// SPDX-License-Identifier: MIT

//go:build !windows

package agent_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// runnerMachine is an inferenceMachine with one runner listening on a usual port.
func runnerMachine(t *testing.T) (*inferenceMachine, *countedRunner) {
	t.Helper()
	m := newInferenceMachine(t)
	r := newCountedRunner(t, `{"id":"qwen3","owned_by":"someone"}`)
	m.usual = []string{strconv.Itoa(r.port)}
	m.listen(t, "127.0.0.1", r.port, "", "")
	m.write(t)
	return m, r
}

func (m *inferenceMachine) state() string { return filepath.Join(m.root, "state", "inference") }

// once runs one round of finding and sending, as the agent's loop starts it.
func (m *inferenceMachine) once(t *testing.T, url string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), threadsBash(t), "agent.sh", "--inference-once") //nolint:gosec // G204: a bash the test picked.
	cmd.Env = m.env("SERVER_URL=" + url)
	out, err := cmd.CombinedOutput()
	t.Logf("--inference-once: err = %v, output: %q", err, out)
}

// printed is what --inference-print prints now.
func (m *inferenceMachine) printed(t *testing.T) string {
	t.Helper()
	_, out := m.print(t)
	return out
}

// beat reads the field that the next heartbeat will carry, or nil if there is none.
func (m *inferenceMachine) beat(t *testing.T) *inferenceBeat {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(m.state(), "beat"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var beat inferenceBeat
	if err := json.Unmarshal(b, &beat); err != nil {
		t.Fatalf("beat %q: %v", b, err)
	}
	return &beat
}

// loop runs the agent as a service does, with a heartbeat and a round of finding every second,
// until the test ends.
func (m *inferenceMachine) loop(t *testing.T, url string) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the heartbeat reads the machine's metrics from /proc, so it runs on Linux only")
	}
	cmd := exec.CommandContext(t.Context(), "bash", "agent.sh")
	cmd.Env = m.env("SERVER_URL="+url, "INTERVAL=1", "INFERENCE_INTERVAL=1", "THREADS_INTERVAL=3600", "SESSIONS_INTERVAL=3600")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		// A round that is running when the agent stops ends by itself.
		for range 300 {
			if _, err := os.Stat(filepath.Join(m.state(), "lock")); err != nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
	})
}

// ssCalls is how many times the finder listed the listening ports.
func (m *inferenceMachine) ssCalls() int {
	b, _ := os.ReadFile(filepath.Join(m.root, "ss.calls"))
	return strings.Count(string(b), "\n")
}

// The first round posts the report as --inference-print prints it, and the beat carries its hash.
// A round with nothing changed sends nothing, the hub asking sends it again, and a runner that
// stopped listening is gone from the next report.
func TestInferenceOnce_reports(t *testing.T) {
	m, _ := runnerMachine(t)
	hub, url := newInferenceHub(t)
	hub.set(func(h *inferenceHub) { h.find = true })
	printed := m.printed(t)

	m.once(t, url)
	if _, n := hub.counts(); n != 1 {
		t.Fatalf("reports after the first round = %d, want 1", n)
	}
	if got := string(hub.report(0)); got != printed {
		t.Errorf("the report sent is not what --inference-print prints:\n%s\nwant:\n%s", got, printed)
	}
	if !strings.Contains(printed, `"kind":"openai"`) {
		t.Errorf("the runner isn't in the report:\n%s", printed)
	}
	if beat := m.beat(t); beat == nil || beat.V != 1 || beat.Hash != sha(hub.report(0)) {
		t.Fatalf("beat = %+v, want v 1 and the hash of the report, %s", beat, sha(hub.report(0)))
	}

	m.once(t, url)
	if _, n := hub.counts(); n != 1 {
		t.Errorf("reports after a round without change = %d, want still 1", n)
	}

	// The heartbeat's answer said {"inference":{"enabled":true,"report":true}}.
	writeFile(t, filepath.Join(m.state(), "want"), "")
	m.once(t, url)
	if _, n := hub.counts(); n != 2 {
		t.Fatalf("reports after the hub asked = %d, want 2", n)
	}
	if string(hub.report(1)) != string(hub.report(0)) {
		t.Errorf("the report the hub asked for differs from the last one:\n%s\n%s", hub.report(1), hub.report(0))
	}
	if _, err := os.Stat(filepath.Join(m.state(), "want")); !os.IsNotExist(err) {
		t.Errorf("the request is still there after the report went: %v", err)
	}

	writeFile(t, filepath.Join(m.root, "ss.txt"), "")
	m.once(t, url)
	if _, n := hub.counts(); n != 3 {
		t.Fatalf("reports after the runner stopped = %d, want 3", n)
	}
	if got := string(hub.report(2)); got != `{"v":1,"runners":[],"leftOut":0}`+"\n" {
		t.Errorf("the report after the runner stopped = %s, want no runners", got)
	}
	if beat := m.beat(t); beat == nil || beat.Hash != sha(hub.report(2)) {
		t.Errorf("beat = %+v, want the hash of the last report", beat)
	}
}

