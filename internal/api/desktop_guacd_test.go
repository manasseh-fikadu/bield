package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/desktop"
	"github.com/manasseh-fikadu/bield/internal/guac"
	"github.com/manasseh-fikadu/bield/internal/store"
	"github.com/manasseh-fikadu/bield/internal/tailnet/tailnettest"
)

// fakeGuacd answers handshakes as guacd does, ending a frame as the browser
// joins, connects to the relay it's given, and checks that the relay reaches
// Remote Desktop. With the password "wrong" it turns the sign-in down, and
// otherwise it draws a frame and echoes what the browser sends.
type fakeGuacd struct {
	ln net.Listener
	mu sync.Mutex
	// params are the parameters of each connection, by name.
	params []map[string]string
	size   []string
}

var guacdArgs = []string{"VERSION_1_5_0", "hostname", "port", "username", "password", "domain", "security", "ignore-cert", "client-name"}

func newFakeGuacd(t *testing.T) *fakeGuacd {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	g := &fakeGuacd{ln: ln}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go g.serve(conn)
		}
	}()
	return g
}

func (g *fakeGuacd) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	r := guac.NewReader(conn)
	params := map[string]string{}
	var size []string
	for {
		in, _, err := r.Read()
		if err != nil {
			return
		}
		if in.Opcode == "select" {
			_, _ = io.WriteString(conn, guac.Encode("args", guacdArgs...))
			continue
		}
		if in.Opcode == "size" {
			size = in.Args
		}
		if in.Opcode == "connect" {
			for i, v := range in.Args {
				params[guacdArgs[i]] = v
			}
			break
		}
	}
	g.mu.Lock()
	g.params, g.size = append(g.params, params), size
	g.mu.Unlock()
	join := guac.Encode("ready", "$conn") + guac.Encode("cursor", "0", "0", "-1", "0", "0", "0", "0") + guac.Encode("sync", "0")
	if _, err := io.WriteString(conn, join); err != nil {
		return
	}
	var d net.Dialer
	rdp, err := d.DialContext(context.Background(), "tcp", net.JoinHostPort(params["hostname"], params["port"]))
	if err != nil {
		_, _ = io.WriteString(conn, guac.EncodeError("Connection failed (server unreachable?)", guac.StatusUpstreamNotFound))
		return
	}
	defer func() { _ = rdp.Close() }()
	hello := make([]byte, 5)
	if _, err := io.WriteString(rdp, "hello"); err != nil {
		return
	}
	if _, err := io.ReadFull(rdp, hello); err != nil || string(hello) != "HELLO" {
		_, _ = io.WriteString(conn, guac.EncodeError("Remote Desktop didn't answer", guac.StatusUpstreamError))
		return
	}
	if params["password"] == "wrong" {
		_, _ = io.WriteString(conn, guac.EncodeError("Authentication failure (invalid credentials?)", guac.StatusClientUnauthorized))
		return
	}
	frame := guac.Encode("size", "0", "1024", "768") + guac.Encode("img", "1", "14", "0", "image/png", "0", "0") + guac.Encode("sync", "1")
	if _, err := io.WriteString(conn, frame); err != nil {
		return
	}
	for {
		in, raw, err := r.Read()
		if err != nil {
			return
		}
		if in.Opcode != "nop" {
			if _, err := conn.Write(raw); err != nil {
				return
			}
		}
	}
}

func (g *fakeGuacd) connections() ([]map[string]string, []string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.params), g.size
}

// fakeRemoteDesktop answers "hello" with "HELLO", and then waits.
func fakeRemoteDesktop(t *testing.T) net.Listener {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				b := make([]byte, 5)
				if _, err := io.ReadFull(conn, b); err != nil {
					return
				}
				_, _ = conn.Write([]byte(strings.ToUpper(string(b))))
				_, _ = io.Copy(io.Discard, conn)
			}()
		}
	}()
	return ln
}

