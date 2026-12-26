// SPDX-License-Identifier: MIT

//go:build !windows

package agent_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// threadsBeat is the heartbeat's threads field, as threads.Beat in internal/threads.
type threadsBeat struct {
	V    int    `json:"v"`
	Hash string `json:"hash"`
	List []struct {
		ID    string `json:"id"`
		Tool  string `json:"tool"`
		State string `json:"s"`
		At    int64  `json:"at"`
	} `json:"list"`
}

// threadsHub answers heartbeats and thread reports as Bield does: while watch is on, a heartbeat
// with a threads field whose hash isn't that of the last report it took asks for a report.
type threadsHub struct {
	mu    sync.Mutex
	watch bool
	// hubMachine says the agent runs on the machine the hub runs on, whose heartbeat the hub
	// answers with a 409 and no coding key while watch is off. refused runs on each.
	hubMachine bool
	refused    func()
	status     int    // the answer to a report
	body       string // and its body
	hash       string // of the last report taken
	heartbeats [][]byte
	reports    [][]byte
}

func newThreadsHub(t *testing.T) (*threadsHub, string) {
	t.Helper()
	h := &threadsHub{status: http.StatusNoContent}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		h.mu.Lock()
		defer h.mu.Unlock()
		switch r.URL.Path {
		case "/api/agent/heartbeat":
			h.heartbeats = append(h.heartbeats, b)
			if !h.watch && h.hubMachine {
				if h.refused != nil {
					h.refused()
				}
				w.WriteHeader(http.StatusConflict)
				_, _ = io.WriteString(w, `{"error":"Bield runs on this machine and measures it itself, so it doesn't need the agent"}`)
				return
			}
			if !h.watch {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			var hb struct {
				Threads *threadsBeat `json:"threads"`
			}
			if json.Unmarshal(b, &hb) != nil || hb.Threads == nil {
				_, _ = io.WriteString(w, `{"coding":{"enabled":true}}`)
				return
			}
			_, _ = fmt.Fprintf(w, `{"coding":{"enabled":true},"threads":{"report":%t}}`, h.hash == "" || h.hash != hb.Threads.Hash)
		case "/api/agent/threads":
			h.reports = append(h.reports, b)
			if h.status/100 == 2 {
				sum := sha256.Sum256(b)
				h.hash = hex.EncodeToString(sum[:])
			}
			w.WriteHeader(h.status)
			_, _ = io.WriteString(w, h.body)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return h, srv.URL
}

func (h *threadsHub) set(f func(h *threadsHub)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	f(h)
}

func (h *threadsHub) counts() (heartbeats, reports int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.heartbeats), len(h.reports)
}

func (h *threadsHub) report(i int) []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.reports[i]
}

func (h *threadsHub) heartbeat(i int) []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.heartbeats[i]
}

// threadsOnce runs one round of reading and sending threads, as the agent's loop starts it.
func (m *threadsMachine) once(t *testing.T, url string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), threadsBash(t), "agent.sh", "--threads-once") //nolint:gosec // G204: a bash the test picked.
	cmd.Env = m.env("SERVER_URL=" + url)
	out, err := cmd.CombinedOutput()
	t.Logf("--threads-once: err = %v, output: %q", err, out)
}

// loop runs the agent as a service does, with a heartbeat every second, until the test ends.
func (m *threadsMachine) loop(t *testing.T, url string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "bash", "agent.sh")
	cmd.Env = m.env("SERVER_URL="+url, "INTERVAL=1", "THREADS_INTERVAL=1", "SESSIONS_INTERVAL=3600")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		// A round that is running when the agent stops ends by itself.
		for range 300 {
			_, err1 := os.Stat(filepath.Join(m.state(), "lock"))
			_, err2 := os.Stat(filepath.Join(filepath.Dir(m.state()), "sessions", "lock"))
			if err1 != nil && err2 != nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
	})
}

// slowRead makes a read of the threads create the file read and then hang for as long as the file
// slow exists. Remove slow before the test ends, or the read outlives it.
func (m *threadsMachine) slowRead(t *testing.T) (slow, read string) {
	t.Helper()
	dir := filepath.Dir(m.home)
	slow, read = filepath.Join(dir, "slow"), filepath.Join(dir, "read")
	writeExec(t, filepath.Join(m.bin, "ps"), "#!/bin/sh\ncase \"$*\" in *lstart*) [ -f '"+slow+"' ] && { : >> '"+read+"'; while [ -f '"+slow+"' ]; do sleep 0.1; done; } ;; esac\ncat '"+m.ps+"'\n")
	return slow, read
}

