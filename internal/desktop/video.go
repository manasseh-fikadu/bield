package desktop

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/manasseh-fikadu/bield/internal/screen/wire"
)

// A desktop on X11 can come as video, which is faster than VNC, most of all
// when much of the screen changes and when the machine is far away. That
// takes bield-desktop on the machine (cmd/bield-desktop), which Bield
// installs when an admin asks and starts over SSH for each session. The
// video goes from it to the browser over WebRTC, and not through here, unless
// they need the hub's relay (see package relay).

// videoJSON is the bield-desktop release Bield installs, which `make
// desktop-pin` writes from GitHub's.
//
//go:embed release.json
var videoJSON []byte

// VideoRelease is a version of bield-desktop and its builds. With no version,
// there's none to install, and desktops come through VNC.
type VideoRelease struct {
	Version string       `json:"version"`
	Assets  []VideoAsset `json:"assets"`
}

// VideoAsset is the build for Linux on one kind of processor: a tarball, the
// SHA-256 of which the machine checks before it unpacks it.
type VideoAsset struct {
	Arch string `json:"arch"`
	URL  string `json:"url"`
	// SHA256 is the tarball's SHA-256, in hex.
	SHA256 string `json:"sha256"`
	// Size is the tarball's size in bytes.
	Size int64 `json:"size"`
}

// PinnedVideo returns the release Bield installs.
var PinnedVideo = sync.OnceValue(func() VideoRelease {
	r, err := parseVideoRelease(videoJSON)
	if err != nil {
		panic(fmt.Sprintf("desktop: read release.json: %v", err))
	}
	return r
})

// ReadVideoRelease reads a release from a file like release.json, to install
// bield-desktop from somewhere other than Bield's own releases.
func ReadVideoRelease(path string) (VideoRelease, error) {
	b, err := os.ReadFile(path) //nolint:gosec // G304: a path from the hub's own settings.
	if err != nil {
		return VideoRelease{}, err
	}
	r, err := parseVideoRelease(b)
	if err != nil {
		return VideoRelease{}, fmt.Errorf("read %s: %w", path, err)
	}
	return r, nil
}

