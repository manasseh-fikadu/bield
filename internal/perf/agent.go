package main

import (
	"context"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	agentScript = "agent/agent.sh"
	// fourDays is how many rounds of reading an agent starts in four days:
	// sessions once a minute, and threads four times. What bash keeps about
	// them grows evenly up to the limit on processes, often about 30,000.
	fourDays = 4 * 24 * 60 * 5
	// beats is how many heartbeats it measures. Eight are two minutes, which
	// is two rounds of sessions and eight of threads.
	beats = 8
)

// These go into a copy of agent.sh around its loop. The first ages the agent:
// it has the agent's own functions start as many background rounds as it would
// in BIELD_PERF_ROUNDS, with nothing for each to do, so what the shell keeps
// about finished rounds is what a long run leaves. Asking for the time each
// round would double how long that takes, so the functions skip it until the
// end. The second notes the CPU time of the shell and everything it ran, after
// each heartbeat.
const (
	ageScript = `
perf_note() { { echo "at $SECONDS"; times; } >> "$BIELD_PERF_NOTES"; }
perf_round() {
  local last=$2
  while [ "${!3}" = "$last" ]; do
    NEXT_SCAN=0 NEXT_THR=0
    "$1"
  done
}
perf_starts=$(declare -f start_sessions start_threads)
eval "${perf_starts//'$(date +%s)'/0}"
nice() { :; }
CODING=1
for ((perf_i = 0; perf_i < BIELD_PERF_ROUNDS; perf_i++)); do
  if ((perf_i % 5)); then perf_round start_threads "$THR_PID" THR_PID; else perf_round start_sessions "$SCAN_PID" SCAN_PID; fi
done
unset -f nice
eval "$perf_starts"
CODING=0 NEXT_SCAN=0 NEXT_THR=0 SCAN_PID="" THR_PID="" THR_ON=""
perf_note
`
	noteScript = "  perf_note\n"
)

// instrument returns a copy of agent.sh that ages itself and notes what it
// uses.
func instrument(script string) (string, error) {
	const loop, end = "\nwhile true; do\n", "\n  sleep \"$delay\"\ndone\n"
	at := strings.LastIndex(script, loop)
	if at < 0 || !strings.HasSuffix(script, end) {
		return "", errors.New("agent.sh doesn't end in the loop that sends heartbeats, so internal/perf/agent.go needs to change with it")
	}
	for _, name := range []string{"start_sessions() {", "start_threads() {", "\nSCAN_PID=", "\nTHR_PID=", "\nNEXT_SCAN=", "\nNEXT_THR=", "\nCODING="} {
		if !strings.Contains(script, name) {
			return "", fmt.Errorf("agent.sh has no %q, so internal/perf/agent.go needs to change with it", strings.TrimSpace(name))
		}
	}
	return script[:at] + ageScript + strings.TrimSuffix(script[at:], "done\n") + noteScript + "done\n", nil
}

// A note is what an agent had used at a time.
type note struct{ at, cpu time.Duration }

// parseNotes reads what perf_note writes: the shell's age in seconds, and then
// what bash's times prints, user and system time of the shell and of its
// children.
func parseNotes(s string) ([]note, error) {
	var out []note
	for block := range strings.SplitSeq(s, "at ") {
		fields := strings.Fields(block)
		if len(fields) < 5 {
			// Before the first, or half written.
			continue
		}
		sec, err := strconv.Atoi(fields[0])
		if err != nil {
			return nil, err
		}
		n := note{at: time.Duration(sec) * time.Second}
		for _, f := range fields[1:5] {
			d, err := time.ParseDuration(f)
			if err != nil {
				return nil, err
			}
			n.cpu += d
		}
		out = append(out, n)
	}
	return out, nil
}

// measureAgent runs two copies of the agent against a hub that only says
// thanks: one that has just started, and one with four days behind it.
func measureAgent(ctx context.Context, b *bench) error {
	raw, err := os.ReadFile(agentScript)
	if err != nil {
		return err
	}
	script, err := instrument(string(raw))
	if err != nil {
		return err
	}
	file := filepath.Join(b.dir, "agent.sh")
	if err := os.WriteFile(file, []byte(script), 0o600); err != nil { //nolint:gosec // G703: in this run's directory.
		return err
	}
	home := filepath.Join(b.dir, "home")
	if err := writeSessions(home, time.Now()); err != nil {
		return err
	}

	var beatBytes, beatCount, reports atomic.Int64
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, _ := io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/heartbeat") {
			beatBytes.Add(n)
			beatCount.Add(1)
			_, _ = io.WriteString(w, `{"coding":{"enabled":true}}`)
			return
		}
		reports.Add(1)
		_, _ = io.WriteString(w, "{}")
	}))
	defer srv.Close()
	ca := filepath.Join(b.dir, "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		return err
	}

	type result struct{ cpu, memory float64 }
	var (
		wg      sync.WaitGroup
		results [2]result
		errs    [2]error
	)
	for i, rounds := range []int{0, fourDays} {
		wg.Go(func() {
			results[i].cpu, results[i].memory, errs[i] = runAgent(ctx, b, file, home, srv.URL, ca, rounds)
		})
	}
	wg.Wait()
	if err := errors.Join(errs[:]...); err != nil {
		return err
	}
	if reports.Load() == 0 {
		return errors.New("the agents reported no sessions, so this measured less than an agent does")
	}
	b.set("agent.fresh", results[0].cpu)
	b.set("agent.aged", results[1].cpu)
	b.set("agent.memory", results[1].memory)
	b.set("agent.heartbeat", float64(beatBytes.Load())/float64(beatCount.Load())/1000)
	return nil
}