// windowsEnv is a tailnet whose server is a Windows machine, with Remote
// Desktop on, and a guacd next to Bield.
type windowsEnv struct {
	tn     *tailnettest.Tailnet
	st     *store.Store
	opts   api.Options
	h      http.Handler
	guacd  *fakeGuacd
	rdp    net.Listener
	served bool
}

func newWindowsEnv(t *testing.T, withGuacd bool) *windowsEnv {
	t.Helper()
	tn := testTailnet()
	status, err := tn.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for i := range status.Peers {
		if status.Peers[i].ID == "server" {
			status.Peers[i].OS = "windows"
		}
	}
	tn.SetStatus(*status)
	e := &windowsEnv{tn: tn, st: testStore(t), rdp: fakeRemoteDesktop(t)}
	rdpAddr := netip.AddrPortFrom(serverIP, desktop.RDPPort).String()
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != rdpAddr || e.rdp == nil {
			return nil, errors.New("connection refused")
		}
		var d net.Dialer
		return d.DialContext(ctx, network, e.rdp.Addr().String())
	}
	tn.SetDialer(dial)
	e.opts = withStore(t, tn, e.st, api.Options{})
	if withGuacd {
		e.guacd = newFakeGuacd(t)
		e.opts.Guacd = &desktop.Guacd{Addr: e.guacd.ln.Addr().String(), Dial: dial}
	}
	e.h = api.New(e.opts)
	return e
}

func (e *windowsEnv) desktop(t *testing.T) api.DeviceDesktop {
	t.Helper()
	var out api.DeviceDesktop
	get(t, e.h, "/api/devices/server/desktop", laptopIP, &out)
	return out
}

func (e *windowsEnv) turnOn(t *testing.T) {
	t.Helper()
	if rec := send(t, e.h, http.MethodPut, "/api/devices/server/desktop", laptopIP, `{"enabled":true}`); rec.Code != http.StatusOK {
		t.Fatalf("PUT desktop = %d %s", rec.Code, rec.Body)
	}
}

func (e *windowsEnv) open(t *testing.T, body string) string {
	t.Helper()
	rec := send(t, e.h, http.MethodPost, "/api/devices/server/desktop/guacamole", laptopIP, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST desktop/guacamole = %d %s", rec.Code, rec.Body)
	}
	var out api.DesktopGuacamole
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Token) < 16 {
		t.Fatalf("POST desktop/guacamole = %s, %v", rec.Body, err)
	}
	return out.Token
}

