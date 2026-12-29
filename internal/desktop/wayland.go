package desktop

import "strings"

// startWayland opens a Wayland desktop, which classic VNC servers can't
// capture, through what its compositor offers. It runs only as the
// desktop's own user, since each of them reaches the session's socket and
// bus, and with neither found it exits 3.
//
// GNOME (start_gnome) has GNOME Remote Desktop, an RDP server that the
// desktop's user turns on in Settings and that listens on its own port, on
// every interface. The script answers the user name and password set there,
// which the browser signs in with, and then rdp=port, and keeps its input
// open as x11vnc's does, with nothing to stop.
//
// KDE Plasma (start_kde) has KRdp. The script starts krdpserver for the
// session, listening on 127.0.0.1 only, with a certificate it makes and a
// one-time password, and answers them as GNOME's are. --plasma has KWin
// share the screen without asking the person at it, as x11vnc does. When
// its input ends, it stops krdpserver and removes the folder.
//
// Any other compositor (wlroots, such as sway, Hyprland or labwc) gets
// wayvnc, which serves VNC on a Unix socket as x11vnc does (see serve). It
// reads an empty config file, so a config of the user's own doesn't turn on
// a password, and keeps its control socket in the folder, apart from one the
// user runs. A compositor wayvnc can't capture, such as GNOME's, makes it
// stop as it starts, which the hub reports with what it said.
//
// serve runs a server that listens on $sock, says socket=$sock once it
// does, and removes the socket once the hub says it connected, so no one
// else can. It exits with its first argument if the server stops as it
// starts, and with its second if it doesn't listen in 30 seconds.
//
// cleanup kills a server that's still there 2 seconds after it's told to
// stop, since x11vnc can hang in its own signal handler and keep a core busy
// from then on.
//
//nolint:dupword // sh ends nested ifs with fi and fi.
const startWayland = `serve() {
	died=$1 late=$2
	shift 2
	"$@" >/dev/null </dev/null &
	pid=$!
	i=0
	while [ ! -S "$sock" ]; do
		if ! kill -0 "$pid" 2>/dev/null; then
			pid=''
			exit "$died"
		fi
		if [ "$i" -ge 150 ]; then exit "$late"; fi
		sleep 0.2 2>/dev/null || sleep 1
		i=$((i + 1))
	done
	echo "socket=$sock"
	read -r _ || exit 0
	rm -f "$sock"
	cat >/dev/null
}
cleanup() {
	trap '' HUP INT TERM
	if [ -n "$pid" ] && kill "$pid" 2>/dev/null; then
		i=0
		while kill -0 "$pid" 2>/dev/null; do
			if [ "$i" -ge 10 ]; then
				kill -KILL "$pid" 2>/dev/null
				break
			fi
			sleep 0.2 2>/dev/null || sleep 1
			i=$((i + 1))
		done
	fi
	rm -rf "$dir"
}
rundir() {
	umask 077
	dir=$(mktemp -d /tmp/bield-desktop.XXXXXX) || exit 1
	pid=''
	trap cleanup EXIT
	trap 'exit 1' HUP INT TERM
}
start_gnome() {
	command -v grdctl >/dev/null 2>&1 || exit 17
	out=$(grd_status --show-credentials)
	val() { echo "$out" | sed -n "s/^$1=//p" | head -n 1; }
	[ "$(val grd)" = enabled ] || exit 18
	u=$(val grduser)
	case $u in '' | '(empty)') exit 18 ;; esac
	if [ "$(val grdviewonly)" = yes ]; then exit 19; fi
	port=$(val grdport)
	if command -v ss >/dev/null 2>&1; then
		live=$(ss -ltnpH 2>/dev/null | awk '/"gnome-remote-de/ { n = split($4, a, ":"); print a[n]; exit }')
		if [ -n "$live" ]; then port=$live; fi
	fi
	echo "rdpserver=gnome"
	echo "rdpuser=$u"
	echo "rdppass=$(val grdpass)"
	echo "rdp=${port:-3389}"
	read -r _ || exit 0
	cat >/dev/null
	exit 0
}
listening() {
	awk -v p="$(printf %04X "$1")" 'FNR > 1 && $4 == "0A" { split($2, a, ":"); if (a[2] == p) found = 1 } END { exit !found }' /proc/net/tcp /proc/net/tcp6 2>/dev/null
}
start_kde() {
	command -v krdpserver >/dev/null 2>&1 || exit 20
	command -v openssl >/dev/null 2>&1 || exit 21
	rundir
	if ! openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj /CN=bield -keyout "$dir/key.pem" -out "$dir/cert.pem" >"$dir/log" 2>&1; then
		cat "$dir/log" >&2
		exit 22
	fi
	port=13389
	while listening "$port"; do
		port=$((port + 1))
		if [ "$port" -gt 13489 ]; then
			echo "every port from 13389 to 13489 is taken" >&2
			exit 22
		fi
	done
	pass=$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')
	set -- --address 127.0.0.1 --port "$port" -u bield -p "$pass" --certificate "$dir/cert.pem" --certificate-key "$dir/key.pem"
	if krdpserver --help 2>/dev/null | grep -q -- --plasma; then set -- --plasma "$@"; fi
	WAYLAND_DISPLAY=$wd XDG_RUNTIME_DIR=$rd DBUS_SESSION_BUS_ADDRESS=$bus QT_QPA_PLATFORM=wayland \
		krdpserver "$@" >"$dir/log" 2>&1 </dev/null &
	pid=$!
	i=0
	until listening "$port"; do
		if ! kill -0 "$pid" 2>/dev/null; then
			pid=''
			tail -n 20 "$dir/log" >&2
			exit 22
		fi
		if [ "$i" -ge 150 ]; then
			tail -n 20 "$dir/log" >&2
			exit 23
		fi
		sleep 0.2 2>/dev/null || sleep 1
		i=$((i + 1))
	done
	echo "rdpserver=kde"
	echo "rdpuser=bield"
	echo "rdppass=$pass"
	echo "rdp=$port"
	read -r _ || exit 0
	cat >/dev/null
	exit 0
}
start_wayland() {
	if [ "$sowner" != "$me" ]; then
		echo "owner=$sowner"
		exit 6
	fi
	wayland_env
	[ -n "$wd" ] || exit 3
	case $kind in
	gnome) start_gnome ;;
	kde) start_kde ;;
	esac
	command -v wayvnc >/dev/null 2>&1 || exit 14
	rundir
	sock=$dir/rfb.sock
	: >"$dir/config"
	serve 15 16 env WAYLAND_DISPLAY="$wd" XDG_RUNTIME_DIR="$rd" wayvnc -C "$dir/config" -S "$dir/ctl" -u "$sock"
	exit 0
}
`

