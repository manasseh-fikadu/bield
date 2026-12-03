package desktop

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
)

// A virtual desktop is a screen in memory for a machine no one is logged in
// to a desktop on, such as a server: TigerVNC's Xvnc, which is an X server
// and a VNC server in one, with IceWM, xterm and a browser on it. It runs as
// the user Bield logs in as, in a session of its own that outlives the SSH
// connection that started it, so what's open on it stays open between
// visits, until an admin stops it or the machine restarts.
//
// Its files are in ~/.local/state/bield-desktop: the session file, which
// says where it runs; the packages Bield installed for it; the scripts
// IceWM's taskbar starts; IceWM's settings; and the browser's profile.
// What only lasts while it runs, Xvnc's Unix socket, the X cookie and the
// logs, is in a folder of mode 0700 in /tmp, which the session file names.

// startVirtual defines start_virtual, which startScript runs on a machine
// with no desktop. If the virtual desktop runs, it says where; otherwise it
// starts one, as big as its arguments say, and says where once Xvnc listens.
// Either way it answers virtual= with the display and socket= with Xvnc's
// socket, started=1 first if it started it, and exits, leaving the desktop
// running. A folder in the state folder is a lock, so two admins opening it
// at once start one desktop, not two.
//
// Xvnc listens on no TCP port (-rfbport -1) and on a Unix socket of mode
// 0600 in a folder of mode 0700, so only the user Bield logs in as, and
// root, can connect, which is why it asks for no VNC password. Its X
// display needs the cookie in that folder, so other users of the machine
// can't open windows on it or read its keys.
const startVirtual = `start_virtual() {
	if [ -n "$vup" ]; then
		echo "virtual=$vdisplay"
		echo "socket=$vrun/rfb.sock"
		exit 0
	fi
	for t in Xvnc xauth; do
		command -v "$t" >/dev/null 2>&1 || exit 10
	done
	geo=1280x800
	if [ $# -ge 2 ] && [ "$1" -ge 320 ] 2>/dev/null && [ "$1" -le 7680 ] && [ "$2" -ge 240 ] 2>/dev/null && [ "$2" -le 4320 ]; then
		geo=$1x$2
	fi
	umask 077
	mkdir -p "$vstate" || exit 1
	i=0
	while ! mkdir "$vstate/starting" 2>/dev/null; do
		if read_virtual; then
			echo "virtual=$vdisplay"
			echo "socket=$vrun/rfb.sock"
			exit 0
		fi
		if [ "$i" -ge 150 ]; then
			rmdir "$vstate/starting" 2>/dev/null
			i=0
		fi
		sleep 0.2 2>/dev/null || sleep 1
		i=$((i + 1))
	done
	run='' ok=''
	trap 'rmdir "$vstate/starting" 2>/dev/null
		if [ -z "$ok" ] && [ -n "$run" ]; then
			if [ -s "$run/pid" ]; then kill -TERM "-$(cat "$run/pid")" 2>/dev/null; fi
			rm -rf "$run"
		fi' EXIT
	trap 'exit 1' HUP INT TERM
	n=10
	while [ -e "/tmp/.X11-unix/X$n" ] || [ -e "/tmp/.X$n-lock" ]; do
		n=$((n + 1))
		[ "$n" -le 99 ] || exit 11
	done
	run=$(mktemp -d /tmp/bield-vdesk.XXXXXX) || exit 1
	cookie=$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')
	if ! xauth -f "$run/xauthority" add ":$n" . "$cookie" >"$run/xvnc.log" 2>&1; then
		cat "$run/xvnc.log" >&2
		exit 1
	fi
	virtual_config
	setsid sh -c "$virtual_session" bield-desktop "$run" "$n" "$geo" </dev/null >/dev/null 2>&1 &
	i=0
	until [ -S "$run/rfb.sock" ] && [ -s "$run/pid" ]; do
		if [ -e "$run/ended" ] || [ "$i" -ge 150 ]; then
			tail -n 20 "$run/xvnc.log" >&2
			if [ -e "$run/ended" ]; then exit 12; fi
			exit 13
		fi
		sleep 0.2 2>/dev/null || sleep 1
		i=$((i + 1))
	done
	printf 'pid=%s\ndisplay=:%s\nrun=%s\nsince=%s\n' "$(cat "$run/pid")" "$n" "$run" "$(date +%s)" >"$vstate/session"
	ok=1
	echo "started=1"
	echo "virtual=:$n"
	echo "socket=$run/rfb.sock"
	exit 0
}
virtual_config() {
	mkdir -p "$vstate/icewm"
	cat >"$vstate/terminal" <<'EOF'
#!/bin/sh
cd "$HOME" || :
exec xterm -fa Monospace -fs 11 "$@"
EOF
	b=''
	for c in firefox-esr firefox chromium chromium-browser; do
		if command -v "$c" >/dev/null 2>&1; then
			b=$c
			break
		fi
	done
	case $b in
	firefox*)
		mkdir -p "$vstate/firefox"
		if [ ! -e "$vstate/firefox/user.js" ]; then
			cat >"$vstate/firefox/user.js" <<'EOF'
user_pref("browser.shell.checkDefaultBrowser", false);
user_pref("browser.aboutwelcome.enabled", false);
user_pref("datareporting.policy.firstRunURL", "");
EOF
		fi
		cat >"$vstate/browser" <<EOF
#!/bin/sh
case \$(command -v $b) in /snap/*) exec $b "\$@" ;; esac
exec $b --profile "$vstate/firefox" "\$@"
EOF
		;;
	chromium*)
		sandbox=''
		if [ "$uid" = 0 ]; then sandbox=--no-sandbox; fi
		cat >"$vstate/browser" <<EOF
#!/bin/sh
case \$(command -v $b) in /snap/*) exec $b $sandbox "\$@" ;; esac
exec $b $sandbox --no-first-run --user-data-dir="$vstate/chromium" "\$@"
EOF
		;;
	*) rm -f "$vstate/browser" ;;
	esac
	chmod 700 "$vstate/terminal"
	{
		echo 'prog "Terminal" xterm '"$vstate/terminal"
		if [ -n "$b" ]; then
			chmod 700 "$vstate/browser"
			echo 'prog "Browser" mozilla '"$vstate/browser"
		fi
	} >"$vstate/icewm/toolbar"
	cp "$vstate/icewm/toolbar" "$vstate/icewm/menu"
	cat >"$vstate/icewm/preferences" <<'EOF'
TaskBarShowWorkspaces=0
TaskBarShowMailboxStatus=0
TaskBarShowCPUStatus=0
TaskBarShowNetStatus=0
EOF
}
virtual_session=$(cat <<'EOS'
` + virtualSession + `
EOS
)
`