// runAgent runs one agent for a few heartbeats after it has done rounds, and
// returns its CPU use in percent of a core and its memory in megabytes.
func runAgent(ctx context.Context, b *bench, script, home, url, ca string, rounds int) (cpu, memory float64, err error) {
	dir, err := os.MkdirTemp(b.dir, "agent-")
	if err != nil {
		return 0, 0, err
	}
	notes := filepath.Join(dir, "notes")
	conf := filepath.Join(dir, "env")
	if err := os.WriteFile(conf, []byte("SERVER_URL="+url+"\nSECRET=none\n"), 0o600); err != nil {
		return 0, 0, err
	}
	var logs strings.Builder
	command := func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, "/bin/bash", append([]string{script}, args...)...) //nolint:gosec // G204: a copy of agent.sh.
		// Nothing else of this environment: several variables, such as CODEX_HOME
		// and XDG_DATA_HOME, would have it read a person's own sessions.
		cmd.Env = []string{
			"PATH=" + os.Getenv("PATH"), "HOME=" + home, "BIELD_AGENT_CONF=" + conf, "BIELD_AGENT_STATE=" + filepath.Join(dir, "state"),
			"CURL_CA_BUNDLE=" + ca, "BIELD_PERF_NOTES=" + notes, "BIELD_PERF_ROUNDS=" + strconv.Itoa(rounds),
		}
		cmd.Stderr = &logs
		// Its own process group, to stop what it runs with it.
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
		cmd.WaitDelay = 5 * time.Second
		return cmd
	}
	// The first read of every session happens once in an agent's life.
	if err := command("--sessions-once").Run(); err != nil {
		return 0, 0, fmt.Errorf("agent.sh --sessions-once: %w\n%s", err, logs.String())
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	cmd := command()
	if err := cmd.Start(); err != nil {
		return 0, 0, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case err := <-done:
			return 0, 0, fmt.Errorf("the agent stopped: %w\n%s", errors.Join(err, ctx.Err()), logs.String())
		case <-tick.C:
		}
		text, err := os.ReadFile(notes) //nolint:gosec // G304: in this run's directory.
		if err != nil {
			continue
		}
		got, err := parseNotes(string(text))
		if err != nil {
			return 0, 0, err
		}
		if len(got) <= beats {
			continue
		}
		_, memory, err := usage(ctx, cmd.Process.Pid)
		cancel()
		<-done //nolint:errcheck // It was told to stop.
		if err != nil {
			return 0, 0, err
		}
		if logs.Len() > 0 {
			return 0, 0, fmt.Errorf("the agent had trouble:\n%s", logs.String())
		}
		first, last := got[0], got[beats]
		return (last.cpu - first.cpu).Seconds() / (last.at - first.at).Seconds() * 100, memory, nil
	}
}

// writeSessions makes up a home directory with 200 Claude Code sessions of the
// last weeks, so that every run reads the same amount, and none of a person's.
func writeSessions(home string, now time.Time) error {
	for i := range 200 {
		dir := filepath.Join(home, ".claude", "projects", fmt.Sprintf("-home-demo-project-%d", i%10))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		id := fmt.Sprintf("00000000-0000-4000-8000-%012d", i)
		began := now.Add(-time.Duration(i+1) * 3 * time.Hour).UTC()
		var s strings.Builder
		for j := range 100 {
			fmt.Fprintf(&s, `{"parentUuid":null,"isSidechain":false,"type":"assistant","uuid":"u-%d-%d","timestamp":%q,`+
				`"message":{"id":"msg_%d_%d","model":"claude-sonnet-5-5","stop_reason":"end_turn","usage":{"input_tokens":%d,`+
				`"cache_creation_input_tokens":100,"cache_read_input_tokens":5000,"output_tokens":200,"speed":"standard"},`+
				`"content":[{"type":"text","text":"Made up."}]},"requestId":"req_%d_%d","cwd":"/home/demo/project-%d","sessionId":%q}`+"\n",
				i, j, began.Add(time.Duration(j)*time.Minute).Format("2006-01-02T15:04:05.000Z"), i, j, 10+j, i, j, i%10, id)
		}
		if err := os.WriteFile(filepath.Join(dir, id+".jsonl"), []byte(s.String()), 0o600); err != nil {
			return err
		}
	}
	return nil
}
