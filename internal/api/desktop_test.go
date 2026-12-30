package api_test

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"

	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/desktop"
	"github.com/manasseh-fikadu/bield/internal/ssh/sshtest"
)

const desktopSocket = "/tmp/bield-desktop.test/rfb.sock"

// fakeDesktop answers the desktop's scripts as a Linux laptop would, with an
// X11 desktop alice is logged in to, and serves a fake x11vnc on the socket
// once the start script runs: it says its version, then echoes.
type fakeDesktop struct {
	mu sync.Mutex
	// status is what the status script says.
	status string
	// startCode, if set, is how the start script fails.
	startCode int
	// installCode is how the install ends, and installs counts them.
	installCode int
	installs    int
	installArgs string
	// starts counts the start scripts, and running those still running.
	// startArgs are the last one's arguments, quoted.
	starts, running int
	startArgs       string
	// mac makes the start script answer as a Mac's does, and rdp as
	// GNOME's Desktop Sharing does.
	mac, rdp bool
	// virtual makes it answer as a virtual desktop's does: the first start
	// starts it, and the scripts that stop and remove it answer. vstarted
	// says it runs, and stops and purges count those scripts.
	virtual          bool
	vstarted         bool
	stops, purges    int
	virtualInstalled string
	// video is the version of bield-desktop installed, and videoCode how the
	// next install of it ends.
	video     string
	videoCode int
}

// virtualStatus is a server with no desktop and nothing installed for a
// virtual one.
const virtualStatus = "system=Linux\nuser=alice\ntype=\ndisplay=\nowner=\nos=debian\npm=apt-get\nsudo=1\n"

// virtualHas is what the status script says once the virtual desktop is
// installed, and virtualRunning while it runs.
const (
	virtualHas     = "has=Xvnc\nhas=xauth\nhas=icewm\nhas=xterm\nbrowser=firefox-esr\n"
	virtualRunning = "virtual=:10\nsince=1796230000\nmemory=30720\n"
)

const readyStatus = "system=Linux\nuser=alice\ntype=x11\ndisplay=:0\nowner=alice\nx11vnc=1\npm=apt-get\nsudo=1\n"

func (f *fakeDesktop) handle(x *sshtest.Exec) int {
	cmd := x.Command
	switch {
	case strings.Contains(cmd, `if command -v x11vnc >/dev/null 2>&1; then echo "x11vnc=1"; fi`):
		f.mu.Lock()
		defer f.mu.Unlock()
		_, _ = io.WriteString(x.Stdout, f.status)
	case strings.Contains(cmd, `exec "$bin" -display`):
		return f.sendVideo(x)
	case strings.Contains(cmd, `echo "Downloading $url"`):
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.videoCode != 0 {
			_, _ = io.WriteString(x.Stdout, "This machine couldn't download bield-desktop.\n")
			return f.videoCode
		}
		f.video = testVideo.Version
		f.status += "video=" + f.video + "\n"
		_, _ = io.WriteString(x.Stdout, "Installed bield-desktop "+f.video+"\n")
	case strings.Contains(cmd, `rm -rf "$videos"`):
		f.mu.Lock()
		defer f.mu.Unlock()
		f.status = strings.Replace(f.status, "video="+f.video+"\n", "", 1)
		f.video = ""
	case strings.Contains(cmd, "-unixsock"):
		f.mu.Lock()
		f.starts++
		_, f.startArgs, _ = strings.CutLast(cmd, "' sh ")
		code, mac, rdp, virtual := f.startCode, f.mac, f.rdp, f.virtual
		f.mu.Unlock()
		if code != 0 {
			return code
		}
		if virtual {
			f.mu.Lock()
			defer f.mu.Unlock()
			if !f.vstarted {
				f.vstarted = true
				f.status += virtualRunning
				_, _ = io.WriteString(x.Stdout, "started=1\n")
			}
			_, _ = io.WriteString(x.Stdout, "virtual=:10\nsocket="+desktopSocket+"\n")
			return 0
		}
		if mac {
			_, _ = io.WriteString(x.Stdout, "screensharing=1\n")
			return 0
		}
		f.mu.Lock()
		f.running++
		f.mu.Unlock()
		defer func() {
			f.mu.Lock()
			f.running--
			f.mu.Unlock()
		}()
		if rdp {
			_, _ = io.WriteString(x.Stdout, "rdpserver=gnome\nrdpuser=alice\nrdppass=a password\nrdp=3389\n")
		} else {
			_, _ = io.WriteString(x.Stdout, "socket="+desktopSocket+"\n")
		}
		// It runs until the hub closes the session.
		_, _ = io.Copy(io.Discard, x.Stdin)
	case strings.Contains(cmd, `echo "stopped=1"`):
		f.mu.Lock()
		defer f.mu.Unlock()
		f.stops++
		if f.vstarted {
			f.vstarted = false
			f.status = strings.Replace(f.status, virtualRunning, "", 1)
			_, _ = io.WriteString(x.Stdout, "stopped=1\n")
		}
		if f.virtualInstalled != "" {
			_, _ = io.WriteString(x.Stdout, "packages="+f.virtualInstalled+"\n")
		}
	case strings.Contains(cmd, `rm -rf "$HOME/.local/state/bield-desktop"`):
		f.mu.Lock()
		defer f.mu.Unlock()
		f.purges++
		f.virtualInstalled = ""
	case strings.Contains(cmd, `sudo -n "$@" || exit`):
		f.mu.Lock()
		defer f.mu.Unlock()
		f.installs++
		f.installArgs = cmd[strings.Index(cmd, "' sh ")+5:]
		f.virtualInstalled = "tigervnc-standalone-server xauth icewm xterm firefox-esr fonts-dejavu-core"
		f.status += virtualHas + "packages=" + f.virtualInstalled + "\n"
		_, _ = io.WriteString(x.Stdout, "Setting up icewm (3.7.4-1) ...\n")
	case strings.Contains(cmd, `exec sudo -n "$@"`):
		f.mu.Lock()
		defer f.mu.Unlock()
		f.installs++
		f.installArgs = cmd[strings.Index(cmd, "' sh ")+5:]
		if f.installCode != 0 {
			_, _ = io.WriteString(x.Stdout, "E: Unable to locate package x11vnc\n")
			return f.installCode
		}
		_, _ = io.WriteString(x.Stdout, "Setting up x11vnc (0.9.17-1) ...\n")
		f.status = strings.Replace(f.status, "pm=", "x11vnc=1\npm=", 1)
	}
	return 0
}

