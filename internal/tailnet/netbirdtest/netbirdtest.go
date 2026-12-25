// Package netbirdtest fakes the two halves of NetBird that Bield asks: the
// daemon on its own machine, which speaks gRPC on a socket, and the management
// API. Tests use it with the real tailnet.NetBird, so they need no NetBird.
package netbirdtest

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protowire"

	"github.com/manasseh-fikadu/bield/internal/tailnet"
)

// Token is the access token that the management API takes.
const Token = "not-a-secret"

// State is what NetBird knows.
type State struct {
	// Self is the ID of the peer that Bield's machine is.
	Self  string
	Peers []Peer
	Users []User

	// Daemon is the daemon's state, such as "NeedsLogin".
	Daemon string
	// Slow is how long the daemon takes to answer.
	Slow time.Duration
	// NotOwner has the daemon leave out everything but its state, as it does
	// for a user who doesn't own its profile.
	NotOwner bool
	// Management is the server that the daemon uses, or "" for the fake's own.
	Management string
	// Servers are the daemon's STUN and relay servers, and whether they
	// answer.
	Servers map[string]bool

	// API is the HTTP status of the management API's answers, if they fail.
	API int
}

// Peer is a machine on the network.
type Peer struct {
	ID string
	// Name is what the peer is called, and Label its name in NetBird's DNS.
	Name, Label string
	IP, IPv6    string
	OS          string
	// UserID is the user who enrolled the peer, or "" for a setup key.
	UserID string
	// Groups are its groups besides All.
	Groups       []string
	Offline      bool
	LoginExpired bool
	LastSeen     time.Time
	ConnectionIP string

	// Key is the peer's WireGuard key, or "" for one made of its ID.
	Key string
	// Hidden is a peer that no policy connects to Bield's machine.
	Hidden bool
	// Endpoint is its address on a direct path, and Relay the relay server on
	// a relayed one. Without either, the daemon isn't connected to it.
	Endpoint, Relay string
	Handshake       time.Time
	Rx, Tx          int64
}

// User is someone in the account.
type User struct {
	ID, Email, Name           string
	Service, Blocked, Pending bool
}

// NetBird is a fake NetBird.
type NetBird struct {
	socket string
	url    string

	mu     sync.Mutex
	daemon State
	api    State
	reads  int
	probes int
}

// New starts a fake NetBird that stops when the test ends.
func New(tb testing.TB, st State) *NetBird {
	tb.Helper()
	if st.Daemon == "" {
		st.Daemon = "Connected"
	}
	n := &NetBird{daemon: st, api: st}

	// A socket's path can't be as long as TempDir's.
	dir, err := os.MkdirTemp("", "nb") //nolint:usetesting // See above.
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = os.RemoveAll(dir) })
	n.socket = filepath.Join(dir, "netbird.sock")
	ln, err := new(net.ListenConfig).Listen(tb.Context(), "unix", n.socket)
	if err != nil {
		tb.Fatal(err)
	}
	var protocols http.Protocols
	protocols.SetUnencryptedHTTP2(true)
	daemon := &http.Server{Handler: http.HandlerFunc(n.serveDaemon), Protocols: &protocols, ReadHeaderTimeout: time.Minute}
	go func() { _ = daemon.Serve(ln) }()
	tb.Cleanup(func() { _ = daemon.Close() })

	api := httptest.NewServer(http.HandlerFunc(n.serveAPI))
	tb.Cleanup(api.Close)
	n.url = api.URL
	return n
}

// Options are the options for tailnet.NewNetBird that use the fake.
func (n *NetBird) Options() tailnet.NetBirdOptions {
	return tailnet.NetBirdOptions{Socket: n.socket, URL: n.url, Token: Token}
}

// Update changes what both halves say.
func (n *NetBird) Update(change func(*State)) {
	n.UpdateDaemon(change)
	n.UpdateAPI(change)
}

// UpdateDaemon changes what the daemon says, as when the management API hasn't
// heard yet or Bield hasn't asked it.
func (n *NetBird) UpdateDaemon(change func(*State)) { n.update(&n.daemon, change) }

// UpdateAPI changes what the management API says.
func (n *NetBird) UpdateAPI(change func(*State)) { n.update(&n.api, change) }

func (n *NetBird) update(st *State, change func(*State)) {
	n.mu.Lock()
	defer n.mu.Unlock()
	// The two halves start out with the same slices.
	st.Peers, st.Users = slices.Clone(st.Peers), slices.Clone(st.Users)
	change(st)
}

// Reads returns how often the management API's list of peers was read.
func (n *NetBird) Reads() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.reads
}

// Probes returns how often the daemon was asked to check its servers.
func (n *NetBird) Probes() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.probes
}

// Peer returns the peer with the ID in st, to change in Update.
func (st *State) Peer(id string) *Peer {
	for i := range st.Peers {
		if st.Peers[i].ID == id {
			return &st.Peers[i]
		}
	}
	panic("netbirdtest: no peer " + id)
}

func (p Peer) key() string {
	if p.Key != "" {
		return p.Key
	}
	return "key of " + p.ID
}

