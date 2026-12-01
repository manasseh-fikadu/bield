package desktop_test

import (
	"context"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/desktop"
	"github.com/manasseh-fikadu/bield/internal/ssh"
)

func TestStatus_State(t *testing.T) {
	t.Parallel()
	ready := desktop.Status{System: "Linux", User: "alice", Type: "x11", Display: ":0", Owner: "alice", X11VNC: true, PackageManager: "apt-get"}
	with := func(change func(*desktop.Status)) desktop.Status {
		st := ready
		change(&st)
		return st
	}
	tests := []struct {
		name   string
		st     desktop.Status
		state  desktop.State
		reason string
	}{
		{"ready", ready, desktop.StateReady, ""},
		{"a Mac", with(func(s *desktop.Status) { s.System = "Darwin" }), desktop.StateUnavailable, desktop.ReasonMac},
		{"FreeBSD", with(func(s *desktop.Status) { s.System = "FreeBSD" }), desktop.StateUnavailable, desktop.ReasonNotLinux},
		{"Wayland", with(func(s *desktop.Status) { s.Type = "wayland" }), desktop.StateUnavailable, desktop.ReasonWayland},
		{"no one logged in", with(func(s *desktop.Status) { s.Type, s.Owner = "", "" }), desktop.StateUnavailable, desktop.ReasonNoDesktop},
		{"another user's desktop", with(func(s *desktop.Status) { s.Owner = "bob" }), desktop.StateUnavailable, "belongs to bob"},
		{"root opens anyone's", with(func(s *desktop.Status) { s.User, s.Root, s.Owner = "root", true, "bob" }), desktop.StateReady, ""},
		{"Wayland comes before the owner", with(func(s *desktop.Status) { s.Type, s.Owner = "wayland", "bob" }), desktop.StateUnavailable, desktop.ReasonWayland},
		{"no x11vnc", with(func(s *desktop.Status) { s.X11VNC = false }), desktop.StateNotInstalled, ""},
		{"no x11vnc and no known package manager", with(func(s *desktop.Status) { s.X11VNC, s.PackageManager = false, "" }), desktop.StateUnavailable, desktop.ReasonNoManager},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			state, reason := tt.st.State()
			if state != tt.state || !strings.Contains(reason, tt.reason) || (tt.reason == "") != (reason == "") {
				t.Errorf("State() = %q, %q; want %q, %q", state, reason, tt.state, tt.reason)
			}
		})
	}
}

func TestStatus_Command(t *testing.T) {
	t.Parallel()
	tests := []struct {
		pm   string
		root bool
		want string
	}{
		{"apt-get", false, "sudo env DEBIAN_FRONTEND=noninteractive apt-get install -y x11vnc"},
		{"apt-get", true, "env DEBIAN_FRONTEND=noninteractive apt-get install -y x11vnc"},
		{"dnf", false, "sudo dnf install -y x11vnc"},
		{"pacman", false, "sudo pacman -S --noconfirm x11vnc"},
		{"zypper", false, "sudo zypper --non-interactive install x11vnc"},
		{"apk", true, "apk add x11vnc"},
		{"", false, ""},
		{"brew", false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.pm, func(t *testing.T) {
			t.Parallel()
			if got := (desktop.Status{PackageManager: tt.pm, Root: tt.root}).Command(); got != tt.want {
				t.Errorf("Command() = %q, want %q", got, tt.want)
			}
		})
	}
}

// fakeProcess is startScript on a machine, as the test plays it: it says
// what the test writes to say, and gets what the hub writes in input.
type fakeProcess struct {
	out    *io.PipeReader
	say    *io.PipeWriter
	input  chan string
	code   int
	ok     bool
	stderr string
	closed chan struct{}
	once   sync.Once
}

func newFakeProcess() *fakeProcess {
	r, w := io.Pipe()
	return &fakeProcess{out: r, say: w, input: make(chan string, 4), ok: true, closed: make(chan struct{})}
}

