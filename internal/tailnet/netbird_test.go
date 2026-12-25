package tailnet_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/tailnet"
	"github.com/manasseh-fikadu/bield/internal/tailnet/netbirdtest"
)

const (
	webAddr   = "100.90.0.2:40000"
	aliceAddr = "100.90.0.3:40000"
	bobAddr   = "100.90.0.4:40000"
)

func netbirdState() netbirdtest.State {
	return netbirdtest.State{
		Self: "hub",
		Peers: []netbirdtest.Peer{
			{ID: "hub", Name: "hub", Label: "hub.nb.example", IP: "100.90.0.1", OS: "Debian GNU/Linux 13", ConnectionIP: "198.51.100.7"},
			{
				ID: "web", Name: "web", Label: "web.nb.example", IP: "100.90.0.2", IPv6: "fd00::2", OS: "Ubuntu 26.04",
				Groups: []string{"servers"}, Endpoint: "192.0.2.2:51820", Rx: 10, Tx: 20, Handshake: time.Now(),
			},
			{
				ID: "alice", Name: "Alice's Mac", Label: "alice.nb.example", IP: "100.90.0.3", OS: "Darwin 26.1",
				UserID: "u-alice", Groups: []string{"admins", "laptops"}, Relay: "rels://relay.nb.example:443", Handshake: time.Now(),
			},
			{
				ID: "bob", Name: "bob", Label: "bob.nb.example", IP: "100.90.0.4", OS: "windows 11", UserID: "u-bob",
				Offline: true, LastSeen: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
			},
		},
		Users: []netbirdtest.User{
			{ID: "u-alice", Email: "alice@example.com", Name: "Alice"},
			{ID: "u-bob", Email: "bob@example.com", Name: "Bob"},
		},
	}
}

// newNetBird returns a node on a fake NetBird that asks both halves again
// each time, unless ages says otherwise.
func newNetBird(t *testing.T, st netbirdtest.State) (*tailnet.NetBird, *netbirdtest.NetBird) {
	t.Helper()
	fake := netbirdtest.New(t, st)
	n := tailnet.NewNetBird(fake.Options())
	n.SetDirectoryAges(0, 0)
	n.SetEcho(func(context.Context, netip.Addr) (time.Duration, error) { return 5 * time.Millisecond, nil })
	t.Cleanup(func() { _ = n.Close() })
	return n, fake
}

func TestNetBird_Status(t *testing.T) {
	n, fake := newNetBird(t, netbirdState())
	st, err := n.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	want := &tailnet.Status{
		State: tailnet.StateRunning, Network: tailnet.NetworkNetBird, ControlURL: fake.Options().URL, Tailnet: "nb.example",
		Self: tailnet.Device{
			ID: "hub", HostName: "hub", DNSName: "hub.nb.example", OS: "linux",
			IPs: []netip.Addr{netip.MustParseAddr("100.90.0.1")}, Online: true, Created: created,
		},
		Peers: []tailnet.Device{
			{
				ID: "alice", HostName: "Alice's Mac", DNSName: "alice.nb.example", OS: "macOS", Owner: "alice@example.com",
				IPs: []netip.Addr{netip.MustParseAddr("100.90.0.3")}, Tags: []string{"admins", "laptops"}, Online: true,
				RelayServer: "relay.nb.example", Created: created,
			},
			{
				ID: "bob", HostName: "bob", DNSName: "bob.nb.example", OS: "windows", Owner: "bob@example.com",
				IPs: []netip.Addr{netip.MustParseAddr("100.90.0.4")}, Created: created,
				LastSeen: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
			},
			{
				ID: "web", HostName: "web", DNSName: "web.nb.example", OS: "linux",
				IPs:  []netip.Addr{netip.MustParseAddr("100.90.0.2"), netip.MustParseAddr("fd00::2")},
				Tags: []string{"servers"}, Online: true, CurAddr: "192.0.2.2:51820", RxBytes: 10, TxBytes: 20, Created: created,
			},
		},
	}
	if !reflect.DeepEqual(st, want) {
		t.Errorf("Status() =\n%+v\nwant\n%+v", st, want)
	}
}

