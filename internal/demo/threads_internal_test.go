package demo

import (
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/agents"
	"github.com/manasseh-fikadu/bield/internal/threads"
)

// sendAllThreads gives a store the threads of every machine of d at now, and
// returns the store.
func sendAllThreads(d *Demo, now time.Time) *threads.Store {
	st := threads.NewStore()
	for _, m := range d.machines {
		d.sendThreads(st, m, now)
	}
	return st
}

// The cast's threads are of all four tools, in every state at any time, some
// in tmux and one with no title, and one machine's are stale. They change state over time.
func TestThreads_cast(t *testing.T) {
	t.Parallel()
	d := New(Options{Devices: 12, Listen: "127.0.0.1:0"})
	t.Cleanup(d.Close)

	seen := map[string]map[string]bool{} // the states each thread was in
	for step := range 12 {
		now := d.start.Add(time.Duration(step) * threadStep)
		st := sendAllThreads(d, now)
		states, tools := map[string]int{}, map[string]bool{}
		tmux, untitled, staleMachines, machines := 0, 0, 0, 0
		for _, m := range d.machines {
			v, ok := st.Device(historyID(m), now)
			if _, watched := d.codingProfileOf(m); ok != watched {
				t.Fatalf("step %d: %s reports threads = %v, want %v", step, m.host, ok, watched)
			}
			if !ok {
				continue
			}
			if v.Stale {
				staleMachines++
				if now.Sub(v.SeenAt) <= agents.StaleAfter {
					t.Errorf("step %d: %s is stale but was seen %v ago", step, m.host, now.Sub(v.SeenAt))
				}
				continue
			}
			if len(v.Threads) > 0 {
				machines++
			}
			for _, th := range v.Threads {
				states[th.State]++
				if th.Tool == "pi" && th.State == threads.Waiting {
					t.Errorf("step %d: Pi thread %s is waiting, which the agent never reports", step, th.ID)
				}
				if seen[th.ID] == nil {
					seen[th.ID] = map[string]bool{}
				}
				seen[th.ID][th.State] = true
				tools[th.Tool] = true
				if th.Tmux != "" {
					tmux++
				}
				if th.Title == "" {
					untitled++
				}
				if th.LastActivityAt.After(now) || th.LastActivityAt.Before(th.StartedAt) {
					t.Errorf("step %d: %s's last activity %v isn't between its start %v and now", step, th.ID, th.LastActivityAt, th.StartedAt)
				}
			}
		}
		if states[threads.Working] == 0 || states[threads.Waiting] == 0 || states[threads.Idle] == 0 {
			t.Errorf("step %d: states %v, want all three", step, states)
		}
		if len(tools) != 4 || tmux == 0 || untitled != 1 || staleMachines != 1 || machines != 2 {
			t.Errorf("step %d: tools %v, %d in tmux, %d untitled, %d stale machines, %d with threads; want all four, some in tmux, 1 untitled, 1 stale machine and 2 with threads",
				step, tools, tmux, untitled, staleMachines, machines)
		}
	}
	if changed := len(seen["7c1a3f20-5b8e-4d21-9a6c-0e4b7d2f9c13"]); changed != 3 {
		t.Errorf("Fix flaky login test was in %d states over 12 minutes, want all three", changed)
	}
}

// In a demo of 200 machines, about half of those with coding tools have
// threads.
func TestThreads_big(t *testing.T) {
	t.Parallel()
	d := New(Options{Devices: 200, Listen: "127.0.0.1:0"})
	t.Cleanup(d.Close)
	st := sendAllThreads(d, d.start)
	watched, with := 0, 0
	for _, m := range d.machines[len(baseCast):] {
		if _, ok := d.codingProfileOf(m); !ok {
			continue
		}
		watched++
		if v, ok := st.Device(historyID(m), d.start); ok && len(v.Threads) > 0 {
			with++
		}
	}
	if watched < 10 || with < watched/4 || with > watched*3/4 {
		t.Errorf("%d of %d generated machines with coding tools have threads, want about half", with, watched)
	}
}
