package tailnet

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// directoryAge is how old the management API's lists may get before Status
	// reads them again: a little under every third poll, which is 4 requests
	// a minute. A self-hosted server allows a token 100 by default.
	directoryAge = 3*StatusInterval - StatusInterval/2
	// directoryGap is the shortest time between two reads of the management
	// API, whoever asks and whether or not the last one worked.
	directoryGap = 5 * time.Second
	// daemonAge is how old the daemon's answer may be for WhoIs and Ping,
	// which a page load and a round of pings call many times.
	daemonAge = time.Second
	// daemonTimeout is how long the daemon may take, which checks its servers
	// while it answers.
	daemonTimeout = 10 * time.Second
	// While one of its servers is down, the daemon checks them all again for
	// each answer, one caller after the other, which takes seconds. So callers
	// share a call, and after daemonPatience Ping makes do with the last answer
	// if it's younger than daemonStale. WhoIs never does, since the address may
	// have gone to someone else's peer in the meantime.
	daemonPatience = time.Second
	daemonStale    = 30 * time.Second
	// echoTimeout is how long Ping waits for a reply, which leaves time to ask
	// the daemon about the path within PingTimeout.
	echoTimeout = 4 * time.Second
	// A ping of a peer that NetBird wasn't connected to makes the connection,
	// which starts out relayed. Ping looks settleTries more times, settlePause
	// apart, for the direct path that often follows.
	settleTries = 5
	settlePause = 500 * time.Millisecond
	// handshakeFresh is how old a WireGuard handshake may be on a tunnel that
	// works. NetBird keeps connected tunnels alive, and WireGuard drops a
	// session after 3 minutes without a new handshake.
	handshakeFresh = 3 * time.Minute
	// listenRetry is how often Listen looks again while NetBird isn't ready.
	listenRetry = 2 * time.Second
)

// Why a peer that NetBird says is online has no ping.
var (
	errNotConnected = errors.New("NetBird's policies don't connect this machine to it")
	errPingBlocked  = errors.New("NetBird has a connection to it, but it doesn't answer ICMP pings; a policy may only allow some ports")
)

// NetBird uses the NetBird daemon that runs on the machine. The daemon knows
// how traffic reaches each peer, and NetBird's management API who owns it, so
// this joins the two by the peers' addresses and DNS names.
type NetBird struct {
	daemon *netbirdDaemon
	api    *netbirdAPI
	files  *fileSource
	port   int
	log    *slog.Logger
	echo   func(context.Context, netip.Addr) (time.Duration, error)
	// maxAge and minGap are directoryAge and directoryGap, except in tests.
	maxAge, minGap time.Duration

	// fetching lets one goroutine at a time read the management API. It's
	// taken before mu.
	fetching sync.Mutex

	mu sync.Mutex
	// dir is the last directory that was read, dirErr why the latest read
	// failed, if it did, and triedAt when that was.
	dir     *netbirdDirectory
	dirErr  error
	triedAt time.Time
	seen    *netbirdStatus
	seenAt  time.Time
	asking  *daemonCall
	shared  map[string]bool // the logins it warned about, see logins
	ln      net.Listener
}

var _ Node = (*NetBird)(nil)

// NetBirdOptions configures NewNetBird.
type NetBirdOptions struct {
	TLS TLSFiles
	// Port is the port to serve the app on, on each of the machine's NetBird
	// IPs.
	Port int
	// Socket is the daemon's socket, or "" for DefaultNetBirdSocket.
	Socket string
	// URL is the address of the management API, or "" for NetBird Cloud's.
	URL string
	// Token is an access token for the management API, which only needs to
	// read.
	Token string
	// Logger receives progress while Listen waits for NetBird. Nil discards
	// it.
	Logger *slog.Logger
}