func (f *fakeDesktop) runningNow() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.running
}

// x11vnc is a fake x11vnc's side of the forwarded socket.
func x11vnc(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	if _, err := io.WriteString(conn, "RFB 003.008\n"); err != nil {
		return
	}
	_, _ = io.Copy(conn, conn)
}

const macStatus = "system=Darwin\nuser=alice\nowner=alice\nscreensharing=1\n"

// screenSharing is a fake Mac's Screen Sharing on port 5900. It offers a
// plain VNC password and ARD, and for ARD, sends a 16-byte key, and lets in
// credentials that start with "good". Then it echoes.
func screenSharing(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	if _, err := io.WriteString(conn, "RFB 003.889\n"); err != nil {
		return
	}
	buf := make([]byte, 12)
	if _, err := io.ReadFull(conn, buf); err != nil {
		return
	}
	if _, err := conn.Write([]byte{2, 2, 30}); err != nil {
		return
	}
	if _, err := io.ReadFull(conn, buf[:1]); err != nil || buf[0] != 30 {
		return
	}
	if _, err := conn.Write(append([]byte{0, 2, 0, 16}, make([]byte, 32)...)); err != nil {
		return
	}
	creds := make([]byte, 128+16)
	if _, err := io.ReadFull(conn, creds); err != nil {
		return
	}
	if !strings.HasPrefix(string(creds), "good") {
		reason := "Authentication failed"
		msg := binary.BigEndian.AppendUint32([]byte{0, 0, 0, 1}, uint32(len(reason))) //nolint:gosec // G115: a short string.
		_, _ = conn.Write(append(msg, reason...))
		return
	}
	if _, err := conn.Write([]byte{0, 0, 0, 0}); err != nil {
		return
	}
	_, _ = io.Copy(conn, conn)
}

// signInMac plays noVNC signing in to a Mac through Bield with creds, and
// returns the Mac's result: 0 for in.
func signInMac(t *testing.T, nc net.Conn, creds string) uint32 {
	t.Helper()
	version := make([]byte, 12)
	if _, err := io.ReadFull(nc, version); err != nil || string(version) != "RFB 003.889\n" {
		t.Fatalf("the Mac said %q, %v", version, err)
	}
	if _, err := io.WriteString(nc, "RFB 003.008\n"); err != nil {
		t.Fatal(err)
	}
	types := make([]byte, 2)
	if _, err := io.ReadFull(nc, types); err != nil || types[0] != 1 || types[1] != 30 {
		t.Fatalf("Bield offered %v, %v; want only ARD", types, err)
	}
	if _, err := nc.Write([]byte{30}); err != nil {
		t.Fatal(err)
	}
	params := make([]byte, 4+32)
	if _, err := io.ReadFull(nc, params); err != nil {
		t.Fatal(err)
	}
	msg := make([]byte, 128+16)
	copy(msg, creds)
	if _, err := nc.Write(msg); err != nil {
		t.Fatal(err)
	}
	result := make([]byte, 4)
	if _, err := io.ReadFull(nc, result); err != nil {
		t.Fatal(err)
	}
	return binary.BigEndian.Uint32(result)
}