// virtualSession runs the virtual desktop, in a session of its own, as
// setsid makes it, whose ID is its process ID: Xvnc, then IceWM, again
// whenever it quits, and a terminal. It writes its process ID to pid in
// the run folder, its first argument, and ended there when Xvnc stops,
// which ends the rest: a program on an X display quits when it goes. Its
// other arguments are the display's number and its size. It names itself
// bield-desktop ($0), which is how the other scripts know its process is
// still this one.
const virtualSession = `run=$1 n=$2 geo=$3
vstate=$HOME/.local/state/bield-desktop
echo "$$" >"$run/pid"
Xvnc ":$n" -auth "$run/xauthority" -rfbunixpath "$run/rfb.sock" -rfbunixmode 0600 -rfbport -1 \
	-SecurityTypes None -geometry "$geo" -depth 24 -desktop "$(uname -n)" -nolisten tcp >>"$run/xvnc.log" 2>&1 &
x=$!
export DISPLAY=":$n" XAUTHORITY="$run/xauthority"
i=0
while [ ! -S "$run/rfb.sock" ]; do
	if ! kill -0 "$x" 2>/dev/null || [ "$i" -ge 150 ]; then
		kill "$x" 2>/dev/null
		: >"$run/ended"
		exit 1
	fi
	sleep 0.2 2>/dev/null || sleep 1
	i=$((i + 1))
done
cd "$HOME" || :
if command -v icewm >/dev/null 2>&1; then
	(while kill -0 "$x" 2>/dev/null; do
		ICEWM_PRIVCFG="$vstate/icewm" icewm
		sleep 1
	done) >>"$run/session.log" 2>&1 &
fi
"$vstate/terminal" >>"$run/session.log" 2>&1 &
wait "$x"
: >"$run/ended"`

