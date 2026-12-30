package relay

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/pion/logging"
	"github.com/pion/turn/v5"

	"github.com/manasseh-fikadu/bield/internal/screen/wire"
)

var local = netip.MustParseAddr("127.0.0.1")

// newRelay makes a relay on free ports of this machine.
func newRelay(t *testing.T, listens *int) *Relay {
	t.Helper()
	return New(func(ctx context.Context, port int) (net.PacketConn, error) {
		if port == Port && listens != nil {
			*listens++
		}
		var lc net.ListenConfig
		return lc.ListenPacket(ctx, "udp4", "127.0.0.1:0")
	})
}

func grant(t *testing.T, r *Relay, peers ...netip.Addr) *Grant {
	t.Helper()
	g, err := r.Grant(t.Context(), peers)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(g.Close)
	return g
}

func client(t *testing.T, url, user, password string) *turn.Client {
	t.Helper()
	var lc net.ListenConfig
	pc, err := lc.ListenPacket(t.Context(), "udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := strings.TrimSuffix(strings.TrimPrefix(url, "turn:"), "?transport=udp")
	c, err := turn.NewClient(&turn.ClientConfig{
		TURNServerAddr: addr, Conn: pc, Username: user, Password: password, Realm: realm, RTO: 50 * time.Millisecond,
		LoggerFactory: &logging.DefaultLoggerFactory{Writer: io.Discard, DefaultLogLevel: logging.LogLevelDisabled},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Listen(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c.Close()
		_ = pc.Close()
	})
	return c
}

// machine answers what it gets with the same, from a port.
func machine(t *testing.T, port int) net.Addr {
	t.Helper()
	pc, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
	if err != nil {
		t.Skipf("a port the test needs is taken: %v", err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	go func() {
		b := make([]byte, 1500)
		for {
			n, from, err := pc.ReadFrom(b)
			if err != nil {
				return
			}
			_, _ = pc.WriteTo(b[:n], from)
		}
	}()
	return pc.LocalAddr()
}

func echoes(t *testing.T, c net.PacketConn, to net.Addr) bool {
	t.Helper()
	b := make([]byte, 100)
	for range 5 {
		if _, err := c.WriteTo([]byte("hi"), to); err != nil {
			return false
		}
		_ = c.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		if n, _, err := c.ReadFrom(b); err == nil && string(b[:n]) == "hi" {
			return true
		}
	}
	return false
}

func TestRelay(t *testing.T) {
	t.Parallel()
	listens := 0
	r := newRelay(t, &listens)
	g := grant(t, r, local)
	c := client(t, g.URL, g.Username, g.Password)
	pc, err := c.Allocate()
	if err != nil {
		t.Fatal(err)
	}
	if !echoes(t, pc, machine(t, wire.MinPort+7)) {
		t.Error("nothing comes back from the machine")
	}
	if echoes(t, pc, machine(t, 0)) {
		t.Error("the relay reaches another port of the machine")
	}

	// Another session's machine is out of reach, and its password no use.
	other := grant(t, r, netip.MustParseAddr("127.0.0.2"))
	pc2, err := client(t, other.URL, other.Username, other.Password).Allocate()
	if err != nil {
		t.Fatal(err)
	}
	if echoes(t, pc2, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: wire.MinPort + 7}) {
		t.Error("a session reaches another's machine")
	}
	if _, err := client(t, g.URL, g.Username, other.Password).Allocate(); err == nil {
		t.Error("the relay let in the wrong password")
	}
	if _, err := client(t, g.URL, "nobody", "nothing").Allocate(); err == nil {
		t.Error("the relay let in a stranger")
	}

	// The session's end closes its way through, and leaves the other's.
	g.Close()
	g.Close()
	if echoes(t, pc, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: wire.MinPort + 7}) {
		t.Error("the relay goes on after the session")
	}
	if _, err := client(t, g.URL, g.Username, g.Password).Allocate(); err == nil {
		t.Error("the relay let in a session that ended")
	}
	if listens != 1 {
		t.Errorf("listened %d times for two sessions, want once", listens)
	}
	other.Close()
	r.mu.Lock()
	open := r.server != nil || len(r.clients) > 0
	r.mu.Unlock()
	if open {
		t.Error("the relay is open with no session")
	}
	grant(t, r, local)
	if listens != 2 {
		t.Errorf("listened %d times, want again for the next session", listens)
	}
}

func TestRelay_quota(t *testing.T) {
	t.Parallel()
	g := grant(t, newRelay(t, nil), local)
	for i := range maxConns + 1 {
		_, err := client(t, g.URL, g.Username, g.Password).Allocate()
		if ok := i < maxConns; ok != (err == nil) {
			t.Errorf("way %d through the relay: %v", i+1, err)
		}
	}
}

func TestRelay_errors(t *testing.T) {
	t.Parallel()
	if _, err := newRelay(t, nil).Grant(t.Context(), nil); err == nil {
		t.Error("Grant let a session through to nowhere")
	}
	broken := errors.New("no network")
	r := New(func(context.Context, int) (net.PacketConn, error) { return nil, broken })
	if _, err := r.Grant(t.Context(), []netip.Addr{local}); !errors.Is(err, broken) {
		t.Errorf("Grant = %v, want %v", err, broken)
	}
}
