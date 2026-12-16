package api_test

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/desktop"
	"github.com/manasseh-fikadu/bield/internal/ssh/sshtest"
)

// vncPassword is the password the fake TightVNC takes, and vncAnswer what
// DES makes of the challenge 00 01 … 0f with it, as VNC Authentication does.
const (
	vncPassword = "pass1234"
	vncAnswer   = "347fb697af6577eb59ea23b55c25a3ff"
)

// fakeHome is a Windows Home machine with TightVNC: it says which address
// its VNC server listens on, and the server takes vncPassword, then echoes.
type fakeHome struct {
	mu sync.Mutex
	// listen is the address TightVNC listens on.
	listen string
}

func (f *fakeHome) handle(x *sshtest.Exec) int {
	in, err := io.ReadAll(x.Stdin)
	if err != nil {
		return 1
	}
	script, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(in)))
	if err != nil || !strings.Contains(string(script), "Get-NetTCPConnection") {
		return 0
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	_, _ = io.WriteString(x.Stdout, f.listen+"\n")
	return 0
}

func (f *fakeHome) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	if _, err := io.WriteString(conn, "RFB 003.008\n"); err != nil {
		return
	}
	buf := make([]byte, 16)
	if _, err := io.ReadFull(conn, buf[:12]); err != nil {
		return
	}
	if _, err := conn.Write([]byte{1, 2}); err != nil {
		return
	}
	if _, err := io.ReadFull(conn, buf[:1]); err != nil || buf[0] != 2 {
		return
	}
	if _, err := conn.Write(seq(16)); err != nil {
		return
	}
	if _, err := io.ReadFull(conn, buf); err != nil {
		return
	}
	if hex.EncodeToString(buf) != vncAnswer {
		const reason = "Authentication failed"
		_, _ = conn.Write(append([]byte{0, 0, 0, 1, 0, 0, 0, byte(len(reason))}, reason...))
		return
	}
	if _, err := conn.Write([]byte{0, 0, 0, 0}); err != nil {
		return
	}
	_, _ = io.Copy(conn, conn)
}

func seq(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i)
	}
	return b
}

// newHomeEnv is a desktopEnv whose laptop is a Windows Home machine with
// TightVNC on loopback, and SSH set up.
func newHomeEnv(t *testing.T) (*desktopEnv, *fakeHome) {
	t.Helper()
	e := &desktopEnv{sshEnv: newSSHEnv(t, testStore(t), nil)}
	status, err := e.tn.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for i := range status.Peers {
		if status.Peers[i].ID == "laptop" {
			status.Peers[i].OS = "windows"
		}
	}
	e.tn.SetStatus(*status)
	pc := &fakeHome{listen: "127.0.0.1"}
	e.sshd.Handle(pc.handle)
	e.sshd.HandlePort(desktop.VNCAddr, pc.serve)
	e.opts.Desktops = desktop.NewManager(desktop.SSH(e.opts.SSH), nil)
	e.h = api.New(e.opts)
	e.setUp(t)
	return e, pc
}

func (e *desktopEnv) setVNC(t *testing.T, password string) {
	t.Helper()
	if rec := send(t, e.h, http.MethodPut, "/api/devices/laptop/desktop/vnc", laptopIP, `{"password":"`+password+`"}`); rec.Code != http.StatusOK {
		t.Fatalf("PUT vnc = %d %s", rec.Code, rec.Body)
	}
}

