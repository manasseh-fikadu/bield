// Package control stops and restarts what runs on a machine: its systemd
// services and its processes. Bield runs as a user of its own with no
// capabilities, so it does this over SSH, even on the machine it runs on, as
// the user it logs in as, with sudo -n when that user isn't root.
package control

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/manasseh-fikadu/bield/internal/ssh"
	"github.com/manasseh-fikadu/bield/internal/systemd"
)

// Remote runs scripts on devices. *ssh.Manager is one.
type Remote interface {
	Exec(ctx context.Context, deviceID, script string, args ...string) (ssh.Result, error)
}

// Why an action fails.
var (
	// ErrSudoPassword is a user who isn't root and whose sudo asks for a
	// password, which Bield can't type.
	ErrSudoPassword = errors.New("sudo asks for a password")
	// ErrSudoRefused is a user whom sudo doesn't let run the command.
	ErrSudoRefused = errors.New("sudo doesn't let the SSH user do this")
	// ErrNoSudo is a user who isn't root on a machine without sudo.
	ErrNoSudo = errors.New("the SSH user isn't root, and the machine has no sudo")
	// ErrNoSystemd is a machine without systemctl.
	ErrNoSystemd = errors.New("the machine has no systemctl")
	// ErrGone is a process that isn't running anymore.
	ErrGone = errors.New("the process isn't running anymore")
	// ErrChanged is a PID that belongs to another process than the one
	// Bield saw.
	ErrChanged = errors.New("the PID belongs to another process now")
	// ErrNotThread is a thread of a program that isn't a coding tool Bield
	// stops the threads of.
	ErrNotThread = errors.New("the program isn't a coding tool")
	// ErrNotRunner is a service or container that isn't a model runner.
	ErrNotRunner = errors.New("it isn't a model runner")
	// ErrStillRunning is a process that got the signal and hadn't ended
	// when Bield stopped waiting.
	ErrStillRunning = errors.New("the process is still running")
	// ErrBadUnit is a unit's name that systemctl wouldn't take as it is.
	ErrBadUnit = errors.New("a unit's name is letters, digits and :_.\\@- only")
	// ErrBadUser is a user's name that can't be one.
	ErrBadUser = errors.New("a user's name is letters, digits and ._- only")
)

// A CommandError is a command that ran and failed, with what it said.
type CommandError struct {
	What string
	Msg  string
}

func (f *CommandError) Error() string { return f.What + ": " + f.Msg }

// A ProtectedError is a process that Protected names, and that no one
// confirmed stopping.
type ProtectedError struct {
	// Name is what the machine calls it, whatever the agent said.
	Name string
}

func (p *ProtectedError) Error() string { return p.Name + " is protected" }

// UnitAction is what to do to a unit.
type UnitAction string

// The actions on units.
const (
	Start   UnitAction = "start"
	Stop    UnitAction = "stop"
	Restart UnitAction = "restart"
)

// Signal is what to send a process.
type Signal string

// The signals Bield sends.
const (
	// Term asks a process to stop.
	Term Signal = "TERM"
	// Kill stops it, whatever it's doing.
	Kill Signal = "KILL"
)

// protected are the names of what Bield refuses to stop without being told
// twice: Bield itself, and what Bield needs to reach the machine. PID 1 is
// refused too, by its number.
var protected = []string{"bield", "tailscaled", "tailscale", "netbird", "ssh", "sshd", "sshd-session", "systemd"}

// Protected reports whether stopping what's called name would cut Bield off
// from the machine, or stop Bield: a unit or container such as
// "tailscaled.service" or "bield-1", or a process such as "sshd".
func Protected(name string) bool {
	name = strings.ToLower(path.Base(name))
	name = strings.TrimSuffix(name, ".service")
	if slices.Contains(protected, name) {
		return true
	}
	// Compose names the container of compose.yaml's service "project-bield-1".
	return compose.MatchString(name)
}

var compose = regexp.MustCompile(`[-_]bield[-_]\d+$`)

// UnitName returns the name of the unit a service is, adding ".service" to
// a name that has no type, such as the names usage gives services. It
// returns ErrBadUnit for a name that systemctl wouldn't take as it is.
func UnitName(name string) (string, error) {
	if name != "" && !strings.Contains(name, ".") {
		name += ".service"
	}
	if !systemd.ValidName(name) || strings.HasPrefix(name, ".") {
		return "", ErrBadUnit
	}
	return name, nil
}

