package editor

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"net"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/ssh"
	"github.com/manasseh-fikadu/bield/internal/store"
	"github.com/manasseh-fikadu/bield/internal/tailnet"
)

// Each script parses. TestWindowsSSHD in internal/files runs them, on
// Windows.
func TestWindowsScriptsParse(t *testing.T) {
	t.Parallel()
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("PowerShell (pwsh) isn't installed")
	}
	for name, script := range map[string]string{
		"status": windowsStatusScript, "install": windowsInstallScript, "start": windowsStartScript,
		"stop": windowsStopScript, "remove": windowsRemoveScript,
	} {
		//nolint:gosec // G204: the test's own script.
		cmd := exec.CommandContext(t.Context(), pwsh, "-NoProfile", "-NonInteractive", "-Command",
			`$errors=$null;$null=[Management.Automation.Language.Parser]::ParseInput([Console]::In.ReadToEnd(),[ref]$null,[ref]$errors);$errors|ForEach-Object{"$($_.Extent.StartLineNumber): $($_.Message)"}`)
		cmd.Stdin = strings.NewReader(script)
		if out, err := cmd.CombinedOutput(); err != nil || len(out) > 0 {
			t.Errorf("the %s script: %v: %s", name, err, out)
		}
	}
}

// windowsPC is a Windows machine with code-server installed, as a Remote.
// Whatever listens on its port greets with a line.
type windowsPC struct {
	Remote // Exec and DialUnix panic: Windows has neither.

	mu sync.Mutex
	// says is what the scripts say of where code-server listens, while it
	// runs, and ln its port.
	says     string
	ln       net.Listener
	starts   int
	statuses int
}

func (pc *windowsPC) ExecPowerShell(_ context.Context, _, script string, args ...string) (ssh.Result, error) {
	pc.mu.Lock()
	defer pc.mu.Unlock()
	switch script {
	case windowsStatusScript:
		pc.statuses++
		return ssh.Result{Stdout: []byte("system=Windows\nmachine=AMD64\nversion=9.9.9\n" + pc.says)}, nil
	case windowsStartScript:
		if pc.says == "" {
			pc.starts++
			cert, err := tls.X509KeyPair([]byte(args[2]), []byte(args[3]))
			if err != nil {
				return ssh.Result{}, err
			}
			addr, err := pc.listen("127.0.0.1:0", &cert)
			if err != nil {
				return ssh.Result{}, err
			}
			pc.says = "addr=" + addr + "\ntoken=" + args[1] + "\ncert=" + args[4] + "\n"
		}
		return ssh.Result{Stdout: []byte(pc.says)}, nil
	}
	return ssh.Result{}, errors.New("an unexpected script")
}

// listen serves on addr, in TLS with cert, or in the clear without one.
func (pc *windowsPC) listen(addr string, cert *tls.Certificate) (string, error) {
	ln, err := net.Listen("tcp", addr) //nolint:noctx // A test's listener.
	if err != nil {
		return "", err
	}
	pc.ln = ln
	if cert != nil {
		ln = tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{*cert}, MinVersion: tls.VersionTLS13})
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				_, _ = c.Write([]byte("hello\n"))
				_, _ = bufio.NewReader(c).ReadString('\n')
			}()
		}
	}()
	return ln.Addr().String(), nil
}

// stop closes the port, as code-server does when it stops.
func (pc *windowsPC) stop() string {
	pc.mu.Lock()
	defer pc.mu.Unlock()
	pc.says = ""
	_ = pc.ln.Close()
	return pc.ln.Addr().String()
}

func (*windowsPC) DialTCP(ctx context.Context, _, addr string) (net.Conn, error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, &ssh.SocketError{Path: addr, Err: err}
	}
	return conn, nil
}

func newWindowsManager(t *testing.T, pc *windowsPC) *Manager {
	t.Helper()
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "bield.db"), store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.SetEditor(t.Context(), store.Editor{DeviceID: "pc", Port: 4710, Version: "9.9.9", CreatedAt: time.Now(), CreatedBy: "admin@example.com"}); err != nil {
		t.Fatal(err)
	}
	status := tailnet.Status{State: tailnet.StateRunning, Peers: []tailnet.Device{{ID: "pc", OS: "windows", Online: true}}}
	m := NewManager(Options{Remote: pc, Store: st, Tailnet: func() tailnet.Snapshot { return tailnet.Snapshot{Status: &status} }})
	if err := m.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestManager_windowsDial(t *testing.T) {
	t.Parallel()
	pc := &windowsPC{}
	m := newWindowsManager(t, pc)
	ctx := t.Context()
	notRunning := func(when string) {
		t.Helper()
		var closed *ssh.SocketError
		if conn, err := m.Dial(ctx, "pc"); !errors.As(err, &closed) {
			t.Errorf("Dial %s = %v, %v; want an *ssh.SocketError", when, conn, err)
		}
		if token, err := m.Token(ctx, "pc"); !errors.As(err, &closed) || token != "" {
			t.Errorf("Token %s = %q, %v; want an *ssh.SocketError", when, token, err)
		}
	}
	reaches := func(m *Manager, when string) string {
		t.Helper()
		conn, err := m.Dial(ctx, "pc")
		if err != nil {
			t.Fatalf("Dial %s: %v", when, err)
		}
		defer func() { _ = conn.Close() }()
		if line, err := bufio.NewReader(conn).ReadString('\n'); err != nil || line != "hello\n" {
			t.Errorf("code-server said %q, %v", line, err)
		}
		token, err := m.Token(ctx, "pc")
		if err != nil || len(token) != 64 {
			t.Errorf("Token %s = %q, %v", when, token, err)
		}
		return token
	}

	notRunning("before the start")
	if err := m.Start(ctx, "pc"); err != nil {
		t.Fatal(err)
	}
	first := reaches(m, "after the start")
	// Starting it again, or a Bield that just started, finds it running.
	if err := m.Start(ctx, "pc"); err != nil {
		t.Fatal(err)
	}
	if got := reaches(m, "after another start"); got != first || pc.starts != 1 {
		t.Errorf("the second start made %d, with the token %q, want the first's", pc.starts, got)
	}
	other := newWindowsManager(t, pc)
	if got := reaches(other, "from another Bield"); got != first || pc.statuses == 0 {
		t.Errorf("another Bield has the token %q, want %q", got, first)
	}

	// Once it stops, another user's program can take its port. Bield mustn't
	// take it for code-server, in TLS or in the clear.
	addr := pc.stop()
	p, err := newPass(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	cert, err := tls.X509KeyPair([]byte(p.cert), []byte(p.key))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pc.listen(addr, &cert); err != nil {
		t.Fatal(err)
	}
	notRunning("with another program in its place")
	pc.stop()
	if _, err := pc.listen(addr, nil); err != nil {
		t.Fatal(err)
	}
	var closed *ssh.SocketError
	if _, err := other.Dial(ctx, "pc"); !errors.As(err, &closed) {
		t.Errorf("Dial to a program that speaks no TLS = %v, want an *ssh.SocketError", err)
	}
	pc.stop()

	// The next start has a token and a certificate of its own.
	if err := m.Start(ctx, "pc"); err != nil {
		t.Fatal(err)
	}
	if got := reaches(m, "after the next start"); got == first {
		t.Error("the next start has the token of the one before")
	}
}