// dial opens the Guacamole WebSocket with token as alice, as
// guacamole-common-js does.
func (e *windowsEnv) dial(t *testing.T, token string) *websocket.Conn {
	t.Helper()
	if !e.served {
		ln, _, err := e.tn.Listen(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		srv := &http.Server{Handler: e.h, ReadHeaderTimeout: time.Second}
		go func() { _ = srv.Serve(ln) }()
		t.Cleanup(func() { _ = srv.Close() })
		e.served = true
	}
	client := e.tn.Client(laptopIP)
	t.Cleanup(client.CloseIdleConnections)
	//nolint:bodyclose // The WebSocket owns the response's body.
	conn, resp, err := websocket.Dial(t.Context(), "ws://"+bieldHost+"/api/devices/server/desktop/guacamole?token="+token, &websocket.DialOptions{
		HTTPClient: client, HTTPHeader: http.Header{"Origin": {bieldOrigin}}, Subprotocols: []string{"guacamole"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Header.Get("Sec-WebSocket-Protocol") != "guacamole" {
		t.Errorf("the WebSocket's protocol is %q", resp.Header.Get("Sec-WebSocket-Protocol"))
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	return conn
}

// read reads the instructions in the next message.
func read(t *testing.T, conn *websocket.Conn) []guac.Instruction {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	typ, msg, err := conn.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if typ != websocket.MessageText {
		t.Fatalf("a %v message", typ)
	}
	var out []guac.Instruction
	r := guac.NewReader(strings.NewReader(string(msg)))
	for {
		in, _, err := r.Read()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatalf("the message %q: %v", msg, err)
		}
		out = append(out, in)
	}
}

// readUntil reads messages until one has an instruction with opcode, and
// returns it.
func readUntil(t *testing.T, conn *websocket.Conn, opcode string) guac.Instruction {
	t.Helper()
	for range 20 {
		for _, in := range read(t, conn) {
			if in.Opcode == opcode {
				return in
			}
		}
	}
	t.Fatalf("no %q instruction", opcode)
	return guac.Instruction{}
}

func (e *windowsEnv) messages(t *testing.T) []string {
	t.Helper()
	events, err := e.st.Events(t.Context(), store.EventQuery{Kind: string(api.EventKindDesktop), Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, ev := range events {
		out = append(out, ev.Level+" "+ev.Actor+": "+ev.Message)
	}
	slices.Reverse(out)
	return out
}

func TestDesktop_windowsStatus(t *testing.T) {
	t.Parallel()
	t.Run("no guacd", func(t *testing.T) {
		t.Parallel()
		e := newWindowsEnv(t, false)
		got := e.desktop(t)
		if got.State != api.DesktopStateUnavailable || got.Reason != desktop.ReasonNoGuacd ||
			got.Protocol != api.DesktopProtocolGuacamole || got.Session != "windows" {
			t.Errorf("desktop = %+v", got)
		}
	})
	t.Run("ready", func(t *testing.T) {
		t.Parallel()
		e := newWindowsEnv(t, true)
		e.turnOn(t)
		got := e.desktop(t)
		if got.State != api.DesktopStateReady || got.Reason != "" || !got.Enabled || got.EnabledBy != alice || got.Server != "Remote Desktop" {
			t.Errorf("desktop = %+v", got)
		}
	})
	t.Run("Remote Desktop is off", func(t *testing.T) {
		t.Parallel()
		e := newWindowsEnv(t, true)
		e.rdp = nil
		got := e.desktop(t)
		if got.State != api.DesktopStateUnavailable || got.Reason != desktop.ReasonNoRDP || got.Session != "windows" {
			t.Errorf("desktop = %+v", got)
		}
		// Windows Home has no Remote Desktop to answer, so the reason says so.
		if !strings.Contains(got.Reason, "Windows Home can't host Remote Desktop") {
			t.Errorf("reason = %q, want it to say Windows Home can't host Remote Desktop", got.Reason)
		}
	})
	t.Run("guacd isn't running", func(t *testing.T) {
		t.Parallel()
		e := newWindowsEnv(t, true)
		_ = e.guacd.ln.Close()
		if got := e.desktop(t); got.State != api.DesktopStateUnavailable || !strings.HasPrefix(got.Reason, "Bield couldn't reach guacd at ") {
			t.Errorf("desktop = %+v", got)
		}
	})
	t.Run("nothing to install", func(t *testing.T) {
		t.Parallel()
		e := newWindowsEnv(t, true)
		if rec := send(t, e.h, http.MethodPost, "/api/devices/server/desktop/install", laptopIP, ""); rec.Code != http.StatusConflict {
			t.Errorf("POST desktop/install = %d %s", rec.Code, rec.Body)
		}
	})
}

func TestDesktop_windows(t *testing.T) {
	t.Parallel()
	e := newWindowsEnv(t, true)
	e.turnOn(t)
	token := e.open(t, `{"username":"CORP\\alice","password":"hunter","width":1600,"height":900,"dpi":120}`)
	conn := e.dial(t, token)

	first := read(t, conn)
	if len(first) != 1 || first[0].Opcode != guac.Internal || !slices.Equal(first[0].Args, []string{"$conn"}) {
		t.Fatalf("the first message is %v, want the connection's ID", first)
	}
	readUntil(t, conn, "img")
	params, size := e.guacd.connections()
	if len(params) != 1 {
		t.Fatalf("guacd had %d connections", len(params))
	}
	p := params[0]
	if p["hostname"] != "127.0.0.1" || p["username"] != "alice" || p["domain"] != "CORP" || p["password"] != "hunter" ||
		p["ignore-cert"] != "true" || p["client-name"] != "Bield" || p[guacdArgs[0]] != guac.Version {
		t.Errorf("guacd got %v", p)
	}
	if !slices.Equal(size, []string{"1600", "900", "120"}) {
		t.Errorf("guacd got the size %v", size)
	}

	ping := guac.Encode(guac.Internal, "ping", "123")
	if err := conn.Write(t.Context(), websocket.MessageText, []byte(ping)); err != nil {
		t.Fatal(err)
	}
	if got := readUntil(t, conn, guac.Internal); got.String() != ping {
		t.Errorf("the ping came back as %v", got)
	}
	key := guac.Encode("key", "65307", "1")
	if err := conn.Write(t.Context(), websocket.MessageText, []byte(key)); err != nil {
		t.Fatal(err)
	}
	if got := readUntil(t, conn, "key"); got.String() != key {
		t.Errorf("guacd got %v", got)
	}
	if got := e.desktop(t).OpenBy; !slices.Equal(got, []string{alice}) {
		t.Errorf("OpenBy = %q", got)
	}

	t.Run("a token only opens it once", func(t *testing.T) {
		again := e.dial(t, token)
		if got := readUntil(t, again, "error"); got.Args[1] != strconv.Itoa(guac.StatusClientForbidden) {
			t.Errorf("the error is %v", got)
		}
	})

	_ = conn.Close(websocket.StatusNormalClosure, "")
	waitFor(t, "the close in the activity log", func() bool { return len(e.messages(t)) == 3 })
	got := e.messages(t)
	if got[0] != "info "+alice+": Turned on the desktop of server" || got[1] != "info "+alice+": Opened the desktop of server" ||
		!strings.HasPrefix(got[2], "info "+alice+": Closed the desktop of server after ") {
		t.Errorf("activity = %q", got)
	}
	waitFor(t, "OpenBy to be empty", func() bool { return len(e.desktop(t).OpenBy) == 0 })
}

func TestDesktop_windowsSignInFails(t *testing.T) {
	t.Parallel()
	e := newWindowsEnv(t, true)
	e.turnOn(t)
	conn := e.dial(t, e.open(t, `{"username":"alice","password":"wrong"}`))
	if got := readUntil(t, conn, "error"); got.Args[1] != strconv.Itoa(guac.StatusClientUnauthorized) {
		t.Errorf("the error is %v", got)
	}
	want := "warning " + alice + ": Couldn't sign in to the desktop of server: Windows turned down the name and password"
	waitFor(t, "the warning in the activity log", func() bool { return len(e.messages(t)) == 2 })
	if got := e.messages(t); got[1] != want {
		t.Errorf("activity = %q, want %q last", got, want)
	}
}

func TestDesktop_windowsRefused(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		on     bool
		guacd  bool
		from   netip.Addr
		body   string
		status int
	}{
		{"turned off", false, true, laptopIP, `{"username":"alice","password":"pw"}`, http.StatusConflict},
		{"no password", true, true, laptopIP, `{"username":"alice"}`, http.StatusBadRequest},
		{"no guacd", true, false, laptopIP, `{"username":"alice","password":"pw"}`, http.StatusConflict},
		{"a viewer", true, true, phoneIP, `{"username":"alice","password":"pw"}`, http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newWindowsEnv(t, tt.guacd)
			if tt.on {
				e.turnOn(t)
			}
			rec := send(t, e.h, http.MethodPost, "/api/devices/server/desktop/guacamole", tt.from, tt.body)
			if rec.Code != tt.status {
				t.Errorf("POST desktop/guacamole = %d %s, want %d", rec.Code, rec.Body, tt.status)
			}
		})
	}
}