// waitHeartbeats waits for n more heartbeats. How long one takes depends on the machine, so tests
// that hold a read check that heartbeats come at all, not how many come in a fixed time.
func (h *threadsHub) waitHeartbeats(t *testing.T, n int) {
	t.Helper()
	start, _ := h.counts()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		got, _ := h.counts()
		if got-start >= n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("heartbeats during a slow read = %d, want %d", got-start, n)
		}
	}
}

func (m *threadsMachine) state() string {
	return filepath.Join(filepath.Dir(m.home), "state", "threads")
}

// beat reads the field that the next heartbeat will carry, or nil if there is none.
func (m *threadsMachine) beat(t *testing.T) *threadsBeat {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(m.state(), "beat"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var beat threadsBeat
	if err := json.Unmarshal(b, &beat); err != nil {
		t.Fatalf("beat %q: %v", b, err)
	}
	return &beat
}

// The first round sends the report, as --threads-print prints it, and the beat names it by its hash
// and lists each thread's state and last activity. Another round sends nothing; a change of state
// only goes in the beat; a new title, or the hub asking, sends the report again.
func TestThreadsOnce_reports(t *testing.T) {
	m := newThreadsMachine(t)
	hub, url := newThreadsHub(t)
	_, printed := m.print(t)

	m.once(t, url)
	if _, n := hub.counts(); n != 1 {
		t.Fatalf("reports after the first round = %d, want 1", n)
	}
	if got := string(hub.report(0)); got != printed {
		t.Errorf("the report sent is not what --threads-print prints:\n%s\nwant:\n%s", got, printed)
	}
	beat := m.beat(t)
	if beat == nil || beat.V != 1 || beat.Hash != sha(hub.report(0)) {
		t.Fatalf("beat = %+v, want v 1 and the hash of the report, %s", beat, sha(hub.report(0)))
	}
	var r threadsReport
	if err := json.Unmarshal(hub.report(0), &r); err != nil {
		t.Fatal(err)
	}
	if len(beat.List) != len(r.Threads) {
		t.Fatalf("beat lists %d threads, the report %d", len(beat.List), len(r.Threads))
	}
	for i, th := range r.Threads {
		if b := beat.List[i]; b.ID != th.ID || b.Tool != th.Tool || b.State != th.State || b.At != th.LastActivityAt {
			t.Errorf("beat entry %d = %+v, want %s %s %s %d", i, b, th.Tool, th.ID, th.State, th.LastActivityAt)
		}
	}

	m.once(t, url)
	if _, n := hub.counts(); n != 1 {
		t.Errorf("reports after a round without change = %d, want still 1", n)
	}

	// The first Claude Code session asks a question now, and its file keeps its time.
	transcript := filepath.Join(m.home, ".claude", "projects", "-home-demo-shop", "7c1a0000-0000-4000-8000-000000000001.jsonl")
	fi, err := os.Stat(transcript)
	if err != nil {
		t.Fatal(err)
	}
	appendTo(t, transcript, `{"parentUuid":"a2","isSidechain":false,"cwd":"/home/demo/shop","sessionId":"7c1a0000-0000-4000-8000-000000000001","uuid":"a3","timestamp":"2026-12-16T09:00:06.000Z","type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_q1","name":"AskUserQuestion","input":{}}],"stop_reason":"tool_use"}}`+"\n")
	if err := os.Chtimes(transcript, fi.ModTime(), fi.ModTime()); err != nil {
		t.Fatal(err)
	}
	m.once(t, url)
	if _, n := hub.counts(); n != 1 {
		t.Errorf("reports after a change of state = %d, want still 1: the beat carries states", n)
	}
	if beat := m.beat(t); beat == nil || beat.Hash != sha(hub.report(0)) || !beatHas(beat, "7c1a0000-0000-4000-8000-000000000001", "waiting") {
		t.Errorf("beat after a change of state = %+v, want the same hash and the session waiting", beat)
	}

	appendTo(t, transcript, `{"type":"custom-title","customTitle":"Fix the checkout total and tax","sessionId":"7c1a0000-0000-4000-8000-000000000001"}`+"\n")
	if err := os.Chtimes(transcript, fi.ModTime(), fi.ModTime()); err != nil {
		t.Fatal(err)
	}
	m.once(t, url)
	if _, n := hub.counts(); n != 2 {
		t.Fatalf("reports after a new title = %d, want 2", n)
	}
	if !strings.Contains(string(hub.report(1)), `"title":"Fix the checkout total and tax"`) {
		t.Errorf("the second report has no new title: %s", hub.report(1))
	}
	if beat := m.beat(t); beat == nil || beat.Hash != sha(hub.report(1)) {
		t.Errorf("beat after the second report = %+v, want the hash %s", beat, sha(hub.report(1)))
	}

	// The heartbeat's answer said {"threads":{"report":true}}.
	writeFile(t, filepath.Join(m.state(), "want"), "")
	m.once(t, url)
	if _, n := hub.counts(); n != 3 {
		t.Fatalf("reports after the hub asked = %d, want 3", n)
	}
	if string(hub.report(2)) != string(hub.report(1)) {
		t.Errorf("the report the hub asked for differs from the last one:\n%s\n%s", hub.report(2), hub.report(1))
	}
	if _, err := os.Stat(filepath.Join(m.state(), "want")); !os.IsNotExist(err) {
		t.Errorf("the request is still there after the report went: %v", err)
	}
}

func beatHas(b *threadsBeat, id, state string) bool {
	for _, e := range b.List {
		if e.ID == id {
			return e.State == state
		}
	}
	return false
}

// A hub without the route (404) gets nothing for 10 minutes, not even the beat, and one that
// refuses a report (400) isn't sent another for 10 minutes, even when it asks, though the beat goes on.
func TestThreadsOnce_refused(t *testing.T) {
	for _, tt := range []struct {
		status   int
		file     string
		withBeat bool
	}{
		{http.StatusNotFound, "backoff", false},
		{http.StatusBadRequest, "refused", true},
	} {
		t.Run(strconv.Itoa(tt.status), func(t *testing.T) {
			m := newThreadsMachine(t)
			hub, url := newThreadsHub(t)
			hub.set(func(h *threadsHub) { h.status = tt.status })
			before := time.Now().Unix()
			m.once(t, url)
			if _, n := hub.counts(); n != 1 {
				t.Fatalf("reports = %d, want 1", n)
			}
			b, err := os.ReadFile(filepath.Join(m.state(), tt.file))
			if err != nil {
				t.Fatal(err)
			}
			until, _ := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
			if until < before+600 || until > time.Now().Unix()+600 {
				t.Errorf("%s = %d, want 10 minutes from %d", tt.file, until, before)
			}
			if got := m.beat(t) != nil; got != tt.withBeat {
				t.Errorf("beat after HTTP %d: %v, want %v", tt.status, got, tt.withBeat)
			}

			writeFile(t, filepath.Join(m.state(), "want"), "")
			hub.set(func(h *threadsHub) { h.status = http.StatusNoContent })
			for range 2 {
				m.once(t, url)
			}
			if _, n := hub.counts(); n != 1 {
				t.Errorf("reports in the next rounds = %d, want still 1", n)
			}
			if got := m.beat(t); (got != nil) != tt.withBeat || (got != nil && got.Hash != "") {
				t.Errorf("beat in the next rounds = %+v, want one: %v, with no hash", got, tt.withBeat)
			}

			// Ten minutes later.
			writeFile(t, filepath.Join(m.state(), tt.file), strconv.FormatInt(before-1, 10)+"\n")
			m.once(t, url)
			if _, n := hub.counts(); n != 2 {
				t.Errorf("reports once the 10 minutes are over = %d, want 2", n)
			}
			if got := m.beat(t); got == nil || got.Hash != sha(hub.report(1)) {
				t.Errorf("beat once the report went = %+v, want its hash", got)
			}
		})
	}
}

// A 404 that says the hub doesn't see this machine on the tailnet is no older hub, so the next
// round sends the report again.
func TestThreadsOnce_notOnTailnet(t *testing.T) {
	m := newThreadsMachine(t)
	hub, url := newThreadsHub(t)
	hub.set(func(h *threadsHub) {
		h.status = http.StatusNotFound
		h.body = `{"error":"this machine isn't on the tailnet as Bield last saw it; it tries again later"}`
	})
	m.once(t, url)
	if _, err := os.Stat(filepath.Join(m.state(), "backoff")); !os.IsNotExist(err) {
		t.Errorf("backoff after a 404 for this machine: %v, want none", err)
	}
	if m.beat(t) == nil {
		t.Error("no beat after a 404 for this machine, want one")
	}
	hub.set(func(h *threadsHub) { h.status, h.body = http.StatusNoContent, "" })
	m.once(t, url)
	if _, n := hub.counts(); n != 2 {
		t.Errorf("reports = %d, want 2: the next round sends it again", n)
	}
}

// heartbeat151 is a 1.5.1 heartbeat's bytes with each value but the version made a placeholder:
// S a string, N a number or null, D the other disks, I the drives, T the temperature sensors, F the
// fans, G the GPUs, M the RAID arrays, Z the ZFS pools, H the health of the drives, B the battery and U the usage, which differ from one machine and moment to the next. The
// disks, drives, sensors, fans, GPUs, RAID arrays, ZFS pools and health came in 1.9.0.
const heartbeat151 = `{"v":N,"agentVersion":"1.9.0","hostname":S,"os":S,"osVersion":S,"kernel":S,"model":S,"arch":S,"metrics":{"cpu":N,"cores":N,"load":[N,N,N],"memUsed":N,"memTotal":N,"swapUsed":N,"swapTotal":N,"diskUsed":N,"diskTotal":N,"disks":D,"drives":I,"netRxTotal":N,"netTxTotal":N,"temp":N,"sensors":T,"fans":F,"gpus":G,"mdstat":M,"zfs":Z,"smart":H,"battery":B,"uptime":N,"procs":N},"usage":U}`

var (
	reUsage   = regexp.MustCompile(`,"usage":(null|\{"groups":\[.*\]\})\}$`)
	reBattery = regexp.MustCompile(`"battery":(null|\{"pct":-?[0-9]+,"charging":(true|false|null),"onAc":(true|false|null)\})`)
	reDisks   = regexp.MustCompile(`"disks":\[(\{"mount":"(?:[^"\\]|\\.)*","used":[0-9]+,"total":[0-9]+\},?)*\]`)
	reDrives  = regexp.MustCompile(`"drives":\[(\{"name":"[A-Za-z0-9._/-]+","read":[0-9]+,"write":[0-9]+\},?)*\]`)
	reSensors = regexp.MustCompile(`"sensors":\[(\{"name":"(?:[^"\\]|\\.)*","temp":-?[0-9]+\.[0-9]\},?)*\]`)
	reFans    = regexp.MustCompile(`"fans":\[(\{"name":"(?:[^"\\]|\\.)*","rpm":[0-9]+\},?)*\]`)
	reGPUs    = regexp.MustCompile(`"gpus":\[(\{"name":"(?:[^"\\]|\\.)*"(,"[a-zA-Z]+":(null|true|false|[0-9.-]+))+\},?)*\]`)
	reMDStat  = regexp.MustCompile(`"mdstat":\[("(?:[^"\\]|\\.)*",?)*\]`)
	reZFS     = regexp.MustCompile(`"zfs":\[(\{"name":"(?:[^"\\]|\\.)*","state":"[A-Z]+"\},?)*\]`)
	reSMART   = regexp.MustCompile(`"smart":(null|\{"v":1,"age":[0-9]+,"at":[0-9]+,"drives":\[.*?\]\})`)
	reString  = regexp.MustCompile(`:"(?:[^"\\]|\\.)*"`)
	reNumber  = regexp.MustCompile(`([:\[,])(?:null|-?[0-9]+(?:\.[0-9]+)?)`)
)

func skeleton(hb []byte) string {
	s := reUsage.ReplaceAllString(string(hb), `,"usage":U}`)
	s = reBattery.ReplaceAllString(s, `"battery":B`)
	s = reDisks.ReplaceAllString(s, `"disks":D`)
	s = reDrives.ReplaceAllString(s, `"drives":I`)
	s = reSensors.ReplaceAllString(s, `"sensors":T`)
	s = reFans.ReplaceAllString(s, `"fans":F`)
	s = reGPUs.ReplaceAllString(s, `"gpus":G`)
	s = reMDStat.ReplaceAllString(s, `"mdstat":M`)
	s = reZFS.ReplaceAllString(s, `"zfs":Z`)
	s = reSMART.ReplaceAllString(s, `"smart":H`)
	s = reString.ReplaceAllStringFunc(s, func(v string) string {
		if v == `:"1.9.0"` {
			return v
		}
		return ":S"
	})
	return reNumber.ReplaceAllString(s, "${1}N")
}

// The loop: with watch off the heartbeat is as 1.5.1 sent it apart from the version, and nothing
// reads threads. With watch on, the heartbeats carry the field and the report goes once, and again
// when the hub asks, such as after it restarted. Off again, the field goes away.
func TestThreads_heartbeat(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the heartbeat reads the machine's metrics from /proc, so it runs on Linux only")
	}
	m := newThreadsMachine(t)
	read := filepath.Join(filepath.Dir(m.home), "read")
	writeExec(t, filepath.Join(m.bin, "ps"), "#!/bin/sh\ncase \"$*\" in *lstart*) : >> '"+read+"' ;; esac\ncat '"+m.ps+"'\n")
	hub, url := newThreadsHub(t)
	m.loop(t, url)
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatalf("timed out waiting for %s", what)
	}
	heartbeats := func() int { n, _ := hub.counts(); return n }
	reports := func() int { _, n := hub.counts(); return n }

	waitFor("3 heartbeats", func() bool { return heartbeats() >= 3 })
	for i := range heartbeats() {
		if got := skeleton(hub.heartbeat(i)); got != heartbeat151 {
			t.Errorf("heartbeat %d with watch off:\n%s\nwant as 1.5.1:\n%s\nfrom %s", i, got, heartbeat151, hub.heartbeat(i))
		}
	}
	if _, err := os.Stat(read); !os.IsNotExist(err) {
		t.Errorf("the threads were read with watch off: %v", err)
	}
	if n := reports(); n != 0 {
		t.Errorf("reports with watch off = %d, want 0", n)
	}

	hub.set(func(h *threadsHub) { h.watch = true })
	waitFor("a report", func() bool { return reports() == 1 })
	// The one going now may have left before the beat was written.
	since := heartbeats() + 1
	waitFor("3 heartbeats with the field", func() bool { return heartbeats() >= since+3 })
	for i := since; i < heartbeats(); i++ {
		var hb struct {
			Threads *threadsBeat `json:"threads"`
		}
		if err := json.Unmarshal(hub.heartbeat(i), &hb); err != nil {
			t.Fatal(err)
		}
		if hb.Threads == nil || hb.Threads.Hash != sha(hub.report(0)) || len(hb.Threads.List) != len(fixtureThreads) {
			t.Errorf("heartbeat %d with watch on carries %+v, want the hash of the report and %d threads", i, hb.Threads, len(fixtureThreads))
		}
	}
	if n := reports(); n != 1 {
		t.Errorf("reports while nothing changed = %d, want 1", n)
	}

	// The hub restarted, so it has no report and asks for one.
	hub.set(func(h *threadsHub) { h.hash = "" })
	waitFor("the report the hub asked for", func() bool { return reports() == 2 })
	if string(hub.report(1)) != string(hub.report(0)) {
		t.Errorf("the report the hub asked for differs:\n%s\n%s", hub.report(1), hub.report(0))
	}

	hub.set(func(h *threadsHub) { h.watch = false })
	since = heartbeats()
	waitFor("3 heartbeats with watch off again", func() bool { return heartbeats() >= since+3 })
	// The first may still carry the field: it went before the agent learned that watch is off.
	for i := since + 1; i < heartbeats(); i++ {
		if got := skeleton(hub.heartbeat(i)); got != heartbeat151 {
			t.Errorf("heartbeat %d with watch off again:\n%s\nwant as 1.5.1:\n%s", i, got, heartbeat151)
		}
	}
	if _, err := os.Stat(filepath.Join(m.state(), "sent")); !os.IsNotExist(err) {
		t.Errorf("what was sent is still kept with watch off: %v", err)
	}
}

