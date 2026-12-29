package control

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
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
	for _, tool := range []string{"sh", "cat", "sed", "awk", "getconf", "tr", "ps", "kill", "sleep"} {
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

// looks answers every script with what it prints of a process, and counts
// the signals.
type looks struct {
	out     string
	signals int
}

func (l *looks) Exec(_ context.Context, _, _ string, args ...string) (ssh.Result, error) {
	if args[1] != "" {
		l.signals++
	}
	return ssh.Result{Stdout: []byte(l.out)}, nil
}

func TestSend_protected(t *testing.T) {
	t.Parallel()
	const sshd = "600\nsshd\nsshd: /usr/sbin/sshd -D [listener] 0 of 10-100 startups\n"
	for _, tt := range []struct {
		name, as, out string
		allow         bool
		want          string // the name it's refused by, or "" if it's signaled
	}{
		{name: "sshd", as: "sshd", out: sshd, want: "sshd"},
		{name: "sshd by its title", as: "sshd:", out: sshd, want: "sshd"},
		{name: "sshd by its title, confirmed", as: "sshd:", out: sshd, allow: true},
		{name: "a path for comm, as on macOS", as: "tailscaled:", out: "600\n/usr/local/bin/tailscaled\ntailscaled: up\n", want: "tailscaled"},
		{name: "not protected", as: "nginx", out: "600\nnginx\nnginx: master process\n"},
	} {
		l := &looks{out: tt.out}
		err := Send(t.Context(), l, "box", Process{PID: 77, Name: tt.as, AllowProtected: tt.allow}, Term)
		if tt.want == "" {
			if err != nil || l.signals != 1 {
				t.Errorf("%s: Send = %v with %d signals, want one signal", tt.name, err, l.signals)
			}
			continue
		}
		if p, ok := errors.AsType[*ProtectedError](err); !ok || p.Name != tt.want || l.signals != 0 {
			t.Errorf("%s: Send = %v with %d signals, want it refused as %s", tt.name, err, l.signals, tt.want)
		}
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
	pid1 := Process{PID: 1, Name: strings.TrimSpace(string(comm)), AllowProtected: true}
	// PID 1 belongs to another user, so kill fails and the script asks sudo.
	m := newMachine(t, map[string]string{"id": fakeID, "sudo": fakeSudoAsks})
	if err := Send(t.Context(), m, "box", pid1, Term); !errors.Is(err, ErrSudoPassword) {
		t.Errorf("Send to PID 1 = %v, want ErrSudoPassword", err)
	}
	m = newMachine(t, map[string]string{"id": fakeID})
	if err := Send(t.Context(), m, "box", pid1, Term); !errors.Is(err, ErrNoSudo) {
		t.Errorf("Send to PID 1 without sudo = %v, want ErrNoSudo", err)
	}
}

// startThread starts a process that runs as a thread of claude would, by
// that name, and returns it, its start in clock ticks, and a channel that
// says how it ended. With ignoreTerm, it ignores SIGTERM.
func startThread(t *testing.T, ignoreTerm bool) (*exec.Cmd, string, <-chan error) {
	t.Helper()
	cmd, start := startUnreaped(t, ignoreTerm)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	return cmd, start, done
}

// startUnreaped is startThread for a process that nothing waits for, so it
// stays a zombie once it ends, until the test calls Wait.
func startUnreaped(t *testing.T, ignoreTerm bool) (*exec.Cmd, string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "sleep", "60")
	if ignoreTerm {
		cmd = exec.CommandContext(t.Context(), "sh", "-c", "trap '' TERM; while :; do sleep 1; done")
	}
	cmd.Args[0] = "claude"
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	procs, pid := os.DirFS("/proc"), strconv.Itoa(cmd.Process.Pid)
	stat, err := fs.ReadFile(procs, pid+"/stat")
	if err != nil {
		t.Fatal(err)
	}
	_, after, _ := strings.Cut(string(stat), ") ")
	ticks := strings.Fields(after)[19]
	for ignoreTerm {
		// SIGTERM is bit 15 of SigIgn once the trap has run.
		status, _ := fs.ReadFile(procs, pid+"/status")
		_, ign, _ := strings.Cut(string(status), "SigIgn:\t")
		if mask, err := strconv.ParseUint(ign[:min(16, len(ign))], 16, 64); err == nil && mask&(1<<14) != 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	return cmd, ticks
}

func TestStopThread(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		ps   bool
		sig  Signal
		want string
	}{
		{name: "term", sig: Term, want: "terminated"},
		{name: "kill", sig: Kill, want: "killed"},
		{name: "term, by the start ps shows", ps: true, sig: Term, want: "terminated"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := newMachine(t, map[string]string{"id": fakeID})
			cmd, start, done := startThread(t, false)
			if tt.ps {
				res, err := m.Exec(t.Context(), "box", `LC_ALL=C ps -o lstart= -p "$1"`, strconv.Itoa(cmd.Process.Pid))
				if err != nil || res.Code != 0 {
					t.Skip("no ps with lstart")
				}
				start = strings.Join(strings.Fields(string(res.Stdout)), " ")
			}
			p := ThreadProcess{PID: cmd.Process.Pid, Start: start, Tool: "claude"}
			if err := StopThread(t.Context(), m, "box", p, tt.sig, 5*time.Second); err != nil {
				t.Fatalf("StopThread = %v", err)
			}
			waitSignal(t, done, tt.want)
		})
	}
}

