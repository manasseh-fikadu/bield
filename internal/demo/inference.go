package demo

import (
	"encoding/json"
	"math"
	"slices"
	"time"

	"github.com/manasseh-fikadu/bield/internal/inference"
)

// inferenceQuiet is how long ago the agent of the machine made to be stale
// last reported its runners.
const inferenceQuiet = 6 * time.Minute

// A demoRunner is a program on a demo machine that serves models, as its
// agent reports it (see inference.Report).
type demoRunner struct {
	Port      int         `json:"port"`
	Bind      string      `json:"bind,omitempty"`
	Kind      string      `json:"kind"`
	Version   string      `json:"version,omitempty"`
	Status    string      `json:"status"`
	Error     string      `json:"error,omitempty"`
	PID       int         `json:"pid,omitempty"`
	Process   string      `json:"process,omitempty"`
	Unit      string      `json:"unit,omitempty"`
	Container string      `json:"container,omitempty"`
	Models    []demoModel `json:"models"`
}

// A demoModel is a model a demoRunner serves. Rate is about how many
// requests Bield sends it a minute.
type demoModel struct {
	ID    string  `json:"id"`
	State string  `json:"state,omitempty"`
	Type  string  `json:"type,omitempty"`
	Ctx   int64   `json:"ctx,omitempty"`
	Size  int64   `json:"size,omitempty"`
	Quant string  `json:"quant,omitempty"`
	Rate  float64 `json:"-"`
}

// A runnerSet is the runners on a demo machine. Stale says its agent stopped
// reporting inferenceQuiet ago. Away run only now and then (see awayRunning),
// so the page mostly shows them as gone.
type runnerSet struct {
	list  []demoRunner
	away  []demoRunner
	stale bool
}

const gb = 1 << 30

// castRunners are the runners on the machines of the cast, by host name. The
// model names are made up, in the style each runner names models in.
var castRunners = map[string]runnerSet{
	"desktop": {list: []demoRunner{{
		Port: 11434, Bind: "loopback", Kind: "ollama", Version: "0.40.23", Status: inference.Up,
		PID: 1873, Process: "ollama", Unit: "ollama.service",
		Models: []demoModel{
			{ID: "brightwing:8b", State: "loaded", Type: "text", Ctx: 40960, Size: 5 * gb, Quant: "Q4_K_M", Rate: 4},
			{ID: "tallfern-coder:14b", State: "available", Type: "text", Ctx: 32768, Size: 9 * gb, Quant: "Q4_K_M"},
			{ID: "loam-embed:latest", State: "available", Type: "embedding", Ctx: 8192, Size: gb / 4, Quant: "F16"},
		},
	}}, away: []demoRunner{{
		// Started by hand in a terminal now and then.
		Port: 8081, Bind: "loopback", Kind: "llama-server", Status: inference.Up, PID: 6120, Process: "llama-server",
		Models: []demoModel{{ID: "brightwing-8b-q8_0.gguf", State: "loaded", Type: "text", Ctx: 8192, Quant: "Q8_0"}},
	}}},
	"macbook": {list: []demoRunner{{
		Port: 1234, Bind: "loopback", Kind: "lmstudio", Status: inference.Up, PID: 2240, Process: "LM Studio",
		Models: []demoModel{
			{ID: "marlin-vl-7b-instruct", State: "loaded", Type: "vision", Ctx: 32768, Size: 5 * gb, Quant: "4bit", Rate: 2},
			{ID: "text-embedding-kestrel-v1.5", State: "available", Type: "embedding", Ctx: 2048, Size: gb / 8, Quant: "Q4_0"},
		},
	}}},
	"homelab": {list: []demoRunner{{
		Port: 8000, Bind: "all", Kind: "vllm", Version: "0.35.0", Status: inference.Up,
		PID: 3312, Process: "python3", Container: "vllm",
		Models: []demoModel{{ID: "heronlabs/Heron-12B-Instruct-AWQ", State: "loaded", Type: "text", Ctx: 32768, Rate: 6}},
	}, {
		Port: 30000, Bind: "loopback", Kind: "sglang", Status: inference.Up, PID: 3590, Process: "python3", Unit: "sglang.service",
		Models: []demoModel{{ID: "cobalt-ai/Cobalt-3-4B-Instruct", State: "loaded", Type: "text", Ctx: 16384, Rate: 1.5}},
	}}},
	"pi-kitchen": {list: []demoRunner{{
		Port: 8080, Bind: "loopback", Kind: "llama-server", Status: inference.Up,
		PID: 912, Process: "llama-server", Unit: "llama-server.service",
		Models: []demoModel{{ID: "wren-1.5b-instruct-q4_k_m", State: "loaded", Type: "text", Ctx: 4096, Rate: 0.5}},
	}}},
	// It was started with an API key, which Bield doesn't keep.
	"vps-nyc": {list: []demoRunner{{
		Port: 8080, Bind: "loopback", Kind: "localai", Status: inference.NeedsKey, Container: "localai", Models: []demoModel{},
	}}},
	"nas": {list: []demoRunner{{
		Port: 11434, Kind: "ollama", Status: inference.Stopped, Unit: "ollama.service", Models: []demoModel{},
	}}},
	// It answers, but not with a model list, so Bield doesn't serve it.
	"vps-fra": {list: []demoRunner{{
		Port: 8080, Bind: "loopback", Kind: "llama-swap", Status: inference.Failed, Error: "HTTP 502 from /v1/models",
		PID: 2051, Process: "llama-swap", Unit: "llama-swap.service", Models: []demoModel{},
	}}},
	"work-mac": {stale: true, list: []demoRunner{{
		Port: 8080, Bind: "loopback", Kind: "mlx-lm", Status: inference.Up, PID: 4410, Process: "Python",
		Models: []demoModel{{ID: "mlx-community/Puffin-3B-Instruct-4bit", State: "loaded", Type: "text", Ctx: 8192, Quant: "4bit"}},
	}}},
}

