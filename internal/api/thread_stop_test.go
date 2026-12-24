package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/ssh/sshtest"
	"github.com/manasseh-fikadu/bield/internal/store"
)

// threadProc is a process on the fake machine: when it started, its
// program, and whether it ignores SIGTERM.
type threadProc struct {
	start, tool string
	ignoresTerm bool
}

// threadMachine answers the script that stops a thread as a machine would,
// with the processes in procs, and keeps the signals it sent.
type threadMachine struct {
	mu    sync.Mutex
	procs map[string]threadProc
	sent  []string
}

func (m *threadMachine) handle(x *sshtest.Exec) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if x.Pty != nil || !strings.Contains(x.Command, "lstart") {
		return 0
	}
	// pid, start, tool, signal and how long to wait.
	a := strings.Split(strings.Trim(x.Command[strings.LastIndex(x.Command, " sh ")+4:], "'"), "' '")
	p, ok := m.procs[a[0]]
	switch {
	case !ok:
		return 90
	case p.start != a[1] || p.tool != a[2]:
		return 91
	}
	m.sent = append(m.sent, "kill -"+a[3]+" "+a[0])
	if a[3] == "TERM" && p.ignoresTerm {
		return 94
	}
	delete(m.procs, a[0])
	return 0
}

func (m *threadMachine) signals() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.sent...)
}

