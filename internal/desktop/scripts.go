package desktop

import (
	"bufio"
	"bytes"
	"strconv"
	"strings"
)

// prelude starts every script. On a Mac, screen_sharing says whether
// Screen Sharing listens on port 5900, which launchd does for it while it's
// on, without connecting to it. find_desktop sets stype, sdisplay and sowner
// to the graphical session's type (x11 or wayland), its X display and the
// login of its user. It asks logind for a local session of a user, the
// active one first and then the SSH user's own, and with no logind, or none
// there, it takes an X server whose socket the SSH user owns, as Xvfb's is.
// Nothing from loginctl is ever run as code: each line is split at the first
// "=". find_desktop skips the virtual desktop's display: read_virtual sets
// vpid, vdisplay, vrun and vsince from its session file, and vup if it runs
// (see virtualSession). sdesk is the session's desktop, such as GNOME.
//
// wayland_env finds a Wayland session's socket, wd in the folder rd, its
// D-Bus session bus and XDG_CURRENT_DESKTOP in the environment of one of the
// SSH user's processes, since the SSH session has none of them, and sets kind
// to how Bield opens it: gnome and kde through their RDP servers, and
// wlroots, any other compositor, through wayvnc. grd_status runs GNOME
// Remote Desktop's grdctl status on that bus, in English.
const prelude = `me=$(id -un)
uid=$(id -u)
vstate=$HOME/.local/state/bield-desktop
screen_sharing() {
	netstat -an -p tcp 2>/dev/null | awk '$4 ~ /[.]5900$/ && $6 == "LISTEN" { found = 1 } END { exit !found }'
}
read_virtual() {
	vpid='' vdisplay='' vrun='' vsince='' vup=''
	[ -r "$vstate/session" ] || return 1
	while IFS='=' read -r k v; do
		case $k in
		pid) vpid=$v ;;
		display) vdisplay=$v ;;
		run) vrun=$v ;;
		since) vsince=$v ;;
		esac
	done <"$vstate/session"
	case $vpid in '' | *[!0-9]*) return 1 ;; esac
	tr '\0' '\n' <"/proc/$vpid/cmdline" 2>/dev/null | grep -qx bield-desktop || return 1
	[ -S "$vrun/rfb.sock" ] || return 1
	vup=1
}
find_desktop() {
	read_virtual || :
	stype='' sdisplay='' sowner='' sdesk='' best=-1
	if command -v loginctl >/dev/null 2>&1; then
		for s in $(loginctl list-sessions --no-legend 2>/dev/null | awk '{ print $1 }'); do
			Name='' Type='' Display='' Active='' Remote='' Class='' Desktop=''
			while IFS='=' read -r k v; do
				case $k in
				Name) Name=$v ;;
				Type) Type=$v ;;
				Display) Display=$v ;;
				Active) Active=$v ;;
				Remote) Remote=$v ;;
				Class) Class=$v ;;
				Desktop) Desktop=$v ;;
				esac
			done <<EOF
$(loginctl show-session "$s" -p Name -p Type -p Display -p Active -p Remote -p Class -p Desktop 2>/dev/null)
EOF
			[ "$Class" = user ] && [ "$Remote" != yes ] || continue
			case $Type in x11 | wayland | mir) ;; *) continue ;; esac
			score=0
			if [ "$Active" = yes ]; then score=2; fi
			if [ "$Name" = "$me" ]; then score=$((score + 1)); fi
			if [ "$score" -gt "$best" ]; then
				best=$score stype=$Type sdisplay=$Display sowner=$Name sdesk=$Desktop
			fi
		done
	fi
	if [ -z "$stype" ]; then
		for sock in /tmp/.X11-unix/X*; do
			[ -S "$sock" ] && [ -O "$sock" ] || continue
			n=${sock##*/X}
			case $n in '' | *[!0-9]*) continue ;; esac
			if [ -n "$vup" ] && [ ":$n" = "$vdisplay" ]; then continue; fi
			stype=x11 sdisplay=":$n" sowner=$me
			break
		done
	fi
}
wayland_env() {
	wd='' rd='' bus='' cur=''
	for pid in $(ps -o pid= -u "$me" 2>/dev/null); do
		found=$(tr '\0' '\n' <"/proc/$pid/environ" 2>/dev/null | awk '
			/^WAYLAND_DISPLAY=/ { w = substr($0, 17) }
			/^XDG_RUNTIME_DIR=/ { r = substr($0, 17) }
			/^DBUS_SESSION_BUS_ADDRESS=/ { b = substr($0, 26) }
			/^XDG_CURRENT_DESKTOP=/ { c = substr($0, 21) }
			END { if (w != "") { print w; print r; print b; print c } }')
		[ -n "$found" ] || continue
		wd=$(echo "$found" | sed -n 1p) rd=$(echo "$found" | sed -n 2p)
		bus=$(echo "$found" | sed -n 3p) cur=$(echo "$found" | sed -n 4p)
		[ -n "$rd" ] || rd=/run/user/$uid
		case $wd in /*) sock=$wd ;; *) sock=$rd/$wd ;; esac
		[ -S "$sock" ] && break
		wd=''
	done
	[ -n "$bus" ] || bus=unix:path=${rd:-/run/user/$uid}/bus
	case "$sdesk:$cur" in
	*[Gg][Nn][Oo][Mm][Ee]*) kind=gnome ;;
	*[Kk][Dd][Ee]* | *[Pp][Ll][Aa][Ss][Mm][Aa]*) kind=kde ;;
	*) kind=wlroots ;;
	esac
}
grd_status() {
	LC_ALL=C DBUS_SESSION_BUS_ADDRESS=$bus XDG_RUNTIME_DIR=$rd grdctl status "$@" 2>/dev/null </dev/null | awk '
		/^[A-Z]+:$/ { rdp = ($0 == "RDP:"); next }
		!rdp { next }
		{ sub(/^[ \t]+/, "") }
		/^Status: / { print "grd=" substr($0, 9) }
		/^Port: / { print "grdport=" substr($0, 7) }
		/^View-only: / { print "grdviewonly=" substr($0, 12) }
		/^Username: / { print "grduser=" substr($0, 11) }
		/^Password: / { print "grdpass=" substr($0, 11) }'
}
`