func (p *fakeProcess) Read(b []byte) (int, error) { return p.out.Read(b) }
func (p *fakeProcess) Write(b []byte) (int, error) {
	p.input <- string(b)
	return len(b), nil
}
func (p *fakeProcess) Wait() (int, bool) { return p.code, p.ok }
func (p *fakeProcess) Stderr() []byte    { return []byte(p.stderr) }
func (p *fakeProcess) Close() error {
	p.once.Do(func() {
		close(p.closed)
		_ = p.out.Close()
	})
	return nil
}

// fakeRemote is a machine with one desktop session to start.
type fakeRemote struct {
	proc    *fakeProcess
	scripts []string
	// args are the last Start's arguments.
	args []string
	// dial answers DialUnix.
	dial func(path string) (net.Conn, error)
	exec func(script string, args []string) ssh.Result
}

func (r *fakeRemote) Exec(_ context.Context, _, script string, args ...string) (ssh.Result, error) {
	r.scripts = append(r.scripts, script)
	return r.exec(script, args), nil
}

func (r *fakeRemote) Start(_ context.Context, _, script string, args ...string) (desktop.Process, error) {
	r.scripts = append(r.scripts, script)
	r.args = args
	return r.proc, nil
}

func (r *fakeRemote) DialUnix(_ context.Context, _, path string) (net.Conn, error) {
	return r.dial(path)
}

// vncServer returns a connection to a server that says banner, then echoes.
func vncServer(banner string) net.Conn {
	server, client := net.Pipe()
	go func() {
		defer func() { _ = server.Close() }()
		if _, err := io.WriteString(server, banner); err != nil {
			return
		}
		_, _ = io.Copy(server, server)
	}()
	return client
}

func TestOpen(t *testing.T) {
	t.Parallel()
	t.Run("connects to the socket it says", func(t *testing.T) {
		t.Parallel()
		proc := newFakeProcess()
		var dialed string
		r := &fakeRemote{proc: proc, dial: func(path string) (net.Conn, error) {
			dialed = path
			return vncServer("RFB 003.008\n"), nil
		}}
		go func() { _, _ = io.WriteString(proc.say, "Xlib: some noise\nsocket=/tmp/bield-desktop.abc/rfb.sock\n") }()
		s, err := desktop.NewManager(r, nil).Open(t.Context(), "laptop", desktop.Size{Width: 1280, Height: 800})
		if err != nil {
			t.Fatal(err)
		}
		if dialed != "/tmp/bield-desktop.abc/rfb.sock" || string(s.Banner[:]) != "RFB 003.008\n" {
			t.Errorf("dialed %q and read %q", dialed, s.Banner)
		}
		if !slices.Equal(r.args, []string{"1280", "800"}) {
			t.Errorf("the script's arguments = %q, want the size to fit in", r.args)
		}
		// The script removes the socket once the hub says it's connected.
		if got := <-proc.input; got != "connected\n" {
			t.Errorf("the hub told the script %q", got)
		}
		if _, err := io.WriteString(s, "ping"); err != nil {
			t.Fatal(err)
		}
		echo := make([]byte, 4)
		if _, err := io.ReadFull(s, echo); err != nil || string(echo) != "ping" {
			t.Errorf("the stream echoed %q, %v", echo, err)
		}
		if err := s.Close(); err != nil {
			t.Error(err)
		}
		select {
		case <-proc.closed:
		default:
			t.Error("closing the session left x11vnc's script running")
		}
	})

	tests := []struct {
		name   string
		say    string
		code   int
		stderr string
		want   string
		// unavailable says the error is an *UnavailableError.
		unavailable bool
	}{
		{name: "Wayland", code: 3, want: desktop.ReasonWayland, unavailable: true},
		{name: "no x11vnc", code: 4, want: "x11vnc isn't installed", unavailable: true},
		{name: "no desktop", code: 5, want: desktop.ReasonNoDesktop, unavailable: true},
		{name: "another user's", say: "owner=bob\n", code: 6, want: "belongs to bob", unavailable: true},
		{name: "x11vnc failed", code: 7, stderr: "XOpenDisplay(\":0\") failed.\n", want: `x11vnc stopped as it started: XOpenDisplay(":0") failed.`},
		{name: "x11vnc was slow", code: 8, want: "didn't start in 30 seconds"},
		{name: "something else", say: "mktemp: can't make it\n", code: 1, want: "mktemp: can't make it"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			proc := newFakeProcess()
			proc.code, proc.stderr = tt.code, tt.stderr
			r := &fakeRemote{proc: proc, dial: func(string) (net.Conn, error) {
				t.Error("it dialed with no socket")
				return nil, errors.New("no")
			}}
			go func() {
				_, _ = io.WriteString(proc.say, tt.say)
				_ = proc.say.Close()
			}()
			_, err := desktop.NewManager(r, nil).Open(t.Context(), "laptop", desktop.Size{})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Open = %v, want %q", err, tt.want)
			}
			if _, ok := errors.AsType[*desktop.UnavailableError](err); ok != tt.unavailable {
				t.Errorf("Open = %T, unavailable %v", err, tt.unavailable)
			}
		})
	}

	t.Run("not a VNC server", func(t *testing.T) {
		t.Parallel()
		proc := newFakeProcess()
		r := &fakeRemote{proc: proc, dial: func(string) (net.Conn, error) { return vncServer("HTTP/1.1 400\n"), nil }}
		go func() { _, _ = io.WriteString(proc.say, "socket=/tmp/s\n") }()
		if _, err := desktop.NewManager(r, nil).Open(t.Context(), "laptop", desktop.Size{}); err == nil {
			t.Fatal("Open worked")
		}
		<-proc.closed
	})

	t.Run("gives up when ctx ends", func(t *testing.T) {
		t.Parallel()
		proc := newFakeProcess()
		r := &fakeRemote{proc: proc}
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		if _, err := desktop.NewManager(r, nil).Open(ctx, "laptop", desktop.Size{}); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Open = %v, want the deadline", err)
		}
		<-proc.closed
	})
}