// stopScript stops the virtual desktop, if it runs, and answers stopped=1
// if it did. It sends the session's processes TERM, and KILL to those left
// after 5 seconds, and removes its run folder and session file. It checks
// the process is still the session's before it signals it, so a process ID
// a restart gave to something else is left alone. It answers packages= with
// the packages Bield installed for it, for removeScript.
const stopScript = prelude + `read_virtual || :
if [ -n "$vpid" ] && tr '\0' '\n' <"/proc/$vpid/cmdline" 2>/dev/null | grep -qx bield-desktop; then
	kill -TERM "-$vpid" 2>/dev/null
	i=0
	while kill -0 "-$vpid" 2>/dev/null && [ "$i" -lt 25 ]; do
		sleep 0.2 2>/dev/null || sleep 1
		i=$((i + 1))
	done
	kill -KILL "-$vpid" 2>/dev/null
	echo "stopped=1"
fi
case $vrun in /tmp/bield-vdesk.?*) rm -rf "$vrun" ;; esac
rm -f "$vstate/session"
if [ -r "$vstate/packages" ]; then echo "packages=$(tr '\n' ' ' <"$vstate/packages")"; fi
`

// purgeScript removes the virtual desktop's state folder, with the
// browser's profile and the list of packages Bield installed.
const purgeScript = `rm -rf "$HOME/.local/state/bield-desktop"`

// installVirtualScript runs the command in its arguments after the first,
// which installs packages, as root: with sudo -n unless it's root already.
// The first argument is how many of the last arguments are packages. Once
// the command works, it adds the packages that weren't installed before to
// the state folder's list, which is what removing the virtual desktop
// uninstalls.
const installVirtualScript = `exec 2>&1
k=$1
shift
n=$#
i=0
new=''
for a in "$@"; do
	i=$((i + 1))
	[ "$i" -gt $((n - k)) ] || continue
	if command -v dpkg-query >/dev/null 2>&1; then
		dpkg-query -W -f='${Status}' "$a" 2>/dev/null | grep -q ' installed$' && continue
	elif command -v rpm >/dev/null 2>&1; then
		rpm -q "$a" >/dev/null 2>&1 && continue
	elif command -v pacman >/dev/null 2>&1; then
		pacman -Q "$a" >/dev/null 2>&1 && continue
	elif command -v apk >/dev/null 2>&1; then
		apk info -e "$a" >/dev/null 2>&1 && continue
	fi
	new="$new $a"
done
if [ "$(id -u)" = 0 ]; then
	"$@" || exit
else
	sudo -n "$@" || exit
fi
if [ -n "$new" ]; then
	umask 077
	mkdir -p "$HOME/.local/state/bield-desktop" &&
		printf '%s\n' $new >>"$HOME/.local/state/bield-desktop/packages"
fi
`

// Virtual is what a Linux machine has for a virtual desktop.
type Virtual struct {
	// Xvnc, Xauth, IceWM and XTerm say those programs are installed, and
	// Browser names the browser the desktop's taskbar starts, or "".
	Xvnc, Xauth, IceWM, XTerm bool
	Browser                   string
	// Display is the X display the virtual desktop runs on, such as :10,
	// or "" while it doesn't run. Since is when it started, in Unix
	// seconds, and MemoryKB is how much memory its programs use, as the
	// sum of their proportional set sizes.
	Display  string
	Since    int64
	MemoryKB int64
	// Packages are the packages Bield installed for it, separated by
	// spaces.
	Packages string
}

// Running says the virtual desktop runs.
func (v Virtual) Running() bool { return v.Display != "" }

// Installed says the machine has what the virtual desktop needs. A browser
// is up to the admin.
func (v Virtual) Installed() bool { return v.Xvnc && v.Xauth && v.IceWM && v.XTerm }

