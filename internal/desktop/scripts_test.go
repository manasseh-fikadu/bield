package desktop

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fakeLoginctl answers list-sessions with the files in $FAKE/sessions, one
// session each, and show-session with the file's lines.
const fakeLoginctl = `#!/bin/sh
case $1 in
list-sessions)
	for f in "$FAKE"/sessions/*; do [ -f "$f" ] && echo "${f##*/} 1000 someone seat0 tty2"; done
	;;
show-session) cat "$FAKE/sessions/$2" ;;
esac
`

// fakeX11VNC writes its arguments to $FAKE/args, then serves one VNC client
// on its -unixsock: it says the version and echoes what it's sent.
const fakeX11VNC = `#!/bin/sh
printf '%s\n' "$@" >"$FAKE/args"
while [ $# -gt 0 ]; do
	case $1 in -unixsock) sock=$2; shift ;; esac
	shift
done
exec python3 -c '
import socket, sys
s = socket.socket(socket.AF_UNIX)
s.bind(sys.argv[1])
s.listen()
c, _ = s.accept()
c.sendall(b"RFB 003.008\n")
while True:
    b = c.recv(4096)
    if not b:
        break
    c.sendall(b)
' "$sock"
`

// sandbox returns a PATH with only the tools the scripts use, from this
// machine, and loginctl and x11vnc if asked for, as fakes, and the scripts
// in extra, by name.
func sandbox(t *testing.T, loginctl, x11vnc bool, extra map[string]string) string {
	t.Helper()
	bin := t.TempDir()
	for _, tool := range []string{
		"sh", "id", "awk", "ps", "tr", "head", "tail", "mktemp", "rm", "sleep", "cat", "uname", "getent", "cut", "python3", "sudo",
		"setsid", "od", "date", "mkdir", "rmdir", "chmod", "cp", "grep", "sed", "env",
	} {
		path, err := exec.LookPath(tool)
		if err != nil {
			continue
		}
		if err := os.Symlink(path, filepath.Join(bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{"loginctl": fakeLoginctl, "x11vnc": fakeX11VNC} {
		if (name == "loginctl" && !loginctl) || (name == "x11vnc" && !x11vnc) {
			continue
		}
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil { //nolint:gosec // G306: a script to run.
			t.Fatal(err)
		}
	}
	for name, body := range extra {
		// A fake takes the place of the real tool, rather than writing
		// through its link.
		_ = os.Remove(filepath.Join(bin, name))
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil { //nolint:gosec // G306: a script to run.
			t.Fatal(err)
		}
	}
	return bin
}

// machine is what the scripts find: sessions in logind, by ID, as
// show-session prints them, and X sockets.
type machine struct {
	loginctl, x11vnc bool
	sessions         map[string]string
	// sockets are the X servers in /tmp/.X11-unix, by number.
	sockets []string
	// tools are more programs, as scripts by name, and args the script's
	// arguments.
	tools map[string]string
	args  []string
	// files are more files in $FAKE, by name.
	files map[string]string
}

// script returns a command that runs script on m, with fake as $FAKE, and
// the X sockets in a folder of the test's own.
func (m machine) script(t *testing.T, ctx context.Context, script string) (*exec.Cmd, string) {
	t.Helper()
	fake := t.TempDir()
	if err := os.Mkdir(filepath.Join(fake, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	for id, body := range m.sessions {
		if err := os.WriteFile(filepath.Join(fake, "sessions", id), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range m.files {
		if err := os.WriteFile(filepath.Join(fake, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	xdir := filepath.Join(fake, "x11")
	if err := os.Mkdir(xdir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, n := range m.sockets {
		var lc net.ListenConfig
		ln, err := lc.Listen(t.Context(), "unix", filepath.Join(xdir, "X"+n))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ln.Close() })
	}
	script = strings.ReplaceAll(script, "/tmp/.X11-unix", xdir)
	cmd := exec.CommandContext(ctx, "sh", append([]string{"-c", script, "sh"}, m.args...)...) //nolint:gosec // G204: the scripts under test.
	cmd.Env = []string{"PATH=" + sandbox(t, m.loginctl, m.x11vnc, m.tools), "HOME=" + fake, "FAKE=" + fake}
	return cmd, fake
}

func session(name, typ, display string, active bool) string {
	a := "no"
	if active {
		a = "yes"
	}
	return "Name=" + name + "\nType=" + typ + "\nDisplay=" + display + "\nActive=" + a + "\nRemote=no\nClass=user\n"
}

func requireTools(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the scripts are for Linux")
	}
	for _, tool := range []string{"python3", "ps", "awk"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s isn't installed", tool)
		}
	}
}

func TestStatusScript(t *testing.T) {
	requireTools(t)
	t.Parallel()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	me := u.Username
	tests := []struct {
		name string
		m    machine
		want Status
	}{
		{
			name: "an active X11 session of the user's",
			m:    machine{loginctl: true, x11vnc: true, sessions: map[string]string{"2": session(me, "x11", ":0", true)}},
			want: Status{Type: "x11", Display: ":0", Owner: me, X11VNC: true},
		},
		{
			name: "the active session comes first",
			m: machine{loginctl: true, sessions: map[string]string{
				"2": session(me, "x11", ":1", false),
				"3": session("bob", "wayland", "", true),
			}},
			want: Status{Type: "wayland", Owner: "bob"},
		},
		{
			name: "then the user's own",
			m: machine{loginctl: true, sessions: map[string]string{
				"2": session("bob", "x11", ":0", false),
				"3": session(me, "x11", ":1", false),
			}},
			want: Status{Type: "x11", Display: ":1", Owner: me},
		},
		{
			name: "SSH logins, consoles and greeters aren't desktops",
			m: machine{loginctl: true, sessions: map[string]string{
				"2": session(me, "tty", "", true),
				"3": strings.Replace(session(me, "x11", ":0", true), "Remote=no", "Remote=yes", 1),
				"4": strings.Replace(session("gdm", "x11", ":1", true), "Class=user", "Class=greeter", 1),
			}},
		},
		{
			name: "an X server of the user's own, without logind",
			m:    machine{sockets: []string{"5"}},
			want: Status{Type: "x11", Display: ":5", Owner: me},
		},
		{
			name: "no desktop at all",
			m:    machine{loginctl: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cmd, _ := tt.m.script(t, t.Context(), statusScript)
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("the script failed: %v", err)
			}
			got := parseStatus(out)
			if got.System != "Linux" || got.User != me {
				t.Errorf("system %q and user %q, want Linux and %s", got.System, got.User, me)
			}
			got.System, got.Machine, got.User, got.PackageManager, got.Root, got.Sudo, got.OS, got.OSLike = "", "", "", "", false, false, "", ""
			if got != tt.want {
				t.Errorf("the script found %+v, want %+v\n%s", got, tt.want, out)
			}
		})
	}
}

func TestStartScript(t *testing.T) {
	requireTools(t)
	t.Parallel()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	me := u.Username

	t.Run("serves x11vnc on a socket until its input ends", func(t *testing.T) {
		t.Parallel()
		m := machine{loginctl: true, x11vnc: true, sessions: map[string]string{"2": session(me, "x11", ":7", true)}}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		cmd, fake := m.script(t, ctx, startScript)
		stdin, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		var stderr strings.Builder
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		out := bufio.NewReader(stdout)
		path, ok := strings.CutPrefix(readLine(t, out), "socket=")
		if !ok {
			t.Fatalf("the script didn't say where x11vnc listens; stderr: %s", stderr.String())
		}
		dir := filepath.Dir(path)
		if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
			t.Errorf("the socket's folder: %v, %v; want it only for its user", info.Mode(), err)
		}
		args, err := os.ReadFile(filepath.Join(fake, "args")) //nolint:gosec // G304: the test's own folder.
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"-unixsock\n" + path, "-rfbport\n0", "-rfbportv6\n0", "-display\n:7", "-ncache\n0", "-once", "-nopw", "-norc", "-noremote"} {
			if !strings.Contains(string(args), want+"\n") {
				t.Errorf("x11vnc's arguments don't have %q:\n%s", want, args)
			}
		}
		var d net.Dialer
		conn, err := d.DialContext(ctx, "unix", path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()
		banner := make([]byte, 12)
		if _, err := io.ReadFull(conn, banner); err != nil || string(banner) != "RFB 003.008\n" {
			t.Fatalf("x11vnc said %q, %v", banner, err)
		}
		if _, err := io.WriteString(stdin, "connected\n"); err != nil {
			t.Fatal(err)
		}
		// The socket goes once the hub is connected, and the stream stays.
		deadline := time.Now().Add(10 * time.Second)
		for {
			if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the socket is still there")
			}
			time.Sleep(20 * time.Millisecond)
		}
		if _, err := io.WriteString(conn, "ping"); err != nil {
			t.Fatal(err)
		}
		echo := make([]byte, 4)
		if _, err := io.ReadFull(conn, echo); err != nil || string(echo) != "ping" {
			t.Errorf("the stream echoed %q, %v", echo, err)
		}
		_ = stdin.Close()
		if err := cmd.Wait(); err != nil {
			t.Errorf("the script ended with %v; stderr: %s", err, stderr.String())
		}
		if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the socket's folder is still there: %v", err)
		}
		// x11vnc stopped, so the stream ends.
		if _, err := io.ReadAll(conn); err != nil {
			t.Errorf("reading the rest of the stream: %v", err)
		}
	})

	tests := []struct {
		name string
		m    machine
		code int
		out  string
	}{
		{"Wayland", machine{loginctl: true, x11vnc: true, sessions: map[string]string{"2": session(me, "wayland", "", true)}, tools: map[string]string{"ps": noProcesses}}, exitWayland, ""},
		{"no desktop, and no virtual desktop", machine{loginctl: true, x11vnc: true}, exitNoVirtual, ""},
		{"another user's", machine{loginctl: true, x11vnc: true, sessions: map[string]string{"2": session("bob", "x11", ":0", true)}}, exitOtherUser, "owner=bob"},
		{"no x11vnc", machine{loginctl: true, sessions: map[string]string{"2": session(me, "x11", ":0", true)}}, exitNoX11VNC, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if me == "root" && tt.code == exitOtherUser {
				t.Skip("root opens anyone's desktop")
			}
			cmd, _ := tt.m.script(t, t.Context(), startScript)
			out, err := cmd.Output()
			exit, ok := errors.AsType[*exec.ExitError](err)
			if !ok || exit.ExitCode() != tt.code || strings.TrimSpace(string(out)) != tt.out {
				t.Errorf("the script ended with %v and said %q, want status %d and %q", err, out, tt.code, tt.out)
			}
		})
	}
}

// The start script scales the screen down to fit in its arguments, keeping
// its shape, with what the machine has to say how big the screen is.
func TestStartScript_scale(t *testing.T) {
	requireTools(t)
	t.Parallel()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	// Each fake says the screen is 3000x2000, as its real one prints it, if
	// it's asked about display :7.
	xdpyinfo := `#!/bin/sh
[ "$DISPLAY" = :7 ] || exit 1
printf 'name of display:    :7\nscreen #0:\n  dimensions:    3000x2000 pixels (762x508 millimeters)\n'
`
	xrandr := `#!/bin/sh
[ "$DISPLAY" = :7 ] || exit 1
echo 'Screen 0: minimum 320 x 200, current 3000 x 2000, maximum 16384 x 16384'
echo 'eDP-1 connected primary 3000x2000+0+0 (normal left inverted right x axis y axis) 260mm x 173mm'
`
	xwininfo := `#!/bin/sh
[ "$DISPLAY" = :7 ] || exit 1
printf 'xwininfo: Window id: 0x5a5 (the root window) (has no name)\n\n  Width: 3000\n  Height: 2000\n'
`
	awk, err := exec.LookPath("awk")
	if err != nil {
		t.Fatal(err)
	}
	// Prints numbers as in a locale with a decimal comma.
	commaAwk := `#!/bin/sh
[ "$LC_ALL" = C ] && exec ` + awk + ` "$@"
` + awk + ` "$@" | tr . ,
`
	tests := []struct {
		name  string
		tools map[string]string
		args  []string
		scale string
	}{
		{"half", map[string]string{"xdpyinfo": xdpyinfo}, []string{"1500", "1200"}, "0.500"},
		{"the height decides", map[string]string{"xdpyinfo": xdpyinfo}, []string{"2400", "1000"}, "0.500"},
		{"a decimal comma", map[string]string{"xdpyinfo": xdpyinfo, "awk": commaAwk}, []string{"1920", "1280"}, "0.640"},
		{"xrandr", map[string]string{"xrandr": xrandr}, []string{"1200", "800"}, "0.400"},
		{"xwininfo", map[string]string{"xwininfo": xwininfo}, []string{"1200", "800"}, "0.400"},
		{"not below a quarter", map[string]string{"xdpyinfo": xdpyinfo}, []string{"390", "260"}, "0.250"},
		{"nearly its own size", map[string]string{"xdpyinfo": xdpyinfo}, []string{"2800", "1900"}, ""},
		{"bigger", map[string]string{"xdpyinfo": xdpyinfo}, []string{"4000", "3000"}, ""},
		{"no size asked for", map[string]string{"xdpyinfo": xdpyinfo}, nil, ""},
		{"not numbers", map[string]string{"xdpyinfo": xdpyinfo}, []string{"1500", "1000;x"}, ""},
		{"nothing says the screen's size", nil, []string{"1500", "1000"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := machine{
				loginctl: true, x11vnc: true, tools: tt.tools, args: tt.args,
				sessions: map[string]string{"2": session(u.Username, "x11", ":7", true)},
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			cmd, fake := m.script(t, ctx, startScript)
			stdin, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				_ = stdin.Close()
				_ = cmd.Wait()
			}()
			if line := readLine(t, bufio.NewReader(stdout)); !strings.HasPrefix(line, "socket=") {
				t.Fatalf("the script said %q", line)
			}
			args, err := os.ReadFile(filepath.Join(fake, "args")) //nolint:gosec // G304: the test's own folder.
			if err != nil {
				t.Fatal(err)
			}
			got := ""
			if _, rest, ok := strings.Cut(string(args), "-scale\n"); ok {
				got, _, _ = strings.Cut(rest, "\n")
			}
			if got != tt.scale {
				t.Errorf("-scale %q, want %q; x11vnc's arguments:\n%s", got, tt.scale, args)
			}
		})
	}
}

func TestStartScript_hungServer(t *testing.T) {
	requireTools(t)
	t.Parallel()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	me := u.Username
	ps, _ := waylandProcess(t, "sway")
	hung := func(server string) string {
		return strings.Replace(server, "#!/bin/sh\n", "#!/bin/sh\ntrap '' TERM\n", 1)
	}
	for _, tt := range []struct {
		name string
		m    machine
	}{
		{"x11vnc", machine{loginctl: true, sessions: map[string]string{"2": session(me, "x11", ":7", true)}, tools: map[string]string{"x11vnc": hung(fakeX11VNC)}}},
		{"wayvnc", machine{loginctl: true, sessions: map[string]string{"2": waylandSession(me, "sway")}, tools: map[string]string{"ps": ps, "wayvnc": hung(fakeWayVNC)}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			cmd, _, out, in, stderr := runStart(t, ctx, tt.m)
			path, ok := strings.CutPrefix(readLine(t, out), "socket=")
			if !ok {
				t.Fatalf("the script didn't say where it listens; stderr: %s", stderr)
			}
			var d net.Dialer
			conn, err := d.DialContext(ctx, "unix", path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			if _, err := io.ReadFull(conn, make([]byte, 12)); err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(in, "connected\n"); err != nil {
				t.Fatal(err)
			}
			_ = in.Close()
			// A server that still runs keeps the connection open, and also the
			// script's stderr, which Wait would wait for.
			_ = conn.SetReadDeadline(time.Now().Add(20 * time.Second))
			if _, err := conn.Read(make([]byte, 1)); errors.Is(err, os.ErrDeadlineExceeded) {
				_ = conn.Close()
				t.Error("the server still runs after the desktop closed")
			}
			if err := cmd.Wait(); err != nil {
				t.Errorf("the script: %v; stderr: %s", err, stderr)
			}
			if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the folder is still there: %v", err)
			}
		})
	}
}

// readLine reads a line from r, or fails the test after a while.
func readLine(t *testing.T, r *bufio.Reader) string {
	t.Helper()
	got := make(chan string, 1)
	go func() {
		line, _ := r.ReadString('\n')
		got <- strings.TrimRight(line, "\n")
	}()
	select {
	case line := <-got:
		return line
	case <-time.After(30 * time.Second):
		t.Fatal("no line in 30 seconds")
		return ""
	}
}

// macTools fake a Mac: uname says Darwin, stat says alice is at the screen,
// and netstat prints $FAKE/netstat, as macOS's netstat -an -p tcp does.
func macTools() map[string]string {
	return map[string]string{
		"uname":   "#!/bin/sh\necho Darwin\n",
		"stat":    "#!/bin/sh\n[ \"$1 $2 $3\" = '-f %Su /dev/console' ] && echo alice\n",
		"netstat": "#!/bin/sh\n[ \"$*\" = '-an -p tcp' ] && cat \"$FAKE/netstat\" 2>/dev/null\n",
	}
}

// macNetstat is what netstat says on a Mac with Screen Sharing on.
const macNetstat = `Active Internet connections (including servers)
Proto Recv-Q Send-Q  Local Address          Foreign Address        (state)
tcp4       0      0  100.101.1.2.22         100.72.134.0.51234     ESTABLISHED
tcp6       0      0  *.5900                 *.*                    LISTEN
tcp4       0      0  *.5900                 *.*                    LISTEN
tcp4       0      0  127.0.0.1.15900        *.*                    LISTEN
`

func TestScripts_mac(t *testing.T) {
	requireTools(t)
	t.Parallel()
	tests := []struct {
		name    string
		netstat string
		status  Status
		code    int
		say     string
	}{
		{
			name:    "Screen Sharing on",
			netstat: macNetstat,
			status:  Status{System: "Darwin", Owner: "alice", ScreenSharing: true},
			say:     "screensharing=1\n",
		},
		{
			name:    "Screen Sharing off",
			netstat: strings.ReplaceAll(macNetstat, "*.5900 ", "*.5901 "),
			status:  Status{System: "Darwin", Owner: "alice"},
			code:    exitScreenSharing,
		},
		{
			name:    "only something else on a port ending in 5900",
			netstat: "tcp4       0      0  127.0.0.1.15900        *.*                    LISTEN\n",
			status:  Status{System: "Darwin", Owner: "alice"},
			code:    exitScreenSharing,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := machine{tools: macTools(), args: []string{"1280", "800"}}

			cmd, fake := m.script(t, t.Context(), statusScript)
			if err := os.WriteFile(filepath.Join(fake, "netstat"), []byte(tt.netstat), 0o600); err != nil {
				t.Fatal(err)
			}
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("the status script failed: %v", err)
			}
			got := parseStatus(out)
			got.User, got.Root, got.Sudo, got.OS, got.OSLike = "", false, false, "", ""
			if got != tt.status {
				t.Errorf("the status script found %+v, want %+v\n%s", got, tt.status, out)
			}

			cmd, fake = m.script(t, t.Context(), startScript)
			if err := os.WriteFile(filepath.Join(fake, "netstat"), []byte(tt.netstat), 0o600); err != nil {
				t.Fatal(err)
			}
			out, err = cmd.Output()
			code := 0
			if exit, ok := errors.AsType[*exec.ExitError](err); ok {
				code = exit.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			if code != tt.code || string(out) != tt.say {
				t.Errorf("the start script said %q and exited %d, want %q and %d", out, code, tt.say, tt.code)
			}
		})
	}
}

// fakeXvnc writes its arguments to $FAKE/xvnc-args, and serves VNC clients
// on its -rfbunixpath: it says the version and echoes what it's sent.
const fakeXvnc = `#!/bin/sh
printf '%s\n' "$@" >"$FAKE/xvnc-args"
while [ $# -gt 0 ]; do
	case $1 in -rfbunixpath) sock=$2; shift ;; esac
	shift
done
exec python3 -c '
import socket, sys, threading
s = socket.socket(socket.AF_UNIX)
s.bind(sys.argv[1])
s.listen()
def serve(c):
    c.sendall(b"RFB 003.008\n")
    while True:
        b = c.recv(4096)
        if not b:
            break
        c.sendall(b)
while True:
    c, _ = s.accept()
    threading.Thread(target=serve, args=(c,), daemon=True).start()
' "$sock"
`

// fakeXauth writes the cookie to the file after -f.
const fakeXauth = `#!/bin/sh
[ "$1" = -f ] && [ "$3" = add ] && echo "$4 $6" >"$2"
`

// The virtual desktop starts once, goes on running after the script that
// started it ends, and stops.
func TestVirtualScripts(t *testing.T) {
	requireTools(t)
	for _, tool := range []string{"setsid", "od"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s isn't installed", tool)
		}
	}
	t.Parallel()
	m := machine{loginctl: true, tools: map[string]string{"Xvnc": fakeXvnc, "xauth": fakeXauth}, args: []string{"1024", "700"}}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd, fake := m.script(t, ctx, statusScript)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	st := parseStatus(out)
	if !st.IsVirtual() || st.Virtual.Running() || !st.Virtual.Xvnc || !st.Virtual.Xauth || st.Virtual.IceWM {
		t.Fatalf("before it starts, the status is %+v\n%s", st, out)
	}

	// run runs script on the same machine: the same $HOME and fakes.
	run := func(script string) (string, error) {
		c, _ := m.script(t, ctx, script)
		c.Env = cmd.Env
		got, err := c.Output()
		if exit, ok := errors.AsType[*exec.ExitError](err); ok {
			err = errors.New(err.Error() + ": " + string(exit.Stderr))
		}
		return string(got), err
	}
	t.Cleanup(func() { _, _ = run(stopScript) })

	said, err := run(startScript)
	if err != nil {
		t.Fatalf("the start script failed: %v", err)
	}
	if !strings.HasPrefix(said, "started=1\nvirtual=:10\nsocket=/tmp/bield-vdesk.") {
		t.Fatalf("the start script said %q", said)
	}
	_, path, _ := strings.Cut(strings.TrimSpace(said), "socket=")
	args, err := os.ReadFile(filepath.Join(fake, "xvnc-args")) //nolint:gosec // G304: the test's own folder.
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{":10", "-rfbunixpath\n" + path, "-rfbunixmode\n0600", "-rfbport\n-1", "-SecurityTypes\nNone", "-geometry\n1024x700", "-auth\n" + filepath.Dir(path) + "/xauthority"} {
		if !strings.Contains(string(args), want+"\n") {
			t.Errorf("Xvnc's arguments don't have %q:\n%s", want, args)
		}
	}
	if info, err := os.Stat(filepath.Dir(path)); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the run folder: %v, %v; want it only for its user", info, err)
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		t.Fatal(err)
	}
	banner := make([]byte, 12)
	if _, err := io.ReadFull(conn, banner); err != nil || string(banner) != "RFB 003.008\n" {
		t.Errorf("Xvnc said %q, %v", banner, err)
	}
	_ = conn.Close()

	said, err = run(statusScript)
	if err != nil {
		t.Fatal(err)
	}
	st = parseStatus([]byte(said))
	if st.Virtual.Display != ":10" || st.Virtual.Since == 0 || st.Virtual.MemoryKB <= 0 || st.Type != "" {
		t.Errorf("while it runs, the status is %+v\n%s", st, said)
	}

	if said, err = run(startScript); err != nil || said != "virtual=:10\nsocket="+path+"\n" {
		t.Errorf("starting it again said %q, %v; want where it runs", said, err)
	}

	if said, err = run(stopScript); err != nil || said != "stopped=1\n" {
		t.Errorf("the stop script said %q, %v", said, err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the run folder is still there: %v", err)
	}
	if _, err := d.DialContext(ctx, "unix", path); err == nil {
		t.Error("Xvnc still listens")
	}
	said, err = run(statusScript)
	if err != nil || parseStatus([]byte(said)).Virtual.Running() {
		t.Errorf("after it stopped, the status says %q, %v", said, err)
	}
	if said, err = run(stopScript); err != nil || said != "" {
		t.Errorf("stopping it again said %q, %v", said, err)
	}
}