func TestNetBird_Status_errors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*netbirdtest.State)
		want   string
	}{
		{"wrong token", func(s *netbirdtest.State) { s.API = http.StatusUnauthorized }, "refused the token"},
		{"token may not read", func(s *netbirdtest.State) { s.API = http.StatusForbidden }, "auditor role"},
		{"redirect", func(s *netbirdtest.State) { s.API = http.StatusFound }, "redirects somewhere else"},
		{"API down", func(s *netbirdtest.State) { s.API = http.StatusBadGateway }, "answered 502"},
		{"logged out", func(s *netbirdtest.State) { s.Daemon = "NeedsLogin" }, "has to log in again"},
		{"expired", func(s *netbirdtest.State) { s.Daemon = "SessionExpired" }, "has to log in again"},
		{"connecting", func(s *netbirdtest.State) { s.Daemon = "Connecting" }, "is connecting"},
		{"down", func(s *netbirdtest.State) { s.Daemon = "Idle" }, "isn't connected"},
		{"not the owner of the profile", func(s *netbirdtest.State) { s.NotOwner = true }, "netbird profile claim default --owner uid:"},
		{"another server", func(s *netbirdtest.State) { s.Management = "https://api.netbird.io:443" }, "uses the management server api.netbird.io"},
		{"another account", func(s *netbirdtest.State) { s.Peer("hub").IP = "100.90.7.7" }, "can't see this machine"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, fake := newNetBird(t, netbirdState())
			if tc.name == "another account" {
				fake.UpdateAPI(tc.change)
			} else {
				fake.Update(tc.change)
			}
			st, err := n.Status(t.Context())
			if st != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Status() = %v, %v, want an error with %q", st, err, tc.want)
			}
			if err != nil && strings.Contains(err.Error(), netbirdtest.Token) {
				t.Errorf("the error has the token: %v", err)
			}
		})
	}
}

func TestNetBird_Status_noDaemon(t *testing.T) {
	n := tailnet.NewNetBird(tailnet.NetBirdOptions{Socket: t.TempDir() + "/none.sock", URL: "http://127.0.0.1:1"})
	if _, err := n.Status(t.Context()); err == nil || !strings.Contains(err.Error(), "isn't running on this machine") {
		t.Errorf("Status() error = %v", err)
	}
}