func TestManager_Install(t *testing.T) {
	t.Parallel()
	notInstalled := desktop.Status{System: "Linux", User: "alice", Type: "x11", Owner: "alice", PackageManager: "dnf", Sudo: true}
	tests := []struct {
		name    string
		st      desktop.Status
		code    int
		wantErr string
	}{
		{name: "with sudo", st: notInstalled},
		{name: "as root", st: desktop.Status{PackageManager: "apk", Root: true}},
		{name: "the package manager fails", st: notInstalled, code: 1, wantErr: "No match for argument"},
		{name: "installed already", st: desktop.Status{X11VNC: true, PackageManager: "dnf", Sudo: true}, wantErr: "installed on this machine already"},
		{name: "sudo asks for a password", st: desktop.Status{PackageManager: "dnf"}, wantErr: "sudo without a password"},
		{name: "no package manager", st: desktop.Status{Sudo: true}, wantErr: "package manager"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var ran []string
			r := &fakeRemote{exec: func(_ string, args []string) ssh.Result {
				ran = args
				if tt.code != 0 {
					return ssh.Result{Code: tt.code, Stdout: []byte("Error: No match for argument: x11vnc\n")}
				}
				return ssh.Result{Stdout: []byte("Installed: x11vnc\n")}
			}}
			out, err := desktop.NewManager(r, nil).Install(t.Context(), "laptop", tt.st)
			switch {
			case tt.wantErr == "" && err != nil:
				t.Fatalf("Install = %v", err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Fatalf("Install = %q, %v; want %q", out, err, tt.wantErr)
			case tt.wantErr == "":
				if want := strings.Join(desktop.InstallCommand(tt.st.PackageManager), " "); strings.Join(ran, " ") != want || out != "Installed: x11vnc" {
					t.Errorf("ran %q and said %q, want %q", ran, out, want)
				}
			}
		})
	}
}
