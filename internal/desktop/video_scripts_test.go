package desktop

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeVideo is bield-desktop, which says how it was started.
const fakeVideo = `#!/bin/sh
if [ "$1" = -version ]; then echo 1.2.3; exit 0; fi
echo "{\"type\":\"ready\",\"message\":\"$* auth=$XAUTHORITY\"}"
cat
`

// tarball packs a program as a release of bield-desktop, and returns its
// path and SHA-256.
func tarball(t *testing.T, program string) (path, sum string) {
	t.Helper()
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	for name, body := range map[string]string{"bield-desktop": program, "LICENSE": "a license"} {
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(t.TempDir(), "d.tar.gz")
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(b.Bytes())
	return path, hex.EncodeToString(h[:])
}

// installed puts a version of bield-desktop in a home.
func installed(t *testing.T, home, version string) string {
	t.Helper()
	dir := filepath.Join(home, ".local/share/bield/desktop", version)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "bield-desktop")
	if err := os.WriteFile(bin, []byte(fakeVideo), 0o700); err != nil { //nolint:gosec // G306: a script to run.
		t.Fatal(err)
	}
	return bin
}

// linkTools adds real tools to a sandbox.
func linkTools(t *testing.T, cmd *exec.Cmd, tools ...string) {
	t.Helper()
	bin := strings.TrimPrefix(cmd.Env[0], "PATH=")
	for _, tool := range tools {
		path, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("%s isn't installed", tool)
		}
		if err := os.Symlink(path, filepath.Join(bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestInstallVideoScript(t *testing.T) {
	requireTools(t)
	t.Parallel()
	path, sum := tarball(t, fakeVideo)
	broken, brokenSum := tarball(t, "#!/bin/sh\necho no such instruction >&2\nexit 1\n")
	tests := []struct {
		name, path, sum, want string
		tools                 []string
		ok                    bool
	}{
		{"installs it in place of another version", path, sum, "Installed bield-desktop 1.2.3", []string{"curl", "sha256sum"}, true},
		{"turns down another file", path, strings.Repeat("0", 64), "didn't install it", []string{"curl", "sha256sum"}, false},
		{"says why it doesn't run", broken, brokenSum, "no such instruction", []string{"curl", "sha256sum"}, false},
		{"says it couldn't download it", "/nowhere", sum, "couldn't download", []string{"curl", "sha256sum"}, false},
		{"needs curl or wget", path, sum, "Neither curl nor wget", []string{"sha256sum"}, false},
		{"needs a way to check it", path, sum, "can't check the download", []string{"curl"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := machine{args: []string{"1.2.3", "file://" + tt.path, tt.sum}}
			cmd, home := m.script(t, t.Context(), installVideoScript)
			linkTools(t, cmd, append(tt.tools, "tar", "gzip", "mv")...)
			old := installed(t, home, "1.0.0")
			out, err := cmd.Output()
			if (err == nil) != tt.ok || !strings.Contains(string(out), tt.want) {
				t.Errorf("the script ended with %v and said %q, want %q", err, out, tt.want)
			}
			videos := filepath.Join(home, ".local/share/bield/desktop")
			left, _ := filepath.Glob(videos + "/.install.*")
			if len(left) > 0 {
				t.Errorf("it left %q", left)
			}
			_, oldErr := os.Stat(old)
			_, newErr := os.Stat(filepath.Join(videos, "1.2.3/bield-desktop"))
			if tt.ok != (newErr == nil) || tt.ok == (oldErr == nil) {
				t.Errorf("the new version: %v; the old one: %v", newErr, oldErr)
			}

			status, _ := machine{}.script(t, t.Context(), statusScript)
			status.Env[1] = cmd.Env[1]
			said, err := status.Output()
			if err != nil {
				t.Fatal(err)
			}
			want := "1.0.0"
			if tt.ok {
				want = "1.2.3"
			}
			if st := parseStatus(said); st.Video != want || st.Machine == "" {
				t.Errorf("the status says video %q on %q, want %q", st.Video, st.Machine, want)
			}
		})
	}
}

func TestRemoveVideoScript(t *testing.T) {
	requireTools(t)
	t.Parallel()
	cmd, home := machine{}.script(t, t.Context(), removeVideoScript)
	installed(t, home, "1.2.3")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("the script failed: %v: %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(home, ".local/share/bield")); !os.IsNotExist(err) {
		t.Errorf("the folder is still there: %v", err)
	}
}

func TestStartVideoScript(t *testing.T) {
	requireTools(t)
	t.Parallel()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	me := u.Username
	tests := []struct {
		name    string
		m       machine
		version string
		code    int
		out     string
	}{
		{"an X11 desktop", machine{loginctl: true, sessions: map[string]string{"2": session(me, "x11", ":7", true)}, tools: map[string]string{"ps": noProcesses}},
			"1.2.3", 0, "-display :7 auth="},
		{"an X11 desktop with an .Xauthority", machine{loginctl: true, sessions: map[string]string{"2": session(me, "x11", ":7", true)}, tools: map[string]string{"ps": noProcesses}, files: map[string]string{".Xauthority": ""}},
			"1.2.3", 0, ".Xauthority"},
		{"another version", machine{loginctl: true, sessions: map[string]string{"2": session(me, "x11", ":7", true)}}, "1.2.4", exitNoVideo, ""},
		{"Wayland", machine{loginctl: true, sessions: map[string]string{"2": session(me, "wayland", "", true)}}, "1.2.3", exitWayland, ""},
		{"no desktop, and no virtual desktop", machine{loginctl: true}, "1.2.3", exitNoVirtual, ""},
	}
	if u.Uid != "0" {
		tests = append(tests, struct {
			name    string
			m       machine
			version string
			code    int
			out     string
		}{"another user's", machine{loginctl: true, sessions: map[string]string{"2": session("bob", "x11", ":7", true)}}, "1.2.3", exitOtherUser, "owner=bob"})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.m.args = []string{tt.version, "1280", "800"}
			cmd, home := tt.m.script(t, t.Context(), startVideoScript)
			installed(t, home, "1.2.3")
			out, _ := cmd.Output()
			if code := cmd.ProcessState.ExitCode(); code != tt.code || !strings.Contains(string(out), tt.out) {
				t.Errorf("the script ended with %d and said %q, want %d and %q", code, out, tt.code, tt.out)
			}
		})
	}
}

// The virtual desktop starts for real, if this machine has it.
func TestStartVideoScript_virtual(t *testing.T) {
	requireTools(t)
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	m := machine{args: []string{"1.2.3", "1000", "700"}, tools: map[string]string{"icewm": "#!/bin/sh\nexec sleep 60\n", "icewm-session": "#!/bin/sh\nexec sleep 60\n", "xterm": "#!/bin/sh\nexec sleep 60\n"}}
	// The X sockets are the machine's own, since Xvnc makes one there, but a
	// server that runs already, such as another test's, isn't its desktop.
	cmd, home := m.script(t, ctx, startVideoScript)
	cmd.Args[2] = strings.ReplaceAll(startVideoScript, "/tmp/.X11-unix/X*", filepath.Join(home, "x11", "X*"))
	linkTools(t, cmd, "Xvnc", "xauth", "tee", "ln", "hostname", "xkbcomp", "stat", "kill", "readlink", "nohup")
	installed(t, home, "1.2.3")
	t.Cleanup(func() {
		stop, _ := m.script(t, context.WithoutCancel(t.Context()), stopScript)
		stop.Env = cmd.Env
		_ = stop.Run()
	})
	for _, again := range []bool{false, true} {
		run := exec.CommandContext(ctx, cmd.Args[0], cmd.Args[1:]...) //nolint:gosec // G204: the script under test.
		run.Env = cmd.Env
		run.Stdin = strings.NewReader("{\"type\":\"offer\"}\n")
		var stderr strings.Builder
		run.Stderr = &stderr
		out, err := run.Output()
		if err != nil {
			t.Fatalf("the script failed: %v: %s%s", err, out, stderr.String())
		}
		said := string(out)
		if strings.Contains(said, "started=1\n") == again || !strings.HasPrefix(strings.TrimPrefix(said, "started=1\n"), "virtual=:") ||
			!strings.Contains(said, "-virtual auth=/tmp/bield-vdesk.") || strings.Contains(said, "socket=") || !strings.HasSuffix(said, "{\"type\":\"offer\"}\n") {
			t.Errorf("again %v: the script said %q", again, said)
		}
	}
}