func TestNetBird_Status_readsTheAPIRarely(t *testing.T) {
	n, fake := newNetBird(t, netbirdState())
	n.SetDirectoryAges(time.Hour, 0)
	for range 3 {
		if _, err := n.Status(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if got := fake.Reads(); got != 1 {
		t.Errorf("read the peers %d times, want once", got)
	}

	// Strangers can't make it read more often than the gap.
	n.SetDirectoryAges(time.Hour, time.Hour)
	fake.UpdateDaemon(func(s *netbirdtest.State) { s.Peer("web").Key = "another" })
	n.AgeDaemon(5 * time.Second)
	for range 3 {
		if id, err := n.WhoIs(t.Context(), webAddr); !errors.Is(err, tailnet.ErrUnknownPeer) {
			t.Errorf("WhoIs() = %+v, %v, want ErrUnknownPeer", id, err)
		}
	}
	if got := fake.Reads(); got != 1 {
		t.Errorf("read the peers %d times, want once", got)
	}
}

func TestNetBird_WhoIs(t *testing.T) {
	alice := &tailnet.Identity{NodeID: "alice", NodeName: "alice.nb.example", LoginName: "alice@example.com", DisplayName: "Alice"}
	nobody := &tailnet.Identity{NodeID: "alice", NodeName: "alice.nb.example"}
	user := func(change func(*netbirdtest.User)) func(*netbirdtest.State) {
		return func(s *netbirdtest.State) { change(&s.Users[0]) }
	}
	for _, tc := range []struct {
		name   string
		addr   string
		change func(*netbirdtest.State)
		want   *tailnet.Identity
	}{
		{name: "a user's peer has no tags, whatever its groups", addr: aliceAddr, want: alice},
		{name: "IPv4 in IPv6", addr: "[::ffff:100.90.0.3]:40000", want: alice},
		{
			name: "a peer that joined with a setup key", addr: webAddr,
			want: &tailnet.Identity{NodeID: "web", NodeName: "web.nb.example", Tags: []string{"servers"}},
		},
		{
			name: "a peer over IPv6", addr: "[fd00::2]:40000",
			want: &tailnet.Identity{NodeID: "web", NodeName: "web.nb.example", Tags: []string{"servers"}},
		},
		{name: "Bield's machine", addr: "100.90.0.1:40000", want: &tailnet.Identity{NodeID: "hub", NodeName: "hub.nb.example"}},
		{name: "not on NetBird", addr: "192.0.2.9:40000"},
		{name: "no policy connects it", addr: aliceAddr, change: func(s *netbirdtest.State) { s.Peer("alice").Hidden = true }},
		{name: "its login expired", addr: aliceAddr, change: func(s *netbirdtest.State) { s.Peer("alice").LoginExpired = true }},
		{name: "blocked", addr: aliceAddr, change: user(func(u *netbirdtest.User) { u.Blocked = true }), want: nobody},
		{name: "waits for approval", addr: aliceAddr, change: user(func(u *netbirdtest.User) { u.Pending = true }), want: nobody},
		{name: "service user", addr: aliceAddr, change: user(func(u *netbirdtest.User) { u.Service = true }), want: nobody},
		{name: "deleted user", addr: aliceAddr, change: user(func(u *netbirdtest.User) { u.ID = "u-other" }), want: nobody},
		{
			name: "a user without an email goes by ID, not by the name they picked", addr: aliceAddr,
			change: user(func(u *netbirdtest.User) { u.Email, u.Name = "", "bob@example.com" }),
			want:   &tailnet.Identity{NodeID: "alice", NodeName: "alice.nb.example", LoginName: "u-alice", DisplayName: "bob@example.com"},
		},
		{
			name: "two users with one email", addr: aliceAddr,
			change: user(func(u *netbirdtest.User) { u.Email = "BOB@example.com" }), want: nobody,
		},
		{
			name: "a blocked user with the same email doesn't count", addr: aliceAddr,
			change: func(s *netbirdtest.State) {
				s.Users = append(s.Users, netbirdtest.User{ID: "u-old", Email: "alice@example.com", Blocked: true})
			},
			want: alice,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, fake := newNetBird(t, netbirdState())
			if tc.change != nil {
				fake.Update(tc.change)
			}
			got, err := n.WhoIs(t.Context(), tc.addr)
			if tc.want == nil {
				if got != nil || !errors.Is(err, tailnet.ErrUnknownPeer) {
					t.Errorf("WhoIs() = %+v, %v, want ErrUnknownPeer", got, err)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Errorf("WhoIs() = %+v, %v, want %+v", got, err, tc.want)
			}
		})
	}
}

// NetBird can give a deleted peer's address to a new one. Until Bield reads
// the management API again, the new peer must not get the old one's identity.
func TestNetBird_WhoIs_reusedAddress(t *testing.T) {
	n, fake := newNetBird(t, netbirdState())
	if id, err := n.WhoIs(t.Context(), aliceAddr); err != nil || id.LoginName != "alice@example.com" {
		t.Fatalf("WhoIs() = %+v, %v", id, err)
	}

	mallory := func(s *netbirdtest.State) {
		p := s.Peer("alice")
		p.ID, p.UserID, p.Key = "mallory", "u-bob", "another key"
	}
	fake.UpdateDaemon(mallory)
	fake.UpdateAPI(func(s *netbirdtest.State) { s.API = http.StatusBadGateway })
	n.AgeDaemon(5 * time.Second)
	if id, err := n.WhoIs(t.Context(), aliceAddr); err == nil {
		t.Errorf("WhoIs() with the API down = %+v, want an error", id)
	}

	fake.UpdateAPI(func(s *netbirdtest.State) { s.API = 0; mallory(s) })
	if id, err := n.WhoIs(t.Context(), aliceAddr); err != nil || id.LoginName != "bob@example.com" || id.NodeID != "mallory" {
		t.Errorf("WhoIs() after the API knows = %+v, %v, want bob's peer", id, err)
	}
}

func TestNetBird_WhoIs_whileTheAPIIsDown(t *testing.T) {
	n, fake := newNetBird(t, netbirdState())
	if _, err := n.WhoIs(t.Context(), aliceAddr); err != nil {
		t.Fatal(err)
	}
	fake.UpdateAPI(func(s *netbirdtest.State) { s.API = http.StatusBadGateway })
	n.AgeDaemon(5 * time.Second)
	if id, err := n.WhoIs(t.Context(), aliceAddr); err != nil || id.LoginName != "alice@example.com" {
		t.Errorf("WhoIs() = %+v, %v, want alice still", id, err)
	}
	fake.UpdateDaemon(func(s *netbirdtest.State) { s.Daemon = "Idle" })
	n.AgeDaemon(5 * time.Second)
	if id, err := n.WhoIs(t.Context(), aliceAddr); err == nil {
		t.Errorf("WhoIs() without the daemon = %+v, want an error", id)
	}
}

// While one of its servers is down, the daemon takes seconds to answer. WhoIs
// has to wait, since the address may be another peer's by now.
func TestNetBird_WhoIs_slowDaemon(t *testing.T) {
	t.Parallel()
	const slow = 1500 * time.Millisecond // longer than daemonPatience
	n, fake := newNetBird(t, netbirdState())
	if _, err := n.WhoIs(t.Context(), aliceAddr); err != nil {
		t.Fatal(err)
	}
	fake.UpdateAPI(func(s *netbirdtest.State) { s.API = http.StatusBadGateway })
	var key string
	fake.UpdateDaemon(func(s *netbirdtest.State) {
		s.Slow = slow
		key, s.Peer("alice").Key = s.Peer("alice").Key, "another key"
	})
	n.AgeDaemon(5 * time.Second)
	if id, err := n.WhoIs(t.Context(), aliceAddr); err == nil {
		t.Errorf("WhoIs() once another peer has alice's address = %+v, want an error", id)
	}

	fake.UpdateDaemon(func(s *netbirdtest.State) { s.Peer("alice").Key = key })
	n.AgeDaemon(5 * time.Second)
	if id, err := n.WhoIs(t.Context(), aliceAddr); err != nil || id.LoginName != "alice@example.com" {
		t.Errorf("WhoIs() = %+v, %v, want alice", id, err)
	}

	fake.UpdateDaemon(func(s *netbirdtest.State) { s.Slow = time.Minute })
	n.AgeDaemon(5 * time.Second)
	ctx, cancel := context.WithTimeout(t.Context(), slow)
	defer cancel()
	if id, err := n.WhoIs(ctx, aliceAddr); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("WhoIs() without an answer = %+v, %v, want it to wait", id, err)
	}
}

// A ping says nothing about who a peer belongs to, so the last answer will do.
func TestNetBird_Ping_slowDaemon(t *testing.T) {
	t.Parallel()
	n, fake := newNetBird(t, netbirdState())
	if _, err := n.Status(t.Context()); err != nil {
		t.Fatal(err)
	}
	fake.UpdateDaemon(func(s *netbirdtest.State) { s.Slow = time.Minute })
	n.AgeDaemon(5 * time.Second)
	want := &tailnet.PingResult{Latency: 5 * time.Millisecond, Endpoint: "192.0.2.2:51820"}
	if got, err := n.Ping(t.Context(), netip.MustParseAddr("100.90.0.2")); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Ping() = %+v, %v, want %+v", got, err, want)
	}

	n.AgeDaemon(time.Hour)
	ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
	defer cancel()
	if got, err := n.Ping(ctx, netip.MustParseAddr("100.90.0.2")); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Ping() with an old answer = %+v, %v, want it to wait", got, err)
	}
}