// checkUser returns ErrBadUser unless name can be a user's name.
func checkUser(name string) error {
	if name == "" || len(name) > 32 || name[0] == '-' {
		return ErrBadUser
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
		default:
			return ErrBadUser
		}
	}
	return nil
}

// Exit codes the scripts use for what Bield tells apart, above the ones
// systemctl, kill and sudo exit with.
const (
	codeGone     = 90
	codeChanged  = 91
	codeNoSudo   = 92
	codeNoSystem = 93
	codeRunning  = 94
)

// unitScript runs systemctl $2 on unit $1, as a system unit, or if $3 names
// a user, as one of theirs. A system unit needs root. A user's own units
// need their systemd, which a login over SSH starts, and another user's
// need root and systemd 248 or later for --machine user@.
const unitScript = `unit=$1 action=$2 user=$3
command -v systemctl >/dev/null 2>&1 || exit 93
uid=$(id -u)
if [ -n "$user" ] && [ "$user" = "$(id -un)" ]; then
	export XDG_RUNTIME_DIR="${XDG_RUNTIME_DIR:-/run/user/$uid}"
	exec systemctl --user --no-ask-password "$action" -- "$unit"
fi
set -- systemctl --no-ask-password "$action" -- "$unit"
[ -n "$user" ] && set -- systemctl --user --machine="$user@" --no-ask-password "$action" -- "$unit"
[ "$uid" = 0 ] && exec "$@"
command -v sudo >/dev/null 2>&1 || exit 92
exec sudo -n "$@"
`

// Unit starts, stops or restarts a systemd unit on a device: a system unit,
// or if user isn't "", one of that user's.
func Unit(ctx context.Context, r Remote, deviceID, unit, user string, action UnitAction) error {
	unit, err := UnitName(unit)
	if err != nil {
		return err
	}
	if user != "" {
		if err := checkUser(user); err != nil {
			return err
		}
	}
	if action != Start && action != Stop && action != Restart {
		return fmt.Errorf("control: no action %q", action)
	}
	res, err := r.Exec(ctx, deviceID, unitScript, unit, string(action), user)
	if err != nil {
		return err
	}
	switch res.Code {
	case 0:
		return nil
	case codeNoSystem:
		return ErrNoSystemd
	case codeNoSudo:
		return ErrNoSudo
	}
	return failure("systemctl "+string(action)+" "+unit, res)
}

// describeScript prints the Description of each of user $1's units after it, or
// of the SSH user's if $1 is empty. It prints nothing for another user's units
// unless it runs as root: it runs because someone opened a page, which is no
// reason to use sudo.
const describeScript = `user=$1
shift
command -v systemctl >/dev/null 2>&1 || exit 93
uid=$(id -u)
if [ -z "$user" ] || [ "$user" = "$(id -un)" ]; then
	export XDG_RUNTIME_DIR="${XDG_RUNTIME_DIR:-/run/user/$uid}"
	exec systemctl --user --no-pager show --property=Id,Description -- "$@"
fi
[ "$uid" = 0 ] || exit 0
exec systemctl --user --machine="$user@" --no-pager show --property=Id,Description -- "$@"
`

// maxDescription is how many characters of a unit's Description are kept.
const maxDescription = 200

// Descriptions returns what systemd says each of a user's services is, by the
// name it was given, or of the SSH user's if user is "". It leaves out the ones
// systemd has no Description for, and names that can't be a unit's.
func Descriptions(ctx context.Context, r Remote, deviceID, user string, names []string) (map[string]string, error) {
	if user != "" {
		if err := checkUser(user); err != nil {
			return nil, err
		}
	}
	args := []string{user}
	var asked []string
	for _, name := range names {
		if unit, err := UnitName(name); err == nil {
			asked, args = append(asked, name), append(args, unit)
		}
	}
	if len(asked) == 0 {
		return map[string]string{}, nil
	}
	res, err := r.Exec(ctx, deviceID, describeScript, args...)
	switch {
	case err != nil:
		return nil, err
	case res.Code == codeNoSystem:
		return nil, ErrNoSystemd
	case res.Code != 0:
		return nil, failure("systemctl show", res)
	}
	out := map[string]string{}
	// systemctl shows the units in the order it was given them, with an empty
	// line in between.
	blocks := strings.Split(strings.TrimSpace(string(res.Stdout)), "\n\n")
	if len(blocks) != len(asked) {
		return out, nil
	}
	for i, block := range blocks {
		var id, desc string
		for line := range strings.Lines(block) {
			key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
			switch key {
			case "Id":
				id = value
			case "Description":
				desc = value
			}
		}
		// A unit without a Description, or that isn't there, has its name.
		if desc == "" || desc == id || desc == args[i+1] {
			continue
		}
		if r := []rune(desc); len(r) > maxDescription {
			desc = string(r[:maxDescription-1]) + "…"
		}
		out[asked[i]] = desc
	}
	return out, nil
}

