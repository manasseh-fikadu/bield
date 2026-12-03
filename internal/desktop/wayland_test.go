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
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// waylandProcess starts a process with the environment of a program in a
// Wayland session whose desktop is cur, and a socket for its compositor,
// and returns the fake ps that lists only it, so the scripts find it and no
// session of the machine's own.
func waylandProcess(t *testing.T, cur string) (ps, runtimeDir string) {
	t.Helper()
	rd := t.TempDir()
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "unix", filepath.Join(rd, "wayland-1"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	cmd := exec.CommandContext(t.Context(), "sleep", "300")
	cmd.Env = []string{"WAYLAND_DISPLAY=wayland-1", "XDG_RUNTIME_DIR=" + rd, "XDG_CURRENT_DESKTOP=" + cur, "DBUS_SESSION_BUS_ADDRESS=unix:path=" + rd + "/bus"}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	return "#!/bin/sh\necho " + strconv.Itoa(cmd.Process.Pid) + "\n", rd
}

// noProcesses is a fake ps for a machine with no Wayland session running.
const noProcesses = "#!/bin/sh\n"

// fakeGrdctl answers grdctl status from $FAKE/grd, hiding the credentials
// without --show-credentials, as GNOME 48's does, and writes the bus it
// was given to $FAKE/bus.
const fakeGrdctl = `#!/bin/sh
echo "$DBUS_SESSION_BUS_ADDRESS" >"$FAKE/bus"
[ "$1" = status ] || exit 1
if [ "$2" = --show-credentials ]; then
	cat "$FAKE/grd"
else
	sed -e 's/^\(	Username:\) [^(].*/\1 (hidden)/' -e 's/^\(	Password:\) [^(].*/\1 (hidden)/' "$FAKE/grd"
fi
`

func grdStatus(status, viewOnly, user, pass string) string {
	return "RDP:\n\tStatus: " + status + "\n\tPort: 3390\n\tTLS certificate: /home/u/.local/share/gnome-remote-desktop/tls.crt\n" +
		"\tView-only: " + viewOnly + "\n\tNegotiate port: yes\n\tUsername: " + user + "\n\tPassword: " + pass + "\n"
}

// fakeWayVNC writes its arguments to $FAKE/args and its environment's
// WAYLAND_DISPLAY to $FAKE/display, then serves one VNC client on the
// socket it's given, as fakeX11VNC does.
const fakeWayVNC = `#!/bin/sh
printf '%s\n' "$@" >"$FAKE/args"
echo "$WAYLAND_DISPLAY $XDG_RUNTIME_DIR" >"$FAKE/display"
for a in "$@"; do sock=$a; done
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
' "$sock"
`

// fakeKrdpserver offers --plasma in its help, writes its arguments to
// $FAKE/args, and listens on 127.0.0.1 at its --port until it's stopped.
const fakeKrdpserver = `#!/bin/sh
if [ "$1" = --help ]; then
	echo '  --plasma                             Use Plasma protocols instead of XDP'
	exit 0
fi
printf '%s\n' "$@" >"$FAKE/args"
while [ $# -gt 0 ]; do
	case $1 in --port) port=$2; shift ;; esac
	shift
done
exec python3 -c '
import socket, sys, time
s = socket.socket()
s.bind(("127.0.0.1", int(sys.argv[1])))
s.listen()
time.sleep(300)
' "$port"
`

// fakeOpenSSL writes the files it's told to.
const fakeOpenSSL = `#!/bin/sh
while [ $# -gt 0 ]; do
	case $1 in -keyout | -out) echo fake >"$2"; shift ;; esac
	shift
done
`

func waylandSession(name, desktop string) string {
	return session(name, "wayland", "", true) + "Desktop=" + desktop + "\n"
}

func TestWaylandStatus(t *testing.T) {
	requireTools(t)
	t.Parallel()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	me := u.Username
	tests := []struct {
		name     string
		desktop  string
		cur      string
		session  bool
		grd      string
		tools    []string
		wantKind string
		want     Wayland
	}{
		{
			name: "sway with wayvnc", desktop: "sway", cur: "sway", session: true, tools: []string{"wayvnc"},
			want: Wayland{Kind: KindWlroots, Desktop: "sway", Found: true, WayVNC: true},
		},
		{
			name: "GNOME with Desktop Sharing on", desktop: "gnome", cur: "GNOME", session: true,
			grd:  grdStatus("enabled", "no", "alice", "a secret"),
			want: Wayland{Kind: KindGNOME, Desktop: "gnome", Found: true, GRDCtl: true, GRD: GRD{Enabled: true, Port: 3390, Credentials: true}},
		},
		{
			name: "GNOME with it off and no credentials", desktop: "", cur: "ubuntu:GNOME", session: true,
			grd:  grdStatus("disabled", "yes", "(empty)", "(empty)"),
			want: Wayland{Kind: KindGNOME, Desktop: "ubuntu:GNOME", Found: true, GRDCtl: true, GRD: GRD{Port: 3390, ViewOnly: true}},
		},
		{
			name: "KDE with KRdp", desktop: "KDE", cur: "KDE", session: true, tools: []string{"krdpserver", "openssl"},
			want: Wayland{Kind: KindKDE, Desktop: "KDE", Found: true, KRDP: true, OpenSSL: true},
		},
		{
			name: "no program of the session's running", desktop: "Hyprland",
			want: Wayland{Kind: KindWlroots, Desktop: "Hyprland"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ps := noProcesses
			if tt.session {
				ps, _ = waylandProcess(t, tt.cur)
			}
			tools := map[string]string{"ps": ps}
			for _, tool := range tt.tools {
				tools[tool] = "#!/bin/sh\n"
			}
			if tt.grd != "" {
				tools["grdctl"] = fakeGrdctl
			}
			m := machine{loginctl: true, sessions: map[string]string{"2": waylandSession(me, tt.desktop)}, tools: tools, files: map[string]string{"grd": tt.grd}}
			cmd, _ := m.script(t, t.Context(), statusScript)
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("the script failed: %v", err)
			}
			got := parseStatus(out)
			if got.Type != "wayland" || got.Owner != me || got.Wayland != tt.want {
				t.Errorf("the script found %q of %q, %+v; want wayland of %s, %+v\n%s", got.Type, got.Owner, got.Wayland, me, tt.want, out)
			}
			if strings.Contains(string(out), "secret") || strings.Contains(string(out), "alice") {
				t.Errorf("the status says the credentials:\n%s", out)
			}
		})
	}

	t.Run("another user's session isn't looked at", func(t *testing.T) {
		t.Parallel()
		ps, _ := waylandProcess(t, "sway")
		m := machine{loginctl: true, sessions: map[string]string{"2": waylandSession("bob", "sway")}, tools: map[string]string{"ps": ps}}
		cmd, _ := m.script(t, t.Context(), statusScript)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		if got := parseStatus(out); got.Owner != "bob" || got.Wayland != (Wayland{}) {
			t.Errorf("the script found %+v", got)
		}
	})
}