func TestNetBird_Ping(t *testing.T) {
	const web, alice = "100.90.0.2", "100.90.0.3"
	silent := func(ctx context.Context, _ netip.Addr) (time.Duration, error) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
		defer cancel()
		<-ctx.Done()
		return 0, tailnet.ErrNoReply
	}
	idle := func(s *netbirdtest.State) { s.Peer("web").Endpoint = "" }
	for _, tc := range []struct {
		name    string
		ip      string
		change  func(*netbirdtest.State)
		echo    func(context.Context, netip.Addr) (time.Duration, error)
		want    *tailnet.PingResult
		wantErr string
	}{
		{name: "direct", ip: web, want: &tailnet.PingResult{Latency: 5 * time.Millisecond, Endpoint: "192.0.2.2:51820"}},
		{name: "relayed", ip: alice, want: &tailnet.PingResult{Latency: 5 * time.Millisecond, RelayServer: "relay.nb.example"}},
		{
			name: "cut off by the policies", ip: web, change: func(s *netbirdtest.State) { s.Peer("web").Hidden = true },
			wantErr: "policies don't connect",
		},
		{name: "ping fails", ip: web, echo: silent, wantErr: "no reply"},
		{name: "idle and stays relayed for now", ip: web, change: idle, want: &tailnet.PingResult{Latency: 5 * time.Millisecond, RelayServer: "relay"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			n, fake := newNetBird(t, netbirdState())
			if tc.change != nil {
				fake.Update(tc.change)
			}
			if tc.echo != nil {
				n.SetEcho(tc.echo)
			}
			got, err := n.Ping(t.Context(), netip.MustParseAddr(tc.ip))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("Ping() = %+v, %v, want an error with %q", got, err, tc.wantErr)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Ping() = %+v, %v, want %+v", got, err, tc.want)
			}
		})
	}
}