// A slow read of the threads never makes a heartbeat late.
func TestThreads_heartbeatNotLate(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the heartbeat reads the machine's metrics from /proc, so it runs on Linux only")
	}
	m := newThreadsMachine(t)
	slow, read := m.slowRead(t)
	writeFile(t, slow, "")
	hub, url := newThreadsHub(t)
	hub.set(func(h *threadsHub) { h.watch = true })
	m.loop(t, url)
	t.Cleanup(func() { _ = os.Remove(slow) })
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(read); err == nil {
			break
		}
	}
	if _, err := os.Stat(read); err != nil {
		t.Fatalf("the threads were never read: %v", err)
	}
	hub.waitHeartbeats(t, 2)
	if _, reports := hub.counts(); reports != 0 {
		t.Errorf("reports while the threads were read = %d, want none", reports)
	}
}

// On the machine the hub runs on, turning watch off makes the heartbeat a 409 with no coding key,
// after which the agent reads no threads and has no field for the next heartbeat.
func TestThreads_hubMachineWatchOff(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the heartbeat reads the machine's metrics from /proc, so it runs on Linux only")
	}
	m := newThreadsMachine(t)
	read := filepath.Join(filepath.Dir(m.home), "read")
	writeExec(t, filepath.Join(m.bin, "ps"), "#!/bin/sh\ncase \"$*\" in *lstart*) echo >> '"+read+"' ;; esac\ncat '"+m.ps+"'\n")
	reads := func() int { b, _ := os.ReadFile(read); return strings.Count(string(b), "\n") } //nolint:gosec // G304: the test's own file.
	hub, url := newThreadsHub(t)
	readsAtRefusal := make(chan int, 1)
	hub.set(func(h *threadsHub) {
		h.watch, h.hubMachine = true, true
		h.refused = func() {
			select {
			case readsAtRefusal <- reads():
			default:
			}
		}
	})
	m.loop(t, url)
	for deadline := time.Now().Add(30 * time.Second); m.beat(t) == nil; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for the threads to be read")
		}
	}

	hub.set(func(h *threadsHub) { h.watch = false })
	var before int
	select {
	case before = <-readsAtRefusal:
	case <-time.After(30 * time.Second):
		t.Fatal("timed out waiting for a heartbeat with watch off")
	}
	// THREADS_INTERVAL is 1 s, so an agent that kept reading would have read again by now.
	time.Sleep(4 * time.Second)
	if n := reads(); n != before {
		t.Errorf("the threads were read %d more times after the hub said watch is off", n-before)
	}
	for _, f := range []string{"beat", "sent"} {
		if _, err := os.Stat(filepath.Join(m.state(), f)); !os.IsNotExist(err) {
			t.Errorf("%s is still kept after the hub said watch is off, so the next heartbeat would carry threads: %v", f, err)
		}
	}
}