// runners matches the names, programs and images of the model runners Bield
// starts and stops, in lowercase. The agent finds them by names like these.
var runners = regexp.MustCompile(`ollama|lm-?studio|llmster|vllm|sglang|llama[-_.]?(server|cpp|swap|file)|local-?ai|text-generation-|(^|[/_-])tgi\b|koboldcpp|xinference|mlx[-_]lm|tabbyapi|aphrodite|sonar serve|lmdeploy|model-runner|mlc[-_]llm|lemond|lemonade|/nim/`)

// IsRunner reports whether any of names, such as a container's name, image
// and command, is a model runner's. The agent says which service or container
// a runner is, so without this it could name any on the machine and have
// Bield stop it as root.
func IsRunner(names ...string) bool {
	return slices.ContainsFunc(names, func(s string) bool { return runners.MatchString(strings.ToLower(s)) })
}

// runnerScript prints what unit $1 runs: its ExecStart, and its main process's
// command line if it's running. $2 is as $3 is in unitScript.
const runnerScript = `unit=$1 user=$2
command -v systemctl >/dev/null 2>&1 || exit 93
uid=$(id -u)
if [ -z "$user" ]; then
	set -- systemctl
elif [ "$user" = "$(id -un)" ]; then
	export XDG_RUNTIME_DIR="${XDG_RUNTIME_DIR:-/run/user/$uid}"
	set -- systemctl --user
else
	set -- systemctl --user --machine="$user@"
	[ "$uid" = 0 ] || { command -v sudo >/dev/null 2>&1 || exit 92; set -- sudo -n "$@"; }
fi
out=$("$@" show -p ExecStart -p MainPID -- "$unit") || exit
printf '%s\n' "$out" | sed -n 's/^ExecStart=//p'
pid=$(printf '%s\n' "$out" | sed -n 's/^MainPID=//p')
[ "${pid:-0}" -gt 1 ] && tr '\0' ' ' <"/proc/$pid/cmdline" 2>/dev/null
exit 0
`

// RunnerUnit starts or stops a model runner's systemd unit on a device, as
// Unit does, once the unit's name or what the machine says it runs is one's.
// Otherwise it returns ErrNotRunner.
func RunnerUnit(ctx context.Context, r Remote, deviceID, unit, user string, action UnitAction) error {
	unit, err := UnitName(unit)
	if err != nil {
		return err
	}
	if user != "" {
		if err := checkUser(user); err != nil {
			return err
		}
	}
	if Protected(unit) {
		return ErrNotRunner
	}
	res, err := r.Exec(ctx, deviceID, runnerScript, unit, user)
	if err != nil {
		return err
	}
	switch res.Code {
	case 0:
	case codeNoSystem:
		return ErrNoSystemd
	case codeNoSudo:
		return ErrNoSudo
	default:
		return failure("systemctl show "+unit, res)
	}
	if !IsRunner(unit, string(res.Stdout)) {
		return ErrNotRunner
	}
	return Unit(ctx, r, deviceID, unit, user, action)
}

// A Process is what Bield saw of a process in a sample of what's running.
type Process struct {
	PID int
	// Name is the process's name in the sample: its comm, or the base of
	// its program's path when comm was cut short.
	Name string
	// Seen is how long ago the sample was taken. A process that has been
	// running for less is another one with the same PID.
	Seen time.Duration
	// AllowProtected is an admin's second yes to stopping what Protected
	// names.
	AllowProtected bool
}

// seenSlack is how much younger than Seen a process can look, since the
// machine measures its age in whole seconds and its clock ticks.
const seenSlack = 2 * time.Second

