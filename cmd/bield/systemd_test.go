package main

import (
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/config"
	"github.com/manasseh-fikadu/bield/internal/tailnet"
)

// install.sh takes "Running" as the word that an upgrade worked, so it has to
// come last, once Bield answers.
func TestServe_tellsSystemd(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "notify")
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: socket, Net: "unixgram"})
	if err != nil {
		t.Skip("no unixgram sockets here:", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	t.Setenv("NOTIFY_SOCKET", socket)

	cfg := testConfig(t, config.Embedded)
	_, _, steps := olderDatabase(t, cfg.DataDir)
	log := startServe(t, cfg, fakeTailnet(tailnet.StateRunning))
	log.waitFor(t, "bield is running")

	if err := conn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	want := []string{"STATUS=Starting"}
	for i, step := range steps {
		want = append(want, fmt.Sprintf("STATUS=Updating the database: %s (%d of %d)", step, i+1, len(steps)))
	}
	want = append(want, "STATUS=Running at http")
	buf := make([]byte, 1024)
	for _, w := range want {
		n, err := conn.Read(buf)
		if err != nil {
			t.Fatalf("waiting for %q: %v", w, err)
		}
		if got := string(buf[:n]); !strings.HasPrefix(got, w) {
			t.Errorf("status = %q, want %q", got, w)
		}
	}
}
