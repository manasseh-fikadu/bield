package ssh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/pkg/sftp"
	gossh "golang.org/x/crypto/ssh"
)

// ErrNoSFTP is why Bield can't open the files of a machine whose sshd has no
// SFTP subsystem.
var ErrNoSFTP = errors.New("the machine's sshd doesn't offer SFTP; turn it on with a Subsystem sftp line in sshd_config")

// SFTP is an SFTP client on a device's shared connection.
type SFTP struct {
	*sftp.Client
	// Home is the home folder of the user Bield logs in as.
	Home string
	// Windows marks a Windows machine, whose SFTP server writes paths such
	// as /C:/Users/alice (see WindowsPath), and which runs PowerShell
	// scripts instead of sh ones.
	Windows bool
	// Cache is for what the file manager learns about the machine, such as
	// its users' names, and keeps as long as the client lasts.
	Cache sync.Map
	// done is closed when the client ends, such as when the connection
	// drops.
	done chan struct{}
}

// SFTP returns an SFTP client for a device, over its shared connection,
// which it connects first if need be, and a function to call once done with
// it. Many callers can use it at once. A client that ends, as the connection
// does when it drops, is replaced by the next call.
func (m *Manager) SFTP(ctx context.Context, deviceID string) (*SFTP, func(), error) {
	t, err := m.target(deviceID)
	if err != nil {
		return nil, nil, err
	}
	p, release, err := m.sharedPool(ctx, t)
	if err != nil {
		return nil, nil, err
	}
	c, err := p.sftpClient(t.windows)
	if err != nil {
		release()
		return nil, nil, err
	}
	return c, release, nil
}

// sftpClient returns the connection's SFTP client, making it if there's none
// or it has ended.
func (p *pooled) sftpClient(windows bool) (*SFTP, error) {
	p.sftpMu.Lock()
	defer p.sftpMu.Unlock()
	if p.sftp != nil {
		select {
		case <-p.sftp.done:
			p.sftp = nil
		default:
			return p.sftp, nil
		}
	}
	c, err := newSFTP(p.client)
	if err != nil {
		return nil, err
	}
	home, err := c.Getwd()
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	s := &SFTP{Client: c, Home: home, Windows: windows, done: make(chan struct{})}
	go func() {
		_ = c.Wait()
		close(s.done)
	}()
	p.sftp = s
	return s, nil
}

// newSFTP starts the SFTP subsystem on a new channel of client. It's
// sftp.NewClient, except that it can tell a machine with no SFTP from a
// connection that dropped.
func newSFTP(client *gossh.Client) (*sftp.Client, error) {
	sess, err := client.NewSession()
	if err != nil {
		return nil, err
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		_ = sess.Close()
		return nil, err
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		_ = sess.Close()
		return nil, err
	}
	if err := sess.RequestSubsystem("sftp"); err != nil {
		_ = sess.Close()
		if errors.Is(err, io.EOF) {
			return nil, err
		}
		return nil, ErrNoSFTP
	}
	// A login shell that doesn't start the SFTP server, such as nologin,
	// prints in its place, which SFTP reads as a packet.
	head := &headReader{r: stdout, max: maxSaid + 1}
	c, err := sftp.NewClientPipe(head, stdin)
	if err != nil {
		defer func() { _ = sess.Close() }()
		return nil, explainSFTP(head, err)
	}
	return c, nil
}

// shellWait is how long an SFTP client that couldn't start waits for the
// rest of what the login shell said.
const shellWait = 2 * time.Second

// explainSFTP returns err, why an SFTP client couldn't start, with what the
// login shell said, if it ran in the SFTP server's place. It reads what's
// left of stdout, through head, for shellWait at most. A session that asked
// for a subsystem has no exit status to wait for, so a shell that ended
// without a word, as /bin/false does, is known by stdout ending empty.
func explainSFTP(head *headReader, err error) error {
	ended := make(chan bool, 1)
	go func() {
		_, cerr := io.Copy(io.Discard, io.LimitReader(head, maxStderr))
		ended <- cerr == nil
	}()
	timer := time.NewTimer(shellWait)
	defer timer.Stop()
	select {
	case eof := <-ended:
		// Nothing reads through head any more.
		if eof && len(bytes.TrimSpace(head.head)) == 0 {
			return fmt.Errorf("%w: SFTP ended before it started, without a word (%w). An account with no login shell, such as /bin/false, does that; give it one, or log in as another user", ErrShell, err)
		}
		return sftpShellError(head.head, err)
	case <-timer.C:
		// Something still runs, so this isn't a shell that refused.
		return err
	}
}

// A Stream is a command's output as it comes. Read it to the end, then Wait
// for how the command ended; Close it when done, which ends the command if
// it's still running.
type Stream struct {
	stdout  io.Reader
	session *gossh.Session
	stderr  *limitedBuffer
	release func()
	stop    func() bool

	waitOnce sync.Once
	code     int
	// clixml marks a PowerShell script's stream, whose stderr may hold CLI
	// XML (see cleanCLIXML).
	clixml bool
}

// Stream runs a sh script on a device as Exec does, but returns its output as
// it comes, instead of waiting for it to end.
func (m *Manager) Stream(ctx context.Context, deviceID, script string, args ...string) (*Stream, error) {
	if err := checkArgs(args); err != nil {
		return nil, err
	}
	t, err := m.target(deviceID)
	if err != nil {
		return nil, err
	}
	if t.windows {
		return nil, ErrWindows
	}
	return m.stream(ctx, t, command(extraPath+script, args...), nil)
}

// stream starts cmd on t, with stdin as its input if it isn't nil.
func (m *Manager) stream(ctx context.Context, t target, cmd string, stdin []byte) (*Stream, error) {
	client, release, err := m.sharedTo(ctx, t)
	if err != nil {
		return nil, err
	}
	sess, err := client.NewSession()
	if err != nil {
		release()
		return nil, err
	}
	s := &Stream{session: sess, stderr: &limitedBuffer{max: maxStderr}, release: release}
	sess.Stderr = s.stderr
	if stdin != nil {
		sess.Stdin = bytes.NewReader(stdin)
	}
	if s.stdout, err = sess.StdoutPipe(); err == nil {
		err = sess.Start(cmd)
	}
	if err != nil {
		_ = sess.Close()
		release()
		return nil, err
	}
	s.stop = context.AfterFunc(ctx, func() { _ = sess.Close() })
	return s, nil
}

// Read reads the command's output.
func (s *Stream) Read(p []byte) (int, error) { return s.stdout.Read(p) }

// Wait waits for the command to end, and returns its exit status, or -1 if it
// ended without one, and the start of what it wrote to stderr. Call it after
// reading to the end.
func (s *Stream) Wait() (code int, stderr string) {
	s.waitOnce.Do(func() {
		var exit *gossh.ExitError
		switch err := s.session.Wait(); {
		case err == nil:
		case errors.As(err, &exit):
			s.code = exit.ExitStatus()
		default:
			s.code = -1
		}
	})
	if s.clixml {
		return s.code, string(cleanCLIXML(s.stderr.Bytes()))
	}
	return s.code, s.stderr.String()
}

// Close ends the command, if it's still running, and lets go of the
// connection.
func (s *Stream) Close() error {
	s.stop()
	defer s.release()
	return s.session.Close()
}
