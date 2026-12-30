// Package desktop opens a machine's screen in the browser.
//
// On Linux, it's the X11 desktop someone is logged in to, through x11vnc,
// which Bield starts over SSH for each session and stops when it ends.
// x11vnc listens only on a Unix socket in a folder that only the user Bield
// logs in as can open, and the hub reaches it by forwarding the socket over
// SSH, so nothing listens on the machine's network.
//
// On a Linux machine no one is logged in to a desktop on, such as a server,
// it's a virtual desktop that Bield installs and starts (see Virtual).
//
// On Wayland, which x11vnc can't capture, it's wayvnc for wlroots
// compositors, the same way, and RDP for GNOME and KDE, through their own
// RDP servers, which the browser speaks with IronRDP (see StartRDP).
//
// On a Mac, it's Screen Sharing, which the Mac's own admin turns on and
// which listens on port 5900. The hub reaches it by forwarding the port over
// SSH from the Mac itself, and it signs in with a Mac account's name and
// password, which the browser sends encrypted for the Mac (see Session.Greet).
//
// On a Windows machine that can't host Remote Desktop, it's a VNC server,
// such as TightVNC, that takes connections only from the machine itself.
// The hub checks that it listens only there (see CheckVNCExposed), reaches
// it the same way, and signs in to it with a VNC password (see OpenVNC).
//
// The browser speaks RFB, the VNC protocol, with noVNC, to all but those.
//
// With bield-desktop on a Linux machine, its X11 or virtual desktop comes as
// video instead (see OpenVideo), and through VNC when that doesn't work.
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

// Remote runs scripts on machines, sh ones and PowerShell ones on Windows,
// and opens their Unix sockets and ports, over SSH. SSH makes one of an
// *ssh.Manager.
type Remote interface {
	Exec(ctx context.Context, deviceID, script string, args ...string) (ssh.Result, error)
	Start(ctx context.Context, deviceID, script string, args ...string) (Process, error)
	DialUnix(ctx context.Context, deviceID, path string) (net.Conn, error)
	DialTCP(ctx context.Context, deviceID, addr string) (net.Conn, error)
	ExecPowerShell(ctx context.Context, deviceID, script string, args ...string) (ssh.Result, error)
}

// ScreenSharingAddr is where a Mac's Screen Sharing listens, as the Mac
// itself reaches it.
const ScreenSharingAddr = "127.0.0.1:5900"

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
	video  VideoRelease
}

