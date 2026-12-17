package demo

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/manasseh-fikadu/bield/internal/threads"
)

const (
	// threadStep is how long a demo thread stays in one state of its
	// cycle, so the Threads page changes while someone looks.
	threadStep = time.Minute
	// threadsQuiet is how long ago the threads of the machine made to be
	// stale last reported.
	threadsQuiet = 6 * time.Minute
)

// Short names for the states, for the cycles below.
const (
	tWork = threads.Working
	tWait = threads.Waiting
	tIdle = threads.Idle
)

// A liveThread is a session of a coding tool that is open on a demo machine.
type liveThread struct {
	tool, id, title, project, tmux string
	// states is what the thread does, one state for each threadStep, round
	// and round, starting phase steps in.
	states []string
	phase  int
	// age is how long before the demo started the thread started.
	age time.Duration
}

// A threadSet is the threads open on a demo machine. Stale says its agent
// stopped reporting them threadsQuiet ago.
type threadSet struct {
	list  []liveThread
	stale bool
}

// rotate is a cycle through the three states.
var rotate = []string{tWork, tWait, tIdle}

// castThreads are the threads open on the machines of the cast, by host name.
// Of the four that have coding tools, vps-fra has none open. Every machine
// of the cast with coding tools is on, so work-mac's threads are made to be
// stale, to show how those look, though its agent still reports.
var castThreads = map[string]threadSet{
	"macbook": {list: []liveThread{
		{"claude", "7c1a3f20-5b8e-4d21-9a6c-0e4b7d2f9c13", "Fix flaky login test", "bield", "main:1.0",
			[]string{tWork, tWork, tWork, tWait, tIdle, tIdle}, 0, 50 * time.Minute},
		// No title, so the page falls back to the project and the ID.
		{"claude", "2e9d6b41-8c07-4f3a-b5e2-71a0c4d8e6f9", "", "dotfiles", "",
			[]string{tIdle}, 0, 3 * time.Hour},
		{"codex", "019c2a7e-41d0-7b3c-8e15-6f2a9d0c4b87", "Add retries to the webhook sender", "api-gateway", "",
			[]string{tWait, tWait, tWork, tWork, tWork}, 2, 25 * time.Minute},
	}},
	// One of desktop's threads is in each state at any time. Pi never waits,
	// as the agent can't tell when it does.
	"desktop": {list: []liveThread{
		{"opencode", "ses_4kq8vz2m7rjx1d9hf3wn6tbp0c", "Speed up the image resize job", "mobile-app", "dev:0.1", rotate, 0, 2 * time.Hour},
		{"pi", "019c2b13-9f6a-7d42-a0c8-3e5b1f7d2a64", "Write the backup restore guide", "docs-site", "dev:2.0",
			[]string{tWork, tIdle, tIdle}, 1, 40 * time.Minute},
		{"codex", "019c2b55-0d8e-7a19-b6f3-c24e8a1d5f90", "Move billing emails to a queue", "billing", "",
			[]string{tWork, tWait, tWait}, 2, 90 * time.Minute},
	}},
	"work-mac": {stale: true, list: []liveThread{
		{"claude", "5f8b2c97-1e4d-4a6b-8f03-d9c7a2e5b184", "Review the Terraform plan for staging", "infra", "work:0.0",
			[]string{tWork}, 0, 70 * time.Minute},
	}},
}

// threadTitles are titles for the threads of the generated machines.
var threadTitles = []string{
	"Fix flaky login test", "Bump the Go toolchain", "Add dark mode to settings", "Clean up the deploy script",
	"Write tests for the rate limiter", "Find the memory leak in the worker", "Split the payments module",
	"Update the API docs", "Migrate the cron jobs to timers", "Make the search page faster",
}

// threadCycles are what the generated machines' threads do.
var threadCycles = [][]string{
	{tWork, tWork, tIdle},
	{tWork, tWait, tWork, tIdle, tIdle},
	{tIdle, tIdle, tIdle, tWork},
	rotate,
}