// NewNetBird returns a node on the machine's NetBird. It doesn't connect:
// Listen waits until the daemon and the management API both answer.
func NewNetBird(opts NetBirdOptions) *NetBird {
	log := opts.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &NetBird{
		daemon: newNetBirdDaemon(cmp.Or(opts.Socket, DefaultNetBirdSocket)),
		api:    newNetBirdAPI(cmp.Or(opts.URL, DefaultNetBirdURL), opts.Token),
		files:  newFileSource(opts.TLS), port: opts.Port, log: log,
		echo: icmpEcho, maxAge: directoryAge, minGap: directoryGap, shared: map[string]bool{},
	}
}

// netbirdDirectory is what the management API said at one moment.
type netbirdDirectory struct {
	at    time.Time
	peers []*netbirdMember
}

// netbirdMember is a peer of the account, and who it belongs to.
type netbirdMember struct {
	apiPeer
	addrs []netip.Addr
	// key is the public key the daemon had for the peer when the directory was
	// read. The API doesn't say it. NetBird gives a deleted peer's address to
	// a new one, and the key tells them apart until the next read.
	key string
	// login and name are of the user who enrolled the peer, or "" if nobody
	// did or Bield can't go by them.
	login, name string
}

func (d *netbirdDirectory) member(ip netip.Addr, fqdn string) *netbirdMember {
	for _, m := range d.peers {
		if slices.Contains(m.addrs, ip) && strings.EqualFold(m.DNSLabel, fqdn) {
			return m
		}
	}
	return nil
}

// tags are the peer's groups without the one that every peer is in.
func (m *netbirdMember) tags() []string {
	var out []string
	for _, g := range m.Groups {
		if g.Name != "" && g.Name != "All" {
			out = append(out, g.Name)
		}
	}
	return out
}

// identity returns who a connection from the peer comes from. A peer that
// nobody enrolled has its groups for tags, as a tagged node on Tailscale does.
// Someone's peer has none, since a tag means that a node belongs to no one.
func (m *netbirdMember) identity() *Identity {
	id := &Identity{NodeID: m.ID, NodeName: m.DNSLabel, LoginName: m.login, DisplayName: m.name}
	if m.UserID == "" {
		id.Tags = m.tags()
	}
	return id
}

// daemonCall is a call of the daemon that several callers wait for.
type daemonCall struct {
	done chan struct{} // closed once st and err are set
	st   *netbirdStatus
	err  error
}

// status asks the daemon, unless its last answer is younger than maxAge. If the
// daemon is slow, it returns an answer younger than stale instead of waiting.
func (n *NetBird) status(ctx context.Context, maxAge, stale time.Duration) (*netbirdStatus, error) {
	n.mu.Lock()
	if n.seen != nil && time.Since(n.seenAt) < maxAge {
		defer n.mu.Unlock()
		return n.seen, nil
	}
	call := n.asking
	if call == nil {
		call = &daemonCall{done: make(chan struct{})}
		n.asking = call
		// The others still want the answer if this caller goes away.
		shared := context.WithoutCancel(ctx)
		go func() {
			call.st, call.err = n.askDaemon(shared, false)
			n.mu.Lock()
			n.asking = nil
			n.mu.Unlock()
			close(call.done)
		}()
	}
	n.mu.Unlock()

	patience := time.NewTimer(daemonPatience)
	defer patience.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-call.done:
			return call.st, call.err
		case <-patience.C:
			n.mu.Lock()
			seen, at := n.seen, n.seenAt
			n.mu.Unlock()
			if seen != nil && time.Since(at) < stale {
				return seen, nil
			}
		}
	}
}