func TestStopThread_refuses(t *testing.T) {
	t.Parallel()
	m := newMachine(t, map[string]string{"id": fakeID})
	cmd, start, done := startThread(t, false)
	pid := cmd.Process.Pid
	n, _ := strconv.Atoi(start)

	for _, tt := range []struct {
		name string
		p    ThreadProcess
		want error
	}{
		{"another start: the PID was reused", ThreadProcess{PID: pid, Start: strconv.Itoa(n + 1), Tool: "claude"}, ErrChanged},
		{"another start, as ps shows it", ThreadProcess{PID: pid, Start: "Mon Jan  1 00:00:00 2024", Tool: "claude"}, ErrChanged},
		{"another tool", ThreadProcess{PID: pid, Start: start, Tool: "codex"}, ErrChanged},
		{"no start", ThreadProcess{PID: pid, Tool: "claude"}, ErrChanged},
		{"PID 1", ThreadProcess{PID: 1, Start: start, Tool: "claude"}, ErrChanged},
	} {
		if err := StopThread(t.Context(), m, "box", tt.p, Term, time.Second); !errors.Is(err, tt.want) {
			t.Errorf("%s: StopThread = %v, want %v", tt.name, err, tt.want)
		}
	}
	select {
	case err := <-done:
		t.Fatalf("the thread ended with %v, want it still running", err)
	default:
	}

	gone := exec.CommandContext(t.Context(), "true")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	if err := StopThread(t.Context(), m, "box", ThreadProcess{PID: gone.Process.Pid, Start: start, Tool: "claude"}, Term, time.Second); !errors.Is(err, ErrGone) {
		t.Errorf("StopThread on a process that ended = %v, want ErrGone", err)
	}
}

// noRemote is a Remote that fails the test if StopThread runs a script.
type noRemote struct{ t *testing.T }

func (r noRemote) Exec(context.Context, string, string, ...string) (ssh.Result, error) {
	r.t.Error("StopThread ran its script")
	return ssh.Result{}, nil
}

func TestStopThread_noPID(t *testing.T) {
	t.Parallel()
	for _, pid := range []int{1, 0, -1} {
		p := ThreadProcess{PID: pid, Start: "1", Tool: "claude"}
		if err := StopThread(t.Context(), noRemote{t}, "box", p, Kill, time.Second); !errors.Is(err, ErrChanged) {
			t.Errorf("StopThread on PID %d = %v, want ErrChanged", pid, err)
		}
	}
}

// TestStopThread_otherPrograms checks that an agent can't have Bield signal
// any process it likes by reporting it as a thread of the program it runs.
func TestStopThread_otherPrograms(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"crond", "sshd", "tailscaled", "bield", "systemd", "sleep", "Claude", "claude-code"} {
		p := ThreadProcess{PID: 4242, Start: "1", Tool: tool}
		if err := StopThread(t.Context(), noRemote{t}, "box", p, Term, time.Second); !errors.Is(err, ErrNotThread) {
			t.Errorf("StopThread on a thread of %s = %v, want ErrNotThread", tool, err)
		}
	}
	for _, tool := range threadTools {
		if !stopsThreadsOf(tool) {
			t.Errorf("stopsThreadsOf(%q) = false, want true", tool)
		}
	}
}

// TestStopThread_zombie checks that a process that ended counts as stopped
// even while its parent hasn't waited for it yet.
func TestStopThread_zombie(t *testing.T) {
	t.Parallel()
	m := newMachine(t, map[string]string{"id": fakeID})
	cmd, start := startUnreaped(t, false)
	p := ThreadProcess{PID: cmd.Process.Pid, Start: start, Tool: "claude"}
	if err := StopThread(t.Context(), m, "box", p, Term, 3*time.Second); err != nil {
		t.Errorf("StopThread = %v, want nil once it's a zombie", err)
	}
	if err := cmd.Wait(); err == nil || !strings.Contains(err.Error(), "terminated") {
		t.Errorf("the thread ended with %v, want terminated", err)
	}
}

