package ssh_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/manasseh-fikadu/bield/internal/ssh"
	"github.com/manasseh-fikadu/bield/internal/ssh/sshtest"
)

// stdioConn is a command's input and output as a connection.
type stdioConn struct {
	net.Conn
	x *sshtest.Exec
}

func (c stdioConn) Read(b []byte) (int, error)  { return c.x.Stdin.Read(b) }
func (c stdioConn) Write(b []byte) (int, error) { return c.x.Stdout.Write(b) }

func TestManager_dockerOverTailscaleSSH(t *testing.T) {
	const system = "/var/run/docker.sock"
	for _, tt := range []struct {
		name, socket string
		// stderr is what the machine's docker command fails with, if it does.
		stderr string
		// viaCommand says whether Bield runs the docker command.
		viaCommand bool
		wantErr    string
	}{
		{name: "system socket", socket: system, viaCommand: true},
		{name: "socket in the home", socket: "/home/alice/.docker/run/docker.sock"},
		{name: "no docker command", socket: system, stderr: "sh: 1: exec: docker: not found\n", viaCommand: true, wantErr: "docker: not found"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newEnv(t, envOptions{noRun: true})
				e.laptop.TailscaleSSH(sshtest.PolicyAccept)
				e.laptop.HandleSocket(tt.socket, dockerPing)
				ran := make(chan string, 10)
				e.laptop.Handle(func(x *sshtest.Exec) int {
					if !strings.Contains(x.Command, "dial-stdio") {
						_, _ = io.WriteString(x.Stdout, "docker="+tt.socket+"\n")
						return 0
					}
					ran <- x.Command
					if tt.stderr != "" {
						_, _ = io.WriteString(x.Stderr, tt.stderr)
						return 127
					}
					dockerPing(stdioConn{x: x})
					return 0
				})
				e.setUp(t, "laptop", "alice")
				a, err := e.m.Check(t.Context(), "laptop")
				if err != nil {
					t.Fatal(err)
				}
				works := tt.wantErr == ""
				if a.State != ssh.StateOK || a.Docker == nil || *a.Docker != works || a.DockerSocket != tt.socket ||
					!strings.Contains(a.DockerError, tt.wantErr) || works && a.DockerError != "" {
					t.Errorf("Check = %+v, want docker %v with an error containing %q", a, works, tt.wantErr)
				}

				// Docker's client connects the same way, and gets the same error.
				client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					return e.m.DialDocker(ctx, "laptop")
				}}}
				defer client.CloseIdleConnections()
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://docker/_ping", nil)
				if err != nil {
					t.Fatal(err)
				}
				res, err := client.Do(req)
				switch {
				case works && err != nil:
					t.Errorf("ping: %v", err)
				case works:
					_ = res.Body.Close()
				case err == nil || !strings.Contains(err.Error(), tt.wantErr):
					t.Errorf("ping = %v, want an error containing %q", err, tt.wantErr)
				}
				if got := len(ran) > 0; got != tt.viaCommand {
					t.Errorf("ran the docker command: %v, want %v", got, tt.viaCommand)
				}
				if tt.viaCommand {
					if cmd := <-ran; !strings.Contains(cmd, tt.socket) {
						t.Errorf("ran %q, want it to name %s", cmd, tt.socket)
					}
				}
			})
		})
	}
}