// askDaemon asks the daemon now. It fails if the daemon isn't connected to the
// management server that Bield reads. With probe, the daemon checks its
// servers first.
func (n *NetBird) askDaemon(ctx context.Context, probe bool) (*netbirdStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, daemonTimeout)
	defer cancel()
	at := time.Now()
	st, err := n.daemon.status(ctx, probe)
	if err != nil {
		return nil, err
	}
	switch st.state {
	case netbirdConnected:
	case netbirdNeedsLogin, netbirdLoginFailed, netbirdSessionExpired:
		return nil, errors.New("NetBird on this machine has to log in again; run `netbird up`")
	case netbirdConnecting:
		return nil, errors.New("NetBird on this machine is connecting")
	default:
		return nil, errors.New("NetBird on this machine isn't connected; run `netbird up`")
	}
	if !st.full {
		return nil, fmt.Errorf("NetBird only shows its peers to root and the owner of its profile; "+
			"run `sudo netbird profile claim default --owner uid:%d` on this machine (`netbird profile list` has the name if it isn't default)", os.Geteuid())
	}
	if len(st.self.ips) == 0 {
		return nil, errors.New("NetBird on this machine has no address yet")
	}
	// Another server's peers can have the same addresses as this one's.
	if got, want := hostOf(st.management), hostOf(n.api.base); !strings.EqualFold(got, want) {
		return nil, fmt.Errorf("NetBird on this machine uses the management server %s, but BIELD_NETBIRD_URL is %s", got, want)
	}
	n.mu.Lock()
	if at.After(n.seenAt) {
		n.seen, n.seenAt = st, at
	}
	n.mu.Unlock()
	return st, nil
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// directory returns the management API's lists, which it reads again if they're
// older than maxAge. If that fails, it returns the last ones, if there are
// any, with the error.
func (n *NetBird) directory(ctx context.Context, maxAge time.Duration) (*netbirdDirectory, error) {
	n.fetching.Lock()
	defer n.fetching.Unlock()
	n.mu.Lock()
	dir, err, tried := n.dir, n.dirErr, n.triedAt
	n.mu.Unlock()
	if dir != nil && err == nil && time.Since(dir.at) < maxAge {
		return dir, nil
	}
	if !tried.IsZero() && time.Since(tried) < n.minGap {
		if dir == nil && err == nil {
			err = errors.New("NetBird's management API hasn't answered yet")
		}
		return dir, err
	}
	fresh, err := n.readDirectory(ctx)
	n.mu.Lock()
	defer n.mu.Unlock()
	n.triedAt = time.Now()
	switch {
	case err == nil:
		n.dir, n.dirErr = fresh, nil
	case ctx.Err() != nil:
		// The caller went away, which says nothing about the API.
		return n.dir, err
	default:
		n.dirErr = err
	}
	return n.dir, n.dirErr
}

func (n *NetBird) readDirectory(ctx context.Context) (*netbirdDirectory, error) {
	st, err := n.askDaemon(ctx, false)
	if err != nil {
		return nil, err
	}
	peers, err := n.api.peers(ctx)
	if err != nil {
		return nil, err
	}
	users, err := n.api.users(ctx)
	if err != nil {
		return nil, err
	}
	logins := n.logins(users)
	dir := &netbirdDirectory{at: time.Now()}
	for _, p := range peers {
		m := &netbirdMember{apiPeer: p, addrs: p.ips()}
		m.DNSLabel = strings.TrimSuffix(m.DNSLabel, ".")
		for _, ip := range m.addrs {
			if d, ok := st.peer(ip); ok && strings.EqualFold(d.fqdn, m.DNSLabel) {
				m.key = d.publicKey
			}
		}
		if u, ok := logins[p.UserID]; ok && p.UserID != "" {
			m.login, m.name = u.login, u.name
		}
		dir.peers = append(dir.peers, m)
	}
	if dir.member(st.self.ips[0], st.self.fqdn) == nil {
		return nil, errors.New("the token in BIELD_NETBIRD_TOKEN can't see this machine in NetBird; " +
			"make it for a service user with the auditor role, in the account this machine is in")
	}
	return dir, nil
}

type netbirdLogin struct{ login, name string }