// statusScript says what the machine has for a desktop, as key=value lines
// (see parseStatus). The virtual desktop's memory counts the processes of
// its session and the user's processes on its display, since xterm gives
// its shell a session of its own, and so whatever starts from the terminal.
//
//nolint:dupword // sh ends nested ifs with fi and fi.
const statusScript = prelude + videoFolder + `echo "system=$(uname -s)"
echo "user=$me"
if [ "$(uname -s)" = Darwin ]; then
	echo "owner=$(stat -f %Su /dev/console 2>/dev/null)"
	if screen_sharing; then echo "screensharing=1"; fi
	exit 0
fi
echo "machine=$(uname -m)"
find_desktop
echo "type=$stype"
echo "display=$sdisplay"
echo "owner=$sowner"
if [ "$stype" = wayland ] && [ "$sowner" = "$me" ]; then
	wayland_env
	echo "kind=$kind"
	echo "desktop=${sdesk:-$cur}"
	if [ -n "$wd" ]; then echo "wayland=1"; fi
	if [ "$kind" = gnome ] && command -v grdctl >/dev/null 2>&1; then
		grd_status | sed -e '/^grdpass=/d' -e '/^grduser=\((empty)\)\{0,1\}$/d' -e 's/^grduser=.*/grdcreds=1/'
	fi
fi
if command -v x11vnc >/dev/null 2>&1; then echo "x11vnc=1"; fi
for f in "$videos"/[0-9]*/bield-desktop; do
	if [ -x "$f" ]; then
		f=${f%/*}
		echo "video=${f##*/}"
	fi
done
for t in Xvnc xauth icewm xterm wayvnc krdpserver grdctl openssl; do
	if command -v "$t" >/dev/null 2>&1; then echo "has=$t"; fi
done
for b in firefox-esr firefox chromium chromium-browser; do
	if command -v "$b" >/dev/null 2>&1; then
		echo "browser=$b"
		break
	fi
done
if [ -r /etc/os-release ]; then
	awk -F= '$1 == "ID" || $1 == "ID_LIKE" { gsub(/"/, "", $2); print ($1 == "ID" ? "os=" : "oslike=") $2 }' /etc/os-release
fi
if [ -n "$vup" ]; then
	echo "virtual=$vdisplay"
	echo "since=$vsince"
	mem=0
	for f in /proc/[0-9]*/stat; do
		read -r line <"$f" 2>/dev/null || continue
		set -- ${line##*') '}
		if [ "$4" != "$vpid" ]; then
			[ -O "${f%/stat}" ] || continue
			tr '\0' '\n' <"${f%stat}environ" 2>/dev/null | grep -qx "DISPLAY=$vdisplay" || continue
		fi
		kb=$(awk '/^Pss:/ { print $2; exit }' "${f%stat}smaps_rollup" 2>/dev/null)
		mem=$((mem + ${kb:-0}))
	done
	echo "memory=$mem"
fi
if [ -r "$vstate/packages" ]; then echo "packages=$(tr '\n' ' ' <"$vstate/packages")"; fi
for pm in apt-get dnf pacman zypper apk; do
	if command -v "$pm" >/dev/null 2>&1; then
		echo "pm=$pm"
		break
	fi
done
if [ "$uid" = 0 ]; then
	echo "root=1"
elif command -v sudo >/dev/null 2>&1 && sudo -n true </dev/null >/dev/null 2>&1; then
	echo "sudo=1"
fi
`