// threadsOf returns the threads open on machine m. Half of the generated
// machines with coding tools have some.
func (d *Demo) threadsOf(m *machine) threadSet {
	if s, ok := castThreads[m.host]; ok || m.index < len(baseCast) {
		return s
	}
	prof, ok := d.codingProfileOf(m)
	u := func(k int64) float64 { return unit(d.seed, int64(m.index)*7919+k) }
	if !ok || u(1) >= 0.5 {
		return threadSet{}
	}
	var s threadSet
	for i := range 1 + int(u(2)*3) {
		k := int64(i) * 10
		t := liveThread{
			tool:    pickWeighted(prof.tools, u(k+3)),
			title:   threadTitles[int(u(k+4)*float64(len(threadTitles)))%len(threadTitles)],
			project: codingProjects[int(u(k+5)*float64(len(codingProjects)))%len(codingProjects)],
			states:  threadCycles[int(u(k+6)*float64(len(threadCycles)))%len(threadCycles)],
			phase:   int(u(k+7) * 5),
			age:     time.Duration(10+int(u(k+8)*300)) * time.Minute,
		}
		n := mix(d.seed ^ uint64(m.index)<<16 ^ uint64(i)) //nolint:gosec // G115: only a number to show.
		t.id = fmt.Sprintf("%08x-%04x-4%03x-8%03x-%012x", n>>32, n>>16&0xffff, n>>4&0xfff, n&0xfff, mix(n)>>16)
		if u(k+9) < 0.5 {
			t.tmux = fmt.Sprintf("main:%d.0", i)
		}
		s.list = append(s.list, t)
	}
	return s
}

// stateAt returns the state of thread t at now, and when it last did
// something: now if it works, and else when it went into that state.
func (t liveThread) stateAt(now time.Time) (string, time.Time) {
	step := int(now.Unix() / int64(threadStep/time.Second))
	at := func(i int) string { return t.states[(i+t.phase)%len(t.states)] }
	state := at(step)
	if state == tWork {
		return state, now.Add(-3 * time.Second)
	}
	since := step
	for since > step-len(t.states) && at(since-1) == state {
		since--
	}
	if since == step-len(t.states) {
		// It has been in this state since long before.
		return state, now.Add(-20 * time.Minute)
	}
	return state, time.Unix(int64(since)*int64(threadStep/time.Second), 0)
}

// threadsReport returns the report of threads that machine m's agent sends
// at now, as the body of POST /api/agent/threads, and when it sent it. A
// machine with none open sends an empty one, as a real agent does.
func (d *Demo) threadsReport(m *machine, now time.Time) ([]byte, time.Time) {
	set := d.threadsOf(m)
	if set.stale {
		now = now.Add(-threadsQuiet)
	}
	type thread struct {
		ID             string `json:"id"`
		Tool           string `json:"tool"`
		State          string `json:"state"`
		Title          string `json:"title"`
		Project        string `json:"project"`
		StartedAt      int64  `json:"startedAt"`
		LastActivityAt int64  `json:"lastActivityAt"`
		PID            int    `json:"pid"`
		PIDStart       int64  `json:"pidStart"`
		Tmux           string `json:"tmux"`
	}
	rep := struct {
		V       int      `json:"v"`
		Threads []thread `json:"threads"`
		LeftOut int      `json:"leftOut"`
	}{V: 1, Threads: []thread{}}
	for i, t := range set.list {
		state, last := t.stateAt(now)
		started := d.start.Add(-t.age)
		rep.Threads = append(rep.Threads, thread{
			ID: t.id, Tool: t.tool, State: state, Title: t.title, Project: t.project,
			StartedAt: started.Unix(), LastActivityAt: max(last.Unix(), started.Unix()),
			PID: 4100 + m.index*10 + i, PIDStart: started.Unix(), Tmux: t.tmux,
		})
	}
	body, err := json.Marshal(rep)
	if err != nil {
		panic(err) // It's only strings and numbers.
	}
	return body, now
}

// sendThreads gives Bield machine m's threads at now, if it watches the
// machine's coding tools, before its heartbeat, so the page that the
// heartbeat refreshes has them.
func (d *Demo) sendThreads(st *threads.Store, m *machine, now time.Time) {
	if _, ok := d.codingProfileOf(m); !ok || st == nil {
		return
	}
	body, at := d.threadsReport(m, now)
	if _, err := st.Report(historyID(m), body, at); err != nil {
		d.log.Error("record made-up threads", "machine", m.host, "error", err)
	}
}
