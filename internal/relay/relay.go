// Package relay passes a desktop's video on between a browser and a machine
// that can't reach each other, such as when a tailnet policy lets both reach
// only the hub. It's a TURN server on the hub's tailnet address, open only
// while a desktop that may need it is.
//
// The video is encrypted between the browser and the machine, so the hub
// passes on what it can't read. Each session gets a name and password of its
// own, which reach only that session's machine, on the ports bield-desktop
// uses.
package relay

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"net/netip"
	"slices"
	"sync"

	"github.com/pion/logging"
	"github.com/pion/turn/v5"

	"github.com/manasseh-fikadu/bield/internal/screen/wire"
)

// Port is the UDP port the relay listens on. TURN's own, 3478, is often taken
// on a machine that runs a tailnet's control server.
const Port = 4709

const (
	realm = "bield"
	// maxConns is how many ways through the relay one session gets. A browser
	// asks for one for each of its own addresses.
	maxConns = 8
)

// Relay is the hub's relay. It listens while there's a Grant.
type Relay struct {
	listen func(ctx context.Context, port int) (net.PacketConn, error)

	mu     sync.Mutex
	server *turn.Server
	addr   netip.AddrPort
	// grants are by user name, and clients the grant each browser address
	// last signed in with.
	grants  map[string]*Grant
	clients map[string]*Grant
}

// New makes a relay that listens with listen, on the hub's tailnet address.
// Port 0 is any free one.
func New(listen func(ctx context.Context, port int) (net.PacketConn, error)) *Relay {
	return &Relay{listen: listen, grants: map[string]*Grant{}, clients: map[string]*Grant{}}
}

// Grant is one session's way through the relay.
type Grant struct {
	// URL is the relay's, for the browser's WebRTC.
	URL                string
	Username, Password string

	relay *Relay
	peers []netip.Addr
	conns map[*conn]bool
}

// Grant lets one session through to the machine at peers, until its Close.
func (r *Relay) Grant(ctx context.Context, peers []netip.Addr) (*Grant, error) {
	if len(peers) == 0 {
		return nil, errors.New("the machine has no tailnet address")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.server == nil {
		if err := r.start(ctx); err != nil {
			return nil, err
		}
	}
	g := &Grant{
		URL: "turn:" + r.addr.String() + "?transport=udp", Username: rand.Text(), Password: rand.Text(),
		relay: r, peers: slices.Clone(peers), conns: map[*conn]bool{},
	}
	r.grants[g.Username] = g
	return g, nil
}

// Close ends the session's way through the relay.
func (g *Grant) Close() {
	r := g.relay
	r.mu.Lock()
	if r.grants[g.Username] != g {
		r.mu.Unlock()
		return
	}
	delete(r.grants, g.Username)
	for addr, other := range r.clients {
		if other == g {
			delete(r.clients, addr)
		}
	}
	conns := g.conns
	g.conns = nil
	var server *turn.Server
	if len(r.grants) == 0 {
		server, r.server = r.server, nil
	}
	r.mu.Unlock()
	// These call back into the relay.
	for c := range conns {
		_ = c.Close()
	}
	if server != nil {
		_ = server.Close()
	}
}

func (r *Relay) start(ctx context.Context) error {
	pc, err := r.listen(ctx, Port)
	if err != nil {
		return err
	}
	addr, ok := pc.LocalAddr().(*net.UDPAddr)
	if !ok {
		return errors.Join(errors.New("the relay has no UDP address"), pc.Close())
	}
	server, err := turn.NewServer(turn.ServerConfig{
		Realm:       realm,
		AuthHandler: r.authenticate,
		QuotaHandler: func(user, _ string, _ net.Addr) bool {
			r.mu.Lock()
			defer r.mu.Unlock()
			g := r.grants[user]
			return g != nil && len(g.conns) < maxConns
		},
		PacketConnConfigs: []turn.PacketConnConfig{{
			PacketConn: pc, RelayAddressGenerator: generator{r}, PermissionHandler: r.permit,
		}},
		LoggerFactory: &logging.DefaultLoggerFactory{Writer: io.Discard, DefaultLogLevel: logging.LogLevelDisabled},
	})
	if err != nil {
		return errors.Join(err, pc.Close())
	}
	r.server = server
	r.addr = netip.AddrPortFrom(addr.AddrPort().Addr().Unmap(), addr.AddrPort().Port())
	return nil
}

func (r *Relay) authenticate(ra *turn.RequestAttributes) (user string, key []byte, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	g := r.grants[ra.Username]
	if g == nil {
		return "", nil, false
	}
	// Each request signs in, so permit asks about the one that just did.
	r.clients[ra.SrcAddr.String()] = g
	return g.Username, turn.GenerateAuthKey(g.Username, ra.Realm, g.Password), true
}

func (r *Relay) permit(client net.Addr, peer net.IP) bool {
	ip, ok := netip.AddrFromSlice(peer)
	if !ok {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	g := r.clients[client.String()]
	return g != nil && slices.Contains(g.peers, ip.Unmap())
}

// generator makes the address each way through the relay has toward the
// machine.
type generator struct{ r *Relay }

func (generator) Validate() error { return nil }

func (g generator) AllocatePacketConn(conf turn.AllocateListenerConfig) (net.PacketConn, net.Addr, error) {
	pc, err := g.r.listen(context.Background(), 0)
	if err != nil {
		return nil, nil, err
	}
	g.r.mu.Lock()
	defer g.r.mu.Unlock()
	grant := g.r.grants[conf.UserID]
	if grant == nil {
		return nil, nil, errors.Join(errors.New("the session ended"), pc.Close())
	}
	c := &conn{PacketConn: pc, grant: grant}
	grant.conns[c] = true
	return c, pc.LocalAddr(), nil
}

var errUDPOnly = errors.New("the relay takes only UDP")

func (generator) AllocateListener(turn.AllocateListenerConfig) (net.Listener, net.Addr, error) {
	return nil, nil, errUDPOnly
}

func (generator) AllocateConn(turn.AllocateConnConfig) (net.Conn, error) { return nil, errUDPOnly }

// conn is one way through, which reaches only bield-desktop's ports.
type conn struct {
	net.PacketConn
	grant *Grant
}

func (c *conn) WriteTo(b []byte, to net.Addr) (int, error) {
	if a, ok := to.(*net.UDPAddr); !ok || a.Port < wire.MinPort || a.Port > wire.MaxPort {
		// The server would take an error for the connection's end.
		return len(b), nil
	}
	return c.PacketConn.WriteTo(b, to)
}

func (c *conn) Close() error {
	r := c.grant.relay
	r.mu.Lock()
	delete(c.grant.conns, c)
	r.mu.Unlock()
	return c.PacketConn.Close()
}
