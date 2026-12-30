package desktop_test

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/manasseh-fikadu/bield/internal/desktop"
	"github.com/manasseh-fikadu/bield/internal/screen/wire"
	"github.com/manasseh-fikadu/bield/internal/ssh"
)

var testVideo = desktop.VideoRelease{Version: "1.2.3", Assets: []desktop.VideoAsset{
	{Arch: "amd64", URL: "https://example.com/amd64.tar.gz", SHA256: strings.Repeat("a", 64)},
}}

func videoManager(r desktop.Remote) *desktop.Manager {
	m := desktop.NewManager(r, nil)
	m.UseVideo(testVideo)
	return m
}

func TestPinnedVideo(t *testing.T) {
	t.Parallel()
	r := desktop.PinnedVideo()
	if r.Version != "" && len(r.Assets) != 2 {
		t.Errorf("release.json pins %s with %d builds, want amd64 and arm64", r.Version, len(r.Assets))
	}
}

func TestReadVideoRelease(t *testing.T) {
	t.Parallel()
	sum := strings.Repeat("a", 64)
	tests := []struct {
		name, body, version, err string
	}{
		{"a release", `{"version":"1.2.3","assets":[{"arch":"amd64","url":"file:///x","sha256":"` + sum + `"}]}`, "1.2.3", ""},
		{"none", `{"version":"","assets":[]}`, "", ""},
		{"a version that's a path", `{"version":"../../x"}`, "", "isn't a version"},
		{"no hash", `{"version":"1.2.3","assets":[{"arch":"amd64","url":"file:///x"}]}`, "", "no SHA-256"},
		{"not JSON", `version`, "", "invalid character"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "release.json")
			if err := os.WriteFile(path, []byte(tt.body), 0o600); err != nil {
				t.Fatal(err)
			}
			r, err := desktop.ReadVideoRelease(path)
			if tt.err != "" {
				if err == nil || !strings.Contains(err.Error(), tt.err) {
					t.Errorf("error = %v, want %q", err, tt.err)
				}
				return
			}
			if err != nil || r.Version != tt.version {
				t.Errorf("read %+v, %v", r, err)
			}
		})
	}
}

func TestManager_Video(t *testing.T) {
	t.Parallel()
	ready := desktop.Status{System: "Linux", Machine: "x86_64", User: "alice", Owner: "alice", Type: "x11", X11VNC: true}
	with := func(change func(*desktop.Status)) desktop.Status {
		st := ready
		change(&st)
		return st
	}
	tests := []struct {
		name string
		st   desktop.Status
		want desktop.VideoState
	}{
		{"not installed", ready, desktop.VideoNotInstalled},
		{"installed", with(func(s *desktop.Status) { s.Video = "1.2.3" }), desktop.VideoReady},
		{"another version", with(func(s *desktop.Status) { s.Video = "1.2.2" }), desktop.VideoOutdated},
		{"a virtual desktop", with(func(s *desktop.Status) { s.Type, s.Owner, s.Virtual.Display = "", "", ":10" }), desktop.VideoNotInstalled},
		{"no desktop", with(func(s *desktop.Status) { s.X11VNC = false }), desktop.VideoUnavailable},
		{"Wayland", with(func(s *desktop.Status) { s.Type = "wayland" }), desktop.VideoUnavailable},
		{"a Mac", desktop.Status{System: "Darwin", Machine: "arm64", ScreenSharing: true}, desktop.VideoUnavailable},
		{"no build for it", with(func(s *desktop.Status) { s.Machine = "riscv64" }), desktop.VideoUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := videoManager(nil).Video(tt.st); got != tt.want {
				t.Errorf("Video() = %q, want %q", got, tt.want)
			}
		})
	}
	none := desktop.NewManager(nil, nil)
	none.UseVideo(desktop.VideoRelease{})
	if got := none.Video(ready); got != desktop.VideoUnavailable {
		t.Errorf("Video() = %q with no release, want none", got)
	}
}

