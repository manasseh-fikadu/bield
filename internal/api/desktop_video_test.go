package api_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"

	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/desktop"
	"github.com/manasseh-fikadu/bield/internal/relay"
	"github.com/manasseh-fikadu/bield/internal/screen/wire"
	"github.com/manasseh-fikadu/bield/internal/ssh/sshtest"
)

var testVideo = desktop.VideoRelease{Version: "1.2.3", Assets: []desktop.VideoAsset{
	{Arch: "amd64", URL: "https://example.com/amd64.tar.gz", SHA256: strings.Repeat("a", 64)},
}}

// sendVideo plays bield-desktop: it answers an offer and says the video goes
// out, and takes a candidate named "input" for someone moving the mouse, and
// "crash" to stop.
func (f *fakeDesktop) sendVideo(x *sshtest.Exec) int {
	f.mu.Lock()
	if f.video != testVideo.Version {
		f.mu.Unlock()
		return 30
	}
	f.running++
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.running--
		f.mu.Unlock()
	}()
	say := func(m wire.Message) {
		b, err := json.Marshal(m)
		if err != nil {
			panic(err)
		}
		_, _ = x.Stdout.Write(append(b, '\n'))
	}
	say(wire.Message{Type: wire.MessageReady, Width: 1920, Height: 1080})
	lines := bufio.NewScanner(x.Stdin)
	for lines.Scan() {
		var m wire.Message
		if json.Unmarshal(lines.Bytes(), &m) != nil {
			return 1
		}
		switch {
		case m.Type == wire.MessageOffer:
			say(wire.Message{Type: wire.MessageAnswer, SDP: "answer to " + m.SDP})
			say(wire.Message{Type: wire.MessageConnected, Relayed: true})
		case m.Type == wire.MessageCandidate && m.Candidate.Candidate == "input":
			say(wire.Message{Type: wire.MessageInput})
		case m.Type == wire.MessageCandidate && m.Candidate.Candidate == "crash":
			return 1
		default:
			say(wire.Message{Type: wire.MessageError, Message: "unexpected " + string(m.Type)})
		}
	}
	return 0
}

func newVideoEnv(t *testing.T, installed string) *desktopEnv {
	t.Helper()
	e := newDesktopEnv(t)
	e.laptop.status += "machine=x86_64\n"
	if installed != "" {
		e.laptop.video = installed
		e.laptop.status += "video=" + installed + "\n"
	}
	e.opts.Desktops.UseVideo(testVideo)
	e.setUp(t)
	return e
}