// findXauthority defines find_xauthority, which sets d to the X display of
// the desktop find_desktop found, and xa to the file that lets programs onto
// it: XAUTHORITY in the environment of a process of the desktop's user, or
// else ~/.Xauthority, or "" for neither.
//
//nolint:dupword // sh ends nested ifs with fi and fi.
const findXauthority = `find_xauthority() {
	d=$sdisplay xa=''
	for pid in $(ps -o pid= -u "$sowner" 2>/dev/null); do
		found=$(tr '\0' '\n' <"/proc/$pid/environ" 2>/dev/null | awk -v want="$d" '
			/^DISPLAY=/ { disp = substr($0, 9) }
			/^XAUTHORITY=/ { auth = substr($0, 12) }
			END { if (disp != "" && auth != "" && (want == "" || disp == want)) { print disp; print auth } }')
		if [ -n "$found" ]; then
			d=$(echo "$found" | head -n 1) xa=$(echo "$found" | tail -n 1)
			[ -r "$xa" ] && break
			xa=''
		fi
	done
	if [ -z "$xa" ]; then
		home=$HOME
		if [ "$sowner" != "$me" ]; then home=$(getent passwd "$sowner" 2>/dev/null | cut -d: -f6); fi
		if [ -r "$home/.Xauthority" ]; then xa=$home/.Xauthority; fi
	fi
}
`

// The exit codes of startScript, for what stops it before x11vnc or Xvnc
// runs.
const (
	exitWayland   = 3
	exitNoX11VNC  = 4
	exitNoDesktop = 5
	exitOtherUser = 6
	exitX11VNC    = 7
	exitTimeout   = 8
	// exitScreenSharing is a Mac with Screen Sharing off.
	exitScreenSharing = 9
	// The rest are for the virtual desktop: Xvnc or xauth isn't installed,
	// every display from :10 to :99 is taken, Xvnc stopped as it started,
	// or it didn't start in time.
	exitNoVirtual   = 10
	exitNoDisplay   = 11
	exitXvnc        = 12
	exitXvncTimeout = 13
	// The rest are for Wayland (see startWayland).
	exitNoWayVNC      = 14
	exitWayVNC        = 15
	exitWayVNCTimeout = 16
	exitNoGRD         = 17
	exitGRDOff        = 18
	exitGRDViewOnly   = 19
	exitNoKRDP        = 20
	exitNoOpenSSL     = 21
	exitKRDP          = 22
	exitKRDPTimeout   = 23
)