func TestStopThread_stillRunning(t *testing.T) {
	t.Parallel()
	m := newMachine(t, map[string]string{"id": fakeID})
	cmd, start, done := startThread(t, true)
	p := ThreadProcess{PID: cmd.Process.Pid, Start: start, Tool: "claude"}
	if err := StopThread(t.Context(), m, "box", p, Term, time.Second); !errors.Is(err, ErrStillRunning) {
		t.Fatalf("StopThread with SIGTERM = %v, want ErrStillRunning", err)
	}
	if err := StopThread(t.Context(), m, "box", p, Kill, 5*time.Second); err != nil {
		t.Fatalf("StopThread with SIGKILL = %v", err)
	}
	waitSignal(t, done, "killed")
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

func TestIsRunner(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		want bool
	}{
		{"ollama.service", true},
		{"/usr/local/bin/llama-server -m /models/a.gguf", true},
		{"vllm/vllm-openai:v0.35.0", true},
		{"ghcr.io/ggml-org/llama.cpp:server", true},
		{"ghcr.io/huggingface/text-generation-inference:3", true},
		{"localai/localai:latest-cpu", true},
		{"python3 -m mlx_lm.server", true},
		{"nvcr.io/nim/meta/llama-3.1-8b-instruct:latest", true},
		{"postgresql.service", false},
		{"/usr/sbin/sshd -D", false},
		{"/usr/local/bin/aide --check", false},
		{"nginx:1.27", false},
		{"animation.service", false},
		{"", false},
	} {
		if got := IsRunner("x", tt.name); got != tt.want {
			t.Errorf("IsRunner(%q) = %t, want %t", tt.name, got, tt.want)
		}
	}
}

func TestDescriptions(t *testing.T) {
	t.Parallel()
	const show = `echo "systemctl $*" >>"$FAKE/log"
while [ "$1" != -- ]; do shift; done
shift
for unit; do
	[ -n "$next" ] && echo
	next=1
	echo "Id=$unit"
	case $unit in
	syncthing.service) echo "Description=Syncthing = file sync" ;;
	wordy.service) printf 'Description=%0300d\n' 0 ;;
	blank.service) echo "Description=" ;;
	*) echo "Description=$unit" ;;
	esac
done`
	const systemctl = "systemctl --user --no-pager show --property=Id,Description -- "
	for _, tt := range []struct {
		name      string
		user      string
		units     []string
		systemctl string
		env       []string
		want      map[string]string
		wantRan   []string
		wantErr   error
	}{
		{
			name: "own services", user: "alice", units: []string{"missing", "syncthing", "blank"}, systemctl: show,
			want:    map[string]string{"syncthing": "Syncthing = file sync"},
			wantRan: []string{systemctl + "missing.service syncthing.service blank.service"},
		},
		{
			name: "no user is the SSH user", units: []string{"syncthing"}, systemctl: show,
			want: map[string]string{"syncthing": "Syncthing = file sync"}, wantRan: []string{systemctl + "syncthing.service"},
		},
		{
			name: "another user's, as root", user: "bob", units: []string{"syncthing"}, systemctl: show, env: []string{"FAKE_UID=0", "FAKE_USER=root"},
			want:    map[string]string{"syncthing": "Syncthing = file sync"},
			wantRan: []string{"systemctl --user --machine=bob@ --no-pager show --property=Id,Description -- syncthing.service"},
		},
		{name: "another user's, without sudo", user: "bob", units: []string{"syncthing"}, systemctl: show, want: map[string]string{}, wantRan: []string{""}},
		{
			name: "names that aren't a unit's", user: "alice", units: []string{"systemd --user", "syncthing"}, systemctl: show,
			want: map[string]string{"syncthing": "Syncthing = file sync"}, wantRan: []string{systemctl + "syncthing.service"},
		},
		{name: "nothing to ask", user: "alice", units: []string{"systemd --user"}, systemctl: show, want: map[string]string{}, wantRan: []string{""}},
		{
			name: "a long one", user: "alice", units: []string{"wordy"}, systemctl: show,
			want: map[string]string{"wordy": strings.Repeat("0", 199) + "…"}, wantRan: []string{systemctl + "wordy.service"},
		},
		{name: "no systemd", user: "alice", units: []string{"syncthing"}, wantRan: []string{""}, wantErr: ErrNoSystemd},
		{name: "bad user", user: "bob; reboot", units: []string{"syncthing"}, systemctl: show, wantRan: []string{""}, wantErr: ErrBadUser},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fakes := map[string]string{"id": fakeID, "sudo": fakeSudo}
			if tt.systemctl != "" {
				fakes["systemctl"] = tt.systemctl
			}
			m := newMachine(t, fakes, tt.env...)
			got, err := Descriptions(t.Context(), m, "box", tt.user, tt.units)
			if !errors.Is(err, tt.wantErr) || !maps.Equal(got, tt.want) {
				t.Errorf("Descriptions = %q, %v, want %q, %v", got, err, tt.want, tt.wantErr)
			}
			if ran := m.log(); !slices.Equal(ran, tt.wantRan) {
				t.Errorf("ran %q, want %q", ran, tt.wantRan)
			}
		})
	}
}