// A report the hub refuses (400) is never posted again, even when the hub asks, since it would
// refuse it again; the beat keeps the hash of the last report it took. A change sends the new one.
func TestInferenceOnce_refused(t *testing.T) {
	m, _ := runnerMachine(t)
	hub, url := newInferenceHub(t)
	hub.set(func(h *inferenceHub) { h.find, h.status = true, http.StatusBadRequest })
	m.once(t, url)
	if _, n := hub.counts(); n != 1 {
		t.Fatalf("reports = %d, want 1", n)
	}
	if b, err := os.ReadFile(filepath.Join(m.state(), "refused")); err != nil || strings.TrimSpace(string(b)) != sha(hub.report(0)) {
		t.Errorf("refused = %q, %v; want the hash of the report", b, err)
	}
	if beat := m.beat(t); beat == nil || beat.Hash != "" {
		t.Errorf("beat after a refusal = %+v, want one with no hash", beat)
	}

	hub.set(func(h *inferenceHub) { h.status = http.StatusOK })
	writeFile(t, filepath.Join(m.state(), "want"), "")
	for range 2 {
		m.once(t, url)
	}
	if _, n := hub.counts(); n != 1 {
		t.Errorf("reports in the next rounds = %d, want still 1", n)
	}

	writeFile(t, filepath.Join(m.root, "ss.txt"), "")
	m.once(t, url)
	if _, n := hub.counts(); n != 2 {
		t.Fatalf("reports once the runners changed = %d, want 2", n)
	}
	if beat := m.beat(t); beat == nil || beat.Hash != sha(hub.report(1)) {
		t.Errorf("beat once the report went = %+v, want its hash", beat)
	}
	if _, err := os.Stat(filepath.Join(m.state(), "refused")); !os.IsNotExist(err) {
		t.Errorf("refused is still kept after a report was taken: %v", err)
	}
}