// The kinds of Wayland desktop, by how Bield opens them.
const (
	KindGNOME   = "gnome"
	KindKDE     = "kde"
	KindWlroots = "wlroots"
)

// Wayland is what a Wayland desktop has, as statusScript says.
type Wayland struct {
	// Kind is KindGNOME, KindKDE or KindWlroots, and Desktop the session's
	// own name for it, such as GNOME or sway.
	Kind, Desktop string
	// Found says Bield found the session's socket among its user's
	// programs.
	Found bool
	// WayVNC, KRDP, GRDCtl and OpenSSL say wayvnc, krdpserver, grdctl and
	// openssl are installed.
	WayVNC, KRDP, GRDCtl, OpenSSL bool
	// GRD is GNOME Remote Desktop's RDP server, as grdctl status says.
	GRD GRD
}

// GRD is GNOME Remote Desktop's RDP server: Enabled says Desktop Sharing is
// on, on Port, ViewOnly that remote control is off, and Credentials that it
// has a user name and password.
type GRD struct {
	Enabled, ViewOnly, Credentials bool
	Port                           int
}

// Reasons a Wayland desktop can't open, which an admin reads.
const (
	ReasonNoWaylandSession = "This desktop runs on Wayland, and Bield couldn't find its session among its user's programs"
	ReasonNoGRD            = "This GNOME desktop runs on Wayland, which Bield opens through GNOME Remote Desktop, and it isn't installed. " +
		"Install gnome-remote-desktop, then turn on Desktop Sharing in Settings, under System, then Remote Desktop"
	ReasonGRDOff = "This GNOME desktop runs on Wayland, which Bield opens through GNOME's Desktop Sharing, and it's off. " +
		"Turn it on in Settings, under System, then Remote Desktop, with Remote Control, and check again"
	ReasonGRDViewOnly = "GNOME's Desktop Sharing is on, but Remote Control is off, so Bield could only watch. " +
		"Turn on Remote Control in Settings, under System, then Remote Desktop"
	ReasonNoWaylandManager = "This desktop runs on Wayland, and what Bield opens it with isn't installed, nor does Bield know the machine's package manager. Install "
)