type desktopEnv struct {
	*sshEnv
	laptop *fakeDesktop
}

func newDesktopEnv(t *testing.T) *desktopEnv {
	t.Helper()
	e := &desktopEnv{sshEnv: newSSHEnv(t, testStore(t), nil), laptop: &fakeDesktop{status: readyStatus}}
	e.sshd.Handle(e.laptop.handle)
	e.sshd.HandleSocket(desktopSocket, x11vnc)
	e.sshd.HandlePort(desktop.ScreenSharingAddr, screenSharing)
	e.opts.Desktops = desktop.NewManager(desktop.SSH(e.opts.SSH), nil)
	e.h = api.New(e.opts)
	return e
}

func (e *desktopEnv) desktop(t *testing.T) api.DeviceDesktop {
	t.Helper()
	var out api.DeviceDesktop
	get(t, e.h, "/api/devices/laptop/desktop", laptopIP, &out)
	return out
}

func (e *desktopEnv) turn(t *testing.T, on bool) {
	t.Helper()
	body := `{"enabled":false}`
	if on {
		body = `{"enabled":true}`
	}
	if rec := send(t, e.h, http.MethodPut, "/api/devices/laptop/desktop", laptopIP, body); rec.Code != http.StatusOK {
		t.Fatalf("PUT desktop = %d %s", rec.Code, rec.Body)
	}
}

// messages returns the messages of the activity log's desktop events,
// oldest first.
func (e *desktopEnv) messages(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, ev := range e.events(t, api.EventKindDesktop) {
		out = append(out, ev.Actor+": "+ev.Message)
	}
	slices.Reverse(out)
	return out
}