// NewManager returns a Manager that reaches machines through remote. A nil
// log discards what it says.
func NewManager(remote Remote, log *slog.Logger) *Manager {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Manager{remote: remote, log: log, video: PinnedVideo()}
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
	ReasonScreenSharing = "Screen Sharing is off on this Mac. Turn it on in System Settings, under General, then Sharing, and check again"
	ReasonNoARD         = "This Mac's Screen Sharing doesn't offer to sign in with a Mac account's name and password, which is how Bield signs in to it"
	ReasonNoForward     = "Bield couldn't reach Screen Sharing on this Mac: its SSH server didn't forward port 5900. " +
		"Check that Screen Sharing is on, and that sshd_config doesn't turn off AllowTcpForwarding"
	ReasonNotLinux  = "Bield opens the desktops of Linux machines and Macs only, for now"
	ReasonNoDesktop = "No one is logged in to a desktop on this machine"
	ReasonNoManager = "x11vnc isn't installed on this machine, and Bield doesn't know its package manager. Install x11vnc with it, then check again"
	// ReasonNoVirtualManager is a machine with no desktop, whose package
	// manager Bield doesn't know, so it can't install a virtual desktop.
	ReasonNoVirtualManager = "No one is logged in to a desktop on this machine, and Bield doesn't know its package manager to install a virtual desktop. " +
		"Install TigerVNC's Xvnc, xauth, IceWM and xterm with it, then check again"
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
	case st.System == "Darwin" && !st.ScreenSharing:
		return StateUnavailable, ReasonScreenSharing
	case st.System == "Darwin":
		return StateReady, ""
	case st.System != "Linux":
		return StateUnavailable, ReasonNotLinux
	case st.IsWayland():
		return st.waylandState()
	case st.Type == "" && (st.Virtual.Running() || st.Virtual.Installed()):
		return StateReady, ""
	case st.Type == "" && st.VirtualPackages() == nil:
		return StateUnavailable, ReasonNoVirtualManager
	case st.Type == "":
		return StateNotInstalled, ""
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

// Command returns the command that installs what the desktop of a machine
// with status st needs, x11vnc, what a Wayland desktop needs or the virtual
// desktop's packages, as an admin would type it, with sudo unless Bield logs
// in as root, or "".
func (st Status) Command() string {
	cmd := st.installCommand()
	if cmd == nil {
		return ""
	}
	return asTyped(cmd, st.Root)
}

// installCommand returns the command that installs what the desktop needs,
// or nil if Bield doesn't know how.
func (st Status) installCommand() []string {
	switch {
	case st.IsVirtual():
		return virtualInstallCommand(st.PackageManager, st.VirtualPackages())
	case st.IsWayland():
		pkgs := st.waylandPackages()
		if len(pkgs) == 0 {
			return nil
		}
		return packageCommand(st.PackageManager, pkgs)
	}
	return InstallCommand(st.PackageManager)
}

// Installing names what Install installs on a machine with status st, such
// as x11vnc, for the activity log.
func (st Status) Installing() string {
	switch {
	case st.IsVirtual():
		return "a virtual desktop (" + strings.Join(st.VirtualPackages(), ", ") + ")"
	case st.IsWayland():
		return joinAnd(st.waylandPackages())
	}
	return "x11vnc"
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
	ErrInstalled   = errors.New("what the desktop needs is installed on this machine already")
	ErrNoInstaller = errors.New("can't install packages on this machine: Bield needs sudo without a password there, or to log in as root")
)

// Install installs what the desktop of a machine with status st needs,
// x11vnc or the virtual desktop's packages, with sudo -n unless Bield logs
// in as root, and returns what the package manager said. A package manager
// that fails is a *ScriptError, with its output.
func (m *Manager) Install(ctx context.Context, deviceID string, st Status) (string, error) {
	if st.IsVirtual() {
		return m.installVirtual(ctx, deviceID, st)
	}
	cmd := st.installCommand()
	switch {
	case st.IsWayland() && len(st.waylandPackages()) == 0, !st.IsWayland() && st.X11VNC:
		return "", ErrInstalled
	case cmd == nil && st.IsWayland():
		return "", &UnavailableError{Reason: ReasonNoWaylandManager + joinAnd(st.waylandPackages()) + " with it, then check again"}
	case cmd == nil:
		return "", &UnavailableError{Reason: ReasonNoManager}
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

// Session is a desktop open on a machine: the RFB stream from x11vnc, Xvnc
// or Screen Sharing, after the version it said first, which is Banner.
// Greet starts a client on it.
type Session struct {
	net.Conn
	Banner [12]byte
	proc   Process
	mac    bool
	// vnc says the hub signed in to a Windows machine's VNC server, which
	// OpenVNC opened, with no script on the machine.
	vnc bool
	// display is the virtual desktop's, and started says Open started it.
	display string
	started bool
	// rdp is how the browser signs in to an RDP desktop, which the stream
	// is the TCP connection to, before TLS.
	rdp *RDP
}

// RDP returns how the browser signs in to the session's desktop if it's an
// RDP one, or nil for VNC.
func (s *Session) RDP() *RDP { return s.rdp }

// Mac says the desktop is a Mac's Screen Sharing.
func (s *Session) Mac() bool { return s.mac }

// Virtual returns the X display of the virtual desktop the session is on,
// and whether Open started it, or "" for a desktop someone is logged in to.
func (s *Session) Virtual() (display string, started bool) { return s.display, s.started }

// Greet starts the RFB handshake between a client, from its first byte,
// and the desktop: it says Banner to the client. On a Mac it then carries
// the sign-in between them, and offers the client only Apple's own security
// type, which signs in with a Mac account's name and password. The client
// sends those encrypted with a key it agrees with the Mac, so the hub never
// sees them. Greet returns once the Mac has said whether it let the client
// in, with a *SignInError if it didn't, which the client was told. A Mac
// that doesn't offer that type is an *UnavailableError, and Greet tells the
// client why. On a Windows machine's VNC server, which the hub signed in
// to, it lets the client in without a password. ctx bounds it all, and
// closes both streams if it ends first.
func (s *Session) Greet(ctx context.Context, client io.ReadWriteCloser) error {
	if s.vnc {
		return within(ctx, client, func() error { return greetVNC(client) })
	}
	if !s.mac {
		_, err := client.Write(s.Banner[:])
		return err
	}
	return within(ctx, closers{client, s.Conn}, func() error {
		return relaySignIn(client, s.Conn, s.Banner)
	})
}

// A Watcher reads what the browser sends, and says when it's a person's
// input. Lost says it stopped watching, at a message it can't read.
type Watcher interface {
	io.Writer
	Lost() bool
}

// Watch returns a watcher of the client's stream after Greet, or StartRDP,
// which calls onInput for each key, pointer and clipboard message.
func (s *Session) Watch(onInput func()) Watcher {
	if s.rdp != nil {
		return NewRDPInputWatcher(onInput)
	}
	w := NewInputWatcher(onInput)
	if s.mac || s.vnc {
		// Greet carried the handshake up to the client's ClientInit.
		w.handshake = 1
	}
	return w
}

// closers closes each of its Closers.
type closers []io.Closer

func (cs closers) Close() error {
	var errs []error
	for _, c := range cs {
		errs = append(errs, c.Close())
	}
	return errors.Join(errs...)
}

// Close closes the stream, and stops x11vnc on Linux. A virtual desktop
// goes on running.
func (s *Session) Close() error {
	if s.proc == nil {
		return s.Conn.Close()
	}
	return errors.Join(s.Conn.Close(), s.proc.Close())
}

// Size is a width and height in pixels.
type Size struct {
	Width, Height int
}

// MaxSide is the largest width or height Open takes as a Size.
const MaxSide = 16384

// Open starts x11vnc on a machine's desktop, or finds a Mac's Screen
// Sharing on, or starts the virtual desktop if no one is logged in to one
// and it doesn't run, connects to it, and reads the version it says first. ctx
// bounds all of that; once Open returns, the session lasts until it's
// closed. Why the desktop can't open is an *UnavailableError, or a
// *ScriptError if x11vnc failed.
//
// If fit has a width and a height, x11vnc scales the screen down to fit in
// them, keeping its shape, so a slow link carries fewer pixels. With a zero
// Size, or if the machine can't say how big its screen is, it sends the
// screen at its own size. A Mac sends it at its own size. A virtual desktop
// Open starts is as big as fit, or 1280x800 without one, and the browser
// can ask it to change its size.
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
		path, display, rdpPort, rdpServer string
		mac, started                      bool
		rdp                               RDP
		lines                             []string
	)
	err = within(ctx, proc, func() error {
		// Output that ends before a socket= line is the script stopping,
		// which Wait says more of below.
		r := bufio.NewReader(io.LimitReader(proc, 64<<10))
		for path == "" && !mac && rdpPort == "" {
			line, readErr := r.ReadString('\n')
			line = strings.TrimRight(line, "\r\n")
			key, val, _ := strings.Cut(line, "=")
			switch {
			case key == "socket":
				path = val
			case line == "screensharing=1":
				mac = true
			case key == "virtual":
				display = val
			case line == "started=1":
				started = true
			case key == "rdp":
				rdpPort = val
			case key == "rdpserver":
				rdpServer = val
			case key == "rdpuser":
				rdp.Username = val
			case key == "rdppass":
				rdp.Password = val
			case line != "":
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
	if path == "" && !mac && rdpPort == "" {
		code, said := proc.Wait()
		return nil, startError(code, said, lines, proc.Stderr())
	}
	if rdpPort != "" {
		s, err := m.openRDP(ctx, deviceID, proc, rdpServer, rdpPort, rdp)
		if err != nil {
			return nil, err
		}
		ok = true
		return s, nil
	}
	server := "x11vnc"
	if display != "" {
		server = "Xvnc"
	}
	var conn net.Conn
	if mac {
		server = "Screen Sharing"
		conn, err = m.remote.DialTCP(ctx, deviceID, ScreenSharingAddr)
		if _, refused := errors.AsType[*ssh.SocketError](err); refused {
			err = &UnavailableError{Reason: ReasonNoForward}
		}
	} else {
		conn, err = m.remote.DialUnix(ctx, deviceID, path)
	}
	if err != nil {
		return nil, err
	}
	s := &Session{Conn: conn, proc: proc, mac: mac, display: display, started: started}
	err = within(ctx, conn, func() error {
		if _, err := io.ReadFull(conn, s.Banner[:]); err != nil {
			return errors.New(server + " closed the connection before it said hello")
		}
		return nil
	})
	if err == nil && !isBanner(s.Banner[:]) {
		err = errors.New(server + " didn't answer as a VNC server does")
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if !mac && display == "" {
		// The script removes the socket once it reads this, so no one else
		// can connect to x11vnc.
		if _, err := io.WriteString(proc, "connected\n"); err != nil {
			_ = conn.Close()
			return nil, err
		}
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
	if err := waylandStartError(code, stderr); err != nil {
		return err
	}
	switch code {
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
		return &UnavailableError{Reason: "The desktop on this machine belongs to " + owner + ", and Bield can only open the screen of the user it logs in as"}
	case exitX11VNC:
		msg := "x11vnc stopped as it started"
		if out := trimOutput(string(stderr)); out != "" {
			msg += ": " + out
		}
		return &ScriptError{Code: code, Output: msg}
	case exitTimeout:
		return &ScriptError{Code: code, Output: "x11vnc didn't start in 30 seconds"}
	case exitScreenSharing:
		return &UnavailableError{Reason: ReasonScreenSharing}
	case exitNoVirtual:
		return ErrNoVirtual
	case exitNoDisplay:
		return &ScriptError{Code: code, Output: "every X display from :10 to :99 is taken on this machine, so Bield can't start a virtual desktop"}
	case exitXvnc:
		msg := "Xvnc stopped as it started"
		if out := trimOutput(string(stderr)); out != "" {
			msg += ": " + out
		}
		return &ScriptError{Code: code, Output: msg}
	case exitXvncTimeout:
		return &ScriptError{Code: code, Output: "Xvnc didn't start in 30 seconds"}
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