func TestDesktop_vncPassword(t *testing.T) {
	t.Parallel()
	e, _ := newHomeEnv(t)
	if got := e.desktop(t); got.Protocol != api.DesktopProtocolGuacamole || got.VNC != nil {
		t.Fatalf("before a password, protocol = %q, VNC = %v", got.Protocol, got.VNC)
	}

	for _, c := range []struct {
		name, target, body string
		code               int
	}{
		{name: "empty", target: "laptop", body: `{"password":""}`, code: http.StatusBadRequest},
		{name: "too long", target: "laptop", body: `{"password":"123456789"}`, code: http.StatusBadRequest},
		{name: "not ASCII", target: "laptop", body: `{"password":"pässwd"}`, code: http.StatusBadRequest},
		{name: "not Windows", target: "phone", body: `{"password":"abc"}`, code: http.StatusConflict},
		{name: "unknown", target: "nope", body: `{"password":"abc"}`, code: http.StatusNotFound},
	} {
		if rec := send(t, e.h, http.MethodPut, "/api/devices/"+c.target+"/desktop/vnc", laptopIP, c.body); rec.Code != c.code {
			t.Errorf("%s: PUT = %d %s, want %d", c.name, rec.Code, rec.Body, c.code)
		}
	}
	if rec := send(t, e.h, http.MethodPut, "/api/devices/laptop/desktop/vnc", phoneIP, `{"password":"abc"}`); rec.Code != http.StatusForbidden {
		t.Errorf("a viewer's PUT = %d, want 403", rec.Code)
	}

	rec := send(t, e.h, http.MethodPut, "/api/devices/laptop/desktop/vnc", laptopIP, `{"password":"`+vncPassword+`"}`)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), vncPassword) {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	e.setVNC(t, vncPassword)

	got := e.desktop(t)
	if got.Protocol != api.DesktopProtocolVNC || got.State != api.DesktopStateReady || got.Server != "VNC server" {
		t.Errorf("status = %+v", got)
	}
	if got.VNC == nil || got.VNC.SetBy != alice {
		t.Errorf("VNC = %+v", got.VNC)
	}
	if rec := send(t, e.h, http.MethodGet, "/api/devices/laptop/desktop", laptopIP, ""); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), vncPassword) {
		t.Errorf("GET = %d %s", rec.Code, rec.Body)
	}
	msgs := e.messages(t)
	want := []string{
		alice + ": Saved the VNC password of laptop, so its desktop opens through its VNC server",
		alice + ": Changed the VNC password of laptop",
	}
	if strings.Join(msgs, "\n") != strings.Join(want, "\n") {
		t.Errorf("activity = %q, want %q", msgs, want)
	}
	raw, err := json.Marshal(e.events(t, api.EventKindDesktop))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), vncPassword) {
		t.Error("the activity log has the password")
	}

	var removed api.DesktopVNCRemove
	for _, want := range []bool{true, false} {
		rec := send(t, e.h, http.MethodDelete, "/api/devices/laptop/desktop/vnc", laptopIP, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("DELETE = %d %s", rec.Code, rec.Body)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &removed); err != nil || removed.Removed != want {
			t.Errorf("DELETE = %s, want removed %v", rec.Body, want)
		}
	}
	if got := e.desktop(t); got.Protocol != api.DesktopProtocolGuacamole || got.VNC != nil {
		t.Errorf("after forgetting, protocol = %q, VNC = %v", got.Protocol, got.VNC)
	}
	if msgs := e.messages(t); len(msgs) != 3 || msgs[2] != alice+": Forgot the VNC password of laptop, so its desktop opens through Remote Desktop" {
		t.Errorf("activity = %q", msgs)
	}
}

func TestDesktop_connectVNC(t *testing.T) {
	t.Parallel()
	t.Run("signed in", func(t *testing.T) {
		t.Parallel()
		e, _ := newHomeEnv(t)
		e.turn(t, true)
		e.setVNC(t, vncPassword)
		nc, _ := dialDesktop(t, e)
		// Bield signs in, so the browser sees a server that asks for none.
		version := make([]byte, 12)
		if _, err := io.ReadFull(nc, version); err != nil || string(version) != desktop.Version {
			t.Fatalf("Bield said %q, %v", version, err)
		}
		if _, err := io.WriteString(nc, desktop.Version); err != nil {
			t.Fatal(err)
		}
		types := make([]byte, 2)
		if _, err := io.ReadFull(nc, types); err != nil || types[0] != 1 || types[1] != 1 {
			t.Fatalf("Bield offered %v, %v; want only None", types, err)
		}
		if _, err := nc.Write([]byte{1}); err != nil {
			t.Fatal(err)
		}
		result := make([]byte, 4)
		if _, err := io.ReadFull(nc, result); err != nil || string(result) != "\x00\x00\x00\x00" {
			t.Fatalf("result = %v, %v", result, err)
		}
		hello := []byte("\x01hello")
		if _, err := nc.Write(hello); err != nil {
			t.Fatal(err)
		}
		echo := make([]byte, len(hello))
		if _, err := io.ReadFull(nc, echo); err != nil || string(echo) != string(hello) {
			t.Fatalf("the stream echoed %q, %v", echo, err)
		}
	})
	t.Run("wrong password", func(t *testing.T) {
		t.Parallel()
		e, _ := newHomeEnv(t)
		e.turn(t, true)
		e.setVNC(t, "nope")
		nc, _ := dialDesktop(t, e)
		if got := refusal(t, nc); got != "The VNC server on laptop turned down the password Bield has for it. An admin saves the one set in its configuration again" {
			t.Errorf("reason = %q", got)
		}
		waitFor(t, "the warning", func() bool {
			for _, ev := range e.events(t, api.EventKindDesktop) {
				if ev.Level == string(api.EventLevelWarning) && strings.HasPrefix(ev.Message, "Couldn't sign in to the desktop of laptop") {
					return true
				}
			}
			return false
		})
	})
	t.Run("exposed", func(t *testing.T) {
		t.Parallel()
		e, pc := newHomeEnv(t)
		e.turn(t, true)
		e.setVNC(t, vncPassword)
		pc.mu.Lock()
		pc.listen = "0.0.0.0"
		pc.mu.Unlock()
		if got := e.desktop(t); got.State == api.DesktopStateReady || got.Reason != desktop.ReasonVNCExposed {
			t.Errorf("status = %q %q", got.State, got.Reason)
		}
		nc, _ := dialDesktop(t, e)
		if got := refusal(t, nc); !strings.Contains(got, desktop.ReasonVNCExposed) {
			t.Errorf("reason = %q", got)
		}
	})
	t.Run("no password", func(t *testing.T) {
		t.Parallel()
		e, _ := newHomeEnv(t)
		e.turn(t, true)
		nc, _ := dialDesktop(t, e)
		if got := refusal(t, nc); !strings.Contains(got, "through Remote Desktop") {
			t.Errorf("reason = %q", got)
		}
	})
}
