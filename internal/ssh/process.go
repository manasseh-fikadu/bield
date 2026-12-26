package ssh

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"

	gossh "golang.org/x/crypto/ssh"
)

// Process is a sh script running on a device, with no terminal, on the
// device's shared connection. Read its output and write its input. What it
// writes to stderr is kept, up to 64 KiB, for Stderr. Close it once done.
type Process struct {
	io.Reader
	io.Writer

	stdin io.WriteCloser

	session *gossh.Session
	stderr  syncBuffer
	release func()
	once    sync.Once
	// exited is closed once the script is done, with its status in code if
	// it said one: hasCode.
	exited  chan struct{}
	code    int
	hasCode bool
}

// Start starts a sh script on a device, with args as $1, $2 and so on, as
// Exec does, but returns at once, with its input and output. The device's
// shared connection counts as in use until the process is closed. If ctx
// ends before the script starts, Start fails, and once it has started, ctx
// doesn't stop it: Close does.
func (m *Manager) Start(ctx context.Context, deviceID, script string, args ...string) (*Process, error) {
	if err := checkArgs(args); err != nil {
		return nil, err
	}
	t, err := m.target(deviceID)
	if err != nil {
		return nil, err
	}
	return m.start(ctx, t, script, args...)
}

func (m *Manager) start(ctx context.Context, t target, script string, args ...string) (*Process, error) {
	if err := checkArgs(args); err != nil {
		return nil, err
	}
	if t.windows {
		return nil, ErrWindows
	}
	client, release, err := m.sharedTo(ctx, t)
	if err != nil {
		return nil, err
	}
	p, err := startProcess(client, command(extraPath+script, args...))
	if err != nil {
		release()
		return nil, err
	}
	p.release = release
	return p, nil
}

func startProcess(client *gossh.Client, cmd string) (*Process, error) {
	s, err := client.NewSession()
	if err != nil {
		return nil, err
	}
	p := &Process{session: s, exited: make(chan struct{})}
	if p.stdin, err = s.StdinPipe(); err != nil {
		return nil, errors.Join(err, s.Close())
	}
	p.Writer = p.stdin
	if p.Reader, err = s.StdoutPipe(); err != nil {
		return nil, errors.Join(err, s.Close())
	}
	p.stderr.max = maxStderr
	s.Stderr = &p.stderr
	if err := s.Start(cmd); err != nil {
		return nil, errors.Join(err, s.Close())
	}
	go func() {
		p.code, p.hasCode = exitCode(s.Wait())
		close(p.exited)
	}()
	return p, nil
}

// Exited is closed once the script is done.
func (p *Process) Exited() <-chan struct{} { return p.exited }

// Wait waits for the script to be done and returns its exit status. ok is
// false if it didn't say one, as when the connection dropped.
func (p *Process) Wait() (code int, ok bool) {
	<-p.exited
	return p.code, p.hasCode
}

// Stderr returns what the script has written to stderr so far.
func (p *Process) Stderr() []byte { return p.stderr.bytes() }

// Close closes the script's input and its session, which sshd takes as the
// end of the input, and frees the connection.
func (p *Process) Close() error {
	var err error
	p.once.Do(func() {
		_ = p.stdin.Close()
		err = p.hangUp()
	})
	return err
}

// hangUp closes the script's session and frees the connection.
func (p *Process) hangUp() error {
	err := p.session.Close()
	if p.release != nil {
		p.release()
	}
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

// syncBuffer is a limitedBuffer that can be read while it's written to.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if room := b.max - b.buf.Len(); room > 0 {
		b.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func (b *syncBuffer) bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return bytes.Clone(b.buf.Bytes())
}