// threadsOn reports threads as a device's agent does, one to each pid and
// start, as s1, s2 and so on.
func threadsOn(t *testing.T, opts api.Options, historyID string, procs ...[2]string) {
	t.Helper()
	var list []string
	for i, p := range procs {
		list = append(list, fmt.Sprintf(`{"id":"s%d","tool":"claude","state":"working","title":"Fix the build %d","startedAt":%d,"lastActivityAt":%d,"pid":%s,"pidStart":%s}`,
			i+1, i+1, time.Now().Unix(), time.Now().Unix(), p[0], p[1]))
	}
	body := `{"v":1,"threads":[` + strings.Join(list, ",") + `],"leftOut":0}`
	if _, err := opts.Threads.Report(historyID, []byte(body), time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestStopThread(t *testing.T) {
	t.Parallel()
	e := newSSHEnv(t, testStore(t), nil)
	e.setUp(t)
	m := &threadMachine{procs: map[string]threadProc{
		"4242": {start: "123456", tool: "claude"},
		"4343": {start: "Wed Dec 16 10:00:00 2026", tool: "claude", ignoresTerm: true},
		// The thread's PID now belongs to a process that started later.
		"4444": {start: "999999", tool: "claude"},
	}}
	e.sshd.Handle(m.handle)
	// An agent, so the list has the laptop's threads.
	if rec := sendBeat(t, e.h, laptopIP, enrolled(t, e.st, "laptop"), laptopBeat); rec.Code != http.StatusOK {
		t.Fatalf("heartbeat = %d %s", rec.Code, rec.Body)
	}
	threadsOn(t, e.opts, "laptop", [2]string{"4242", "123456"},
		[2]string{"4343", `"Wed Dec 16 10:00:00 2026"`}, [2]string{"4444", "555555"})
	threadsOn(t, e.opts, store.HubID, [2]string{"77", "1"})

	stop := func(id string) (int, api.ThreadStopResult, string) {
		t.Helper()
		var res api.ThreadStopResult
		rec := send(t, e.h, http.MethodPost, "/api/threads/"+id+"/stop", laptopIP, "")
		_ = json.Unmarshal(rec.Body.Bytes(), &res)
		return rec.Code, res, rec.Body.String()
	}

	if code, res, body := stop("laptop/s1"); code != http.StatusOK || res != (api.ThreadStopResult{Signal: "TERM"}) {
		t.Errorf("stop = %d %s, want 200 and SIGTERM", code, body)
	}
	if code, res, body := stop("laptop/s2"); code != http.StatusOK || res != (api.ThreadStopResult{Signal: "TERM", Running: true}) {
		t.Errorf("stop one that ignores SIGTERM = %d %s, want 200 and still running", code, body)
	}
	// The list says the next Stop forces it, so the app can say so too.
	forced := func(ip netip.Addr) []string {
		t.Helper()
		var list api.ThreadList
		get(t, e.h, "/api/threads", ip, &list)
		var out []string
		for _, th := range list.Threads {
			if th.Force {
				out = append(out, th.DeviceID+"/"+th.ID)
			}
		}
		return out
	}
	if got := forced(laptopIP); !slices.Equal(got, []string{"laptop/s2"}) {
		t.Errorf("threads to force = %q, want laptop/s2", got)
	}
	if got := forced(phoneIP); got != nil {
		t.Errorf("threads to force for a viewer = %q, want none", got)
	}
	if code, res, body := stop("laptop/s2"); code != http.StatusOK || res != (api.ThreadStopResult{Signal: "KILL"}) {
		t.Errorf("stop it again = %d %s, want 200 and SIGKILL", code, body)
	}
	if got := forced(laptopIP); got != nil {
		t.Errorf("threads to force after SIGKILL stopped it = %q, want none", got)
	}
	if code, _, body := stop("laptop/s3"); code != http.StatusConflict || !strings.Contains(body, "already ended") {
		t.Errorf("stop a reused PID = %d %s, want 409 saying the thread already ended", code, body)
	}
	if code, _, body := stop("bield/s1"); code != http.StatusConflict || !strings.Contains(body, "SSH access isn't set up") {
		t.Errorf("stop with no SSH = %d %s, want 409 saying SSH isn't set up", code, body)
	}
	for _, id := range []string{"laptop/nope", "nope/s1"} {
		if code, _, body := stop(id); code != http.StatusNotFound {
			t.Errorf("stop %s = %d %s, want 404", id, code, body)
		}
	}
	m.procs["4242"] = threadProc{start: "123456", tool: "claude"}
	if rec := send(t, e.h, http.MethodPost, "/api/threads/laptop/s1/stop", phoneIP, ""); rec.Code != http.StatusForbidden {
		t.Errorf("stop as a viewer = %d, want 403", rec.Code)
	}

	if got, want := strings.Join(m.signals(), "|"), "kill -TERM 4242|kill -TERM 4343|kill -KILL 4343"; got != want {
		t.Errorf("sent %q, want %q", got, want)
	}
	var msgs []string
	for _, ev := range e.events(t, api.EventKindProcess) {
		if ev.Actor != alice || ev.DeviceID != "laptop" {
			t.Errorf("event %+v, want one by alice about the laptop", ev)
		}
		msgs = append(msgs, ev.Message)
	}
	want := "Force stopped the thread Fix the build 2 (claude · s2) on laptop|" +
		"Sent the thread Fix the build 2 (claude · s2) on laptop SIGTERM, and it's still running|" +
		"Stopped the thread Fix the build 1 (claude · s1) on laptop"
	if got := strings.Join(msgs, "|"); got != want {
		t.Errorf("events = %q, want %q", got, want)
	}

	// Titles are for admins only, so viewers and viewer tokens get the tool
	// and the ID.
	viewerToken := newToken(t, e.st, "status", store.Viewer, alice)
	for _, c := range []struct {
		name string
		get  func(target string) *httptest.ResponseRecorder
	}{
		{"a viewer", func(target string) *httptest.ResponseRecorder {
			return send(t, e.h, http.MethodGet, target, phoneIP, "")
		}},
		{"a viewer token", func(target string) *httptest.ResponseRecorder {
			return withToken(t, e.h, http.MethodGet, target, serverIP, viewerToken, "")
		}},
	} {
		if rec := c.get("/api/events"); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "Fix the build") {
			t.Errorf("GET /api/events by %s = %d, want 200 with no titles\n%s", c.name, rec.Code, rec.Body)
		}
		rec := c.get("/api/events?kind=process")
		var seen api.EventList
		if err := json.Unmarshal(rec.Body.Bytes(), &seen); err != nil {
			t.Fatalf("GET /api/events by %s: %v\n%s", c.name, err, rec.Body)
		}
		msgs = nil
		for _, ev := range seen.Events {
			msgs = append(msgs, ev.Message)
		}
		want := "Force stopped the thread claude · s2 on laptop|" +
			"Sent the thread claude · s2 on laptop SIGTERM, and it's still running|" +
			"Stopped the thread claude · s1 on laptop"
		if got := strings.Join(msgs, "|"); got != want {
			t.Errorf("events for %s = %q, want %q", c.name, got, want)
		}
	}
}

// TestStopThread_otherPrograms checks that a thread the agent says is of a
// program that isn't a coding tool is listed, but not stopped.
func TestStopThread_otherPrograms(t *testing.T) {
	t.Parallel()
	e := newSSHEnv(t, testStore(t), nil)
	e.setUp(t)
	m := &threadMachine{procs: map[string]threadProc{"14": {start: "100", tool: "crond"}}}
	e.sshd.Handle(m.handle)
	if rec := sendBeat(t, e.h, laptopIP, enrolled(t, e.st, "laptop"), laptopBeat); rec.Code != http.StatusOK {
		t.Fatalf("heartbeat = %d %s", rec.Code, rec.Body)
	}
	body := fmt.Sprintf(`{"v":1,"threads":[{"id":"s1","tool":"crond","state":"waiting","title":"Fix the build","startedAt":%d,"lastActivityAt":%[1]d,"pid":14,"pidStart":100}],"leftOut":0}`,
		time.Now().Unix())
	if _, err := e.opts.Threads.Report("laptop", []byte(body), time.Now()); err != nil {
		t.Fatal(err)
	}
	var list api.ThreadList
	get(t, e.h, "/api/threads", laptopIP, &list)
	if len(list.Threads) != 1 || list.Threads[0].Tool != "crond" {
		t.Errorf("threads = %+v, want the one of crond", list.Threads)
	}
	rec := send(t, e.h, http.MethodPost, "/api/threads/laptop/s1/stop", laptopIP, "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "only stops threads of") {
		t.Errorf("stop = %d %s, want 409 saying which threads Bield stops", rec.Code, rec.Body)
	}
	if got := m.signals(); len(got) != 0 {
		t.Errorf("sent %q, want nothing", got)
	}
}
