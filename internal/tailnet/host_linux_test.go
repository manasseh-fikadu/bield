package tailnet

import (
	"net"
	"net/http"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
	"tailscale.com/net/netmon"
	"tailscale.com/net/netns"
	"tailscale.com/types/logger"
	"tailscale.com/util/eventbus"
)

func TestHostConnectivityRouting(t *testing.T) {
	// netns is process-wide, so this test must not run in parallel.
	t.Cleanup(func() { netns.SetEnabled(true) })

	for _, tc := range []struct {
		name   string
		status string
		bound  bool
	}{
		{"no exit node", `{}`, false},
		{"exit node", `{"ExitNodeStatus":{"ID":"n1"}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A tailscaled that only answers status, so the check stops at
			// the DERP map, after it has chosen the routing.
			socket := filepath.Join(t.TempDir(), "s")
			ln, err := new(net.ListenConfig).Listen(t.Context(), "unix", socket)
			if err != nil {
				t.Fatal(err)
			}
			mux := http.NewServeMux()
			mux.HandleFunc("/localapi/v0/status", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(tc.status))
			})
			srv := &http.Server{Handler: mux} //nolint:gosec // G112: a test server on a unix socket.
			go func() { _ = srv.Serve(ln) }()
			defer func() { _ = srv.Close() }()

			h, err := NewHost(t.Context(), HostOptions{Socket: socket})
			if err != nil {
				t.Fatal(err)
			}
			netns.SetEnabled(!tc.bound)
			if _, err := h.Connectivity(t.Context()); err == nil {
				t.Fatal("Connectivity without a DERP map: got no error")
			}
			if got := probeSocketBypasses(t); got != tc.bound {
				t.Errorf("netcheck socket bypasses the normal routes: got %v, want %v", got, tc.bound)
			}
		})
	}
}

// probeSocketBypasses opens a socket as netcheck does and reports whether it
// has a bypass mark or is bound to an interface.
func probeSocketBypasses(t *testing.T) bool {
	t.Helper()
	bus := eventbus.New()
	defer bus.Close()
	mon, err := netmon.New(bus, logger.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer mon.Close()
	pc, err := netns.Listener(logger.Discard, mon).ListenPacket(t.Context(), "udp4", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pc.Close() }()
	udp, ok := pc.(*net.UDPConn)
	if !ok {
		t.Fatalf("got packet connection %T, want *net.UDPConn", pc)
	}
	raw, err := udp.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var bypasses bool
	if err := raw.Control(func(fd uintptr) {
		mark, err := unix.GetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_MARK)
		if err != nil {
			t.Error(err)
		}
		device, err := unix.GetsockoptString(int(fd), unix.SOL_SOCKET, unix.SO_BINDTODEVICE)
		if err != nil {
			t.Error(err)
		}
		bypasses = mark != 0 || device != ""
	}); err != nil {
		t.Fatal(err)
	}
	return bypasses
}
