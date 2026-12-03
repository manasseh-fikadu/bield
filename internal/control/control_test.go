package control

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/ssh"
)

// machine runs the scripts with sh on this machine, with only the tools in
// tools and the fakes in fakes on the PATH, and $FAKE a folder of the test's
// own.
type machine struct {
	t     *testing.T
	bin   string
	fake  string
	env   []string
	calls int
	// edit changes each script before it runs.
	edit func(string) string
}

func newMachine(t *testing.T, fakes map[string]string, env ...string) *machine {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the tests run the scripts on Linux")
	}
	m := &machine{t: t, bin: t.TempDir(), fake: t.TempDir()}
	for _, tool := range []string{"sh", "cat", "sed", "awk", "getconf", "tr", "ps", "kill"} {
		p, err := exec.LookPath(tool)
		if err != nil {
			continue
		}
		if err := os.Symlink(p, filepath.Join(m.bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range fakes {
		if err := os.WriteFile(filepath.Join(m.bin, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil { //nolint:gosec // G306: a script to run.
			t.Fatal(err)
		}
	}
	m.env = append([]string{"PATH=" + m.bin, "FAKE=" + m.fake, "HOME=" + m.fake}, env...)
	return m
}

func (m *machine) Exec(ctx context.Context, _ string, script string, args ...string) (ssh.Result, error) {
	m.calls++
	if m.edit != nil {
		script = m.edit(script)
	}
	cmd := exec.CommandContext(ctx, "sh", append([]string{"-c", script, "sh"}, args...)...) //nolint:gosec // G204: the scripts under test.
	cmd.Env = m.env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	if ee, ok := errors.AsType[*exec.ExitError](err); ok {
		code, err = ee.ExitCode(), nil
	}
	return ssh.Result{Code: code, Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}, err
}

// log returns what the fakes logged to $FAKE/log, one call to a line.
func (m *machine) log() []string {
	b, _ := os.ReadFile(filepath.Join(m.fake, "log"))
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

const (
	fakeID = `case $1 in -u) echo "${FAKE_UID:-1000}" ;; -un) echo "${FAKE_USER:-alice}" ;; esac`
	// fakeSystemctl logs its arguments, and fails as systemctl does for a
	// unit called missing.service.
	fakeSystemctl = `echo "systemctl $*" >>"$FAKE/log"
case "$*" in *missing.service*) echo "Failed to stop missing.service: Unit missing.service not loaded." >&2; exit 5 ;; esac`
	fakeSudo = `[ "$1" = -n ] || { echo "sudo without -n" >&2; exit 99; }
shift
echo "sudo $*" >>"$FAKE/log"
exec "$@"`
	fakeSudoAsks    = `echo "sudo: a password is required" >&2; exit 1`
	fakeSudoRefused = `echo "Sorry, user alice is not allowed to execute '/usr/bin/systemctl stop nginx.service' as root on box." >&2; exit 1`
)

func TestUnit(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name       string
		unit, user string
		action     UnitAction
		sudo       string
		noSystemd  bool
		env        []string
		want       []string
		wantErr    error
		wantMsg    string
	}{
		{
			name: "root", unit: "nginx", action: Stop, env: []string{"FAKE_UID=0"},
			want: []string{"systemctl --no-ask-password stop -- nginx.service"},
		},
		{
			name: "with sudo", unit: "nginx.service", action: Restart, sudo: fakeSudo,
			want: []string{"sudo systemctl --no-ask-password restart -- nginx.service", "systemctl --no-ask-password restart -- nginx.service"},
		},
		{name: "sudo wants a password", unit: "nginx", action: Stop, sudo: fakeSudoAsks, wantErr: ErrSudoPassword},
		{name: "sudo refuses", unit: "nginx", action: Stop, sudo: fakeSudoRefused, wantErr: ErrSudoRefused},
		{name: "no sudo", unit: "nginx", action: Stop, wantErr: ErrNoSudo},
		{name: "no systemd", unit: "nginx", action: Stop, noSystemd: true, wantErr: ErrNoSystemd},
		{
			name: "own user service", unit: "syncthing", user: "alice", action: Restart,
			want: []string{"systemctl --user --no-ask-password restart -- syncthing.service"},
		},
		{
			name: "another user's service", unit: "syncthing", user: "bob", action: Stop, sudo: fakeSudo,
			want: []string{
				"sudo systemctl --user --machine=bob@ --no-ask-password stop -- syncthing.service",
				"systemctl --user --machine=bob@ --no-ask-password stop -- syncthing.service",
			},
		},
		{
			name: "systemctl fails", unit: "missing", action: Stop, env: []string{"FAKE_UID=0"},
			wantMsg: "Unit missing.service not loaded.",
		},
		{name: "bad unit", unit: "a b", action: Stop, wantErr: ErrBadUnit},
		{name: "option for a unit", unit: "--now", action: Stop, wantErr: ErrBadUnit},
		{name: "bad user", unit: "nginx", user: "bob; reboot", action: Stop, wantErr: ErrBadUser},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fakes := map[string]string{"id": fakeID}
			if !tt.noSystemd {
				fakes["systemctl"] = fakeSystemctl
			}
			if tt.sudo != "" {
				fakes["sudo"] = tt.sudo
			}
			m := newMachine(t, fakes, tt.env...)
			err := Unit(t.Context(), m, "box", tt.unit, tt.user, tt.action)
			switch {
			case tt.wantErr != nil:
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("Unit = %v, want %v", err, tt.wantErr)
				}
				return
			case tt.wantMsg != "":
				f, ok := errors.AsType[*CommandError](err)
				if !ok || f.Msg != "Failed to stop missing.service: "+tt.wantMsg {
					t.Fatalf("Unit = %v, want a failure saying %q", err, tt.wantMsg)
				}
				return
			case err != nil:
				t.Fatalf("Unit = %v", err)
			}
			if got := m.log(); strings.Join(got, "\n") != strings.Join(tt.want, "\n") {
				t.Errorf("ran %q, want %q", got, tt.want)
			}
		})
	}
}

// start starts a process that sleeps, and returns it and a channel that
// says how it ended.
func start(t *testing.T) (*exec.Cmd, <-chan error) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	return cmd, done
}

