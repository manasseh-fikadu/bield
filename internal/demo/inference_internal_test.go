package demo

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/inference"
)

// sendAllInference gives a store the runners of every machine of d at now.
func sendAllInference(d *Demo, st *inference.Store, now time.Time) {
	for _, m := range d.machines {
		d.sendInference(st, m, now)
	}
}

// The cast runs the runners the Inference page shows: Ollama with three
// models, one loaded, LM Studio with two, one each of vLLM, SGLang and
// llama-server, one that needs its own key, a stopped unit, one that answers
// with an error, one on a stale machine, and one that went away. Bield sends their loaded models
// requests, whose counts drift a little each minute.
func TestInference_cast(t *testing.T) {
	t.Parallel()
	d := New(Options{Devices: 12, Listen: "127.0.0.1:0"})
	t.Cleanup(d.Close)
	st := inference.NewStore()
	var totals []int
	for step := range 10 {
		now := d.start.Add(time.Duration(step) * time.Minute)
		sendAllInference(d, st, now)
		var got, stale, gone []string
		total := 0
		for _, m := range d.machines {
			v, ok := st.Device(historyID(m), now)
			if !ok {
				continue
			}
			if v.Stale {
				stale = append(stale, m.host)
			}
			for _, g := range v.Gone {
				gone = append(gone, fmt.Sprintf("%s %s %d went away %v ago", m.host, g.Kind, g.Port, now.Sub(g.Last.At)))
			}
			for _, r := range v.Runners {
				loaded := 0
				for _, mod := range r.Models {
					if mod.State == "loaded" {
						loaded++
					}
					n, failed := st.Requests(historyID(m), r.Port, mod.ID, now)
					if busy := mod.State == "loaded" && !v.Stale; (n > 0) != busy || failed > n {
						t.Errorf("step %d: %s's %s had %d requests, %d failed; want some only if it's loaded on a machine that reports", step, m.host, mod.ID, n, failed)
					}
					total += n
				}
				got = append(got, fmt.Sprintf("%s %s %s %d/%d", m.host, r.Kind, r.Status, loaded, len(r.Models)))
			}
		}
		want := []string{
			"nas ollama stopped 0/0",
			"homelab sglang up 1/1",
			"homelab vllm up 1/1",
			"pi-kitchen llama-server up 1/1",
			"vps-fra llama-swap error 0/0",
			"vps-nyc localai needs-key 0/0",
			"desktop ollama up 1/3",
			"macbook lmstudio up 1/2",
			"work-mac mlx-lm up 1/1",
		}
		slices.Sort(got[1:3]) // a machine's runners are in the order of their report
		if !slices.Equal(got, want) {
			t.Fatalf("step %d: runners =\n%q\nwant\n%q", step, got, want)
		}
		if !slices.Equal(stale, []string{"work-mac"}) {
			t.Errorf("step %d: stale machines = %q, want work-mac", step, stale)
		}
		if want := fmt.Sprintf("desktop llama-server 8081 went away %v ago", 5*time.Minute+time.Duration(step)*time.Minute); !slices.Equal(gone, []string{want}) {
			t.Errorf("step %d: gone = %q, want %q", step, gone, want)
		}
		totals = append(totals, total)
	}
	for i := 1; i < len(totals); i++ {
		if d := totals[i] - totals[i-1]; d*10 > totals[i-1] || d*10 < -totals[i-1] {
			t.Errorf("requests went from %d to %d in a minute, want a little drift", totals[i-1], totals[i])
		}
	}
	if slices.Min(totals) == slices.Max(totals) {
		t.Errorf("requests stayed at %d for 10 minutes, want them to drift", totals[0])
	}
}

// The runner that comes and goes runs in the last 10 minutes of each hour, and
// is gone the rest of it, so the page always shows it.
func TestInference_away(t *testing.T) {
	t.Parallel()
	d := New(Options{Devices: 12, Listen: "127.0.0.1:0"})
	t.Cleanup(d.Close)
	st := inference.NewStore()
	desktop := slices.IndexFunc(d.machines, func(m *machine) bool { return m.host == "desktop" })
	for _, c := range []struct {
		after time.Duration
		up    bool
	}{{0, false}, {49 * time.Minute, false}, {55 * time.Minute, true}, {61 * time.Minute, false}, {115 * time.Minute, true}} {
		now := d.start.Add(c.after)
		d.sendInference(st, d.machines[desktop], now)
		v, _ := st.Device(historyID(d.machines[desktop]), now)
		if up := len(v.Runners) == 2; up != c.up || up == (len(v.Gone) == 1) {
			t.Errorf("after %v: %d runners, %d gone; want it running: %v", c.after, len(v.Runners), len(v.Gone), c.up)
		}
	}
}

// The generated machines of a big demo run no runners, so it stays fast.
func TestInference_big(t *testing.T) {
	t.Parallel()
	d := New(Options{Devices: 200, Listen: "127.0.0.1:0"})
	t.Cleanup(d.Close)
	st := inference.NewStore()
	sendAllInference(d, st, d.start)
	for _, m := range d.machines[len(baseCast):] {
		if _, ok := st.Device(historyID(m), d.start); ok {
			t.Fatalf("generated machine %s has runners", m.host)
		}
	}
}