// processScript looks at process $1, and with a signal in $2, sends it
// that signal if it's still called $3 and is at least $4 seconds old. It
// prints its age in seconds, its comm and its command line, one to a line.
// On Linux it reads /proc, since BusyBox's ps has no -p, and elsewhere ps.
const processScript = `pid=$1 sig=$2 want=$3 min=$4
look() {
	if [ -d /proc/self ]; then
		[ -r "/proc/$pid/stat" ] || return 1
		comm=$(cat "/proc/$pid/comm" 2>/dev/null) || return 1
		start=$(sed 's/.*) //' "/proc/$pid/stat" 2>/dev/null | awk '{ print $20 }')
		[ -n "$start" ] || return 1
		hz=$(getconf CLK_TCK 2>/dev/null) || hz=100
		age=$(awk -v s="$start" -v hz="${hz:-100}" '{ printf "%d", $1 - s / hz }' /proc/uptime)
		args=$(tr '\0' ' ' <"/proc/$pid/cmdline" 2>/dev/null)
	else
		comm=$(ps -o comm= -p "$pid" 2>/dev/null) || return 1
		[ -n "$comm" ] || return 1
		age=$(ps -o etime= -p "$pid" | awk '{
			t = $1; d = 0
			if (i = index(t, "-")) { d = substr(t, 1, i - 1); t = substr(t, i + 1) }
			n = split(t, p, ":"); s = 0
			for (j = 1; j <= n; j++) s = s * 60 + p[j]
			printf "%d", d * 86400 + s
		}')
		args=$(ps -o args= -p "$pid" 2>/dev/null)
	fi
}
look || exit 90
printf '%s\n%s\n%s\n' "$age" "$comm" "$args"
[ -n "$sig" ] || exit 0
[ "$comm" = "$want" ] && [ "$age" -ge "$min" ] || exit 91
kill -s "$sig" "$pid" 2>/dev/null && exit 0
look || exit 90
[ "$(id -u)" = 0 ] && exec kill -s "$sig" "$pid"
command -v sudo >/dev/null 2>&1 || exit 92
exec sudo -n kill -s "$sig" "$pid"
`

// Send sends a signal to a process on a device, once it has checked that
// the PID is still the process Bield saw: that it has a name that fits and
// was running when Bield saw it. It returns ErrGone or ErrChanged if not, and
// a ProtectedError for a protected process without AllowProtected. That goes
// by the name the machine gives now, since p.Name comes from the agent, which
// can call sshd something else that fits, such as "sshd:" from its title.
func Send(ctx context.Context, r Remote, deviceID string, p Process, sig Signal) error {
	if p.PID <= 0 {
		return ErrGone
	}
	if sig != Term && sig != Kill {
		return fmt.Errorf("control: no signal %q", sig)
	}
	pid := strconv.Itoa(p.PID)
	res, err := r.Exec(ctx, deviceID, processScript, pid, "", "", "0")
	if err != nil {
		return err
	}
	if res.Code == codeGone {
		return ErrGone
	}
	if res.Code != 0 {
		return failure("look at process "+pid, res)
	}
	age, comm, args, ok := parseLook(string(res.Stdout))
	least := max(0, (p.Seen - seenSlack).Truncate(time.Second))
	if !ok || !sameName(p.Name, comm, args) || age < least {
		return ErrChanged
	}
	if !p.AllowProtected && Protected(comm) {
		return &ProtectedError{Name: path.Base(comm)}
	}
	res, err = r.Exec(ctx, deviceID, processScript, pid, string(sig), comm, strconv.Itoa(int(least/time.Second)))
	if err != nil {
		return err
	}
	switch res.Code {
	case 0:
		return nil
	case codeGone:
		return ErrGone
	case codeChanged:
		return ErrChanged
	case codeNoSudo:
		return ErrNoSudo
	}
	return failure("kill -"+string(sig)+" "+pid, res)
}

// threadTools are the programs whose threads Bield stops, the ones agents
// report threads of.
var threadTools = []string{"claude", "codex", "opencode", "pi"}

// stopsThreadsOf reports whether Bield stops threads of tool. The agent says
// which tool a thread is of, and which process, so without this it could
// name any process on the machine and have Bield signal it as root.
func stopsThreadsOf(tool string) bool {
	return slices.Contains(threadTools, tool) && !Protected(tool)
}

// A ThreadProcess is the process of a coding tool's thread, as the agent
// reported it.
type ThreadProcess struct {
	PID int
	// Start is when the process started, as the agent read it: in clock
	// ticks since boot from /proc, or else as ps shows it.
	Start string
	// Tool is the name of the tool's program, such as claude.
	Tool string
}