// The loop: with finding off, no port is listed or asked anything and the heartbeat has no
// inference field. On, the runner reaches the hub and the heartbeats carry the report's hash,
// a hub that restarted gets the report again, and a runner that stops listening goes. Off again,
// nothing more is probed, and the field and what was sent go.
func TestInference_heartbeat(t *testing.T) {
	m, runner := runnerMachine(t)
	hub, url := newInferenceHub(t)
	m.loop(t, url)
	heartbeats := func() int { n, _ := hub.counts(); return n }
	reports := func() int { _, n := hub.counts(); return n }

	waitUntil(t, "3 heartbeats", func() bool { return heartbeats() >= 3 })
	for i := range heartbeats() {
		if got := skeleton(hub.heartbeat(i)); got != heartbeat151 {
			t.Errorf("heartbeat %d with finding off:\n%s\nwant:\n%s", i, got, heartbeat151)
		}
	}
	if n, calls := runner.got.Load(), m.ssCalls(); n != 0 || calls != 0 {
		t.Errorf("with finding off the runner got %d requests and the ports were listed %d times, want none", n, calls)
	}
	if n := reports(); n != 0 {
		t.Errorf("reports with finding off = %d, want 0", n)
	}

	hub.set(func(h *inferenceHub) { h.find = true })
	waitUntil(t, "a report", func() bool { return reports() == 1 })
	if !strings.Contains(string(hub.report(0)), fmt.Sprintf(`{"port":%d,"bind":"loopback","kind":"openai"`, runner.port)) {
		t.Errorf("the report has no runner on %d:\n%s", runner.port, hub.report(0))
	}
	// The one going now may have left before the beat was written.
	since := heartbeats() + 1
	waitUntil(t, "3 heartbeats with the field", func() bool { return heartbeats() >= since+3 })
	for i := since; i < heartbeats(); i++ {
		var hb struct {
			Inference *inferenceBeat `json:"inference"`
		}
		if err := json.Unmarshal(hub.heartbeat(i), &hb); err != nil {
			t.Fatal(err)
		}
		if hb.Inference == nil || hb.Inference.V != 1 || hb.Inference.Hash != sha(hub.report(0)) {
			t.Errorf("heartbeat %d with finding on carries %+v, want the hash of the report", i, hb.Inference)
		}
	}
	if n := reports(); n != 1 {
		t.Errorf("reports while nothing changed = %d, want 1", n)
	}

	// The hub restarted, so it has no report and asks for one.
	hub.set(func(h *inferenceHub) { h.hash = "" })
	waitUntil(t, "the report the hub asked for", func() bool { return reports() == 2 })
	if string(hub.report(1)) != string(hub.report(0)) {
		t.Errorf("the report the hub asked for differs:\n%s\n%s", hub.report(1), hub.report(0))
	}

	writeFile(t, filepath.Join(m.root, "ss.txt"), "")
	waitUntil(t, "the report without the runner", func() bool { return reports() == 3 })
	if !strings.Contains(string(hub.report(2)), `"runners":[]`) {
		t.Errorf("the report after the runner stopped listening still has it:\n%s", hub.report(2))
	}

	hub.set(func(h *inferenceHub) { h.find = false })
	since = heartbeats()
	waitUntil(t, "3 heartbeats with finding off again", func() bool { return heartbeats() >= since+3 })
	// The first may still carry the field: it went before the agent learned that finding is off.
	for i := since + 1; i < heartbeats(); i++ {
		if got := skeleton(hub.heartbeat(i)); got != heartbeat151 {
			t.Errorf("heartbeat %d with finding off again:\n%s\nwant:\n%s", i, got, heartbeat151)
		}
	}
	calls := m.ssCalls()
	// INFERENCE_INTERVAL is 1 s, so an agent that kept finding would have listed the ports by now.
	time.Sleep(3 * time.Second)
	if n := m.ssCalls(); n != calls {
		t.Errorf("the ports were listed %d more times with finding off", n-calls)
	}
	for _, f := range []string{"beat", "sent", "report.json"} {
		if _, err := os.Stat(filepath.Join(m.state(), f)); !os.IsNotExist(err) {
			t.Errorf("%s is still kept with finding off: %v", f, err)
		}
	}
}

// A hub older than agent 1.7.0 says nothing about runners: the heartbeat stays as it was, and
// nothing is probed or posted.
func TestInference_olderHub(t *testing.T) {
	m, runner := runnerMachine(t)
	hub, url := newInferenceHub(t)
	hub.set(func(h *inferenceHub) { h.older = true })
	m.loop(t, url)
	waitUntil(t, "4 heartbeats", func() bool { n, _ := hub.counts(); return n >= 4 })
	n, reports := hub.counts()
	for i := range n {
		if got := skeleton(hub.heartbeat(i)); got != heartbeat151 {
			t.Errorf("heartbeat %d to an older hub:\n%s\nwant:\n%s", i, got, heartbeat151)
		}
	}
	if got, calls := runner.got.Load(), m.ssCalls(); got != 0 || calls != 0 || reports != 0 {
		t.Errorf("with an older hub the runner got %d requests, the ports were listed %d times and %d reports went; want none", got, calls, reports)
	}
	if _, err := os.Stat(m.state()); !os.IsNotExist(err) {
		t.Errorf("the agent keeps runner state for an older hub: %v", err)
	}
}

