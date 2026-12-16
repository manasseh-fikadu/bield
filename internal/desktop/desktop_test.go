package desktop_test

import (
	"bytes"
	"context"
	"encoding/binary"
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
	wayland := func(w desktop.Wayland) desktop.Status {
		return with(func(s *desktop.Status) { s.Type, s.Wayland = "wayland", w })
	}
	tests := []struct {
		name   string
		st     desktop.Status
		state  desktop.State
		reason string
	}{
		{"ready", ready, desktop.StateReady, ""},
		{"a Mac", desktop.Status{System: "Darwin", User: "alice", Owner: "alice", ScreenSharing: true}, desktop.StateReady, ""},
		{"a Mac without Screen Sharing", desktop.Status{System: "Darwin", User: "alice", Owner: "alice"}, desktop.StateUnavailable, desktop.ReasonScreenSharing},
		{"FreeBSD", with(func(s *desktop.Status) { s.System = "FreeBSD" }), desktop.StateUnavailable, desktop.ReasonNotLinux},
		{"Wayland with no session found", with(func(s *desktop.Status) { s.Type = "wayland" }), desktop.StateUnavailable, desktop.ReasonNoWaylandSession},
		{"sway with wayvnc", wayland(desktop.Wayland{Kind: desktop.KindWlroots, Found: true, WayVNC: true}), desktop.StateReady, ""},
		{"sway without wayvnc", wayland(desktop.Wayland{Kind: desktop.KindWlroots, Found: true}), desktop.StateNotInstalled, ""},
		{"sway without wayvnc, and no known package manager", with(func(s *desktop.Status) {
			s.Type, s.PackageManager, s.Wayland = "wayland", "", desktop.Wayland{Kind: desktop.KindWlroots, Found: true}
		}), desktop.StateUnavailable, "Install wayvnc with it"},
		{"KDE with KRdp", wayland(desktop.Wayland{Kind: desktop.KindKDE, Found: true, KRDP: true, OpenSSL: true}), desktop.StateReady, ""},
		{"KDE without openssl", wayland(desktop.Wayland{Kind: desktop.KindKDE, Found: true, KRDP: true}), desktop.StateNotInstalled, ""},
		{"GNOME with Desktop Sharing", wayland(desktop.Wayland{Kind: desktop.KindGNOME, Found: true, GRDCtl: true, GRD: desktop.GRD{Enabled: true, Credentials: true}}), desktop.StateReady, ""},
		{"GNOME without GNOME Remote Desktop", wayland(desktop.Wayland{Kind: desktop.KindGNOME, Found: true}), desktop.StateUnavailable, desktop.ReasonNoGRD},
		{"GNOME with Desktop Sharing off", wayland(desktop.Wayland{Kind: desktop.KindGNOME, Found: true, GRDCtl: true}), desktop.StateUnavailable, desktop.ReasonGRDOff},
		{"GNOME without credentials", wayland(desktop.Wayland{Kind: desktop.KindGNOME, Found: true, GRDCtl: true, GRD: desktop.GRD{Enabled: true}}), desktop.StateUnavailable, desktop.ReasonGRDOff},
		{"GNOME view only", wayland(desktop.Wayland{Kind: desktop.KindGNOME, Found: true, GRDCtl: true, GRD: desktop.GRD{Enabled: true, Credentials: true, ViewOnly: true}}), desktop.StateUnavailable, desktop.ReasonGRDViewOnly},
		{"no one logged in", with(func(s *desktop.Status) { s.Type, s.Owner = "", "" }), desktop.StateNotInstalled, ""},
		{"no one logged in, and no known package manager", with(func(s *desktop.Status) { s.Type, s.Owner, s.PackageManager = "", "", "" }), desktop.StateUnavailable, desktop.ReasonNoVirtualManager},
		{"a virtual desktop installed", with(func(s *desktop.Status) {
			s.Type, s.Owner = "", ""
			s.Virtual = desktop.Virtual{Xvnc: true, Xauth: true, IceWM: true, XTerm: true}
		}), desktop.StateReady, ""},
		{"a virtual desktop without a terminal", with(func(s *desktop.Status) {
			s.Type, s.Owner = "", ""
			s.Virtual = desktop.Virtual{Xvnc: true, Xauth: true, IceWM: true}
		}), desktop.StateNotInstalled, ""},
		{"a virtual desktop running", with(func(s *desktop.Status) { s.Type, s.Owner, s.Virtual.Display = "", "", ":10" }), desktop.StateReady, ""},
		{"another user's desktop", with(func(s *desktop.Status) { s.Owner = "bob" }), desktop.StateUnavailable, "belongs to bob"},
		{"root opens anyone's", with(func(s *desktop.Status) { s.User, s.Root, s.Owner = "root", true, "bob" }), desktop.StateReady, ""},
		{"root can't open someone else's Wayland desktop", with(func(s *desktop.Status) {
			s.User, s.Root, s.Owner, s.Type = "root", true, "bob", "wayland"
		}), desktop.StateUnavailable, "on Wayland, Bield only opens its own user's desktop"},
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
	// dial answers DialUnix, and dialTCP DialTCP.
	dial    func(path string) (net.Conn, error)
	dialTCP func(addr string) (net.Conn, error)
	exec    func(script string, args []string) ssh.Result
	// ps answers ExecPowerShell.
	ps func(ctx context.Context, script string, args []string) (ssh.Result, error)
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

func (r *fakeRemote) DialTCP(_ context.Context, _, addr string) (net.Conn, error) {
	return r.dialTCP(addr)
}

func (r *fakeRemote) ExecPowerShell(ctx context.Context, _, script string, args ...string) (ssh.Result, error) {
	r.scripts = append(r.scripts, script)
	return r.ps(ctx, script, args)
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

	t.Run("connects to a Mac's Screen Sharing", func(t *testing.T) {
		t.Parallel()
		proc := newFakeProcess()
		var dialed string
		r := &fakeRemote{proc: proc, dialTCP: func(addr string) (net.Conn, error) {
			dialed = addr
			return vncServer("RFB 003.889\n"), nil
		}}
		go func() {
			_, _ = io.WriteString(proc.say, "screensharing=1\n")
			_ = proc.say.Close()
		}()
		s, err := desktop.NewManager(r, nil).Open(t.Context(), "mac", desktop.Size{Width: 1280, Height: 800})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()
		if dialed != desktop.ScreenSharingAddr || !s.Mac() || string(s.Banner[:]) != "RFB 003.889\n" {
			t.Errorf("dialed %q and read %q, Mac %v", dialed, s.Banner, s.Mac())
		}
		select {
		case got := <-proc.input:
			t.Errorf("the hub told the Mac's script %q", got)
		default:
		}
	})

	t.Run("a Mac's sshd that doesn't forward the port", func(t *testing.T) {
		t.Parallel()
		proc := newFakeProcess()
		r := &fakeRemote{proc: proc, dialTCP: func(addr string) (net.Conn, error) {
			return nil, &ssh.SocketError{Path: addr, Err: errors.New("administratively prohibited")}
		}}
		go func() { _, _ = io.WriteString(proc.say, "screensharing=1\n") }()
		_, err := desktop.NewManager(r, nil).Open(t.Context(), "mac", desktop.Size{})
		if u, ok := errors.AsType[*desktop.UnavailableError](err); !ok || u.Reason != desktop.ReasonNoForward {
			t.Fatalf("Open = %v, want ReasonNoForward", err)
		}
		<-proc.closed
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
		{name: "no Wayland session", code: 3, want: desktop.ReasonNoWaylandSession, unavailable: true},
		{name: "no wayvnc", code: 14, want: "wayvnc isn't installed", unavailable: true},
		{name: "wayvnc failed", code: 15, stderr: "ERROR: Virtual Pointer protocol not supported by compositor.\n", want: "wayvnc stopped as it started: ERROR: Virtual Pointer"},
		{name: "GNOME Remote Desktop isn't installed", code: 17, want: desktop.ReasonNoGRD, unavailable: true},
		{name: "Desktop Sharing is off", code: 18, want: desktop.ReasonGRDOff, unavailable: true},
		{name: "Remote Control is off", code: 19, want: desktop.ReasonGRDViewOnly, unavailable: true},
		{name: "no KRdp", code: 20, want: "KRdp", unavailable: true},
		{name: "KRdp failed", code: 22, stderr: "A valid TLS certificate is required\n", want: "KRdp stopped as it started: A valid TLS"},
		{name: "no x11vnc", code: 4, want: "x11vnc isn't installed", unavailable: true},
		{name: "no desktop", code: 5, want: desktop.ReasonNoDesktop, unavailable: true},
		{name: "no virtual desktop", code: 10, want: "virtual desktop isn't installed", unavailable: true},
		{name: "no free display", code: 11, want: "every X display"},
		{name: "Xvnc failed", code: 12, stderr: "Fatal server error\n", want: "Xvnc stopped as it started: Fatal server error"},
		{name: "Xvnc was slow", code: 13, want: "Xvnc didn't start in 30 seconds"},
		{name: "another user's", say: "owner=bob\n", code: 6, want: "belongs to bob", unavailable: true},
		{name: "x11vnc failed", code: 7, stderr: "XOpenDisplay(\":0\") failed.\n", want: `x11vnc stopped as it started: XOpenDisplay(":0") failed.`},
		{name: "x11vnc was slow", code: 8, want: "didn't start in 30 seconds"},
		{name: "Screen Sharing is off", code: 9, want: desktop.ReasonScreenSharing, unavailable: true},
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

// fakeMac plays a Mac's Screen Sharing on conn: it offers types, and if the
// client picks ARD, sends its Diffie-Hellman values with a 16-byte key, reads
// the credentials, and answers with result, and reason if it's not 0. Then
// it echoes. It returns what the client sent for the credentials.
func fakeMac(conn net.Conn, types []byte, result uint32, reason string) <-chan []byte {
	got := make(chan []byte, 1)
	go func() {
		defer func() { _ = conn.Close() }()
		defer close(got)
		if _, err := io.WriteString(conn, "RFB 003.889\n"); err != nil {
			return
		}
		version := make([]byte, 12)
		if _, err := io.ReadFull(conn, version); err != nil {
			return
		}
		if _, err := conn.Write(append([]byte{byte(len(types))}, types...)); err != nil { //nolint:gosec // G115: a few test types.
			return
		}
		pick := make([]byte, 1)
		if _, err := io.ReadFull(conn, pick); err != nil || pick[0] != 30 {
			return
		}
		params := append([]byte{0, 2, 0, 16}, bytes.Repeat([]byte{0xab}, 32)...)
		if _, err := conn.Write(params); err != nil {
			return
		}
		creds := make([]byte, 128+16)
		if _, err := io.ReadFull(conn, creds); err != nil {
			return
		}
		got <- creds
		msg := binary.BigEndian.AppendUint32(nil, result)
		if result != 0 {
			msg = binary.BigEndian.AppendUint32(msg, uint32(len(reason))) //nolint:gosec // G115: a short test string.
			msg = append(msg, reason...)
		}
		if _, err := conn.Write(msg); err != nil || result != 0 {
			return
		}
		_, _ = io.Copy(conn, conn)
	}()
	return got
}

// openMac opens a desktop on a Mac that fakeMac plays.
func openMac(t *testing.T, types []byte, result uint32, reason string) (*desktop.Session, <-chan []byte) {
	t.Helper()
	proc := newFakeProcess()
	mac, hub := net.Pipe()
	creds := fakeMac(mac, types, result, reason)
	r := &fakeRemote{proc: proc, dialTCP: func(string) (net.Conn, error) { return hub, nil }}
	go func() { _, _ = io.WriteString(proc.say, "screensharing=1\n") }()
	s, err := desktop.NewManager(r, nil).Open(t.Context(), "mac", desktop.Size{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, creds
}

// signIn plays noVNC signing in to a Mac on conn with creds, up to the
// security types the hub offers, and returns them.
func signIn(t *testing.T, conn net.Conn, creds []byte) []byte {
	t.Helper()
	banner := make([]byte, 12)
	if _, err := io.ReadFull(conn, banner); err != nil || string(banner) != "RFB 003.889\n" {
		t.Fatalf("the hub said %q, %v", banner, err)
	}
	if _, err := io.WriteString(conn, "RFB 003.008\n"); err != nil {
		t.Fatal(err)
	}
	n := make([]byte, 1)
	if _, err := io.ReadFull(conn, n); err != nil {
		t.Fatal(err)
	}
	if n[0] == 0 {
		return nil
	}
	types := make([]byte, n[0])
	if _, err := io.ReadFull(conn, types); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte{30}); err != nil {
		t.Fatal(err)
	}
	params := make([]byte, 4+32)
	if _, err := io.ReadFull(conn, params); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(creds); err != nil {
		t.Fatal(err)
	}
	return types
}

func TestSession_GreetMac(t *testing.T) {
	t.Parallel()
	creds := bytes.Repeat([]byte{7}, 128+16)

	t.Run("signs in with ARD and offers nothing else", func(t *testing.T) {
		t.Parallel()
		s, sent := openMac(t, []byte{2, 30, 33, 36}, 0, "")
		browser, hub := net.Pipe()
		defer func() { _ = browser.Close() }()
		greeted := make(chan error, 1)
		go func() { greeted <- s.Greet(t.Context(), hub) }()
		types := signIn(t, browser, creds)
		if !bytes.Equal(types, []byte{30}) {
			t.Errorf("the hub offered %v, want only ARD", types)
		}
		if got := <-sent; !bytes.Equal(got, creds) {
			t.Errorf("the Mac got %x, want what the browser sent", got)
		}
		result := make([]byte, 4)
		if _, err := io.ReadFull(browser, result); err != nil || binary.BigEndian.Uint32(result) != 0 {
			t.Fatalf("the browser got result %v, %v", result, err)
		}
		if err := <-greeted; err != nil {
			t.Fatalf("Greet = %v", err)
		}
		// The watcher starts at the ClientInit.
		inputs := 0
		w := s.Watch(func() { inputs++ })
		_, _ = w.Write([]byte{1})
		_, _ = w.Write(key)
		_, _ = w.Write(pointer)
		if inputs != 2 || w.Lost() {
			t.Errorf("the watcher saw %d inputs, lost %v; want 2", inputs, w.Lost())
		}
	})

	t.Run("a wrong password", func(t *testing.T) {
		t.Parallel()
		s, _ := openMac(t, []byte{30}, 1, "Authentication failed")
		browser, hub := net.Pipe()
		defer func() { _ = browser.Close() }()
		greeted := make(chan error, 1)
		go func() { greeted <- s.Greet(t.Context(), hub) }()
		signIn(t, browser, creds)
		reply := make([]byte, 4+4+len("Authentication failed"))
		if _, err := io.ReadFull(browser, reply); err != nil || string(reply[8:]) != "Authentication failed" {
			t.Errorf("the browser got %q, %v", reply, err)
		}
		err := <-greeted
		if denied, ok := errors.AsType[*desktop.SignInError](err); !ok || denied.Reason != "Authentication failed" {
			t.Errorf("Greet = %v, want a SignInError with the Mac's reason", err)
		}
	})

	t.Run("a Mac without ARD", func(t *testing.T) {
		t.Parallel()
		s, _ := openMac(t, []byte{2}, 0, "")
		browser, hub := net.Pipe()
		defer func() { _ = browser.Close() }()
		greeted := make(chan error, 1)
		go func() { greeted <- s.Greet(t.Context(), hub) }()
		if types := signIn(t, browser, creds); types != nil {
			t.Fatalf("the hub offered %v, want none", types)
		}
		reason := make([]byte, 4+len(desktop.ReasonNoARD))
		if _, err := io.ReadFull(browser, reason); err != nil || string(reason[4:]) != desktop.ReasonNoARD {
			t.Errorf("the browser got %q, %v", reason, err)
		}
		if _, ok := errors.AsType[*desktop.UnavailableError](<-greeted); !ok {
			t.Error("Greet didn't say the Mac can't open")
		}
	})

	t.Run("a browser that never answers", func(t *testing.T) {
		t.Parallel()
		s, _ := openMac(t, []byte{30}, 0, "")
		browser, hub := net.Pipe()
		defer func() { _ = browser.Close() }()
		go func() { _, _ = io.Copy(io.Discard, browser) }()
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		if err := s.Greet(ctx, hub); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Greet = %v, want the deadline", err)
		}
	})
}

func TestOpen_rdp(t *testing.T) {
	t.Parallel()
	proc := newFakeProcess()
	var dialed string
	server, client := net.Pipe()
	defer func() { _ = server.Close() }()
	r := &fakeRemote{proc: proc, dialTCP: func(addr string) (net.Conn, error) {
		dialed = addr
		return client, nil
	}}
	go func() {
		_, _ = io.WriteString(proc.say, "rdpserver=kde\nrdpuser=bield\nrdppass=0123abcd\nrdp=13390\n")
	}()
	s, err := desktop.NewManager(r, nil).Open(t.Context(), "laptop", desktop.Size{Width: 1280, Height: 800})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if dialed != "127.0.0.1:13390" {
		t.Errorf("dialed %q", dialed)
	}
	if got := s.RDP(); got == nil || *got != (desktop.RDP{Username: "bield", Password: "0123abcd"}) {
		t.Errorf("RDP() = %+v", got)
	}
	select {
	case got := <-proc.input:
		t.Errorf("the hub told the script %q", got)
	default:
	}

	t.Run("a GNOME that isn't listening", func(t *testing.T) {
		t.Parallel()
		proc := newFakeProcess()
		r := &fakeRemote{proc: proc, dialTCP: func(string) (net.Conn, error) {
			return nil, &ssh.SocketError{Path: "127.0.0.1:3389", Err: errors.New("connection refused")}
		}}
		go func() { _, _ = io.WriteString(proc.say, "rdpserver=gnome\nrdpuser=a\nrdppass=b\nrdp=3389\n") }()
		_, err := desktop.NewManager(r, nil).Open(t.Context(), "laptop", desktop.Size{})
		if u, ok := errors.AsType[*desktop.UnavailableError](err); !ok || !strings.Contains(u.Reason, "GNOME Remote Desktop isn't listening on port 3389") {
			t.Errorf("Open = %v", err)
		}
	})
}

func TestStatus_Command_wayland(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		w    desktop.Wayland
		pm   string
		want string
	}{
		{"wayvnc", desktop.Wayland{Kind: desktop.KindWlroots}, "apt-get", "sudo env DEBIAN_FRONTEND=noninteractive apt-get install -y wayvnc"},
		{"KRdp and openssl", desktop.Wayland{Kind: desktop.KindKDE}, "dnf", "sudo dnf install -y krdp openssl"},
		{"KRdp alone", desktop.Wayland{Kind: desktop.KindKDE, OpenSSL: true}, "pacman", "sudo pacman -S --noconfirm krdp"},
		{"nothing for GNOME", desktop.Wayland{Kind: desktop.KindGNOME}, "apt-get", ""},
		{"nothing missing", desktop.Wayland{Kind: desktop.KindWlroots, WayVNC: true}, "apt-get", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			st := desktop.Status{System: "Linux", Type: "wayland", PackageManager: tt.pm, Wayland: tt.w}
			if got := st.Command(); got != tt.want {
				t.Errorf("Command() = %q, want %q", got, tt.want)
			}
		})
	}
}