// inferenceReport returns the report of a machine's runners that its agent
// sends at now, as the body of POST /api/agent/inference, and when it sent it.
// It has the runners that come and go if away says they run.
func inferenceReport(set runnerSet, now time.Time, away bool) ([]byte, time.Time) {
	if set.stale {
		now = now.Add(-inferenceQuiet)
	}
	runners := set.list
	if away {
		runners = append(slices.Clip(runners), set.away...)
	}
	body, err := json.Marshal(struct {
		V       int          `json:"v"`
		Runners []demoRunner `json:"runners"`
		LeftOut int          `json:"leftOut"`
	}{V: 1, Runners: runners})
	if err != nil {
		panic(err) // It's only strings and numbers.
	}
	return body, now
}

// awayRunning says whether the runners that come and go run at t: in the last
// 10 minutes of each hour since the demo started, and for a while before it,
// so a runner has gone away when the page first shows it.
func (d *Demo) awayRunning(t time.Time) bool {
	since := t.Sub(d.start)
	return since < -10*time.Minute || since%time.Hour >= 50*time.Minute
}

// sendInference gives Bield the runners on machine m at now, and counts the
// requests Bield sent their models in each minute since the last time, or in
// the hour before the first, so the counts drift a little each minute.
func (d *Demo) sendInference(st *inference.Store, m *machine, now time.Time) {
	set, ok := castRunners[m.host]
	if !ok || st == nil || m.index >= len(baseCast) {
		return
	}
	d.mu.Lock()
	_, sent := d.counted[m.id]
	d.mu.Unlock()
	times := []time.Time{now}
	if !sent && len(set.away) > 0 {
		times = []time.Time{now.Add(-20 * time.Minute), now.Add(-5 * time.Minute), now}
	}
	for _, t := range times {
		body, at := inferenceReport(set, t, d.awayRunning(t))
		if err := st.Report(historyID(m), body, at); err != nil {
			d.log.Error("record made-up model runners", "machine", m.host, "error", err)
			return
		}
	}
	minute := now.Unix() / 60
	d.mu.Lock()
	from, ok := d.counted[m.id]
	d.counted[m.id] = minute
	d.mu.Unlock()
	if !ok {
		from = minute - 60
	}
	for t := from + 1; t <= minute; t++ {
		for i, r := range set.list {
			for j, mod := range r.Models {
				k := (int64(m.index)*1_000_003+t)*64 + int64(i*8+j)
				n := int(math.Round(mod.Rate * (0.5 + unit(d.seed, k))))
				if n == 0 {
					continue
				}
				failed := 0
				if unit(d.seed, ^k) < 0.03 {
					failed = 1
				}
				st.Count(historyID(m), r.Port, mod.ID, n, failed, time.Unix(t*60, 0))
			}
		}
	}
}
