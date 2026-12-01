// Package desktop opens a Linux machine's screen in the browser: the X11
// desktop someone is logged in to, through x11vnc, which Bield starts over
// SSH for each session and stops when it ends. x11vnc listens only on a Unix
// socket in a folder that only the user Bield logs in as can open, and the
// hub reaches it by forwarding the socket over SSH, so nothing listens on the
// machine's network. The browser speaks RFB, the VNC protocol, to it, with
// noVNC.
package desktop

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"strconv"
	"strings"

	"github.com/manasseh-fikadu/bield/internal/ssh"
)

// Process is a script running on a machine: read its output and write its
// input. *ssh.Process is one.
type Process interface {
	io.ReadWriter
	// Wait waits for it to end, and returns its exit status, if it said one.
	Wait() (code int, ok bool)
	// Stderr returns what it wrote to stderr so far.
	Stderr() []byte
	Close() error
}

// Remote runs scripts on machines and opens their Unix sockets, over SSH.
// SSH makes one of an *ssh.Manager.
type Remote interface {
	Exec(ctx context.Context, deviceID, script string, args ...string) (ssh.Result, error)
	Start(ctx context.Context, deviceID, script string, args ...string) (Process, error)
	DialUnix(ctx context.Context, deviceID, path string) (net.Conn, error)
}

// SSH returns the Remote that m is.
func SSH(m *ssh.Manager) Remote { return sshRemote{m} }

type sshRemote struct{ *ssh.Manager }

func (r sshRemote) Start(ctx context.Context, deviceID, script string, args ...string) (Process, error) {
	p, err := r.Manager.Start(ctx, deviceID, script, args...)
	if err != nil {
		return nil, err
	}
	return p, nil
}

// Manager asks machines what they have for a desktop, installs x11vnc and
// opens desktops.
type Manager struct {
	remote Remote
	log    *slog.Logger
}

// NewManager returns a Manager that reaches machines through remote. A nil
// log discards what it says.
func NewManager(remote Remote, log *slog.Logger) *Manager {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Manager{remote: remote, log: log}
}

// State says whether a machine's desktop can open.
type State string

// The states of a machine's desktop.
const (
	// StateUnavailable means it can't, and Reason says why.
	StateUnavailable State = "unavailable"
	// StateNotInstalled means it can once x11vnc is installed.
	StateNotInstalled State = "not-installed"
	StateReady        State = "ready"
)

// Reasons a machine's desktop can't open, which an admin reads.
const (
	ReasonMac       = "Bield can't open a Mac's screen yet: Macs come next, through Screen Sharing"
	ReasonNotLinux  = "Bield opens the desktops of Linux machines only, for now"
	ReasonWayland   = "This desktop runs on Wayland, and classic VNC servers can't capture a Wayland screen. Log in to an X11 (Xorg) session on the machine to open it from Bield"
	ReasonNoDesktop = "No one is logged in to a desktop on this machine. Bield opens the screen of a desktop someone is logged in to, and doesn't make one for a server yet"
	ReasonNoManager = "x11vnc isn't installed on this machine, and Bield doesn't know its package manager. Install x11vnc with it, then check again"
)

// otherUser says why Bield can't open a desktop that owner is logged in to,
// when it logs in as user.
func otherUser(owner, user string) string {
	return "The desktop on this machine belongs to " + owner + ", and Bield logs in as " + user +
		"; x11vnc can only open its own user's screen. Set up SSH access as " + owner + " to open it"
}

// State says whether the desktop of a machine with status st can open, and
// if it can't, why.
func (st Status) State() (State, string) {
	switch {
	case st.System == "Darwin":
		return StateUnavailable, ReasonMac
	case st.System != "Linux":
		return StateUnavailable, ReasonNotLinux
	case st.Type == "wayland" || st.Type == "mir":
		return StateUnavailable, ReasonWayland
	case st.Type == "":
		return StateUnavailable, ReasonNoDesktop
	case st.Owner != st.User && !st.Root:
		return StateUnavailable, otherUser(st.Owner, st.User)
	case st.X11VNC:
		return StateReady, ""
	case InstallCommand(st.PackageManager) == nil:
		return StateUnavailable, ReasonNoManager
	}
	return StateNotInstalled, ""
}

// CanInstall says whether Bield can install x11vnc itself: it logs in as
// root, or sudo lets it in without a password.
func (st Status) CanInstall() bool { return st.Root || st.Sudo }