// RunnerUnit asks the machine what a unit runs before it starts or stops it,
// since the unit's name comes from the machine's agent.
func TestRunnerUnit(t *testing.T) {
	t.Parallel()
	show := func(execStart string) string {
		return `echo "systemctl $*" >>"$FAKE/log"
case "$*" in *show*) echo "ExecStart=` + execStart + `"; echo MainPID=0 ;; esac`
	}
	for _, tt := range []struct {
		name       string
		unit, user string
		systemctl  string
		want       []string
		wantErr    error
	}{
		{
			name: "by its name", unit: "ollama.service", systemctl: show("{ path=/opt/run.sh }"),
			want: []string{"systemctl show -p ExecStart -p MainPID -- ollama.service", "systemctl --no-ask-password start -- ollama.service"},
		},
		{
			name: "by what it runs", unit: "models.service", systemctl: show("{ path=/usr/bin/llama-server ; argv[]=/usr/bin/llama-server -m a.gguf }"),
			want: []string{"systemctl show -p ExecStart -p MainPID -- models.service", "systemctl --no-ask-password start -- models.service"},
		},
		{
			name: "own user service", unit: "ollama.service", user: "root", systemctl: show(""),
			want: []string{"systemctl --user show -p ExecStart -p MainPID -- ollama.service", "systemctl --user --no-ask-password start -- ollama.service"},
		},
		{
			name: "something else", unit: "postgresql.service", systemctl: show("{ path=/usr/bin/postgres }"),
			want: []string{"systemctl show -p ExecStart -p MainPID -- postgresql.service"}, wantErr: ErrNotRunner,
		},
		{name: "protected, whatever it runs", unit: "sshd.service", systemctl: show("ollama"), want: []string{""}, wantErr: ErrNotRunner},
		{name: "no systemd", unit: "ollama.service", want: []string{""}, wantErr: ErrNoSystemd},
		{name: "bad unit", unit: "a b", systemctl: show(""), want: []string{""}, wantErr: ErrBadUnit},
		{name: "bad user", unit: "ollama", user: "bob; reboot", systemctl: show(""), want: []string{""}, wantErr: ErrBadUser},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fakes := map[string]string{"id": fakeID}
			if tt.systemctl != "" {
				fakes["systemctl"] = tt.systemctl
			}
			m := newMachine(t, fakes, "FAKE_UID=0", "FAKE_USER=root")
			if err := RunnerUnit(t.Context(), m, "box", tt.unit, tt.user, Start); !errors.Is(err, tt.wantErr) {
				t.Errorf("RunnerUnit = %v, want %v", err, tt.wantErr)
			}
			if got := m.log(); !slices.Equal(got, tt.want) {
				t.Errorf("ran %q, want %q", got, tt.want)
			}
		})
	}
}

// A unit that starts its runner through a script is known by its main
// process.
func TestRunnerUnit_mainProcess(t *testing.T) {
	t.Parallel()
	cmd := exec.CommandContext(t.Context(), "sleep", "60")
	cmd.Args[0] = "koboldcpp"
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	m := newMachine(t, map[string]string{"id": fakeID, "systemctl": fmt.Sprintf(`case "$*" in *show*) echo ExecStart=/opt/run.sh; echo MainPID=%d ;; *) echo "$*" >>"$FAKE/log" ;; esac`, cmd.Process.Pid)}, "FAKE_UID=0")
	if err := RunnerUnit(t.Context(), m, "box", "models", "", Stop); err != nil {
		t.Fatal(err)
	}
	if got := m.log(); !slices.Equal(got, []string{"--no-ask-password stop -- models.service"}) {
		t.Errorf("ran %q, want the stop", got)
	}
}