// The version names a folder on the machine.
var (
	videoVersion = regexp.MustCompile(`^[0-9]+(\.[0-9]+)*(-[0-9A-Za-z.]+)?$`)
	hexSHA256    = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func parseVideoRelease(b []byte) (VideoRelease, error) {
	var r VideoRelease
	if err := json.Unmarshal(b, &r); err != nil {
		return r, err
	}
	if r.Version == "" {
		return VideoRelease{}, nil
	}
	if !videoVersion.MatchString(r.Version) {
		return r, fmt.Errorf("%q isn't a version", r.Version)
	}
	for _, a := range r.Assets {
		if !hexSHA256.MatchString(a.SHA256) {
			return r, fmt.Errorf("the build for %s has no SHA-256", a.Arch)
		}
	}
	return r, nil
}

// asset returns the build for a machine with status st, if there's one.
func (r VideoRelease) asset(st Status) (VideoAsset, bool) {
	arch := ""
	switch st.Machine {
	case "x86_64", "amd64":
		arch = "amd64"
	case "aarch64", "arm64":
		arch = "arm64"
	}
	i := slices.IndexFunc(r.Assets, func(a VideoAsset) bool { return a.Arch == arch })
	if r.Version == "" || i < 0 {
		return VideoAsset{}, false
	}
	return r.Assets[i], true
}

// VideoState says whether a machine's desktop can come as video.
type VideoState string

// The states of a desktop's video.
const (
	// VideoUnavailable means it can't: it isn't X11, or there's no build of
	// bield-desktop for the machine.
	VideoUnavailable VideoState = ""
	// VideoNotInstalled means it can once bield-desktop is installed, and
	// VideoOutdated once it's updated to the version this Bield speaks to.
	VideoNotInstalled VideoState = "not-installed"
	VideoOutdated     VideoState = "outdated"
	VideoReady        VideoState = "ready"
)

// UseVideo sets the release of bield-desktop to install, in place of the
// pinned one. Call it before anything else.
func (m *Manager) UseVideo(r VideoRelease) { m.video = r }

// VideoRelease returns the release the manager installs.
func (m *Manager) VideoRelease() VideoRelease { return m.video }

// Video says whether the desktop of a machine with status st can come as
// video.
func (m *Manager) Video(st Status) VideoState {
	if _, ok := m.video.asset(st); !ok || st.System != "Linux" || st.IsWayland() {
		return VideoUnavailable
	}
	if state, _ := st.State(); state != StateReady {
		return VideoUnavailable
	}
	switch st.Video {
	case "":
		return VideoNotInstalled
	case m.video.Version:
		return VideoReady
	}
	return VideoOutdated
}

// videoFolder is where bield-desktop is on a machine, in a folder for its
// version, so one that runs isn't written over.
const videoFolder = `videos="$HOME/.local/share/bield/desktop"
`

// installVideoScript downloads a build of bield-desktop, checks its SHA-256
// and that it runs, and removes other versions. $1 is the version, $2 the
// tarball's URL and $3 its SHA-256.
const installVideoScript = `exec 2>&1
if [ -z "${HOME:-}" ]; then echo "HOME isn't set for the user Bield logs in as."; exit 1; fi
` + videoFolder + `version=$1 url=$2 sum=$3
umask 077
mkdir -p "$videos" || exit 1
tmp=$(mktemp -d "$videos/.install.XXXXXX") || exit 1
trap 'rm -rf "$tmp"' EXIT
trap 'exit 1' HUP INT TERM
echo "Downloading $url"
if command -v curl >/dev/null 2>&1; then
	curl -fsSL --retry 2 -o "$tmp/d.tar.gz" "$url" || { echo "This machine couldn't download bield-desktop."; exit 1; }
elif command -v wget >/dev/null 2>&1; then
	wget -q -O "$tmp/d.tar.gz" "$url" || { echo "This machine couldn't download bield-desktop."; exit 1; }
else
	echo "Neither curl nor wget is installed on this machine, so it can't download bield-desktop."
	exit 1
fi
if command -v sha256sum >/dev/null 2>&1; then
	got=$(sha256sum "$tmp/d.tar.gz" | awk '{ print $1 }')
elif command -v shasum >/dev/null 2>&1; then
	got=$(shasum -a 256 "$tmp/d.tar.gz" | awk '{ print $1 }')
else
	echo "Neither sha256sum nor shasum is installed on this machine, so Bield can't check the download."
	exit 1
fi
if [ "$got" != "$sum" ]; then
	echo "The download's SHA-256 is $got, not $sum as Bield expects, so Bield didn't install it."
	exit 1
fi
mkdir "$tmp/new" && tar -xzf "$tmp/d.tar.gz" -C "$tmp/new" || { echo "Couldn't unpack the download."; exit 1; }
if ! out=$("$tmp/new/bield-desktop" -version 2>&1); then
	echo "bield-desktop doesn't run on this machine:"
	echo "$out" | tail -n 20
	exit 1
fi
rm -rf "${videos:?}/$version"
mv "$tmp/new" "$videos/$version" || exit 1
for old in "$videos"/[0-9]*; do
	[ "${old##*/}" = "$version" ] || rm -rf "$old"
done
echo "Installed bield-desktop $version"
`

// removeVideoScript deletes bield-desktop. One that runs goes on until its
// session ends.
const removeVideoScript = videoFolder + `rm -rf "$videos"
rmdir "$HOME/.local/share/bield" 2>/dev/null
exit 0
`

// startVideoScript runs bield-desktop on the desktop startScript would open,
// in its own place, so the program's input and output are the hub's. $1 is
// its version, and the next two how big to make a virtual desktop it starts,
// which it says the display of as startScript does.
const startVideoScript = prelude + startVirtual + findXauthority + videoFolder + `bin="$videos/$1/bield-desktop"
shift
[ "$(uname -s)" = Linux ] || exit 5
[ -x "$bin" ] || exit 30
find_desktop
case $stype in
wayland | mir) exit 3 ;;
'')
	said=$(start_virtual "$@") || exit $?
	echo "$said" | grep -v '^socket='
	read_virtual || exit 13
	XAUTHORITY=$vrun/xauthority
	export XAUTHORITY
	exec "$bin" -display "$vdisplay" -virtual
	;;
esac
if [ "$sowner" != "$me" ] && [ "$uid" != 0 ]; then
	echo "owner=$sowner"
	exit 6
fi
find_xauthority
[ -n "$d" ] || exit 5
if [ -n "$xa" ]; then
	XAUTHORITY=$xa
	export XAUTHORITY
fi
exec "$bin" -display "$d"
`

// exitNoVideo is startVideoScript's exit code without bield-desktop in the
// version it's asked for.
const exitNoVideo = 30

// ErrNoVideo is why a desktop can't come as video.
var ErrNoVideo = &UnavailableError{Reason: "This machine's desktop doesn't come as video until bield-desktop is installed there"}

// InstallVideo installs bield-desktop on a machine with status st, or updates
// it, and returns what the script said, which is also in a *ScriptError if it
// failed. It needs no root: it goes in the home of the user Bield logs in as.
func (m *Manager) InstallVideo(ctx context.Context, deviceID string, st Status) (string, error) {
	switch m.Video(st) {
	case VideoUnavailable:
		return "", &UnavailableError{Reason: "This machine's desktop can't come as video"}
	case VideoReady:
		return "", ErrInstalled
	case VideoNotInstalled, VideoOutdated:
	}
	a, _ := m.video.asset(st)
	res, err := m.remote.Exec(ctx, deviceID, installVideoScript, m.video.Version, a.URL, a.SHA256)
	if err != nil {
		return "", err
	}
	out := trimOutput(string(res.Stdout))
	if res.Code != 0 {
		return out, &ScriptError{Code: res.Code, Output: out}
	}
	return out, nil
}

// RemoveVideo removes bield-desktop from a machine.
func (m *Manager) RemoveVideo(ctx context.Context, deviceID string) error {
	res, err := m.remote.Exec(ctx, deviceID, removeVideoScript)
	if err != nil {
		return err
	}
	if res.Code != 0 {
		return scriptError(res.Code, res.Stdout, res.Stderr)
	}
	return nil
}

// VideoSession is bield-desktop running on a machine for one browser. Close
// stops it.
type VideoSession struct {
	// Ready is the program's first message, for the browser.
	Ready wire.Message

	proc    Process
	lines   *bufio.Scanner
	display string
	started bool
}

// OpenVideo starts bield-desktop on a machine's desktop, or on the virtual
// one, which it starts as big as fit if it doesn't run. ctx bounds the start.
// Why it can't is an *UnavailableError or a *ScriptError.
func (m *Manager) OpenVideo(ctx context.Context, deviceID string, fit Size) (*VideoSession, error) {
	if m.video.Version == "" {
		return nil, ErrNoVideo
	}
	args := []string{m.video.Version}
	if fit.Width > 0 && fit.Height > 0 && fit.Width <= MaxSide && fit.Height <= MaxSide {
		args = append(args, strconv.Itoa(fit.Width), strconv.Itoa(fit.Height))
	}
	proc, err := m.remote.Start(ctx, deviceID, startVideoScript, args...)
	if err != nil {
		return nil, err
	}
	s := &VideoSession{proc: proc, lines: bufio.NewScanner(proc)}
	s.lines.Buffer(nil, maxVideoLine)
	var said []string
	err = within(ctx, proc, func() error {
		for s.lines.Scan() {
			line := s.lines.Text()
			key, val, _ := strings.Cut(line, "=")
			var msg wire.Message
			switch {
			case strings.HasPrefix(line, "{") && json.Unmarshal([]byte(line), &msg) == nil:
				if msg.Type == wire.MessageReady {
					s.Ready = msg
					return nil
				}
			case key == "virtual":
				s.display = val
			case line == "started=1":
				s.started = true
			case line != "":
				said = append(said, line)
			}
		}
		code, ok := proc.Wait()
		return videoStartError(code, ok, said, proc.Stderr())
	})
	if err != nil {
		_ = proc.Close()
		return nil, err
	}
	return s, nil
}

func videoStartError(code int, said bool, lines []string, stderr []byte) error {
	switch {
	case !said:
		return errors.New("the connection to the machine dropped while bield-desktop started")
	case code == exitNoVideo:
		return ErrNoVideo
	case code == exitWayland:
		return &UnavailableError{Reason: "This machine's desktop runs on Wayland, which doesn't come as video"}
	case code == 0, code == 1:
		msg := "bield-desktop stopped as it started"
		if out := trimOutput(string(stderr)); out != "" {
			msg += ": " + out
		}
		return &ScriptError{Code: code, Output: msg}
	}
	return startError(code, said, lines, stderr)
}

// maxVideoLine is the longest message the program and the browser may send:
// an offer or an answer is a few KB.
const maxVideoLine = 64 << 10

// Virtual returns the X display of the virtual desktop the session is on,
// and whether OpenVideo started it, or "" for one someone is logged in to.
func (s *VideoSession) Virtual() (display string, started bool) { return s.display, s.started }

// Receive returns the program's next message, or io.EOF once it ended.
func (s *VideoSession) Receive() (wire.Message, error) {
	for s.lines.Scan() {
		var m wire.Message
		if json.Unmarshal(s.lines.Bytes(), &m) == nil && m.Type != "" {
			return m, nil
		}
	}
	if err := s.lines.Err(); err != nil {
		return wire.Message{}, err
	}
	return wire.Message{}, io.EOF
}

// Send gives the program one of the browser's messages.
func (s *VideoSession) Send(m wire.Message) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = s.proc.Write(append(b, '\n'))
	return err
}

// Close stops the program. A virtual desktop goes on running.
func (s *VideoSession) Close() error { return s.proc.Close() }