// runStart starts startScript on m and returns its output and input.
func runStart(t *testing.T, ctx context.Context, m machine) (cmd *exec.Cmd, fake string, out *bufio.Reader, in io.WriteCloser, stderr *strings.Builder) {
	t.Helper()
	cmd, fake = m.script(t, ctx, startScript)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr = &strings.Builder{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return cmd, fake, bufio.NewReader(stdout), in, stderr
}

func TestWaylandStart(t *testing.T) {
	requireTools(t)
	t.Parallel()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	me := u.Username

	t.Run("serves wayvnc on a socket for a wlroots compositor", func(t *testing.T) {
		t.Parallel()
		ps, rd := waylandProcess(t, "sway")
		m := machine{loginctl: true, sessions: map[string]string{"2": waylandSession(me, "sway")}, tools: map[string]string{"ps": ps, "wayvnc": fakeWayVNC}}
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		cmd, fake, out, in, stderr := runStart(t, ctx, m)
		path, ok := strings.CutPrefix(readLine(t, out), "socket=")
		if !ok {
			t.Fatalf("the script didn't say where wayvnc listens; stderr: %s", stderr)
		}
		dir := filepath.Dir(path)
		if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
			t.Errorf("the socket's folder: %v, %v; want it only for its user", info, err)
		}
		args, _ := os.ReadFile(filepath.Join(fake, "args"))       //nolint:gosec // G304: the test's own folder.
		display, _ := os.ReadFile(filepath.Join(fake, "display")) //nolint:gosec // G304: the test's own folder.
		want := "-C\n" + dir + "/config\n-S\n" + dir + "/ctl\n-u\n" + path + "\n"
		if string(args) != want {
			t.Errorf("wayvnc's arguments:\n%s\nwant:\n%s", args, want)
		}
		if string(display) != "wayland-1 "+rd+"\n" {
			t.Errorf("wayvnc ran on %q, want wayland-1 in %s", display, rd)
		}
		if config, err := os.ReadFile(filepath.Join(dir, "config")); err != nil || len(config) != 0 { //nolint:gosec // G304: the script's folder.
			t.Errorf("wayvnc's config: %q, %v; want it empty", config, err)
		}
		var d net.Dialer
		conn, err := d.DialContext(ctx, "unix", path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()
		banner := make([]byte, 12)
		if _, err := io.ReadFull(conn, banner); err != nil || string(banner) != "RFB 003.008\n" {
			t.Fatalf("wayvnc said %q, %v", banner, err)
		}
		if _, err := io.WriteString(in, "connected\n"); err != nil {
			t.Fatal(err)
		}
		_ = in.Close()
		if err := cmd.Wait(); err != nil {
			t.Errorf("the script: %v; stderr: %s", err, stderr)
		}
		if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the folder is still there: %v", err)
		}
	})

	t.Run("answers GNOME's credentials and port", func(t *testing.T) {
		t.Parallel()
		ps, rd := waylandProcess(t, "GNOME")
		m := machine{
			loginctl: true, sessions: map[string]string{"2": waylandSession(me, "gnome")},
			tools: map[string]string{"ps": ps, "grdctl": fakeGrdctl}, files: map[string]string{"grd": grdStatus("enabled", "no", "alice", "a secret=1")},
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		cmd, fake, out, in, stderr := runStart(t, ctx, m)
		var got []string
		for len(got) == 0 || !strings.HasPrefix(got[len(got)-1], "rdp=") {
			line := readLine(t, out)
			if line == "" {
				t.Fatalf("the script stopped after %q; stderr: %s", got, stderr)
			}
			got = append(got, line)
		}
		want := []string{"rdpserver=gnome", "rdpuser=alice", "rdppass=a secret=1", "rdp=3390"}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("the script said %q, want %q", got, want)
		}
		if bus, _ := os.ReadFile(filepath.Join(fake, "bus")); string(bus) != "unix:path="+rd+"/bus\n" { //nolint:gosec // G304: the test's own folder.
			t.Errorf("grdctl ran on the bus %q", bus)
		}
		_ = in.Close()
		if err := cmd.Wait(); err != nil {
			t.Errorf("the script: %v; stderr: %s", err, stderr)
		}
	})

	t.Run("starts KRdp on 127.0.0.1 with a one-time password", func(t *testing.T) {
		t.Parallel()
		ps, _ := waylandProcess(t, "KDE")
		m := machine{loginctl: true, sessions: map[string]string{"2": waylandSession(me, "KDE")}, tools: map[string]string{
			"ps": ps, "krdpserver": fakeKrdpserver, "openssl": fakeOpenSSL,
		}}
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		cmd, fake, out, in, stderr := runStart(t, ctx, m)
		lines := map[string]string{}
		for lines["rdp"] == "" {
			line := readLine(t, out)
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				t.Fatalf("the script said %q; stderr: %s", line, stderr)
			}
			lines[k] = v
		}
		if lines["rdpserver"] != "kde" || lines["rdpuser"] != "bield" || !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(lines["rdppass"]) {
			t.Errorf("the script said %v", lines)
		}
		args, _ := os.ReadFile(filepath.Join(fake, "args")) //nolint:gosec // G304: the test's own folder.
		for _, want := range []string{"--plasma\n", "--address\n127.0.0.1\n", "--port\n" + lines["rdp"] + "\n", "-u\nbield\n", "-p\n" + lines["rdppass"] + "\n"} {
			if !strings.Contains(string(args), want) {
				t.Errorf("krdpserver's arguments don't have %q:\n%s", want, args)
			}
		}
		var d net.Dialer
		conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", lines["rdp"]))
		if err != nil {
			t.Fatalf("KRdp isn't listening: %v", err)
		}
		_ = conn.Close()
		_ = in.Close()
		if err := cmd.Wait(); err != nil {
			t.Errorf("the script: %v; stderr: %s", err, stderr)
		}
		deadline := time.Now().Add(10 * time.Second)
		for {
			c, err := d.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", lines["rdp"]))
			if err != nil {
				break
			}
			_ = c.Close()
			if time.Now().After(deadline) {
				t.Fatal("KRdp still listens after the script ended")
			}
			time.Sleep(50 * time.Millisecond)
		}
	})

	for _, tt := range []struct {
		name    string
		owner   string
		desktop string
		session bool
		grd     string
		tools   []string
		code    int
	}{
		{name: "another user's desktop", owner: "bob", desktop: "sway", session: true, code: exitOtherUser},
		{name: "no program of the session's running", desktop: "sway", code: exitWayland},
		{name: "no wayvnc", desktop: "sway", session: true, code: exitNoWayVNC},
		{name: "no grdctl", desktop: "gnome", session: true, code: exitNoGRD},
		{name: "Desktop Sharing off", desktop: "gnome", session: true, grd: grdStatus("disabled", "no", "alice", "x"), code: exitGRDOff},
		{name: "no credentials", desktop: "gnome", session: true, grd: grdStatus("enabled", "no", "(empty)", "(empty)"), code: exitGRDOff},
		{name: "view only", desktop: "gnome", session: true, grd: grdStatus("enabled", "yes", "alice", "x"), code: exitGRDViewOnly},
		{name: "no krdpserver", desktop: "KDE", session: true, tools: []string{"openssl"}, code: exitNoKRDP},
		{name: "no openssl", desktop: "KDE", session: true, tools: []string{"krdpserver"}, code: exitNoOpenSSL},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ps := noProcesses
			if tt.session {
				ps, _ = waylandProcess(t, tt.desktop)
			}
			tools := map[string]string{"ps": ps}
			for _, tool := range tt.tools {
				tools[tool] = "#!/bin/sh\n"
			}
			if tt.grd != "" {
				tools["grdctl"] = fakeGrdctl
			}
			owner := me
			if tt.owner != "" {
				owner = tt.owner
			}
			m := machine{loginctl: true, sessions: map[string]string{"2": waylandSession(owner, tt.desktop)}, tools: tools, files: map[string]string{"grd": tt.grd}}
			cmd, _ := m.script(t, t.Context(), startScript)
			out, err := cmd.Output()
			code := 0
			if exit, ok := errors.AsType[*exec.ExitError](err); ok {
				code = exit.ExitCode()
			}
			if code != tt.code {
				t.Errorf("the script exited %d, %v, want %d\n%s", code, err, tt.code, out)
			}
		})
	}
}