func dialVideo(t *testing.T, e *desktopEnv) *websocket.Conn {
	t.Helper()
	e.serve(t)
	client := e.tn.Client(laptopIP)
	t.Cleanup(client.CloseIdleConnections)
	//nolint:bodyclose // The WebSocket owns the response's body.
	conn, _, err := websocket.Dial(t.Context(), "ws://"+bieldHost+"/api/devices/laptop/desktop/video?width=800&height=600",
		&websocket.DialOptions{HTTPClient: client, HTTPHeader: http.Header{"Origin": {bieldOrigin}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	return conn
}

func hear(t *testing.T, conn *websocket.Conn) wire.Message {
	t.Helper()
	_, b, err := conn.Read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var m wire.Message
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func say(t *testing.T, conn *websocket.Conn, m string) {
	t.Helper()
	if err := conn.Write(t.Context(), websocket.MessageText, []byte(m)); err != nil {
		t.Fatal(err)
	}
}

const (
	someoneInput = `{"type":"candidate","candidate":{"candidate":"input"}}`
	programCrash = `{"type":"candidate","candidate":{"candidate":"crash"}}`
)

func openVideo(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	if m := hear(t, conn); m.Type != wire.MessageReady {
		t.Fatalf("the first message is %+v", m)
	}
	say(t, conn, `{"type":"offer","sdp":"x"}`)
	if m := hear(t, conn); m.Type != wire.MessageAnswer || m.SDP != "answer to x" {
		t.Fatalf("the answer is %+v", m)
	}
	if m := hear(t, conn); m.Type != wire.MessageConnected || !m.Relayed {
		t.Fatalf("after the answer came %+v", m)
	}
}

func TestDesktopVideo_status(t *testing.T) {
	t.Parallel()
	tests := []struct {
		installed string
		want      api.DesktopVideo
	}{
		{"", api.DesktopVideo{State: api.DesktopVideoStateNotInstalled, Version: "1.2.3"}},
		{"1.0.0", api.DesktopVideo{State: api.DesktopVideoStateOutdated, Installed: "1.0.0", Version: "1.2.3"}},
		{"1.2.3", api.DesktopVideo{State: api.DesktopVideoStateReady, Installed: "1.2.3", Version: "1.2.3"}},
	}
	for _, tt := range tests {
		t.Run("installed "+tt.installed, func(t *testing.T) {
			t.Parallel()
			got := newVideoEnv(t, tt.installed).desktop(t).Video
			if got == nil || *got != tt.want {
				t.Errorf("video = %+v, want %+v", got, tt.want)
			}
		})
	}
	t.Run("no release", func(t *testing.T) {
		t.Parallel()
		e := newVideoEnv(t, "")
		e.opts.Desktops.UseVideo(desktop.VideoRelease{})
		if got := e.desktop(t).Video; got != nil {
			t.Errorf("video = %+v, want none", got)
		}
	})
}

func TestDesktopVideo_installAndRemove(t *testing.T) {
	t.Parallel()
	e := newVideoEnv(t, "")
	do := func(method string, status int, out any) {
		t.Helper()
		rec := send(t, e.h, method, "/api/devices/laptop/desktop/video", laptopIP, "")
		if rec.Code != status {
			t.Fatalf("%s = %d %s", method, rec.Code, rec.Body)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}

	e.laptop.videoCode = 1
	var in api.DesktopVideoInstall
	do(http.MethodPost, http.StatusOK, &in)
	if in.OK || !strings.Contains(in.Output, "couldn't download") {
		t.Errorf("a failed install answered %+v", in)
	}
	e.laptop.videoCode = 0
	do(http.MethodPost, http.StatusOK, &in)
	if !in.OK || in.Version != "1.2.3" {
		t.Errorf("the install answered %+v", in)
	}
	var refused api.ErrorBody
	do(http.MethodPost, http.StatusConflict, &refused)
	if refused.Error != "bield-desktop 1.2.3 is installed there already" {
		t.Errorf("a second install said %q", refused.Error)
	}
	var out api.DesktopVideoRemove
	for _, want := range []bool{true, false} {
		do(http.MethodDelete, http.StatusOK, &out)
		if out.Removed != want {
			t.Errorf("removed = %t, want %t", out.Removed, want)
		}
	}
	want := []string{
		alice + ": Installing bield-desktop on laptop failed",
		alice + ": Installed bield-desktop 1.2.3 on laptop, so its desktop comes as video",
		alice + ": Removed bield-desktop from laptop",
	}
	if got := e.messages(t); !slices.Equal(got, want) {
		t.Errorf("activity = %q, want %q", got, want)
	}
}

func TestDesktopVideo_connectRefused(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, installed string
		on              bool
		want            string
	}{
		{"turned off", "1.2.3", false, "turned off for this device"},
		{"not installed", "", true, "until bield-desktop is installed"},
		{"another version", "1.0.0", true, "until bield-desktop is installed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newVideoEnv(t, tt.installed)
			if tt.on {
				e.turn(t, true)
			}
			conn := dialVideo(t, e)
			if m := hear(t, conn); m.Type != wire.MessageError || !strings.Contains(m.Message, tt.want) {
				t.Errorf("Bield said %+v, want %q", m, tt.want)
			}
			if _, _, err := conn.Read(t.Context()); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
				t.Errorf("then %v", err)
			}
		})
	}
}

func TestDesktopVideo_connect(t *testing.T) {
	t.Parallel()
	e := newVideoEnv(t, "1.2.3")
	e.turn(t, true)
	conn := dialVideo(t, e)
	openVideo(t, conn)
	if got := e.desktop(t).OpenBy; !slices.Equal(got, []string{alice}) {
		t.Errorf("open by %q", got)
	}
	// What only the program or the hub says doesn't get through to it.
	for _, m := range []string{`{"type":"ready"}`, `{"type":"input"}`, `nonsense`} {
		say(t, conn, m)
	}
	say(t, conn, `{"type":"offer","sdp":"y"}`)
	if m := hear(t, conn); m.SDP != "answer to y" {
		t.Errorf("after messages that aren't the browser's came %+v", m)
	}
	_ = conn.Close(websocket.StatusNormalClosure, "")
	waitFor(t, "bield-desktop to stop", func() bool { return e.laptop.runningNow() == 0 })
	waitFor(t, "the close in the activity log", func() bool { return len(e.messages(t)) == 3 })
	got := e.messages(t)
	if got[1] != alice+": Opened the desktop of laptop" || !strings.HasSuffix(got[2], ": the browser closed it") {
		t.Errorf("activity = %q", got)
	}
}

// A browser that never got the video through leaves nothing in the activity
// log, since it opens the desktop through VNC next.
func TestDesktopVideo_neverConnected(t *testing.T) {
	t.Parallel()
	e := newVideoEnv(t, "1.2.3")
	e.turn(t, true)
	conn := dialVideo(t, e)
	hear(t, conn)
	_ = conn.Close(websocket.StatusNormalClosure, "")
	waitFor(t, "bield-desktop to stop", func() bool { return e.laptop.runningNow() == 0 && len(e.desktop(t).OpenBy) == 0 })
	if got := e.messages(t); len(got) != 1 {
		t.Errorf("activity = %q, want only the desktop turned on", got)
	}
}

func TestDesktopVideo_relay(t *testing.T) {
	t.Parallel()
	e := newVideoEnv(t, "1.2.3")
	e.opts.DesktopRelay = relay.New(func(ctx context.Context, _ int) (net.PacketConn, error) {
		return (&net.ListenConfig{}).ListenPacket(ctx, "udp4", "127.0.0.1:0")
	})
	e.h = api.New(e.opts)
	e.turn(t, true)
	conn := dialVideo(t, e)
	m := hear(t, conn)
	if m.Relay == nil || !strings.HasPrefix(m.Relay.URL, "turn:127.0.0.1:") || m.Relay.Username == "" || m.Relay.Password == "" {
		t.Errorf("ready came with the relay %+v", m.Relay)
	}
}

func TestDesktopVideo_ends(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		end   func(t *testing.T, e *desktopEnv, conn *websocket.Conn)
		close string
		log   string
	}{
		{"turned off", func(t *testing.T, e *desktopEnv, _ *websocket.Conn) {
			t.Helper()
			e.turn(t, false)
		}, "An admin turned the desktop off", "an admin turned the desktop off"},
		{"the program stops", func(t *testing.T, _ *desktopEnv, conn *websocket.Conn) {
			t.Helper()
			say(t, conn, programCrash)
		}, "The machine stopped sending its desktop", "the device closed it"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newVideoEnv(t, "1.2.3")
			e.turn(t, true)
			conn := dialVideo(t, e)
			openVideo(t, conn)
			tt.end(t, e, conn)
			_, _, err := conn.Read(t.Context())
			if err == nil || !strings.Contains(err.Error(), tt.close) {
				t.Errorf("the WebSocket ended with %v, want %q", err, tt.close)
			}
			waitFor(t, "the close in the activity log", func() bool {
				got := e.messages(t)
				return strings.HasSuffix(got[len(got)-1], ": "+tt.log)
			})
		})
	}
}

// Input doesn't come through the hub, so the program says there is some.
func TestDesktopVideo_idle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newVideoEnv(t, "1.2.3")
		e.turn(t, true)
		conn := dialVideo(t, e)
		openVideo(t, conn)
		ended := make(chan error, 1)
		go func() {
			for {
				if _, _, err := conn.Read(t.Context()); err != nil {
					ended <- err
					return
				}
			}
		}()
		for range 3 {
			time.Sleep(10 * time.Minute)
			say(t, conn, someoneInput)
		}
		if err := <-ended; !strings.Contains(err.Error(), "No one used the desktop for 15 minutes") {
			t.Errorf("the WebSocket ended with %v", err)
		}
		synctest.Wait()
		got := e.messages(t)
		if len(got) != 3 || got[2] != alice+": Closed the desktop of laptop after 45 minutes: no one used it for 15 minutes" {
			t.Errorf("activity = %q", got)
		}
	})
}