// serve serves the API on the tailnet, once.
func (e *desktopEnv) serve(t *testing.T) {
	t.Helper()
	if e.served {
		return
	}
	ln, _, err := e.tn.Listen(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: e.h, ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	e.served = true
}

// dialDesktop serves e on its tailnet, and opens the laptop's desktop as
// alice, from one of Bield's pages, as noVNC does: the stream of a
// WebSocket's binary messages. query, if any, goes on the URL.
func dialDesktop(t *testing.T, e *desktopEnv, query ...string) (net.Conn, *websocket.Conn) {
	t.Helper()
	e.serve(t)
	client := e.tn.Client(laptopIP)
	t.Cleanup(client.CloseIdleConnections)
	u := "ws://" + bieldHost + "/api/devices/laptop/desktop/connect"
	if len(query) > 0 {
		u += "?" + query[0]
	}
	//nolint:bodyclose // The WebSocket owns the response's body.
	conn, _, err := websocket.Dial(t.Context(), u, &websocket.DialOptions{
		HTTPClient: client, HTTPHeader: http.Header{"Origin": {bieldOrigin}}, Subprotocols: []string{"binary"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	return websocket.NetConn(context.Background(), conn, websocket.MessageBinary), conn
}

// refusal reads the reason Bield turns a VNC client away with.
func refusal(t *testing.T, nc net.Conn) string {
	t.Helper()
	version := make([]byte, 12)
	if _, err := io.ReadFull(nc, version); err != nil || string(version) != "RFB 003.008\n" {
		t.Fatalf("Bield said %q, %v", version, err)
	}
	if _, err := io.WriteString(nc, "RFB 003.008\n"); err != nil {
		t.Fatal(err)
	}
	head := make([]byte, 5)
	if _, err := io.ReadFull(nc, head); err != nil || head[0] != 0 {
		t.Fatalf("Bield offered %v, %v; want no security types", head, err)
	}
	reason := make([]byte, binary.BigEndian.Uint32(head[1:]))
	if _, err := io.ReadFull(nc, reason); err != nil {
		t.Fatal(err)
	}
	return string(reason)
}

// handshake reads x11vnc's version through Bield and answers it, as noVNC
// does, so what follows is input.
func handshake(t *testing.T, nc net.Conn) {
	t.Helper()
	version := make([]byte, 12)
	if _, err := io.ReadFull(nc, version); err != nil || string(version) != "RFB 003.008\n" {
		t.Fatalf("x11vnc said %q, %v", version, err)
	}
	// The fake x11vnc echoes, which is enough to see the bytes go both ways.
	hello := []byte("RFB 003.008\n\x01\x01")
	if _, err := nc.Write(hello); err != nil {
		t.Fatal(err)
	}
	echo := make([]byte, len(hello))
	if _, err := io.ReadFull(nc, echo); err != nil || string(echo) != string(hello) {
		t.Fatalf("the stream echoed %q, %v", echo, err)
	}
}

func TestDesktop_status(t *testing.T) {
	t.Parallel()
	e := newDesktopEnv(t)
	got := e.desktop(t)
	if got.State != api.DesktopStateUnavailable || !strings.Contains(got.Reason, "Set up SSH access") || got.Enabled {
		t.Errorf("before SSH is set up, %+v", got)
	}
	if got.MaxPerDevice != 2 || got.MaxOpen != 8 || got.IdleMinutes != 15 {
		t.Errorf("the limits are %d, %d and %d minutes", got.MaxPerDevice, got.MaxOpen, got.IdleMinutes)
	}
	e.setUp(t)
	tests := []struct {
		name, status string
		want         api.DeviceDesktop
	}{
		{"ready", readyStatus, api.DeviceDesktop{State: api.DesktopStateReady, Session: "x11", Display: ":0", Owner: "alice"}},
		{
			"x11vnc to install with sudo",
			strings.Replace(readyStatus, "x11vnc=1\n", "", 1),
			api.DeviceDesktop{
				State: api.DesktopStateNotInstalled, Session: "x11", Display: ":0", Owner: "alice",
				Install: "sudo env DEBIAN_FRONTEND=noninteractive apt-get install -y x11vnc", CanInstall: true,
			},
		},
		{
			"x11vnc for an admin to install",
			strings.Replace(readyStatus, "x11vnc=1\npm=apt-get\nsudo=1\n", "pm=dnf\n", 1),
			api.DeviceDesktop{State: api.DesktopStateNotInstalled, Session: "x11", Display: ":0", Owner: "alice", Install: "sudo dnf install -y x11vnc"},
		},
		{
			"Wayland with no session found",
			strings.Replace(readyStatus, "type=x11\ndisplay=:0", "type=wayland\ndisplay=", 1),
			api.DeviceDesktop{State: api.DesktopStateUnavailable, Reason: desktop.ReasonNoWaylandSession, Session: "wayland", Owner: "alice", Server: "wayvnc"},
		},
		{
			"sway",
			strings.Replace(readyStatus, "type=x11\ndisplay=:0", "type=wayland\ndisplay=\nkind=wlroots\ndesktop=sway\nwayland=1\nhas=wayvnc", 1),
			api.DeviceDesktop{State: api.DesktopStateReady, Session: "wayland", Desktop: "sway", Owner: "alice", Server: "wayvnc"},
		},
		{
			"GNOME with Desktop Sharing on",
			strings.Replace(readyStatus, "type=x11\ndisplay=:0", "type=wayland\ndisplay=\nkind=gnome\ndesktop=GNOME\nwayland=1\nhas=grdctl\ngrd=enabled\ngrdport=3389\ngrdcreds=1", 1),
			api.DeviceDesktop{
				State: api.DesktopStateReady, Session: "wayland", Desktop: "GNOME", Owner: "alice",
				Protocol: api.DesktopProtocolRDP, Server: "GNOME Remote Desktop",
			},
		},
		{
			"KDE without KRdp",
			strings.Replace(readyStatus, "type=x11\ndisplay=:0", "type=wayland\ndisplay=\nkind=kde\ndesktop=KDE\nwayland=1\nhas=openssl", 1),
			api.DeviceDesktop{
				State: api.DesktopStateNotInstalled, Session: "wayland", Desktop: "KDE", Owner: "alice", Protocol: api.DesktopProtocolRDP, Server: "KRdp",
				Install: "sudo env DEBIAN_FRONTEND=noninteractive apt-get install -y krdp", CanInstall: true,
			},
		},
		{
			"a Mac",
			macStatus,
			api.DeviceDesktop{State: api.DesktopStateReady, Session: "macos", Owner: "alice"},
		},
		{
			"a Mac without Screen Sharing",
			"system=Darwin\nuser=alice\nowner=alice\n",
			api.DeviceDesktop{State: api.DesktopStateUnavailable, Reason: desktop.ReasonScreenSharing, Session: "macos", Owner: "alice"},
		},
		{
			"a Mac at its login window",
			"system=Darwin\nuser=alice\nowner=root\nscreensharing=1\n",
			api.DeviceDesktop{State: api.DesktopStateReady, Session: "macos"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e.laptop.mu.Lock()
			e.laptop.status = tt.status
			e.laptop.mu.Unlock()
			got := e.desktop(t)
			want := tt.want
			want.OpenBy, want.MaxPerDevice, want.MaxOpen, want.IdleMinutes = []string{}, 2, 8, 15
			if want.Protocol == "" {
				want.Protocol = api.DesktopProtocolVNC
			}
			if want.Server == "" {
				want.Server = "x11vnc"
				if want.Session == "macos" {
					want.Server = "Screen Sharing"
				}
			}
			if !slices.Equal(got.OpenBy, want.OpenBy) {
				t.Errorf("OpenBy = %q", got.OpenBy)
			}
			got.OpenBy = want.OpenBy
			if got.State != want.State || got.Reason != want.Reason || got.Session != want.Session || got.Display != want.Display ||
				got.Owner != want.Owner || got.Install != want.Install || got.CanInstall != want.CanInstall ||
				got.Desktop != want.Desktop || got.Protocol != want.Protocol || got.Server != want.Server {
				t.Errorf("desktop = %+v, want %+v", got, want)
			}
		})
	}
}

func TestDesktop_turnOnAndOff(t *testing.T) {
	t.Parallel()
	e := newDesktopEnv(t)
	e.setUp(t)
	e.turn(t, true)
	got := e.desktop(t)
	if !got.Enabled || got.EnabledBy != alice || got.EnabledAt == nil {
		t.Errorf("after alice turned it on, %+v", got)
	}
	e.turn(t, true)
	e.turn(t, false)
	if e.desktop(t).Enabled {
		t.Error("it's still on")
	}
	want := []string{alice + ": Turned on the desktop of laptop", alice + ": Turned off the desktop of laptop"}
	if got := e.messages(t); !slices.Equal(got, want) {
		t.Errorf("activity = %q, want %q", got, want)
	}
	// Only admins see what's done with desktops.
	var events api.EventList
	get(t, e.h, "/api/events?kind=desktop", phoneIP, &events)
	if len(events.Events) != 0 {
		t.Errorf("bob, a viewer, sees %+v", events.Events)
	}
}

func TestDesktop_install(t *testing.T) {
	t.Parallel()
	notInstalled := strings.Replace(readyStatus, "x11vnc=1\n", "", 1)
	tests := []struct {
		name, status string
		code         int
		want         api.DesktopInstall
		installs     int
		activity     string
	}{
		{
			name: "with sudo", status: notInstalled, installs: 1,
			want: api.DesktopInstall{
				OK: true, Command: "sudo env DEBIAN_FRONTEND=noninteractive apt-get install -y x11vnc",
				Output: "Setting up x11vnc (0.9.17-1) ...",
			},
			activity: "Installed x11vnc on laptop for its desktop",
		},
		{
			name: "the package manager fails", status: notInstalled, code: 100, installs: 1,
			want: api.DesktopInstall{
				Command: "sudo env DEBIAN_FRONTEND=noninteractive apt-get install -y x11vnc",
				Output:  "E: Unable to locate package x11vnc",
			},
			activity: "Installing x11vnc on laptop failed",
		},
		{
			name: "sudo wants a password", status: strings.Replace(notInstalled, "sudo=1\n", "", 1),
			want: api.DesktopInstall{Command: "sudo env DEBIAN_FRONTEND=noninteractive apt-get install -y x11vnc", Manual: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newDesktopEnv(t)
			e.setUp(t)
			e.laptop.status, e.laptop.installCode = tt.status, tt.code
			var got api.DesktopInstall
			rec := send(t, e.h, http.MethodPost, "/api/devices/laptop/desktop/install", laptopIP, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("install = %d %s", rec.Code, rec.Body)
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got != tt.want || e.laptop.installs != tt.installs {
				t.Errorf("install = %+v after %d installs, want %+v", got, e.laptop.installs, tt.want)
			}
			if tt.installs > 0 && e.laptop.installArgs != "'env' 'DEBIAN_FRONTEND=noninteractive' 'apt-get' 'install' '-y' 'x11vnc'" {
				t.Errorf("the device ran %s", e.laptop.installArgs)
			}
			var msgs []string
			if tt.activity != "" {
				msgs = []string{alice + ": " + tt.activity}
			}
			if got := e.messages(t); !slices.Equal(got, msgs) {
				t.Errorf("activity = %q, want %q", got, msgs)
			}
		})
	}

	t.Run("installed already", func(t *testing.T) {
		t.Parallel()
		e := newDesktopEnv(t)
		e.setUp(t)
		rec := send(t, e.h, http.MethodPost, "/api/devices/laptop/desktop/install", laptopIP, "")
		if rec.Code != http.StatusConflict || e.laptop.installs != 0 {
			t.Errorf("install = %d %s", rec.Code, rec.Body)
		}
	})
}

// A desktop fails closed: it opens only once an admin turned it on and SSH is
// set up, and the browser hears why in VNC.
func TestDesktop_connectRefused(t *testing.T) {
	t.Parallel()
	t.Run("turned off", func(t *testing.T) {
		t.Parallel()
		e := newDesktopEnv(t)
		e.setUp(t)
		nc, _ := dialDesktop(t, e)
		if got := refusal(t, nc); !strings.Contains(got, "turned off for this device") {
			t.Errorf("reason = %q", got)
		}
		if e.laptop.starts != 0 {
			t.Error("x11vnc started")
		}
	})
	t.Run("no SSH", func(t *testing.T) {
		t.Parallel()
		e := newDesktopEnv(t)
		e.turn(t, true)
		nc, _ := dialDesktop(t, e)
		if got := refusal(t, nc); !strings.Contains(got, "Set up SSH access") {
			t.Errorf("reason = %q", got)
		}
	})
	t.Run("Wayland", func(t *testing.T) {
		t.Parallel()
		e := newDesktopEnv(t)
		e.setUp(t)
		e.turn(t, true)
		e.laptop.startCode = 3
		nc, _ := dialDesktop(t, e)
		if got := refusal(t, nc); got != "Bield couldn't open the desktop: "+desktop.ReasonNoWaylandSession {
			t.Errorf("reason = %q", got)
		}
		if got := e.messages(t); len(got) != 1 {
			t.Errorf("activity = %q, want only turning it on", got)
		}
	})
}

func TestDesktop_connect(t *testing.T) {
	t.Parallel()
	e := newDesktopEnv(t)
	e.setUp(t)
	e.turn(t, true)
	nc, conn := dialDesktop(t, e)
	handshake(t, nc)
	if got := e.desktop(t).OpenBy; !slices.Equal(got, []string{alice}) {
		t.Errorf("OpenBy = %q", got)
	}

	// Two at once on a device, and no more.
	second, _ := dialDesktop(t, e)
	handshake(t, second)
	third, _ := dialDesktop(t, e)
	if got := refusal(t, third); !strings.Contains(got, "open 2 times already") {
		t.Errorf("the third's reason = %q", got)
	}

	_ = conn.Close(websocket.StatusNormalClosure, "")
	_ = second.Close()
	waitFor(t, "x11vnc to stop", func() bool { return e.laptop.runningNow() == 0 })
	waitFor(t, "the closes in the activity log", func() bool { return len(e.messages(t)) == 5 })
	got := e.messages(t)
	for i, want := range []string{
		"Turned on the desktop of laptop", "Opened the desktop of laptop", "Opened the desktop of laptop",
		"Closed the desktop of laptop after 0 seconds: the browser closed it",
		"Closed the desktop of laptop after 0 seconds: the browser closed it",
	} {
		if got[i] != alice+": "+want {
			t.Errorf("activity[%d] = %q, want %q", i, got[i], want)
		}
	}
	waitFor(t, "OpenBy to be empty", func() bool { return len(e.desktop(t).OpenBy) == 0 })
}

func TestDesktop_connectMac(t *testing.T) {
	t.Parallel()
	e := newDesktopEnv(t)
	e.laptop.status, e.laptop.mac = macStatus, true
	e.setUp(t)
	e.turn(t, true)
	if got := e.desktop(t); got.State != api.DesktopStateReady || got.Session != "macos" || got.Owner != "alice" {
		t.Errorf("a Mac with Screen Sharing on: %+v", got)
	}

	nc, conn := dialDesktop(t, e)
	if result := signInMac(t, nc, "good"); result != 0 {
		t.Fatalf("the Mac answered %d", result)
	}
	hello := []byte{1, 4, 1, 0, 0, 0, 0, 0xff, 0x0d}
	if _, err := nc.Write(hello); err != nil {
		t.Fatal(err)
	}
	echo := make([]byte, len(hello))
	if _, err := io.ReadFull(nc, echo); err != nil || string(echo) != string(hello) {
		t.Fatalf("the stream echoed %v, %v", echo, err)
	}
	_ = conn.Close(websocket.StatusNormalClosure, "")
	waitFor(t, "the close in the activity log", func() bool { return len(e.messages(t)) == 3 })

	wrong, _ := dialDesktop(t, e)
	if result := signInMac(t, wrong, "bad"); result != 1 {
		t.Fatalf("the Mac answered %d to a wrong password", result)
	}
	reason := make([]byte, 4+len("Authentication failed"))
	if _, err := io.ReadFull(wrong, reason); err != nil || string(reason[4:]) != "Authentication failed" {
		t.Errorf("the browser got %q, %v", reason, err)
	}

	waitFor(t, "the activity log", func() bool { return len(e.messages(t)) == 4 })
	got := e.messages(t)
	for i, want := range []string{
		"Turned on the desktop of laptop", "Opened the desktop of laptop",
		"Closed the desktop of laptop after 0 seconds: the browser closed it",
		"Couldn't sign in to the desktop of laptop: the Mac turned down the name and password",
	} {
		if got[i] != alice+": "+want {
			t.Errorf("activity[%d] = %q, want %q", i, got[i], want)
		}
	}
	if lvl := e.events(t, api.EventKindDesktop)[0].Level; lvl != string(api.EventLevelWarning) {
		t.Errorf("the failed sign-in's level = %q, want a warning", lvl)
	}
}

// The browser's width and height go to the start script, to scale the
// screen down to, and ones out of range don't.
func TestDesktop_connectFit(t *testing.T) {
	t.Parallel()
	tests := []struct {
		query, args string
	}{
		{"width=1280&height=800", "'1280' '800'"},
		{"", ""},
		{"width=1280", ""},
		{"width=0&height=800", ""},
		{"width=99999&height=800", ""},
		{"width=12a&height=800", ""},
	}
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			t.Parallel()
			e := newDesktopEnv(t)
			e.setUp(t)
			e.turn(t, true)
			nc, _ := dialDesktop(t, e, tt.query)
			handshake(t, nc)
			e.laptop.mu.Lock()
			got := e.laptop.startArgs
			e.laptop.mu.Unlock()
			if got != tt.args {
				t.Errorf("the start script's arguments = %q, want %q", got, tt.args)
			}
		})
	}
}

func TestDesktop_turnOffCloses(t *testing.T) {
	t.Parallel()
	e := newDesktopEnv(t)
	e.setUp(t)
	e.turn(t, true)
	nc, _ := dialDesktop(t, e)
	handshake(t, nc)
	e.turn(t, false)
	if _, err := io.ReadAll(nc); err != nil && websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Errorf("the desktop ended with %v", err)
	}
	waitFor(t, "the close in the activity log", func() bool { return len(e.messages(t)) == 4 })
	got := e.messages(t)
	if !strings.HasSuffix(got[2], "Turned off the desktop of laptop, and closed 1 open desktop") ||
		!strings.HasSuffix(got[3], ": an admin turned the desktop off") {
		t.Errorf("activity = %q", got)
	}
}

// A desktop no one types in or moves the mouse on closes after 15 minutes,
// and input keeps it open.
func TestDesktop_idle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newDesktopEnv(t)
		e.setUp(t)
		e.turn(t, true)
		nc, _ := dialDesktop(t, e)
		handshake(t, nc)
		// A browser reads all the time, which answers the hub's pings.
		ended := make(chan error, 1)
		go func() {
			_, err := io.Copy(io.Discard, nc)
			ended <- err
		}()
		// noVNC asks for updates all the time, which isn't input.
		pointer := []byte{5, 0, 0, 10, 0, 20}
		update := []byte{3, 1, 0, 0, 0, 0, 5, 0, 3, 32}
		for range 4 {
			time.Sleep(10 * time.Minute)
			for _, msg := range [][]byte{update, pointer} {
				if _, err := nc.Write(msg); err != nil {
					t.Fatalf("the desktop closed with input every 10 minutes: %v", err)
				}
			}
		}
		for range 3 {
			time.Sleep(5 * time.Minute)
			if _, err := nc.Write(update); err != nil {
				break
			}
		}
		if err := <-ended; err != nil && websocket.CloseStatus(err) != websocket.StatusNormalClosure {
			t.Errorf("the desktop ended with %v", err)
		}
		synctest.Wait()
		got := e.messages(t)
		if len(got) != 3 || got[2] != alice+": Closed the desktop of laptop after 55 minutes: no one used it for 15 minutes" {
			t.Errorf("activity = %q", got)
		}
	})
}