func (n *NetBird) serveAPI(w http.ResponseWriter, r *http.Request) {
	n.mu.Lock()
	defer n.mu.Unlock()
	switch {
	case r.Header.Get("Authorization") != "Token "+Token:
		http.Error(w, `{"message":"token invalid","code":401}`, http.StatusUnauthorized)
		return
	case n.api.API >= 300 && n.api.API < 400:
		http.Redirect(w, r, "/elsewhere", n.api.API)
		return
	case n.api.API != 0:
		http.Error(w, `{"message":"no"}`, n.api.API)
		return
	}
	var out any
	switch r.Method + " " + r.URL.Path {
	case "GET /api/peers":
		n.reads++
		out = n.api.apiPeers()
	case "GET /api/users":
		out = n.api.apiUsers()
	default:
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(out); err != nil {
		panic(err)
	}
}

func (st *State) apiPeers() []map[string]any {
	out := []map[string]any{}
	for _, p := range st.Peers {
		groups := []map[string]any{{"id": "all", "name": "All"}}
		for _, g := range p.Groups {
			groups = append(groups, map[string]any{"id": g, "name": g})
		}
		out = append(out, map[string]any{
			"id": p.ID, "name": p.Name, "hostname": p.Name, "ip": p.IP, "ipv6": p.IPv6,
			"dns_label": p.Label, "os": p.OS, "user_id": p.UserID, "groups": groups,
			"connected": !p.Offline, "login_expired": p.LoginExpired, "connection_ip": p.ConnectionIP,
			"last_seen": p.LastSeen, "created_at": time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		})
	}
	return out
}

func (st *State) apiUsers() []map[string]any {
	out := []map[string]any{}
	for _, u := range st.Users {
		out = append(out, map[string]any{
			"id": u.ID, "email": u.Email, "name": u.Name,
			"is_service_user": u.Service, "is_blocked": u.Blocked, "pending_approval": u.Pending,
		})
	}
	return out
}

func (n *NetBird) serveDaemon(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	w.Header().Set("Content-Type", "application/grpc")
	if err != nil || r.URL.Path != "/daemon.DaemonService/Status" || len(body) < 5 {
		w.Header().Set("Grpc-Status", "12")
		w.Header().Set("Grpc-Message", "unknown method%3A "+r.URL.Path)
		return
	}
	n.mu.Lock()
	// The second field, true, has it check its servers.
	if len(body) > 7 {
		n.probes++
	}
	slow := n.daemon.Slow
	n.mu.Unlock()
	select {
	case <-r.Context().Done():
		return
	case <-time.After(slow):
	}
	// The real one also checks its servers first, and then says what it knows.
	n.mu.Lock()
	msg := n.daemon.message(n.url)
	n.mu.Unlock()
	w.Header().Set("Trailer", "Grpc-Status")
	_, _ = w.Write(binary.BigEndian.AppendUint32([]byte{0}, uint32(len(msg)))) //nolint:gosec // G115: a test's status is small.
	_, _ = w.Write(msg)
	w.Header().Set("Grpc-Status", "0")
}

// message is the daemon's StatusResponse, with the field numbers of NetBird's
// client/proto/daemon.proto.
func (st *State) message(url string) []byte {
	if st.NotOwner {
		return new(message).string(1, st.Daemon).string(3, "0.86.0").b
	}
	var full message
	management := st.Management
	if management == "" {
		management = url
	}
	full.message(1, new(message).string(1, management).bool(2, true))
	for _, p := range st.Peers {
		if p.ID == st.Self {
			self := new(message).string(1, p.IP+"/16").string(2, p.key()).string(4, p.Label)
			if p.IPv6 != "" {
				self.string(8, p.IPv6+"/64")
			}
			full.message(3, self)
			continue
		}
		if p.Hidden {
			continue
		}
		state := "Connected"
		if p.Offline || p.Endpoint == "" && p.Relay == "" {
			state = "Idle"
		}
		peer := new(message).string(1, p.IP).string(2, p.key()).string(3, state).
			bool(5, p.Relay != "").string(9, p.Label).string(11, p.Endpoint).
			int(13, p.Rx).int(14, p.Tx).string(18, p.Relay).string(20, p.IPv6)
		if !p.Handshake.IsZero() {
			peer.message(12, new(message).int(1, p.Handshake.Unix()).int(2, int64(p.Handshake.Nanosecond())))
		}
		full.message(4, peer)
	}
	for uri, up := range st.Servers {
		full.message(5, new(message).string(1, uri).bool(2, up))
	}
	return new(message).string(1, st.Daemon).message(2, &full).string(3, "0.86.0").b
}

// message builds a protobuf message. Like protobuf, it leaves out zero values.
type message struct{ b []byte }

func (m *message) string(num protowire.Number, s string) *message {
	if s != "" {
		m.b = protowire.AppendString(protowire.AppendTag(m.b, num, protowire.BytesType), s)
	}
	return m
}

func (m *message) bool(num protowire.Number, v bool) *message {
	if v {
		return m.int(num, 1)
	}
	return m
}

func (m *message) int(num protowire.Number, v int64) *message {
	if v != 0 {
		m.b = protowire.AppendVarint(protowire.AppendTag(m.b, num, protowire.VarintType), uint64(v)) //nolint:gosec // G115: protobuf sends an int64 as these bits.
	}
	return m
}

func (m *message) message(num protowire.Number, sub *message) *message {
	m.b = protowire.AppendBytes(protowire.AppendTag(m.b, num, protowire.BytesType), sub.b)
	return m
}