func waitSignal(t *testing.T, done <-chan error, want string) {
	t.Helper()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("sleep ended with %v, want %s", err, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("sleep is still running")
	}
}

func TestSend(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		ps   bool
		sig  Signal
		want string
	}{
		{name: "term", sig: Term, want: "terminated"},
		{name: "kill", sig: Kill, want: "killed"},
		{name: "term with ps", ps: true, sig: Term, want: "terminated"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := newMachine(t, map[string]string{"id": fakeID})
			if tt.ps {
				if _, err := exec.LookPath("ps"); err != nil {
					t.Skip("no ps")
				}
				m.edit = func(s string) string { return strings.Replace(s, "[ -d /proc/self ]", "false", 1) }
			}
			cmd, done := start(t)
			if err := Send(t.Context(), m, "box", Process{PID: cmd.Process.Pid, Name: "sleep"}, tt.sig); err != nil {
				t.Fatalf("Send = %v", err)
			}
			waitSignal(t, done, tt.want)
		})
	}
}

func TestSend_refuses(t *testing.T) {
	t.Parallel()
	m := newMachine(t, map[string]string{"id": fakeID})
	cmd, done := start(t)
	pid := cmd.Process.Pid

	if err := Send(t.Context(), m, "box", Process{PID: pid, Name: "nginx"}, Term); !errors.Is(err, ErrChanged) {
		t.Errorf("Send with another name = %v, want ErrChanged", err)
	}
	// Seen an hour ago, so a process that started a moment ago is another.
	if err := Send(t.Context(), m, "box", Process{PID: pid, Name: "sleep", Seen: time.Hour}, Term); !errors.Is(err, ErrChanged) {
		t.Errorf("Send to a younger process = %v, want ErrChanged", err)
	}
	select {
	case err := <-done:
		t.Fatalf("sleep ended with %v, want it still running", err)
	default:
	}

	gone := exec.CommandContext(t.Context(), "true")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	if err := Send(t.Context(), m, "box", Process{PID: gone.Process.Pid, Name: "true"}, Term); !errors.Is(err, ErrGone) {
		t.Errorf("Send to a process that ended = %v, want ErrGone", err)
	}
}

func TestSend_sudo(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root can signal PID 1, which this test mustn't")
	}
	comm, err := os.ReadFile("/proc/1/comm")
	if err != nil {
		t.Skip("can't read PID 1")
	}
	// PID 1 belongs to another user, so kill fails and the script asks sudo.
	m := newMachine(t, map[string]string{"id": fakeID, "sudo": fakeSudoAsks})
	if err := Send(t.Context(), m, "box", Process{PID: 1, Name: strings.TrimSpace(string(comm))}, Term); !errors.Is(err, ErrSudoPassword) {
		t.Errorf("Send to PID 1 = %v, want ErrSudoPassword", err)
	}
	m = newMachine(t, map[string]string{"id": fakeID})
	if err := Send(t.Context(), m, "box", Process{PID: 1, Name: strings.TrimSpace(string(comm))}, Term); !errors.Is(err, ErrNoSudo) {
		t.Errorf("Send to PID 1 without sudo = %v, want ErrNoSudo", err)
	}
}

func TestSameName(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, comm, args string
		want             bool
	}{
		{"nginx", "nginx", "nginx: master process", true},
		{"sshd", "/usr/sbin/sshd", "/usr/sbin/sshd -D", true},
		{"containerd-shim-runc-v2", "containerd-shim", "/usr/bin/containerd-shim-runc-v2 -id x", true},
		{"node", "MainThread", "/usr/bin/node server.js", true},
		{"nginx", "sleep", "sleep 60", false},
		{"containerd-shim-runc-v2", "containerd", "/usr/bin/containerd", false},
		{"", "sleep", "sleep 60", false},
	} {
		if got := sameName(tt.name, tt.comm, tt.args); got != tt.want {
			t.Errorf("sameName(%q, %q, %q) = %v, want %v", tt.name, tt.comm, tt.args, got, tt.want)
		}
	}
}

func TestProtected(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{
		"bield": true, "bield.service": true, "tailscaled": true, "tailscaled.service": true, "sshd": true,
		"ssh.service": true, "/usr/sbin/sshd": true, "roost-bield-1": true, "Bield": true,
		"bield-agent": false, "nginx": false, "postgres": false, "bieldx": false,
	} {
		if got := Protected(name); got != want {
			t.Errorf("Protected(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestParseLook(t *testing.T) {
	t.Parallel()
	age, comm, args, ok := parseLook("75\nnginx\nnginx: worker process\n")
	if !ok || age != 75*time.Second || comm != "nginx" || args != "nginx: worker process" {
		t.Errorf("parseLook = %v %q %q %v", age, comm, args, ok)
	}
	for _, out := range []string{"", "x\nnginx\n", "5\n\n"} {
		if _, _, _, ok := parseLook(out); ok {
			t.Errorf("parseLook(%q) is ok, want not", out)
		}
	}
}