// InstallCommand returns the command that installs x11vnc with a package
// manager, as statusScript names it, or nil for one Bield doesn't know.
func InstallCommand(pm string) []string {
	switch pm {
	case "apt-get":
		return []string{"env", "DEBIAN_FRONTEND=noninteractive", "apt-get", "install", "-y", "x11vnc"}
	case "dnf":
		return []string{"dnf", "install", "-y", "x11vnc"}
	case "pacman":
		return []string{"pacman", "-S", "--noconfirm", "x11vnc"}
	case "zypper":
		return []string{"zypper", "--non-interactive", "install", "x11vnc"}
	case "apk":
		return []string{"apk", "add", "x11vnc"}
	}
	return nil
}

// Command returns the install command of st's package manager as an admin
// would type it, with sudo unless Bield logs in as root, or "".
func (st Status) Command() string {
	cmd := InstallCommand(st.PackageManager)
	if cmd == nil {
		return ""
	}
	if !st.Root {
		cmd = append([]string{"sudo"}, cmd...)
	}
	return strings.Join(cmd, " ")
}

// Status asks a machine what it has for a desktop.
func (m *Manager) Status(ctx context.Context, deviceID string) (Status, error) {
	res, err := m.remote.Exec(ctx, deviceID, statusScript)
	if err != nil {
		return Status{}, err
	}
	if res.Code != 0 {
		return Status{}, scriptError(res.Code, res.Stdout, res.Stderr)
	}
	return parseStatus(res.Stdout), nil
}

// Errors from Install.
var (
	ErrInstalled   = errors.New("x11vnc is installed on this machine already")
	ErrNoInstaller = errors.New("can't install x11vnc on this machine: Bield needs sudo without a password there, or to log in as root")
)

// Install installs x11vnc on a machine with status st, with sudo -n unless
// Bield logs in as root, and returns what the package manager said. A
// package manager that fails is a *ScriptError, with its output.
func (m *Manager) Install(ctx context.Context, deviceID string, st Status) (string, error) {
	cmd := InstallCommand(st.PackageManager)
	switch {
	case st.X11VNC:
		return "", ErrInstalled
	case cmd == nil:
		return "", errors.New(ReasonNoManager)
	case !st.CanInstall():
		return "", ErrNoInstaller
	}
	res, err := m.remote.Exec(ctx, deviceID, installScript, cmd...)
	if err != nil {
		return "", err
	}
	out := trimOutput(string(res.Stdout))
	if res.Code != 0 {
		return out, &ScriptError{Code: res.Code, Output: out}
	}
	return out, nil
}

// An UnavailableError says why a desktop can't open, for an admin.
type UnavailableError struct{ Reason string }

func (e *UnavailableError) Error() string { return e.Reason }

// ErrNotInstalled is why a desktop can't open on a machine without x11vnc.
var ErrNotInstalled = &UnavailableError{Reason: "x11vnc isn't installed on this machine: install it from the device's page"}

// A ScriptError is a script on the machine that failed, with what it said.
type ScriptError struct {
	Code   int
	Output string
}

func (e *ScriptError) Error() string {
	if e.Output == "" {
		return "the script on the machine failed with status " + strconv.Itoa(e.Code)
	}
	return e.Output
}

func scriptError(code int, stdout, stderr []byte) error {
	return &ScriptError{Code: code, Output: trimOutput(string(stdout) + string(stderr))}
}

// Session is a desktop open on a machine: the RFB stream from x11vnc, after
// the version it said first, which is Banner.
type Session struct {
	net.Conn
	Banner [12]byte
	proc   Process
}

// Close closes the stream and stops x11vnc.
func (s *Session) Close() error {
	return errors.Join(s.Conn.Close(), s.proc.Close())
}

// Size is a width and height in pixels.
type Size struct {
	Width, Height int
}

// MaxSide is the largest width or height Open takes as a Size.
const MaxSide = 16384