// logins returns what Bield calls each user who can sign in, by user ID: their
// email address, or their ID if NetBird has no email for them. Names aren't
// used, since people pick their own.
//
// Bield gives roles to logins, so two users with one email would share a role.
// NetBird allows that when it has several identity providers, and someone could
// set their email to an admin's in one of them, so neither can sign in.
func (n *NetBird) logins(users []apiUser) map[string]netbirdLogin {
	out := map[string]netbirdLogin{}
	count := map[string]int{}
	for _, u := range users {
		if u.ID == "" || u.IsServiceUser || u.IsBlocked || u.PendingApproval {
			continue
		}
		login := cmp.Or(strings.TrimSpace(u.Email), u.ID)
		out[u.ID] = netbirdLogin{login: login, name: u.Name}
		count[strings.ToLower(login)]++
	}
	for id, u := range out {
		key := strings.ToLower(u.login)
		if count[key] < 2 {
			continue
		}
		delete(out, id)
		n.mu.Lock()
		warned := n.shared[key]
		n.shared[key] = true
		n.mu.Unlock()
		if !warned {
			n.log.Warn("several NetBird users have the same email address, so Bield signs none of them in", "email", u.login)
		}
	}
	return out
}

// Status returns the peers of the NetBird account. While the management API
// doesn't answer it fails, so a Poller keeps showing the last ones.
func (n *NetBird) Status(ctx context.Context) (*Status, error) {
	// An answer from this moment is as good, such as the one directory used.
	dir, err := n.directory(ctx, n.maxAge)
	if err != nil {
		return nil, err
	}
	st, err := n.status(ctx, daemonAge, 0)
	if err != nil {
		return nil, err
	}
	out := &Status{State: StateRunning, Network: NetworkNetBird, ControlURL: n.api.base, Peers: []Device{}}
	_, out.Tailnet, _ = strings.Cut(st.self.fqdn, ".")
	self := dir.member(st.self.ips[0], st.self.fqdn)
	if self == nil {
		// Someone renamed this machine since the directory was read.
		return nil, errors.New("NetBird's management API doesn't know this machine by its name yet")
	}
	for _, m := range dir.peers {
		d := m.device()
		if m == self {
			d.Online, d.LastSeen = true, time.Time{}
			out.Self = d
			continue
		}
		for _, ip := range m.addrs {
			if p, ok := st.peer(ip); ok && strings.EqualFold(p.fqdn, m.DNSLabel) {
				d.RxBytes, d.TxBytes = p.rx, p.tx
				d.CurAddr, d.RelayServer = p.path()
				break
			}
		}
		out.Peers = append(out.Peers, d)
	}
	slices.SortFunc(out.Peers, func(a, b Device) int {
		return cmp.Or(cmp.Compare(a.DNSName, b.DNSName), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

func (m *netbirdMember) device() Device {
	d := Device{
		ID: m.ID, HostName: cmp.Or(m.Name, m.Hostname), DNSName: m.DNSLabel, OS: netbirdOS(m.OS),
		IPs: m.addrs, Owner: m.login, Tags: m.tags(), Online: m.Connected, Created: m.CreatedAt,
	}
	if !m.Connected {
		d.LastSeen = m.LastSeen
	}
	return d
}

// netbirdOS returns Tailscale's name for an operating system, which the rest
// of Bield goes by. NetBird has a Linux distribution's own name, such as
// "Ubuntu 26.04", so whatever isn't another system is Linux.
func netbirdOS(s string) string {
	name, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(s)), " ")
	switch name {
	case "":
		return ""
	case "darwin", "macos":
		return "macOS"
	case "windows", "microsoft":
		return "windows"
	case "android", "freebsd":
		return name
	case "ios", "ipados":
		return "iOS"
	}
	return "linux"
}

// path returns the ip:port of a direct path to the peer, or the relay server
// that carries traffic to it, or neither if there's no connection. NetBird
// connects to a peer when there's traffic for it.
func (p netbirdPeer) path() (endpoint, relay string) {
	switch {
	case !p.connected:
		return "", ""
	case p.relayed || p.endpoint == "":
		return "", cmp.Or(hostOf(p.relay), "relay")
	}
	return p.endpoint, ""
}

// Ping sends ICMP echo requests to ip, since the daemon has no ping of its
// own, and asks the daemon which path they took.
func (n *NetBird) Ping(ctx context.Context, ip netip.Addr) (*PingResult, error) {
	st, err := n.status(ctx, daemonAge, daemonStale)
	if err != nil {
		return nil, err
	}
	p, ok := st.peer(ip)
	if !ok {
		return nil, errNotConnected
	}
	idle := !p.connected
	echoCtx, cancel := context.WithTimeout(ctx, echoTimeout)
	defer cancel()
	rtt, echoErr := n.echo(echoCtx, ip)
	if echoErr != nil && echoCtx.Err() == nil {
		return nil, echoErr
	}
	if st, err = n.status(ctx, daemonAge, daemonStale); err != nil {
		return nil, err
	}
	p, ok = st.peer(ip)
	if ok && idle && echoErr == nil {
		if settled := n.settle(ctx, ip); settled != nil {
			p = *settled
		}
		// The first reply waited for the connection.
		if again, err := n.echo(ctx, ip); err == nil {
			rtt = again
		}
	}
	switch {
	case !ok:
		return nil, errNotConnected
	case echoErr != nil && p.connected && time.Since(p.handshake) < handshakeFresh:
		return nil, errPingBlocked
	case echoErr != nil:
		return nil, ErrNoReply
	}
	p.connected = true
	res := &PingResult{Latency: rtt}
	res.Endpoint, res.RelayServer = p.path()
	return res, nil
}

// settle waits a moment for a direct path to ip, and returns the peer as it is
// then, or nil if the daemon doesn't say.
func (n *NetBird) settle(ctx context.Context, ip netip.Addr) *netbirdPeer {
	var last *netbirdPeer
	for i := 0; ; i++ {
		if st, err := n.status(ctx, settlePause/2, daemonStale); err == nil {
			if p, ok := st.peer(ip); ok {
				last = &p
				if endpoint, _ := p.path(); endpoint != "" {
					return last
				}
			}
		}
		if i == settleTries {
			return last
		}
		select {
		case <-ctx.Done():
			return last
		case <-time.After(settlePause):
		}
	}
}

// WhoIs identifies the peer at remoteAddr. The daemon says which key holds the
// address now, and the directory whose that peer is. When they don't agree,
// such as for a peer that just joined, it reads the management API again, and
// a peer that still doesn't match is ErrUnknownPeer. While the API is down,
// peers it named before keep their identity as long as the daemon has the same
// key for them.
func (n *NetBird) WhoIs(ctx context.Context, remoteAddr string) (*Identity, error) {
	ap, err := netip.ParseAddrPort(remoteAddr)
	if err != nil {
		return nil, err
	}
	ip := ap.Addr().Unmap()
	st, err := n.status(ctx, daemonAge, 0)
	if err != nil {
		return nil, err
	}
	self := slices.Contains(st.self.ips, ip)
	p, ok := st.peer(ip)
	if !self && !ok {
		return nil, ErrUnknownPeer
	}
	find := func(dir *netbirdDirectory) *netbirdMember {
		if dir == nil {
			return nil
		}
		if self {
			return dir.member(ip, st.self.fqdn)
		}
		m := dir.member(ip, p.fqdn)
		if m == nil || m.LoginExpired || p.publicKey == "" || m.key != p.publicKey {
			return nil
		}
		return m
	}
	n.mu.Lock()
	dir := n.dir
	n.mu.Unlock()
	if m := find(dir); m != nil {
		return m.identity(), nil
	}
	dir, err = n.directory(ctx, 0)
	if m := find(dir); m != nil {
		return m.identity(), nil
	}
	if err != nil {
		return nil, err
	}
	return nil, ErrUnknownPeer
}

// DERPMap returns no regions, since NetBird has none.
func (n *NetBird) DERPMap(context.Context) ([]DERPRegion, error) { return nil, nil }

// Connectivity has the daemon check its STUN and relay servers.
func (n *NetBird) Connectivity(ctx context.Context) (*Connectivity, error) {
	st, err := n.askDaemon(ctx, true)
	if err != nil {
		return nil, err
	}
	c := &Connectivity{}
	stuns := 0
	for _, r := range st.relays {
		scheme, _, _ := strings.Cut(r.uri, ":")
		switch strings.ToLower(scheme) {
		case "stun", "stuns", "turn", "turns":
			stuns++
			c.UDP = c.UDP || r.available
		default:
			c.RelayServers++
			if r.available {
				c.RelayServersUp++
			}
		}
	}
	if stuns == 0 {
		// Nothing says that UDP is blocked.
		c.UDP = true
	}
	n.mu.Lock()
	dir := n.dir
	n.mu.Unlock()
	if dir != nil {
		if self := dir.member(st.self.ips[0], st.self.fqdn); self != nil {
			// It's empty when NetBird doesn't know the address.
			ip, _ := netip.ParseAddr(self.ConnectionIP)
			ip = ip.Unmap()
			switch {
			case ip.Is4():
				c.IPv4, c.PublicIPv4 = true, ip
			case ip.Is6():
				c.IPv6, c.PublicIPv6 = true, ip
			}
		}
	}
	return c, nil
}

// Dial connects to addr through the machine's network stack, which routes
// NetBird addresses to its interface.
func (n *NetBird) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, network, addr)
}