// A heartbeat answered with 401 or 403, from a hub that refuses this agent, or 409, as on the
// machine the hub runs on, turns finding off: no port is listed again, and the field and what
// was sent go.
func TestInference_heartbeatRefused(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusConflict} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			m, _ := runnerMachine(t)
			hub, url := newInferenceHub(t)
			hub.set(func(h *inferenceHub) { h.find = true })
			m.loop(t, url)
			waitUntil(t, "a report", func() bool { _, n := hub.counts(); return n == 1 })
			waitUntil(t, "the beat", func() bool { return m.beat(t) != nil })

			hub.set(func(h *inferenceHub) { h.refuse = status })
			since, _ := hub.counts()
			waitUntil(t, "a refused heartbeat", func() bool { n, _ := hub.counts(); return n > since })
			// A round may have started before that heartbeat; let it end.
			waitUntil(t, "no round running", func() bool {
				_, err := os.Stat(filepath.Join(m.state(), "lock"))
				return os.IsNotExist(err)
			})
			calls := m.ssCalls()
			// INFERENCE_INTERVAL is 1 s, so rounds left running would list the ports again here.
			// After a 401 or 403 the loop also waits 5 minutes for its next heartbeat; the beat
			// and sent files below are what show the switch went off.
			time.Sleep(3 * time.Second)
			if n := m.ssCalls(); n != calls {
				t.Errorf("the ports were listed %d more times after HTTP %d", n-calls, status)
			}
			for _, f := range []string{"beat", "sent"} {
				if _, err := os.Stat(filepath.Join(m.state(), f)); !os.IsNotExist(err) {
					t.Errorf("%s is still kept after HTTP %d: %v", f, status, err)
				}
			}
		})
	}
}

// Turning finding off while a round is slow stops it at once, whether it waits on the port list,
// a runner or the hub: the runner is asked nothing more, nothing is posted, and nothing the round
// found is kept. Without the pkill in start_inference, the round waits out what it was waiting on
// and goes on; without the kill, a round whose post was cut short still leaves the field.
func TestInference_offDuringSlowRound(t *testing.T) {
	for _, tc := range []struct {
		name string
		// slow makes the round slow and waits until it is.
		slow func(t *testing.T, m *inferenceMachine, r *countedRunner, hub *inferenceHub)
	}{
		{"listing the ports", func(t *testing.T, m *inferenceMachine, _ *countedRunner, _ *inferenceHub) {
			t.Helper()
			writeFile(t, filepath.Join(m.root, "slow"), "")
			calls := m.ssCalls()
			waitUntil(t, "a slow round", func() bool { return m.ssCalls() > calls })
		}},
		{"asking a runner", func(t *testing.T, _ *inferenceMachine, r *countedRunner, _ *inferenceHub) {
			t.Helper()
			r.slow.Store(true)
			got := r.got.Load()
			waitUntil(t, "a slow request", func() bool { return r.got.Load() > got })
		}},
		// The hub asks for a report again, as when it lost the last one.
		{"posting the report", func(t *testing.T, _ *inferenceMachine, _ *countedRunner, hub *inferenceHub) {
			t.Helper()
			_, reports := hub.counts()
			hub.set(func(h *inferenceHub) { h.slowPost, h.hash = true, "lost" })
			waitUntil(t, "a slow report", func() bool { _, n := hub.counts(); return n > reports })
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, runner := runnerMachine(t)
			writeExec(t, filepath.Join(m.bin, "ss"), "#!/bin/sh\necho >> '"+m.root+"/ss.calls'\n[ -f '"+m.root+"/slow' ] && sleep 8\ncat '"+m.root+"/ss.txt'\n")
			hub, url := newInferenceHub(t)
			hub.set(func(h *inferenceHub) { h.find = true })
			m.loop(t, url)
			waitUntil(t, "a report", func() bool { _, n := hub.counts(); return n == 1 })
			waitUntil(t, "the beat", func() bool { return m.beat(t) != nil })

			tc.slow(t, m, runner, hub)
			hub.set(func(h *inferenceHub) { h.find = false })
			since, _ := hub.counts()
			waitUntil(t, "a heartbeat with finding off", func() bool { n, _ := hub.counts(); return n > since })
			// The loop stops the round right after that heartbeat; a request it was making
			// before then may still arrive.
			time.Sleep(500 * time.Millisecond)
			got := runner.got.Load()
			_, reports := hub.counts()
			// ss sleeps 8 s, a runner and the hub less; a round that wasn't stopped would go on by then.
			time.Sleep(10 * time.Second)
			if n := runner.got.Load(); n != got {
				t.Errorf("the runner got %d more requests after finding went off", n-got)
			}
			if _, n := hub.counts(); n != reports {
				t.Errorf("%d reports went after finding went off", n-reports)
			}
			if _, err := os.Stat(filepath.Join(m.state(), "lock")); !os.IsNotExist(err) {
				t.Errorf("the stopped round still holds its lock: %v", err)
			}
			for _, f := range []string{"beat", "sent", "report.json"} {
				if _, err := os.Stat(filepath.Join(m.state(), f)); !os.IsNotExist(err) {
					t.Errorf("%s is still kept after the round stopped: %v", f, err)
				}
			}
		})
	}
}

