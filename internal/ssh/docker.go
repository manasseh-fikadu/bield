package ssh

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"time"

	gossh "golang.org/x/crypto/ssh"
)

// dockerScript connects its input and output to the Docker socket $1, as the
// docker command does itself on a host it reaches over SSH.
const dockerScript = `exec docker -H "unix://$1" system dial-stdio`

// dialDocker connects to the Docker socket at path on t. Tailscale SSH only
// forwards sockets in the user's home, /tmp and /run/user, whoever the user
// is, so if the SSH server won't forward this one, it goes through the
// machine's docker command.
func (m *Manager) dialDocker(ctx context.Context, t target, path string) (net.Conn, error) {
	conn, err := m.dialUnix(ctx, t, path)
	refused, ok := errors.AsType[*gossh.OpenChannelError](err)
	if !ok || refused.Reason != gossh.Prohibited {
		return conn, err
	}
	p, err := m.start(ctx, t, dockerScript, path)
	if err != nil {
		return nil, err
	}
	return &dockerConn{Process: p, path: path}, nil
}

// dockerConn is a connection to a Docker socket through dockerScript.
type dockerConn struct {
	*Process
	path     string
	answered atomic.Bool
}

func (c *dockerConn) Read(b []byte) (int, error) {
	n, err := c.Process.Read(b)
	if n > 0 {
		c.answered.Store(true)
	}
	return n, c.explain(err)
}

func (c *dockerConn) Write(b []byte) (int, error) {
	n, err := c.Process.Write(b)
	return n, c.explain(err)
}

// Close closes the session, which ends the command's input too. Unlike
// Process.Close, it doesn't end the input first: x/crypto/ssh can't do that
// during a Write, and net/http closes connections that it's writing to.
func (c *dockerConn) Close() error {
	var err error
	c.once.Do(func() { err = c.hangUp() })
	return err
}

// explain returns why the docker command failed in place of err, the end of
// its input or output, if it failed before Docker answered.
func (c *dockerConn) explain(err error) error {
	if err == nil || c.answered.Load() {
		return err
	}
	code, ok := c.Wait()
	if !ok || code == 0 {
		return err
	}
	why := strings.TrimSpace(string(c.Stderr()))
	if why == "" {
		why = fmt.Sprintf("it exited with status %d", code)
	}
	return &SocketError{Path: c.path, Err: fmt.Errorf("the SSH server doesn't forward it, and the machine's docker command failed: %s", why)}
}

func (c *dockerConn) LocalAddr() net.Addr  { return &net.UnixAddr{Name: "@", Net: "unix"} }
func (c *dockerConn) RemoteAddr() net.Addr { return &net.UnixAddr{Name: c.path, Net: "unix"} }

// The connections that x/crypto/ssh forwards have no deadlines either.
var errNoDeadline = errors.New("ssh: a connection through the docker command has no deadlines")

func (c *dockerConn) SetDeadline(time.Time) error      { return errNoDeadline }
func (c *dockerConn) SetReadDeadline(time.Time) error  { return errNoDeadline }
func (c *dockerConn) SetWriteDeadline(time.Time) error { return errNoDeadline }