// waylandOwner says why Bield can't open a Wayland desktop that owner is
// logged in to, when it logs in as user.
func waylandOwner(owner, user string) string {
	return "The desktop on this machine belongs to " + owner + ", and Bield logs in as " + user +
		"; on Wayland, Bield only opens its own user's desktop. Set up SSH access as " + owner + " to open it"
}

// IsWayland says the machine's desktop is a Wayland one.
func (st Status) IsWayland() bool {
	return st.System == "Linux" && (st.Type == "wayland" || st.Type == "mir")
}

// Protocol is how the browser speaks to the machine's desktop: rdp to GNOME
// and KDE on Wayland, and vnc to the rest.
func (st Status) Protocol() string {
	if st.IsWayland() && (st.Wayland.Kind == KindGNOME || st.Wayland.Kind == KindKDE) {
		return "rdp"
	}
	return "vnc"
}

// Server names what serves the machine's desktop, for an admin.
func (st Status) Server() string {
	switch {
	case st.System == "Darwin":
		return "Screen Sharing"
	case st.IsVirtual():
		return "Xvnc"
	case !st.IsWayland():
		return "x11vnc"
	case st.Wayland.Kind == KindGNOME:
		return "GNOME Remote Desktop"
	case st.Wayland.Kind == KindKDE:
		return "KRdp"
	}
	return "wayvnc"
}

// waylandPackages returns the packages a Wayland desktop needs that aren't
// installed, by the names every package manager Bield knows uses.
func (st Status) waylandPackages() []string {
	w := st.Wayland
	switch w.Kind {
	case KindGNOME:
		return nil
	case KindKDE:
		var pkgs []string
		if !w.KRDP {
			pkgs = append(pkgs, "krdp")
		}
		if !w.OpenSSL {
			pkgs = append(pkgs, "openssl")
		}
		return pkgs
	}
	if !w.WayVNC {
		return []string{"wayvnc"}
	}
	return nil
}

// waylandState says whether a Wayland desktop can open.
func (st Status) waylandState() (State, string) {
	w := st.Wayland
	switch {
	case st.Owner != st.User:
		return StateUnavailable, waylandOwner(st.Owner, st.User)
	case !w.Found:
		return StateUnavailable, ReasonNoWaylandSession
	case w.Kind == KindGNOME && !w.GRDCtl:
		return StateUnavailable, ReasonNoGRD
	case w.Kind == KindGNOME && (!w.GRD.Enabled || !w.GRD.Credentials):
		return StateUnavailable, ReasonGRDOff
	case w.Kind == KindGNOME && w.GRD.ViewOnly:
		return StateUnavailable, ReasonGRDViewOnly
	case w.Kind == KindGNOME:
		return StateReady, ""
	}
	pkgs := st.waylandPackages()
	switch {
	case len(pkgs) == 0:
		return StateReady, ""
	case packageCommand(st.PackageManager, pkgs) == nil:
		return StateUnavailable, ReasonNoWaylandManager + joinAnd(pkgs) + " with it, then check again"
	}
	return StateNotInstalled, ""
}

// joinAnd joins words with commas and a last "and".
func joinAnd(words []string) string {
	switch len(words) {
	case 0:
		return ""
	case 1:
		return words[0]
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}

// RDP is how the browser signs in to an RDP desktop: the user name and
// password of GNOME's Desktop Sharing, or the one-time ones of the KRdp
// Bield started.
type RDP struct {
	Username, Password string
}

// packageCommand returns the command that installs pkgs with a package
// manager, or nil for one Bield doesn't know.
func packageCommand(pm string, pkgs []string) []string {
	cmd := InstallCommand(pm)
	if cmd == nil {
		return nil
	}
	return append(cmd[:len(cmd)-1], pkgs...)
}