// The ports that an admin added come with the answer to a heartbeat. The agent looks at them as at
// the usual ones, and no more once they're gone, and forgets them when finding goes off.
func TestInference_extraPorts(t *testing.T) {
	m := newInferenceMachine(t)
	extra, other := newCountedRunner(t, `{"id":"qwen3","owned_by":"someone"}`), newCountedRunner(t, `{"id":"m","owned_by":"someone"}`)
	m.listen(t, "127.0.0.1", extra.port, "python3 201 1 python3 wrapper.py", "")
	m.listen(t, "127.0.0.1", other.port, "python3 202 1 python3 -m http.server", "")
	m.write(t)
	hub, url := newInferenceHub(t)
	hub.set(func(h *inferenceHub) { h.find = true })
	m.loop(t, url)
	latest := func() string {
		_, n := hub.counts()
		if n == 0 {
			return ""
		}
		return string(hub.report(n - 1))
	}
	waitUntil(t, "a report with no runner", func() bool { return strings.Contains(latest(), `"runners":[]`) })

	hub.set(func(h *inferenceHub) { h.ports = fmt.Sprintf("1,%d", extra.port) })
	found := fmt.Sprintf(`"runners":[{"port":%d,"bind":"loopback","kind":"openai","status":"up","pid":201,`, extra.port)
	waitUntil(t, "a report with the runner on the extra port", func() bool { return strings.Contains(latest(), found) })
	if out := m.printed(t); out != latest() {
		t.Errorf("--inference-print = %s, want the report sent, %s", out, latest())
	}

	hub.set(func(h *inferenceHub) { h.ports = "" })
	waitUntil(t, "a report without it", func() bool { return strings.Contains(latest(), `"runners":[]`) })

	hub.set(func(h *inferenceHub) { h.ports = strconv.Itoa(extra.port) })
	waitUntil(t, "a report with it again", func() bool { return strings.Contains(latest(), found) })
	hub.set(func(h *inferenceHub) { h.find = false })
	waitUntil(t, "the ports to be forgotten", func() bool {
		_, err := os.Stat(filepath.Join(m.state(), "ports"))
		return os.IsNotExist(err)
	})
	if n := other.got.Load(); n != 0 {
		t.Errorf("a port that nobody added got %d requests, want none", n)
	}
}

// Only a list of ports from the hub is kept, and an extra port goes before the usual ones, so the
// limit of 30 doesn't leave it out.
func TestInference_extraPortsFirst(t *testing.T) {
	m := newInferenceMachine(t)
	openai := &fakeRunner{name: "openai", routes: map[string]fakeRoute{
		"/v1/models": {200, `{"object":"list","data":[{"id":"m","owned_by":"someone"}]}`},
	}}
	closed := make([]int, 30)
	for i := range closed {
		closed[i] = i + 1
		m.usual = append(m.usual, strconv.Itoa(closed[i]))
		m.listen(t, "127.0.0.1", closed[i], "", "")
	}
	p := openai.serve(t)
	m.listen(t, "127.0.0.1", p, "", "")
	for ports, want := range map[string]int{fmt.Sprintf("9000,%d", p): 1, fmt.Sprintf("1%d,9000", p): 0, "": 0} {
		writeFile(t, filepath.Join(m.state(), "ports"), ports+"\n")
		if rep, out := m.print(t); len(rep.Runners) != want {
			t.Errorf("with the extra ports %q, %d runners, want %d:\n%s", ports, len(rep.Runners), want, out)
		}
	}
}