// InstalledPackages returns Packages as a list, each once.
func (v Virtual) InstalledPackages() []string {
	var out []string
	for p := range strings.FieldsSeq(v.Packages) {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// IsVirtual says the desktop of a machine with status st is the virtual
// one: it's Linux, and no one is logged in to a desktop there.
func (st Status) IsVirtual() bool { return st.System == "Linux" && st.Type == "" }

// virtualPackages are the packages of a virtual desktop's parts, by package
// manager.
var virtualPackages = map[string]struct{ xvnc, xauth, icewm, xterm, browser, fonts string }{
	"apt-get": {"tigervnc-standalone-server", "xauth", "icewm", "xterm", "firefox-esr", "fonts-dejavu-core"},
	"dnf":     {"tigervnc-server-minimal", "xorg-x11-xauth", "icewm", "xterm", "firefox", "dejavu-sans-mono-fonts"},
	"pacman":  {"tigervnc", "xorg-xauth", "icewm", "xterm", "firefox", "ttf-dejavu"},
	"zypper":  {"xorg-x11-Xvnc", "xauth", "icewm", "xterm", "MozillaFirefox", "dejavu-fonts"},
	"apk":     {"tigervnc", "xauth", "icewm", "xterm", "firefox", "font-dejavu"},
}

// VirtualPackages returns the packages that install what a machine with
// status st lacks for a virtual desktop, or nil if Bield doesn't know its
// package manager. Fonts come with the terminal and the browser, which
// need them. Ubuntu, and distributions based on it, have Firefox rather
// than Firefox ESR, which on Ubuntu itself is a snap.
func (st Status) VirtualPackages() []string {
	p, ok := virtualPackages[st.PackageManager]
	if !ok {
		return nil
	}
	if st.PackageManager == "apt-get" && (st.OS == "ubuntu" || slices.Contains(strings.Fields(st.OSLike), "ubuntu")) {
		p.browser = "firefox"
	}
	v := st.Virtual
	var out []string
	for _, part := range []struct {
		have bool
		pkg  string
	}{{v.Xvnc, p.xvnc}, {v.Xauth, p.xauth}, {v.IceWM, p.icewm}, {v.XTerm, p.xterm}, {v.Browser != "", p.browser}} {
		if !part.have {
			out = append(out, part.pkg)
		}
	}
	if !v.XTerm || v.Browser == "" {
		out = append(out, p.fonts)
	}
	return out
}

// virtualInstallCommand returns the command that installs pkgs with a
// package manager, without recommended packages on apt, which would bring
// a good part of a desktop with Firefox ESR. pacman leaves out what's
// installed already, as the others do by themselves.
func virtualInstallCommand(pm string, pkgs []string) []string {
	var cmd []string
	switch pm {
	case "apt-get":
		cmd = []string{"env", "DEBIAN_FRONTEND=noninteractive", "apt-get", "install", "-y", "--no-install-recommends"}
	case "pacman":
		cmd = []string{"pacman", "-S", "--noconfirm", "--needed"}
	default:
		cmd = InstallCommand(pm)
		if cmd == nil {
			return nil
		}
		cmd = cmd[:len(cmd)-1]
	}
	return append(cmd, pkgs...)
}

// UninstallCommand returns the command that removes pkgs, which Bield
// installed, with a package manager, and the packages that came with them
// and nothing else needs, or nil for a package manager Bield doesn't know.
func UninstallCommand(pm string, pkgs []string) []string {
	var cmd []string
	switch pm {
	case "apt-get":
		cmd = []string{"env", "DEBIAN_FRONTEND=noninteractive", "apt-get", "purge", "-y", "--autoremove"}
	case "dnf":
		cmd = []string{"dnf", "remove", "-y"}
	case "pacman":
		cmd = []string{"pacman", "-Rns", "--noconfirm"}
	case "zypper":
		cmd = []string{"zypper", "--non-interactive", "remove", "--clean-deps"}
	case "apk":
		cmd = []string{"apk", "del"}
	default:
		return nil
	}
	return append(cmd, pkgs...)
}

// asTyped returns cmd as an admin would type it, with sudo unless Bield
// logs in as root.
func asTyped(cmd []string, root bool) string {
	if !root {
		cmd = append([]string{"sudo"}, cmd...)
	}
	return strings.Join(cmd, " ")
}

// ErrNoVirtual is why a desktop can't open on a machine with no one logged
// in to a desktop and no virtual desktop installed.
var ErrNoVirtual = &UnavailableError{Reason: "The virtual desktop isn't installed on this machine: install it from the device's page"}

// Stop stops a machine's virtual desktop, and reports whether it ran. It
// closes every program open on it.
func (m *Manager) Stop(ctx context.Context, deviceID string) (bool, error) {
	stopped, _, err := m.stop(ctx, deviceID)
	return stopped, err
}

func (m *Manager) stop(ctx context.Context, deviceID string) (bool, []string, error) {
	res, err := m.remote.Exec(ctx, deviceID, stopScript)
	if err != nil {
		return false, nil, err
	}
	if res.Code != 0 {
		return false, nil, scriptError(res.Code, res.Stdout, res.Stderr)
	}
	var (
		stopped bool
		pkgs    []string
	)
	sc := bufio.NewScanner(bytes.NewReader(res.Stdout))
	for sc.Scan() {
		key, val, _ := strings.Cut(sc.Text(), "=")
		switch key {
		case "stopped":
			stopped = val == "1"
		case "packages":
			pkgs = Virtual{Packages: val}.InstalledPackages()
		}
	}
	return stopped, pkgs, nil
}

// A Removal is what removing a virtual desktop did.
type Removal struct {
	// Stopped says it ran, and Bield stopped it.
	Stopped bool
	// Packages are the packages Bield installed for it, which Uninstall
	// removes, or which an admin has to, when Manual says Bield can't:
	// sudo wants a password there. Output is what the package manager said.
	Packages  []string
	Uninstall string
	Manual    bool
	Output    string
}

// Remove stops a machine's virtual desktop, uninstalls the packages Bield
// installed for it, with sudo -n unless Bield logs in as root, and removes
// its files, with the browser's profile. Packages it didn't install stay.
// If sudo wants a password, it removes the files and leaves the packages
// to an admin. A package manager that fails is a *ScriptError, with its
// output, and leaves the files, so removing it again tries again.
func (m *Manager) Remove(ctx context.Context, deviceID string, st Status) (Removal, error) {
	stopped, pkgs, err := m.stop(ctx, deviceID)
	if err != nil {
		return Removal{}, err
	}
	r := Removal{Stopped: stopped, Packages: pkgs}
	if len(pkgs) > 0 {
		cmd := UninstallCommand(st.PackageManager, pkgs)
		if cmd == nil {
			return r, errors.New("Bield doesn't know this machine's package manager, so it can't uninstall " + strings.Join(pkgs, ", "))
		}
		r.Uninstall = asTyped(cmd, st.Root)
		if st.CanInstall() {
			res, err := m.remote.Exec(ctx, deviceID, installScript, cmd...)
			if err != nil {
				return r, err
			}
			r.Output = trimOutput(string(res.Stdout))
			if res.Code != 0 {
				return r, &ScriptError{Code: res.Code, Output: r.Output}
			}
		} else {
			r.Manual = true
		}
	}
	res, err := m.remote.Exec(ctx, deviceID, purgeScript)
	if err != nil {
		return r, err
	}
	if res.Code != 0 {
		return r, scriptError(res.Code, res.Stdout, res.Stderr)
	}
	return r, nil
}

// installVirtual installs what a machine with status st lacks for a virtual
// desktop.
func (m *Manager) installVirtual(ctx context.Context, deviceID string, st Status) (string, error) {
	pkgs := st.VirtualPackages()
	cmd := virtualInstallCommand(st.PackageManager, pkgs)
	switch {
	case st.Virtual.Installed():
		return "", ErrInstalled
	case cmd == nil:
		return "", &UnavailableError{Reason: ReasonNoVirtualManager}
	case !st.CanInstall():
		return "", ErrNoInstaller
	}
	res, err := m.remote.Exec(ctx, deviceID, installVirtualScript, append([]string{strconv.Itoa(len(pkgs))}, cmd...)...)
	if err != nil {
		return "", err
	}
	out := trimOutput(string(res.Stdout))
	if res.Code != 0 {
		return out, &ScriptError{Code: res.Code, Output: out}
	}
	return out, nil
}