// Listen waits until the daemon is connected and the management API answers,
// and listens on the machine's NetBird IPs: over HTTPS with the supplied
// certificate files, or else over plain HTTP.
func (n *NetBird) Listen(ctx context.Context) (net.Listener, string, error) {
	last := ""
	for {
		_, err := n.Status(ctx)
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		if msg := err.Error(); msg != last {
			last = msg
			n.log.Warn("waiting for NetBird", "error", err)
		}
		select {
		case <-ctx.Done():
			return nil, "", ctx.Err()
		case <-time.After(listenRetry):
		}
	}
	ln, url, err := n.ListenPort(ctx, n.port)
	if err != nil {
		return nil, "", err
	}
	if n.files == nil {
		n.log.Info("NetBird doesn't issue HTTPS certificates, so Bield uses HTTP over WireGuard. " +
			"Set BIELD_TLS_CERT_FILE and BIELD_TLS_KEY_FILE to use your own certificate")
	}
	n.mu.Lock()
	n.ln = ln
	n.mu.Unlock()
	return ln, url, nil
}

// ListenPort listens on port of each of the machine's NetBird IPs, over HTTPS
// if there are certificate files.
func (n *NetBird) ListenPort(ctx context.Context, port int) (net.Listener, string, error) {
	st, err := n.status(ctx, daemonAge, 0)
	if err != nil {
		return nil, "", err
	}
	ln, err := listenOn(ctx, st.self.ips, port, n.log)
	if err != nil {
		return nil, "", err
	}
	host := st.self.fqdn
	if host == "" {
		host = st.self.ips[0].String()
	}
	if n.files != nil {
		return n.files.wrap(ln, host, port, n.log)
	}
	return ln, appURL("http", host, port), nil
}

// ListenPacket listens on the machine's NetBird IPv4 address.
func (n *NetBird) ListenPacket(ctx context.Context, port int) (net.PacketConn, error) {
	st, err := n.status(ctx, daemonAge, 0)
	if err != nil {
		return nil, err
	}
	return listenPacketOn(ctx, st.self.ips, port)
}

// Close closes the listener. It leaves the machine's NetBird alone.
func (n *NetBird) Close() error {
	n.daemon.close()
	n.api.client.CloseIdleConnections()
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.ln == nil {
		return nil
	}
	return n.ln.Close()
}