// startScript, on a Mac, answers screensharing=1 if Screen Sharing is on,
// and exits, since the hub connects to it on port 5900 itself.
//
// On Linux with no one logged in to a desktop, it opens the virtual desktop,
// starting it if it doesn't run (see startVirtual), and on Wayland, it opens
// the desktop as its compositor allows (see startWayland).
//
// On X11, it runs x11vnc on the desktop's display, listening only on a Unix
// socket in a folder of its own that only the SSH user can open, and answers
// socket=path once it listens. Its input stays open while the hub uses the
// desktop: the hub sends a line once it's connected, and the script removes
// the socket then, so no one else can connect, and when the input ends,
// which is when the hub closes the session or the connection drops, it stops
// x11vnc and removes the folder.
//
// x11vnc can't speak on the session's own output instead (-inetd), because
// sshd gives a command pipes, and x11vnc drops a client that isn't on a
// socket. -rfbport 0 alone still listens on IPv6 port 5900, hence
// -rfbportv6 0. -ncache 0 keeps the screen its own size. Without an
// XAUTHORITY (see findXauthority), x11vnc connects as the display's own user
// may, as to an Xvfb.
//
// With a width and a height as its arguments, it scales the screen down to
// fit in them. x11vnc's -scale WxH would stretch it to that shape, so the
// script asks xdpyinfo, xrandr or xwininfo how big the screen is and gives
// -scale a fraction. It doesn't scale for less than a tenth, which isn't
// worth the blurring, nor below a quarter, where text can't be read even
// zoomed in, and without one of those tools it sends the screen as it is.
const startScript = prelude + startVirtual + startWayland + findXauthority + `if [ "$(uname -s)" = Darwin ]; then
	screen_sharing || exit 9
	echo "screensharing=1"
	exit 0
fi
find_desktop
case $stype in
wayland | mir) start_wayland ;;
'') start_virtual "$@" ;;
esac
if [ "$sowner" != "$me" ] && [ "$uid" != 0 ]; then
	echo "owner=$sowner"
	exit 6
fi
command -v x11vnc >/dev/null 2>&1 || exit 4
find_xauthority
[ -n "$d" ] || exit 5
xrun() {
	if [ -n "$xa" ]; then DISPLAY=$d XAUTHORITY=$xa "$@"; else DISPLAY=$d "$@"; fi
}
scale=''
if [ $# -ge 2 ] && [ "$1" -gt 0 ] 2>/dev/null && [ "$2" -gt 0 ] 2>/dev/null; then
	size=''
	if command -v xdpyinfo >/dev/null 2>&1; then
		size=$(xrun xdpyinfo 2>/dev/null | awk '$1 == "dimensions:" { print $2; exit }')
	fi
	if [ -z "$size" ] && command -v xrandr >/dev/null 2>&1; then
		size=$(xrun xrandr --current 2>/dev/null | awk '{
			for (i = 1; i < NF - 2; i++) if ($i == "current") { h = $(i + 3); sub(/,.*/, "", h); print $(i + 1) "x" h; exit }
		}')
	fi
	if [ -z "$size" ] && command -v xwininfo >/dev/null 2>&1; then
		size=$(xrun xwininfo -root 2>/dev/null | awk '$1 == "Width:" { w = $2 } $1 == "Height:" { h = $2 } END { if (w && h) print w "x" h }')
	fi
	scale=$(echo "$size" | LC_ALL=C awk -F x -v w="$1" -v h="$2" '$1 > 0 && $2 > 0 {
		f = w / $1
		if (h / $2 < f) f = h / $2
		if (f < 0.25) f = 0.25
		if (f < 0.9) printf "%.3f", f
	}')
fi
umask 077
dir=$(mktemp -d /tmp/bield-desktop.XXXXXX) || exit 1
sock=$dir/rfb.sock
pid=''
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
set -- -unixsock "$sock" -rfbport 0 -rfbportv6 0 -display "$d" -once -q -nopw -norc -noremote -ncache 0
if [ -n "$xa" ]; then set -- "$@" -auth "$xa"; fi
if [ -n "$scale" ]; then set -- "$@" -scale "$scale"; fi
serve 7 8 x11vnc "$@"
`

