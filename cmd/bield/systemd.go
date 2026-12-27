package main

import (
	"log/slog"
	"net"
	"os"
	"strings"
)

// running starts the status that Bield gives systemd once it answers.
// install.sh waits for it after an upgrade.
const running = "Running"

// systemdStatus returns a function that tells systemd what Bield is doing,
// which "systemctl status bield" shows. It does nothing without systemd.
func systemdStatus(logger *slog.Logger) func(status string) {
	const env = "NOTIFY_SOCKET"
	socket := os.Getenv(env)
	if socket == "" {
		return func(string) {}
	}
	// Tailscale's library and the commands Bield runs would use it as well, and
	// the last status is the one that counts.
	if err := os.Unsetenv(env); err != nil {
		logger.Debug("keep systemd's socket", "error", err)
	}
	return func(status string) {
		conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: socket, Net: "unixgram"})
		if err == nil {
			_, err = conn.Write([]byte("STATUS=" + strings.ReplaceAll(status, "\n", " ")))
			_ = conn.Close()
		}
		if err != nil {
			logger.Debug("tell systemd the status", "error", err)
		}
	}
}