// The first ping of a peer makes the connection, so it's slow and starts out
// relayed.
func TestNetBird_Ping_wakesPeer(t *testing.T) {
	n, fake := newNetBird(t, netbirdState())
	fake.UpdateDaemon(func(s *netbirdtest.State) { s.Peer("web").Endpoint = "" })
	pings := 0
	n.SetEcho(func(context.Context, netip.Addr) (time.Duration, error) {
		if pings++; pings > 1 {
			return time.Millisecond, nil
		}
		fake.UpdateDaemon(func(s *netbirdtest.State) { s.Peer("web").Endpoint = "192.0.2.2:51820" })
		return 90 * time.Millisecond, nil
	})
	got, err := n.Ping(t.Context(), netip.MustParseAddr("100.90.0.2"))
	want := &tailnet.PingResult{Latency: time.Millisecond, Endpoint: "192.0.2.2:51820"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Ping() = %+v, %v, want %+v", got, err, want)
	}
}

func TestNetBird_Ping_noReply(t *testing.T) {
	for _, tc := range []struct {
		name      string
		handshake time.Time
		wantErr   string
	}{
		{"works, so ICMP is blocked", time.Now(), "doesn't answer ICMP"},
		{"the tunnel is stale", time.Now().Add(-time.Hour), tailnet.ErrNoReply.Error()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			n, fake := newNetBird(t, netbirdState())
			fake.UpdateDaemon(func(s *netbirdtest.State) { s.Peer("web").Handshake = tc.handshake })
			n.SetEcho(func(ctx context.Context, _ netip.Addr) (time.Duration, error) {
				<-ctx.Done()
				return 0, ctx.Err()
			})
			if got, err := n.Ping(t.Context(), netip.MustParseAddr("100.90.0.2")); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("Ping() = %+v, %v, want an error with %q", got, err, tc.wantErr)
			}
		})
	}
}