// installScript runs its arguments, the command that installs x11vnc, as
// root: with sudo -n unless it's root already, so it fails rather than asks
// for a password.
const installScript = `exec 2>&1
if [ "$(id -u)" = 0 ]; then exec "$@"; fi
exec sudo -n "$@"
`

// Status is what a machine has for a desktop, as statusScript says.
type Status struct {
	// System is what uname -s says, such as Linux or Darwin.
	System string
	// Machine is what uname -m says, such as x86_64.
	Machine string
	// User is who Bield logs in as.
	User string
	// Type is the graphical session's type, x11 or wayland, or "" if no one
	// is logged in to a desktop. Display is its X display, such as :0, and
	// Owner its user's login. On a Mac, Type and Display are "", and Owner
	// is who is logged in at the screen, or root at the login window.
	Type, Display, Owner string
	// X11VNC says x11vnc is installed.
	X11VNC bool
	// Video is the version of bield-desktop that's installed, or "".
	Video string
	// PackageManager is the first of apt-get, dnf, pacman, zypper and apk
	// the machine has, or "".
	PackageManager string
	// Root says Bield logs in as root, and Sudo that sudo -n works for it.
	Root, Sudo bool
	// ScreenSharing says a Mac's Screen Sharing is on.
	ScreenSharing bool
	// OS and OSLike are ID and ID_LIKE from /etc/os-release.
	OS, OSLike string
	// Virtual is what the machine has for a virtual desktop.
	Virtual Virtual
	// Wayland is what a Wayland desktop has, when Bield logs in as its user.
	Wayland Wayland
}

// parseStatus reads statusScript's output.
func parseStatus(out []byte) Status {
	var st Status
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		key, val, ok := strings.Cut(sc.Text(), "=")
		if !ok {
			continue
		}
		switch key {
		case "system":
			st.System = val
		case "machine":
			st.Machine = val
		case "user":
			st.User = val
		case "type":
			st.Type = val
		case "display":
			st.Display = val
		case "owner":
			st.Owner = val
		case "x11vnc":
			st.X11VNC = val == "1"
		case "video":
			st.Video = val
		case "pm":
			st.PackageManager = val
		case "root":
			st.Root = val == "1"
		case "sudo":
			st.Sudo = val == "1"
		case "screensharing":
			st.ScreenSharing = val == "1"
		case "os":
			st.OS = val
		case "oslike":
			st.OSLike = val
		case "has":
			switch val {
			case "Xvnc":
				st.Virtual.Xvnc = true
			case "xauth":
				st.Virtual.Xauth = true
			case "icewm":
				st.Virtual.IceWM = true
			case "xterm":
				st.Virtual.XTerm = true
			case "wayvnc":
				st.Wayland.WayVNC = true
			case "krdpserver":
				st.Wayland.KRDP = true
			case "grdctl":
				st.Wayland.GRDCtl = true
			case "openssl":
				st.Wayland.OpenSSL = true
			}
		case "kind":
			st.Wayland.Kind = val
		case "desktop":
			st.Wayland.Desktop = val
		case "wayland":
			st.Wayland.Found = val == "1"
		case "grd":
			st.Wayland.GRD.Enabled = val == "enabled"
		case "grdport":
			st.Wayland.GRD.Port, _ = strconv.Atoi(val)
		case "grdviewonly":
			st.Wayland.GRD.ViewOnly = val == "yes"
		case "grdcreds":
			st.Wayland.GRD.Credentials = val == "1"
		case "browser":
			st.Virtual.Browser = val
		case "virtual":
			st.Virtual.Display = val
		case "since":
			st.Virtual.Since, _ = strconv.ParseInt(val, 10, 64)
		case "memory":
			st.Virtual.MemoryKB, _ = strconv.ParseInt(val, 10, 64)
		case "packages":
			st.Virtual.Packages = strings.TrimSpace(val)
		}
	}
	return st
}