// waitFor waits up to 10 seconds for done to be true.
func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("waited 10 seconds for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A server's virtual desktop: installed, started by the first open, kept
// running after the browser goes, stopped, and removed with the packages
// Bield installed.
func TestDesktop_virtual(t *testing.T) {
	t.Parallel()
	e := newDesktopEnv(t)
	e.laptop.status, e.laptop.virtual = virtualStatus, true
	e.setUp(t)
	const pkgs = "tigervnc-standalone-server xauth icewm xterm firefox-esr fonts-dejavu-core"

	got := e.desktop(t)
	if got.State != api.DesktopStateNotInstalled || got.Session != "virtual" || got.Virtual == nil || got.Virtual.Running ||
		got.Install != "sudo env DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends "+pkgs || !got.CanInstall {
		t.Fatalf("before it's installed, %+v", got)
	}

	var installed api.DesktopInstall
	rec := send(t, e.h, http.MethodPost, "/api/devices/laptop/desktop/install", laptopIP, "")
	if err := json.Unmarshal(rec.Body.Bytes(), &installed); err != nil || !installed.OK {
		t.Fatalf("install = %d %s", rec.Code, rec.Body)
	}
	if want := "'6' 'env' 'DEBIAN_FRONTEND=noninteractive' 'apt-get' 'install' '-y' '--no-install-recommends' "; !strings.HasPrefix(e.laptop.installArgs, want) {
		t.Errorf("the device ran %s", e.laptop.installArgs)
	}
	got = e.desktop(t)
	if got.State != api.DesktopStateReady || got.Virtual.Running || got.Virtual.Browser != "firefox-esr" || strings.Join(got.Virtual.Packages, " ") != pkgs {
		t.Errorf("once it's installed, %+v %+v", got, got.Virtual)
	}

	e.turn(t, true)
	nc, conn := dialDesktop(t, e, "width=1024&height=700")
	handshake(t, nc)
	got = e.desktop(t)
	if v := got.Virtual; !v.Running || v.Display != ":10" || v.MemoryBytes != 30<<20 || v.Since == nil || got.Display != ":10" || got.Owner != "alice" {
		t.Errorf("while it runs, %+v %+v", got, got.Virtual)
	}
	// Another visit finds it running.
	_ = conn.Close(websocket.StatusNormalClosure, "")
	waitFor(t, "the first close", func() bool { return len(e.desktop(t).OpenBy) == 0 })
	nc, conn = dialDesktop(t, e)
	handshake(t, nc)

	var stopped api.DesktopStop
	rec = send(t, e.h, http.MethodPost, "/api/devices/laptop/desktop/stop", laptopIP, "")
	if err := json.Unmarshal(rec.Body.Bytes(), &stopped); err != nil || !stopped.Stopped {
		t.Fatalf("stop = %d %s", rec.Code, rec.Body)
	}
	if _, _, err := conn.Read(t.Context()); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Errorf("the browser's WebSocket ended with %v", err)
	}
	if e.desktop(t).Virtual.Running {
		t.Error("it still runs")
	}
	// Until then, removing it says that it closes an open desktop.
	waitFor(t, "OpenBy to be empty", func() bool { return len(e.desktop(t).OpenBy) == 0 })

	var removed api.DesktopRemove
	rec = send(t, e.h, http.MethodDelete, "/api/devices/laptop/desktop/virtual", laptopIP, "")
	if err := json.Unmarshal(rec.Body.Bytes(), &removed); err != nil || !removed.OK || removed.Manual || removed.Stopped {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	if want := "sudo env DEBIAN_FRONTEND=noninteractive apt-get purge -y --autoremove " + pkgs; removed.Command != want || strings.Join(removed.Packages, " ") != pkgs {
		t.Errorf("remove = %+v, want it to run %q", removed, want)
	}
	if want := "'env' 'DEBIAN_FRONTEND=noninteractive' 'apt-get' 'purge' '-y' '--autoremove' "; !strings.HasPrefix(e.laptop.installArgs, want) || e.laptop.purges != 1 {
		t.Errorf("the device ran %s, and purged %d times", e.laptop.installArgs, e.laptop.purges)
	}

	waitFor(t, "the activity log", func() bool { return len(e.messages(t)) == 9 })
	list := strings.ReplaceAll(pkgs, " ", ", ")
	// Stopping it and the browser's close are logged at about the same
	// time, in either order.
	activity := e.messages(t)
	slices.Sort(activity[6:8])
	for i, want := range []string{
		"Installed a virtual desktop (" + list + ") on laptop for its desktop",
		"Turned on the desktop of laptop",
		"Started a virtual desktop on laptop, on display :10",
		"Opened the virtual desktop of laptop",
		"Closed the desktop of laptop after 0 seconds: the browser closed it",
		"Opened the virtual desktop of laptop",
		"Closed the desktop of laptop after 0 seconds: an admin stopped the virtual desktop",
		"Stopped the virtual desktop of laptop, and closed 1 open desktop",
		"Removed the virtual desktop of laptop, and uninstalled " + list,
	} {
		if activity[i] != alice+": "+want {
			t.Errorf("activity[%d] = %q, want %q", i, activity[i], want)
		}
	}
}