func TestInstallVideo(t *testing.T) {
	t.Parallel()
	st := desktop.Status{System: "Linux", Machine: "x86_64", User: "alice", Owner: "alice", Type: "x11", X11VNC: true}
	var args []string
	code := 0
	m := videoManager(&fakeRemote{exec: func(_ string, a []string) ssh.Result {
		args = a
		return ssh.Result{Code: code, Stdout: []byte("what it said\n")}
	}})
	out, err := m.InstallVideo(t.Context(), "laptop", st)
	if err != nil || out != "what it said" || strings.Join(args, " ") != "1.2.3 https://example.com/amd64.tar.gz "+strings.Repeat("a", 64) {
		t.Errorf("InstallVideo ran with %q and said %q, %v", args, out, err)
	}
	code = 1
	if _, err := m.InstallVideo(t.Context(), "laptop", st); err == nil || err.Error() != "what it said" {
		t.Errorf("a failed install: %v", err)
	}
	st.Video = "1.2.3"
	if _, err := m.InstallVideo(t.Context(), "laptop", st); !errors.Is(err, desktop.ErrInstalled) {
		t.Errorf("installing it again: %v", err)
	}
	st.Type = "wayland"
	if _, ok := errors.AsType[*desktop.UnavailableError](func() error { _, err := m.InstallVideo(t.Context(), "laptop", st); return err }()); !ok {
		t.Error("it installs on Wayland")
	}
}

func TestOpenVideo(t *testing.T) {
	t.Parallel()
	proc := newFakeProcess()
	r := &fakeRemote{proc: proc}
	go func() {
		_, _ = io.WriteString(proc.say, "started=1\nvirtual=:10\n"+`{"type":"ready","width":1280,"height":800}`+"\n"+
			"noise\n"+`{"type":"answer","sdp":"v=0"}`+"\n")
		_ = proc.say.Close()
	}()
	s, err := videoManager(r).OpenVideo(t.Context(), "vps", desktop.Size{Width: 1280, Height: 800})
	if err != nil {
		t.Fatal(err)
	}
	if display, started := s.Virtual(); display != ":10" || !started || s.Ready.Width != 1280 {
		t.Errorf("Virtual() = %q, %v and ready is %+v", display, started, s.Ready)
	}
	if got := strings.Join(r.args, " "); got != "1.2.3 1280 800" {
		t.Errorf("the script's arguments = %q", got)
	}
	if err := s.Send(wire.Message{Type: wire.MessageOffer, SDP: "a\nb"}); err != nil {
		t.Fatal(err)
	}
	if got := <-proc.input; got != `{"type":"offer","sdp":"a\nb"}`+"\n" {
		t.Errorf("the hub told the program %q", got)
	}
	if m, err := s.Receive(); err != nil || m.Type != wire.MessageAnswer {
		t.Errorf("Receive() = %+v, %v", m, err)
	}
	if _, err := s.Receive(); !errors.Is(err, io.EOF) {
		t.Errorf("Receive() at the end = %v", err)
	}
	_ = s.Close()
	select {
	case <-proc.closed:
	default:
		t.Error("closing the session left the program running")
	}
}

func TestOpenVideo_errors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, say, stderr string
		code              int
		ok                bool
		want              string
	}{
		{"not installed", "", "", 30, true, "until bield-desktop is installed"},
		{"Wayland", "", "", 3, true, "Wayland"},
		{"another user's desktop", "owner=bob\n", "", 6, true, "belongs to bob"},
		{"the program fails", "", "connect to the X display :0: no\n", 1, true, "stopped as it started: connect to the X display :0: no"},
		{"the connection drops", "", "", 0, false, "dropped while bield-desktop started"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			proc := newFakeProcess()
			proc.code, proc.ok, proc.stderr = tt.code, tt.ok, tt.stderr
			go func() {
				_, _ = io.WriteString(proc.say, tt.say)
				_ = proc.say.Close()
			}()
			_, err := videoManager(&fakeRemote{proc: proc}).OpenVideo(t.Context(), "laptop", desktop.Size{})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want %q", err, tt.want)
			}
		})
	}
	m := desktop.NewManager(nil, nil)
	m.UseVideo(desktop.VideoRelease{})
	if _, err := m.OpenVideo(t.Context(), "laptop", desktop.Size{}); !errors.Is(err, desktop.ErrNoVideo) {
		t.Errorf("OpenVideo with no release = %v", err)
	}
}