// Turning watch off while a round is in a slow read stops it without making a heartbeat wait for
// the read to end, and what that round was writing is forgotten when it does.
func TestThreads_watchOffNotLate(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the heartbeat reads the machine's metrics from /proc, so it runs on Linux only")
	}
	m := newThreadsMachine(t)
	slow, read := m.slowRead(t)
	hub, url := newThreadsHub(t)
	hub.set(func(h *threadsHub) { h.watch = true })
	m.loop(t, url)
	t.Cleanup(func() { _ = os.Remove(slow) })
	for deadline := time.Now().Add(30 * time.Second); m.beat(t) == nil; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for the threads to be read")
		}
	}

	if err := os.WriteFile(slow, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(read); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for a slow read")
		}
	}
	hub.set(func(h *threadsHub) { h.watch = false })
	// The first tells the agent that watch is off, and the second shows it didn't wait for the round.
	hub.waitHeartbeats(t, 2)
	if err := os.Remove(slow); err != nil {
		t.Fatal(err)
	}

	lock := filepath.Join(m.state(), "lock")
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		if _, err := os.Stat(lock); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the stopped round never let go of its lock")
		}
	}
	for _, f := range []string{"beat", "sent"} {
		if _, err := os.Stat(filepath.Join(m.state(), f)); !os.IsNotExist(err) {
			t.Errorf("%s is still kept after the round stopped with watch off: %v", f, err)
		}
	}
}