// threadScript sends signal $4 to process $1 if it's still the thread's: it
// started at $2, read as the agent reads it, and its program is called $3.
// Then it waits up to $5 seconds for the process to end. A zombie has ended.
const threadScript = `pid=$1 want=$2 tool=$3 sig=$4 wait=$5
look() {
	case $want in
	*[!0-9]*) st=$(LC_ALL=C ps -o state= -o lstart= -p "$pid" 2>/dev/null |
		awk 'NR == 1 { s = $1; $1 = ""; sub(/^ /, ""); print s " " $0 }') ;;
	*) st=$(sed 's/.*) //' "/proc/$pid/stat" 2>/dev/null | awk '{ print $1 " " $20 }') ;;
	esac
	state=${st%% *}
	[ -n "$st" ] && [ "${state#Z}" = "$state" ] && [ "${st#* }" = "$want" ]
}
[ -r "/proc/$pid/stat" ] || [ -n "$(LC_ALL=C ps -o pid= -p "$pid" 2>/dev/null)" ] || exit 90
look || exit 91
if [ -r "/proc/$pid/cmdline" ]; then
	args=$(tr '\0' ' ' <"/proc/$pid/cmdline" 2>/dev/null)
else
	args=$(LC_ALL=C ps -o args= -p "$pid" 2>/dev/null)
fi
arg0=$(printf '%s\n' "$args" | awk 'NR == 1 { print $1 }')
[ "${arg0##*/}" = "$tool" ] || exit 91
signal() {
	kill -s "$sig" "$pid" 2>/dev/null && return
	look || exit 0
	[ "$(id -u)" = 0 ] && { kill -s "$sig" "$pid" || exit; return; }
	command -v sudo >/dev/null 2>&1 || exit 92
	sudo -n kill -s "$sig" "$pid" || exit
}
signal
i=0
while [ "$i" -lt "$wait" ]; do
	sleep 1
	look || exit 0
	i=$((i + 1))
done
exit 94
`

// StopThread sends a signal to the process of a thread on a device, once it
// has checked that the PID is still that process: that it started when the
// agent said and runs the tool. Then it waits up to wait for it to end. It
// returns ErrGone or ErrChanged if the PID isn't the thread's anymore,
// ErrNotThread if the tool isn't one of threadTools, and ErrStillRunning if
// it hadn't ended in time.
func StopThread(ctx context.Context, r Remote, deviceID string, p ThreadProcess, sig Signal, wait time.Duration) error {
	if p.PID <= 1 || p.Start == "" || p.Tool == "" {
		return ErrChanged
	}
	if !stopsThreadsOf(p.Tool) {
		return ErrNotThread
	}
	if sig != Term && sig != Kill {
		return fmt.Errorf("control: no signal %q", sig)
	}
	pid := strconv.Itoa(p.PID)
	res, err := r.Exec(ctx, deviceID, threadScript, pid, p.Start, p.Tool, string(sig), strconv.Itoa(int(wait/time.Second)))
	if err != nil {
		return err
	}
	switch res.Code {
	case 0:
		return nil
	case codeGone:
		return ErrGone
	case codeChanged:
		return ErrChanged
	case codeNoSudo:
		return ErrNoSudo
	case codeRunning:
		return ErrStillRunning
	}
	return failure("kill -"+string(sig)+" "+pid, res)
}

// parseLook reads what processScript prints of a process.
func parseLook(out string) (age time.Duration, comm, args string, ok bool) {
	lines := strings.SplitN(out, "\n", 3)
	if len(lines) < 2 {
		return 0, "", "", false
	}
	secs, err := strconv.Atoi(strings.TrimSpace(lines[0]))
	if err != nil {
		return 0, "", "", false
	}
	if len(lines) == 3 {
		args = strings.TrimSpace(lines[2])
	}
	return time.Duration(secs) * time.Second, lines[1], args, lines[1] != ""
}

// sameName reports whether a process whose comm and command line are these
// can be the one a sample called name. comm is cut at 15 bytes on Linux and
// is the program's path on macOS, and samples name some processes after
// their program instead.
func sameName(name, comm, args string) bool {
	if name == "" {
		return false
	}
	if name == comm || name == path.Base(comm) {
		return true
	}
	if len(comm) >= 15 && strings.HasPrefix(name, comm) {
		return true
	}
	arg0, _, _ := strings.Cut(args, " ")
	return arg0 != "" && name == path.Base(arg0)
}

// failure returns the error of a script that failed, from what it said.
func failure(what string, res ssh.Result) error {
	msg := strings.TrimSpace(string(res.Stderr))
	if msg == "" {
		msg = strings.TrimSpace(string(res.Stdout))
	}
	switch low := strings.ToLower(msg); {
	case strings.Contains(low, "sudo:") && strings.Contains(low, "password"):
		return ErrSudoPassword
	case strings.Contains(low, "not in the sudoers"), strings.Contains(low, "is not allowed to execute"),
		strings.Contains(low, "may not run sudo"):
		return ErrSudoRefused
	}
	if msg == "" {
		msg = "exit status " + strconv.Itoa(res.Code)
	}
	return &CommandError{What: what, Msg: msg}
}