func TestNetBird_Connectivity(t *testing.T) {
	public := netip.MustParseAddr("198.51.100.7")
	for _, tc := range []struct {
		name    string
		servers map[string]bool
		want    tailnet.Connectivity
	}{
		{
			"all answer", map[string]bool{"stun:nb.example:3478": true, "rels://a.example:443": true, "rels://b.example:443": false},
			tailnet.Connectivity{UDP: true, IPv4: true, PublicIPv4: public, RelayServers: 2, RelayServersUp: 1},
		},
		{
			"UDP is blocked", map[string]bool{"stun:nb.example:3478": false, "rels://a.example:443": true},
			tailnet.Connectivity{IPv4: true, PublicIPv4: public, RelayServers: 1, RelayServersUp: 1},
		},
		{"no STUN server to tell", nil, tailnet.Connectivity{UDP: true, IPv4: true, PublicIPv4: public}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := netbirdState()
			st.Servers = tc.servers
			n, fake := newNetBird(t, st)
			if _, err := n.Status(t.Context()); err != nil {
				t.Fatal(err)
			}
			if fake.Probes() != 0 {
				t.Error("Status had the daemon check its servers")
			}
			got, err := n.Connectivity(t.Context())
			if err != nil || !reflect.DeepEqual(*got, tc.want) {
				t.Errorf("Connectivity() = %+v, %v, want %+v", got, err, tc.want)
			}
			if fake.Probes() != 1 {
				t.Errorf("the daemon checked its servers %d times, want once", fake.Probes())
			}
		})
	}
}

func TestNetBird_Listen(t *testing.T) {
	st := netbirdState()
	st.Peer("hub").IP = "127.0.0.1"
	fake := netbirdtest.New(t, st)
	fake.UpdateDaemon(func(s *netbirdtest.State) { s.Daemon = "NeedsLogin" })

	var logs logBuffer
	opts := fake.Options()
	opts.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	n := tailnet.NewNetBird(opts)
	n.SetDirectoryAges(0, 0)

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, _, err := n.Listen(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Listen() while logged out = %v", err)
	}
	if got := logs.count("waiting for NetBird"); got != 1 {
		t.Errorf("logged that it waits %d times, want once:\n%s", got, logs.String())
	}

	fake.UpdateDaemon(func(s *netbirdtest.State) { s.Daemon = "Connected" })
	ln, url, err := n.Listen(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(url, "http://hub.nb.example") {
		t.Errorf("URL = %q", url)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "hi") }), ReadHeaderTimeout: time.Minute}
	go func() { _ = srv.Serve(ln) }()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+ln.Addr().String(), nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if err := n.Close(); err != nil {
		t.Errorf("Close() = %v", err)
	}
	if strings.Contains(logs.String(), netbirdtest.Token) {
		t.Errorf("the log has the token:\n%s", logs.String())
	}
}

func TestNetBird_DERPMap(t *testing.T) {
	n, _ := newNetBird(t, netbirdState())
	if got, err := n.DERPMap(t.Context()); err != nil || len(got) != 0 {
		t.Errorf("DERPMap() = %v, %v", got, err)
	}
}

func TestNetBirdOS(t *testing.T) {
	for in, want := range map[string]string{
		"Debian GNU/Linux 13": "linux", "Ubuntu 26.04": "linux", "Alpine Linux": "linux", "linux": "linux",
		"Darwin 26.1": "macOS", "windows 11": "windows", "Microsoft Windows 11": "windows",
		"android 16": "android", "iOS 26": "iOS", "iPadOS 26": "iOS", "FreeBSD 15": "freebsd", "": "",
	} {
		if got := tailnet.NetBirdOS(in); got != want {
			t.Errorf("NetBirdOS(%q) = %q, want %q", in, got, want)
		}
	}
}