// Open starts x11vnc on a machine's desktop, connects to it, and reads the
// version it says first. ctx bounds all of that; once Open returns, the
// session lasts until it's closed. Why the desktop can't open is an
// *UnavailableError, or a *ScriptError if x11vnc failed.
//
// If fit has a width and a height, x11vnc scales the screen down to fit in
// them, keeping its shape, so a slow link carries fewer pixels. With a zero
// Size, or if the machine can't say how big its screen is, it sends the
// screen at its own size.
func (m *Manager) Open(ctx context.Context, deviceID string, fit Size) (*Session, error) {
	var args []string
	if fit.Width > 0 && fit.Height > 0 && fit.Width <= MaxSide && fit.Height <= MaxSide {
		args = []string{strconv.Itoa(fit.Width), strconv.Itoa(fit.Height)}
	}
	proc, err := m.remote.Start(ctx, deviceID, startScript, args...)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = proc.Close()
		}
	}()
	// Reads that can't see ctx end when what they read from closes.
	var (
		path  string
		lines []string
	)
	err = within(ctx, proc, func() error {
		// Output that ends before a socket= line is the script stopping,
		// which Wait says more of below.
		r := bufio.NewReader(io.LimitReader(proc, 64<<10))
		for path == "" {
			line, readErr := r.ReadString('\n')
			line = strings.TrimRight(line, "\r\n")
			if p, found := strings.CutPrefix(line, "socket="); found {
				path = p
			} else if line != "" {
				lines = append(lines, line)
			}
			if readErr != nil {
				break
			}
		}
		return nil //nolint:nilerr // The script's exit status says why its output ended.
	})
	if err != nil {
		return nil, err
	}
	if path == "" {
		code, said := proc.Wait()
		return nil, startError(code, said, lines, proc.Stderr())
	}
	conn, err := m.remote.DialUnix(ctx, deviceID, path)
	if err != nil {
		return nil, err
	}
	s := &Session{Conn: conn, proc: proc}
	err = within(ctx, conn, func() error {
		if _, err := io.ReadFull(conn, s.Banner[:]); err != nil {
			return errors.New("x11vnc closed the connection before it said hello")
		}
		return nil
	})
	if err == nil && !isBanner(s.Banner[:]) {
		err = errors.New("x11vnc didn't answer as a VNC server does")
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	// The script removes the socket once it reads this, so no one else can
	// connect to x11vnc.
	if _, err := io.WriteString(proc, "connected\n"); err != nil {
		_ = conn.Close()
		return nil, err
	}
	ok = true
	return s, nil
}

// within runs read, and closes c if ctx ends first, which makes read
// return.
func within(ctx context.Context, c io.Closer, read func() error) error {
	done := make(chan error, 1)
	go func() { done <- read() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		_ = c.Close()
		<-done //nolint:errcheck // Closing c made read fail; ctx is why.
		return ctx.Err()
	}
}

// startError says why startScript stopped with code before x11vnc listened,
// after it said lines.
func startError(code int, said bool, lines []string, stderr []byte) error {
	if !said {
		return errors.New("the connection to the machine dropped while x11vnc started")
	}
	switch code {
	case exitWayland:
		return &UnavailableError{Reason: ReasonWayland}
	case exitNoX11VNC:
		return ErrNotInstalled
	case exitNoDesktop:
		return &UnavailableError{Reason: ReasonNoDesktop}
	case exitOtherUser:
		owner := "another user"
		for _, l := range lines {
			if o, ok := strings.CutPrefix(l, "owner="); ok && o != "" {
				owner = o
			}
		}
		return &UnavailableError{Reason: "The desktop on this machine belongs to " + owner + ", and x11vnc can only open its own user's screen"}
	case exitX11VNC:
		msg := "x11vnc stopped as it started"
		if out := trimOutput(string(stderr)); out != "" {
			msg += ": " + out
		}
		return &ScriptError{Code: code, Output: msg}
	case exitTimeout:
		return &ScriptError{Code: code, Output: "x11vnc didn't start in 30 seconds"}
	}
	return scriptError(code, []byte(strings.Join(lines, "\n")), stderr)
}

// isBanner reports whether b is an RFB ProtocolVersion: RFB xxx.yyy\n.
func isBanner(b []byte) bool {
	if len(b) != 12 || string(b[:4]) != "RFB " || b[7] != '.' || b[11] != '\n' {
		return false
	}
	for _, i := range []int{4, 5, 6, 8, 9, 10} {
		if b[i] < '0' || b[i] > '9' {
			return false
		}
	}
	return true
}

// maxOutput is how much of a script's output an error keeps.
const maxOutput = 8 << 10

// trimOutput returns the end of s, without trailing space.
func trimOutput(s string) string {
	s = strings.TrimRight(s, "\n ")
	if len(s) > maxOutput {
		s = "…" + strings.ToValidUTF8(s[len(s)-maxOutput:], "")
	}
	return s
}
