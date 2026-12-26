package inference

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/manasseh-fikadu/bield/internal/agents"
)

// runner returns a report with one Ollama runner, with fields added to it.
func runner(fields string) string {
	return `{"v":1,"runners":[{"port":11434,"kind":"ollama","status":"up","models":[]` + fields + `}],"leftOut":0}`
}

// model returns a report with one Ollama runner that has one model, with
// fields added to the model.
func model(fields string) string {
	return `{"v":1,"runners":[{"port":11434,"kind":"ollama","status":"up","models":[{"id":"llama3.2:3b"` + fields + `}]}]}`
}

func hashOf(body string) string {
	sum := sha256.Sum256([]byte(body))
	return hex.EncodeToString(sum[:])
}

func TestReport_clean(t *testing.T) {
	t.Parallel()
	now := time.Unix(1800000000, 0)
	full := `{"v":1,"runners":[{"port":11434,"bind":"loopback","kind":"ollama","version":"0.13.5","status":"up","error":"",
		"pid":4242,"process":"ollama","unit":"ollama.service","unitUser":"","container":"","later":true,
		"models":[{"id":"llama3.2:3b","state":"loaded","type":"text","ctx":131072,"size":2019393189,"quant":"Q4_K_M","later":1}]}],
		"leftOut":2,"later":"a field a newer agent sends"}`
	many := func(n int, one string) string { return strings.TrimSuffix(strings.Repeat(one+",", n), ",") }
	models := func(n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, `{"id":"m%d"},`, i)
		}
		return strings.TrimSuffix(b.String(), ",")
	}
	for _, tt := range []struct {
		name, body, wantErr string
		want                []Runner
	}{
		{name: "every field, and some Bield doesn't know", body: full, want: []Runner{{
			Port: 11434, Bind: "loopback", Kind: "ollama", Version: "0.13.5", Status: Up, PID: 4242, Process: "ollama", Unit: "ollama.service",
			Models: []Model{{ID: "llama3.2:3b", State: "loaded", Type: "text", Ctx: 131072, Size: 2019393189, Quant: "Q4_K_M"}},
			Last:   Event{EventFound, now},
		}}},
		{name: "a runner that needs a key", body: `{"v":1,"runners":[{"port":8000,"kind":"vllm","status":"needs-key","models":[]}]}`,
			want: []Runner{{Port: 8000, Kind: "vllm", Status: NeedsKey, Models: []Model{}, Last: Event{EventFound, now}}}},
		{name: "the longest of each", body: `{"v":1,"runners":[{"port":65535,"kind":"openai","status":"error","error":"` + strings.Repeat("e", maxError) +
			`","process":"` + strings.Repeat("p", maxName) + `","unit":"` + strings.Repeat("u", maxName) + `","container":"` + strings.Repeat("c", maxName) +
			`","models":[` + models(MaxModels-1) + `,{"id":"` + strings.Repeat("é", maxID) + `"}]}]}`},
		{name: "no runners", body: `{"v":1,"runners":[]}`, want: []Runner{}},
		{name: "a kind from a newer agent", body: `{"v":1,"runners":[{"port":8000,"kind":"vllm-next","status":"up","models":[{"id":"m"}]}]}`,
			want: []Runner{{Port: 8000, Kind: OpenAI, Status: Up, Models: []Model{{ID: "m"}}, Last: Event{EventFound, now}, UnknownKind: true}}},
		{name: "a model type from a newer agent", body: model(`,"type":"audio"`),
			want: []Runner{{Port: 11434, Kind: "ollama", Status: Up, Models: []Model{{ID: "llama3.2:3b", Type: TypeUnknown}}, Last: Event{EventFound, now}}}},

		{name: "not JSON", body: `{"v":1,`, wantErr: "can't read"},
		{name: "a port that's text", body: `{"v":1,"runners":[{"port":"11434","kind":"ollama","status":"up","models":[]}]}`, wantErr: "can't read"},
		{name: "another version", body: `{"v":2,"runners":[]}`, wantErr: "format"},
		{name: "too many runners", body: `{"v":1,"runners":[` + many(MaxRunners+1, `{}`) + `]}`, wantErr: "at most 20 runners"},
		{name: "too many models", body: runner(`,"models":[` + models(MaxModels+1) + `]`), wantErr: "at most 200"},
		{name: "no port", body: `{"v":1,"runners":[{"kind":"ollama","status":"up","models":[]}]}`, wantErr: "port 0"},
		{name: "a port too high", body: runner(`,"port":65536`), wantErr: "port 65536"},
		{name: "a port twice", body: `{"v":1,"runners":[{"port":8000,"kind":"vllm","status":"up","models":[]},{"port":8000,"kind":"nim","status":"up","models":[]}]}`, wantErr: "twice"},
		{name: "a kind from a newer agent, with a status Bield doesn't know", body: `{"v":1,"runners":[{"port":8000,"kind":"vllm-next","status":"busy","models":[]}]}`, wantErr: "status"},
		{name: "no kind", body: `{"v":1,"runners":[{"port":1234,"status":"up","models":[]}]}`, wantErr: "kind"},
		{name: "an unknown status", body: runner(`,"status":"busy"`), wantErr: "status"},
		{name: "no status", body: `{"v":1,"runners":[{"port":1234,"kind":"lmstudio","models":[]}]}`, wantErr: "status"},
		{name: "an unknown bind", body: runner(`,"bind":"lan"`), wantErr: "bind"},
		{name: "no models", body: `{"v":1,"runners":[{"port":1234,"kind":"lmstudio","status":"up"}]}`, wantErr: "models"},
		{name: "a long error", body: runner(`,"error":"` + strings.Repeat("e", maxError+1) + `"`), wantErr: "error"},
		{name: "an error on two lines", body: runner(`,"error":"no\nkey"`), wantErr: "error"},
		{name: "a long process name", body: runner(`,"process":"` + strings.Repeat("p", maxName+1) + `"`), wantErr: "process"},
		{name: "a long unit", body: runner(`,"unit":"` + strings.Repeat("u", maxName+1) + `"`), wantErr: "unit"},
		{name: "a long container", body: runner(`,"container":"` + strings.Repeat("c", maxName+1) + `"`), wantErr: "container"},
		{name: "a long version", body: runner(`,"version":"` + strings.Repeat("1", maxName+1) + `"`), wantErr: "version"},
		{name: "a negative pid", body: runner(`,"pid":-1`), wantErr: "pid"},
		{name: "a socket that isn't an inode", body: runner(`,"socket":4294967296`), wantErr: "socket"},
		{name: "a negative count left out", body: `{"v":1,"runners":[],"leftOut":-1}`, wantErr: "leftOut"},
		{name: "a model with no ID", body: model(`,"id":""`), wantErr: "no ID"},
		{name: "a long model ID", body: model(`,"id":"` + strings.Repeat("m", maxID+1) + `"`), wantErr: "no ID"},
		{name: "a model ID with a tab", body: model(`,"id":"llama\t3"`), wantErr: "no ID"},
		{name: "a model twice", body: runner(`,"models":[{"id":"a"},{"id":"a"}]`), wantErr: "twice"},
		{name: "an unknown model state", body: model(`,"state":"warm"`), wantErr: "state"},
		{name: "a negative size", body: model(`,"size":-1`), wantErr: "size"},
		{name: "a long quant", body: model(`,"quant":"` + strings.Repeat("q", maxName+1) + `"`), wantErr: "quant"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := NewStore()
			err := s.Report("laptop", []byte(tt.body), now)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Report = %v, want an error about %s", err, tt.wantErr)
				}
				if _, ok := s.Device("laptop", now); ok {
					t.Error("the store kept a report it refused")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			v, ok := s.Device("laptop", now)
			if !ok {
				t.Fatal("the store didn't keep the report")
			}
			if tt.want != nil && !reflect.DeepEqual(v.Runners, tt.want) {
				t.Errorf("runners = %+v, want %+v", v.Runners, tt.want)
			}
		})
	}
}

// Every kind Bield knows is taken.
func TestReport_kinds(t *testing.T) {
	t.Parallel()
	s := NewStore()
	if len(Labels) != len(Kinds) {
		t.Errorf("%d labels for %d kinds", len(Labels), len(Kinds))
	}
	for _, kind := range Kinds {
		if Labels[kind] == "" {
			t.Errorf("kind %s has no label", kind)
		}
		if err := s.Report("laptop", []byte(runner(`,"kind":"`+kind+`"`)), time.Now()); err != nil {
			t.Errorf("a runner of kind %s: %v", kind, err)
		}
	}
}

// A refused report leaves the one before.
func TestReport_refusedKeepsTheLast(t *testing.T) {
	t.Parallel()
	s := NewStore()
	now := time.Now()
	if err := s.Report("laptop", []byte(runner("")), now); err != nil {
		t.Fatal(err)
	}
	if err := s.Report("laptop", []byte(runner(`,"port":0`)), now); err == nil {
		t.Fatal("a report with port 0 was taken")
	}
	if v, _ := s.Device("laptop", now); len(v.Runners) != 1 || v.Runners[0].Port != 11434 {
		t.Errorf("runners = %+v, want the report before", v.Runners)
	}
}

// The hub asks for a report when it has none, or when the heartbeat's hash
// isn't that of the one it has, such as after a restart.
func TestStore_hash(t *testing.T) {
	t.Parallel()
	s := NewStore()
	now := time.Now()
	beat := func(s *Store, hash string) bool {
		return s.Beat("laptop", []byte(`{"v":1,"hash":"`+hash+`"}`), now)
	}
	if !beat(s, "") {
		t.Error("a first heartbeat didn't ask for a report")
	}
	body := runner("")
	if err := s.Report("laptop", []byte(body), now); err != nil {
		t.Fatal(err)
	}
	if beat(s, hashOf(body)) {
		t.Error("a heartbeat with the report's hash asked for it again")
	}
	if !beat(s, hashOf(body+" ")) {
		t.Error("a heartbeat with another hash didn't ask for a report")
	}
	for _, raw := range []string{``, `{"v":2,"hash":""}`, `{"v":1,"hash":7}`, `"nope"`} {
		if s.Beat("laptop", []byte(raw), now) {
			t.Errorf("a heartbeat field %q asked for a report", raw)
		}
	}
	if restarted := NewStore(); !beat(restarted, hashOf(body)) {
		t.Error("an empty store, as after a restart, didn't ask for a report")
	}
}

// Runners go stale with their agent, and are dropped an hour after. A
// heartbeat after that, with the old hash, doesn't bring them back.
func TestStore_stale(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := NewStore()
		body := runner("")
		if err := s.Report("laptop", []byte(body), time.Now()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(agents.StaleAfter)
		if v, ok := s.Device("laptop", time.Now()); !ok || v.Stale {
			t.Errorf("runners = %+v, %v; want them fresh until the agent is stale", v, ok)
		}
		time.Sleep(time.Second)
		if v, _ := s.Device("laptop", time.Now()); !v.Stale {
			t.Error("runners aren't stale once the agent is")
		}
		time.Sleep(DropAfter)
		if _, ok := s.Device("laptop", time.Now()); ok {
			t.Error("runners stayed an hour after the agent went stale")
		}

		if err := s.Report("laptop", []byte(body), time.Now()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(agents.StaleAfter + DropAfter + time.Second)
		if !s.Beat("laptop", []byte(`{"v":1,"hash":"`+hashOf(body)+`"}`), time.Now()) {
			t.Error("a heartbeat an hour after the agent went stale didn't ask for a new report")
		}
		if _, ok := s.Device("laptop", time.Now()); ok {
			t.Error("a heartbeat an hour after the agent went stale brought its old runners back")
		}
	})
}

// Each runner keeps what happened to it last: found, its status changed to
// needs-key, or went away, which is kept for an hour.
func TestStore_events(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := NewStore()
		report := func(runners ...string) {
			t.Helper()
			if err := s.Report("laptop", []byte(`{"v":1,"runners":[`+strings.Join(runners, ",")+`]}`), time.Now()); err != nil {
				t.Fatal(err)
			}
		}
		r := func(port int, kind, status string) string {
			return fmt.Sprintf(`{"port":%d,"kind":%q,"status":%q,"models":[]}`, port, kind, status)
		}
		last := func() (map[int]Event, []Gone) {
			v, _ := s.Device("laptop", time.Now())
			out := map[int]Event{}
			for _, r := range v.Runners {
				out[r.Port] = r.Last
			}
			return out, v.Gone
		}

		start := time.Now()
		report(r(11434, "ollama", Up), r(8000, "vllm", Up))
		time.Sleep(time.Minute)
		report(r(11434, "ollama", Up), r(8000, "vllm", Up))
		if got, _ := last(); got[11434] != (Event{EventFound, start}) || got[8000] != (Event{EventFound, start}) {
			t.Errorf("events = %v, want both found at the start", got)
		}

		changed := time.Now()
		report(r(11434, "ollama", NeedsKey), r(1234, "lmstudio", Up))
		got, gone := last()
		if got[11434] != (Event{EventNeedsKey, changed}) || got[1234] != (Event{EventFound, changed}) {
			t.Errorf("events = %v, want Ollama needs a key and LM Studio found", got)
		}
		if want := []Gone{{Port: 8000, Kind: "vllm", Last: Event{EventWentAway, changed}}}; !reflect.DeepEqual(gone, want) {
			t.Errorf("gone = %+v, want %+v", gone, want)
		}

		// Another runner on the same port is found again.
		time.Sleep(time.Minute)
		again := time.Now()
		report(r(11434, "llama-server", Up), r(1234, "lmstudio", Up))
		if got, _ := last(); got[11434] != (Event{EventFound, again}) || got[1234] != (Event{EventFound, changed}) {
			t.Errorf("events = %v, want llama-server found on 11434", got)
		}

		time.Sleep(DropAfter)
		report(r(11434, "llama-server", Up), r(1234, "lmstudio", Up))
		if _, gone := last(); len(gone) != 0 {
			t.Errorf("gone = %+v an hour after, want none", gone)
		}
	})
}

func TestStore_forget(t *testing.T) {
	t.Parallel()
	s := NewStore()
	now := time.Now()
	for _, d := range []string{"laptop", "server", "hub"} {
		if err := s.Report(d, []byte(runner("")), now); err != nil {
			t.Fatal(err)
		}
	}
	s.Forget("laptop")
	if _, ok := s.Device("laptop", now); ok {
		t.Error("Forget left the laptop's runners")
	}
	if _, ok := s.Device("server", now); !ok {
		t.Error("forgetting the laptop dropped the server's runners")
	}
	s.Clear()
	for _, d := range []string{"server", "hub"} {
		if _, ok := s.Device(d, now); ok {
			t.Errorf("Clear left %s's runners", d)
		}
	}
}

// Requests counts what Bield sent each model in the last hour, by device,
// port and model, and forgetting a device or clearing the store drops them.
func TestStore_count(t *testing.T) {
	t.Parallel()
	s := NewStore()
	now := time.Unix(1_800_000_000, 0)
	// Over an hour ago, in the slot of the minute before now.
	s.Count("laptop", 11434, "llama3.2:3b", 3, 0, now.Add(-61*time.Minute))
	s.Count("laptop", 11434, "llama3.2:3b", 4, 1, now.Add(-59*time.Minute))
	s.Count("laptop", 11434, "llama3.2:3b", 2, 0, now.Add(-10*time.Second))
	s.Count("laptop", 11434, "llama3.2:3b", 1, 1, now)
	s.Count("laptop", 11500, "llama3.2:3b", 9, 0, now)
	s.Count("server", 11434, "llama3.2:3b", 8, 0, now)
	// A minute after now, as a clock that jumped back leaves it.
	s.Count("laptop", 11434, "qwen3:8b", 6, 0, now.Add(time.Minute))
	for _, tt := range []struct {
		device           string
		port             int
		model            string
		at               time.Time
		requests, failed int
	}{
		{"laptop", 11434, "llama3.2:3b", now, 7, 2},
		{"laptop", 11434, "llama3.2:3b", now.Add(2 * time.Minute), 3, 1},
		{"laptop", 11434, "llama3.2:3b", now.Add(time.Hour), 0, 0},
		{"laptop", 11500, "llama3.2:3b", now, 9, 0},
		{"laptop", 11434, "qwen3:8b", now, 0, 0},
		{"laptop", 11434, "qwen3:8b", now.Add(time.Minute), 6, 0},
		{"phone", 11434, "llama3.2:3b", now, 0, 0},
	} {
		if n, failed := s.Requests(tt.device, tt.port, tt.model, tt.at); n != tt.requests || failed != tt.failed {
			t.Errorf("Requests(%s, %d, %s, %v) = %d, %d failed, want %d, %d", tt.device, tt.port, tt.model, tt.at.Sub(now), n, failed, tt.requests, tt.failed)
		}
	}
	s.Forget("laptop")
	if n, _ := s.Requests("laptop", 11434, "llama3.2:3b", now); n != 0 {
		t.Errorf("Forget left the laptop's %d requests", n)
	}
	if n, _ := s.Requests("server", 11434, "llama3.2:3b", now); n != 8 {
		t.Errorf("forgetting the laptop left the server %d requests, want 8", n)
	}
	s.Clear()
	if n, _ := s.Requests("server", 11434, "llama3.2:3b", now); n != 0 {
		t.Errorf("Clear left the server's %d requests", n)
	}
}

// A model's counts go when a report leaves it out, or its runner.
func TestStore_countModelLeaves(t *testing.T) {
	t.Parallel()
	s := NewStore()
	now := time.Now()
	report := func(body string) {
		t.Helper()
		if err := s.Report("laptop", []byte(body), now); err != nil {
			t.Fatal(err)
		}
	}
	two := `{"v":1,"runners":[{"port":11434,"kind":"ollama","status":"up","models":[{"id":"llama3.2:3b"},{"id":"qwen3:8b"}]}]}`
	report(two)
	for _, m := range []string{"llama3.2:3b", "qwen3:8b"} {
		s.Count("laptop", 11434, m, 2, 1, now)
	}
	s.Count("server", 11434, "qwen3:8b", 4, 0, now)
	report(model(""))
	if n, _ := s.Requests("laptop", 11434, "llama3.2:3b", now); n != 2 {
		t.Errorf("llama3.2:3b, still reported, has %d requests, want 2", n)
	}
	if n, failed := s.Requests("laptop", 11434, "qwen3:8b", now); n != 0 || failed != 0 {
		t.Errorf("qwen3:8b, no longer reported, has %d requests and %d failed, want none", n, failed)
	}
	if n, _ := s.Requests("server", 11434, "qwen3:8b", now); n != 4 {
		t.Errorf("the server's qwen3:8b has %d requests after the laptop's left, want 4", n)
	}
	// Back again, it starts from nothing.
	report(two)
	if n, _ := s.Requests("laptop", 11434, "qwen3:8b", now); n != 0 {
		t.Errorf("qwen3:8b came back with %d requests, want 0", n)
	}
	report(`{"v":1,"runners":[]}`)
	if n, _ := s.Requests("laptop", 11434, "llama3.2:3b", now); n != 0 {
		t.Errorf("llama3.2:3b has %d requests after its runner went away, want 0", n)
	}
	if got := len(s.counts); got != 1 {
		t.Errorf("the store keeps %d tallies, want the server's 1", got)
	}
}

// A device whose agent went quiet for DropAfter keeps no counts, whether
// Device, a heartbeat or a report finds it so.
func TestStore_countQuietDevice(t *testing.T) {
	for _, tt := range []struct {
		name string
		back func(s *Store, body string)
	}{
		{"Device", func(s *Store, _ string) { s.Device("laptop", time.Now()) }},
		{"Beat", func(s *Store, body string) {
			s.Beat("laptop", []byte(`{"v":1,"hash":"`+hashOf(body)+`"}`), time.Now())
		}},
		{"Report", func(s *Store, body string) { _ = s.Report("laptop", []byte(body), time.Now()) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := NewStore()
				body := model("")
				for _, d := range []string{"laptop", "server"} {
					if err := s.Report(d, []byte(body), time.Now()); err != nil {
						t.Fatal(err)
					}
				}
				time.Sleep(agents.StaleAfter + DropAfter)
				s.Count("laptop", 11434, "llama3.2:3b", 3, 1, time.Now())
				s.Count("server", 11434, "llama3.2:3b", 5, 0, time.Now())
				if err := s.Report("server", []byte(body), time.Now()); err != nil {
					t.Fatal(err)
				}
				time.Sleep(time.Second)
				tt.back(s, body)
				if n, failed := s.Requests("laptop", 11434, "llama3.2:3b", time.Now()); n != 0 || failed != 0 {
					t.Errorf("the quiet laptop has %d requests and %d failed, want none", n, failed)
				}
				if n, _ := s.Requests("server", 11434, "llama3.2:3b", time.Now()); n != 5 {
					t.Errorf("the server, which reported, has %d requests, want 5", n)
				}
			})
		})
	}
}

// Run with -race.
func TestStore_concurrent(t *testing.T) {
	t.Parallel()
	s := NewStore()
	var wg sync.WaitGroup
	for i := range 8 {
		id := fmt.Sprint("device", i%3)
		wg.Go(func() {
			for j := range 50 {
				now := time.Now()
				body := runner(fmt.Sprintf(`,"pid":%d`, j))
				_ = s.Report(id, []byte(body), now)
				s.Beat(id, []byte(`{"v":1,"hash":"`+hashOf(body)+`"}`), now)
				s.Count(id, 11434, "llama3.2:3b", 1, 0, now)
				_, _ = s.Requests(id, 11434, "llama3.2:3b", now)
				if v, ok := s.Device(id, now); ok && len(v.Runners) > 0 {
					_ = v.Runners[0].Models
				}
				switch j % 17 {
				case 5:
					s.Forget(id)
				case 11:
					s.Clear()
				}
			}
		})
	}
	wg.Wait()
}

// What Bield starts and stops shows at once, and stays until the agent has
// looked again. A stopped container stays after that, since the agent can't
// see it.
func TestStore_startStop(t *testing.T) {
	const (
		unit      = `{"port":11434,"kind":"ollama","status":%q,"pid":%d,"unit":"ollama.service","models":[{"id":"a","state":"loaded","type":"text"}]}`
		container = `{"port":11434,"kind":"ollama","status":%q,"pid":%d,"container":"ollama","models":[]}`
	)
	for _, tt := range []struct {
		name   string
		runner string
		// start stops the runner a minute before it starts it.
		start bool
		// after is how long after that the agent reports the runner with
		// status and pid, or none if status is "".
		after  time.Duration
		status string
		pid    int
		want   string
	}{
		{name: "stopped, and the agent hasn't looked yet", runner: unit, after: 30 * time.Second, status: Up, pid: 1, want: Stopped},
		{name: "stopped, and the agent sees that", runner: unit, after: 30 * time.Second, status: Stopped, want: Stopped},
		{name: "stopped, and it runs again", runner: unit, after: 30 * time.Second, status: Up, pid: 2, want: Up},
		{name: "stopped, and it never ended", runner: unit, after: 2 * time.Minute, status: Up, pid: 1, want: Up},
		{name: "a stopped container the agent can't see", runner: container, after: 30 * time.Minute, want: Stopped},
		{name: "started, and nothing answers yet", runner: unit, start: true, after: 5 * time.Minute, want: Starting},
		{name: "started, and the agent hasn't looked yet", runner: unit, start: true, after: 30 * time.Second, status: Stopped, want: Starting},
		{name: "started, and the agent saw it before the stop", runner: unit, start: true, after: 5 * time.Second, status: Up, pid: 1, want: Starting},
		{name: "started and up", runner: unit, start: true, after: 30 * time.Second, status: Up, pid: 2, want: Up},
		{name: "started and failed", runner: unit, start: true, after: 2 * time.Minute, status: Stopped, want: Stopped},
		{name: "started, and nothing ever answers", runner: unit, start: true, after: 11 * time.Minute, want: Stopped},
		{name: "a started container that never answers", runner: container, start: true, after: 11 * time.Minute, want: Stopped},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := NewStore()
				report := func(runners string) {
					t.Helper()
					if err := s.Report("laptop", []byte(`{"v":1,"runners":[`+runners+`]}`), time.Now()); err != nil {
						t.Fatal(err)
					}
				}
				look := func() Runner {
					t.Helper()
					v, _ := s.Device("laptop", time.Now())
					if len(v.Runners) > 1 {
						t.Fatalf("runners = %+v, want one at most", v.Runners)
					}
					if len(v.Runners) == 0 {
						return Runner{}
					}
					if len(v.Gone) != 0 {
						t.Errorf("gone = %+v, want none next to the runner", v.Gone)
					}
					return v.Runners[0]
				}

				report(fmt.Sprintf(tt.runner, Up, 1))
				s.Stopped("laptop", look(), time.Now())
				if r := look(); r.Status != Stopped || r.Last != (Event{EventStopped, time.Now()}) || len(r.Models) != 0 {
					t.Fatalf("right after the stop = %+v, want it stopped with no models", r)
				}
				if tt.start {
					time.Sleep(time.Minute)
					s.Started("laptop", look(), time.Now())
					if r := look(); r.Status != Starting || r.Last != (Event{EventStarted, time.Now()}) {
						t.Fatalf("right after the start = %+v, want it starting", r)
					}
				}
				time.Sleep(tt.after)
				if tt.status == "" {
					report("")
				} else {
					report(fmt.Sprintf(tt.runner, tt.status, tt.pid))
				}
				if r := look(); r.Status != tt.want {
					t.Errorf("after the agent's report = %+v, want status %q", r, tt.want)
				}
				s.Drop("laptop", 11434)
				if r := look(); r.Status != tt.status {
					t.Errorf("once dropped = %+v, want what the agent said, %q", r, tt.status)
				}
			})
		})
	}
}

// An agent that isn't root can't see the PID of another user's process, such as
// ollama.service's, so a new run looks like the old one unless the agent saw it
// down in between, or says the socket it listens on.
func TestStore_startStopNoPID(t *testing.T) {
	const (
		unit      = `{"port":11434,"kind":"ollama","status":%q,"socket":%d,"unit":"ollama.service","models":[]}`
		container = `{"port":11434,"kind":"ollama","status":%q,"socket":%d,"container":"ollama","models":[]}`
		none      = "none"
	)
	for _, tt := range []struct {
		name   string
		runner string
		// stopped and started are what the agent says, if it looks then,
		// after the stop and right after the start: a status, or none.
		stopped, started string
		// slow says that the start takes so long that the agent reports the
		// runner up before it's done.
		slow bool
		// socket is the one the agent says at the end. It was 7 at first.
		socket int
		want   string
	}{
		{name: "the agent saw it stopped", runner: unit, stopped: Stopped, want: Up},
		{name: "the agent didn't list it once stopped", runner: container, stopped: none, want: Up},
		{name: "the agent saw it stopped after the start", runner: unit, started: Stopped, want: Up},
		{name: "the agent didn't list it after the start", runner: container, started: none, want: Up},
		{name: "the agent saw it up before the start was done", runner: unit, stopped: Stopped, slow: true, want: Up},
		{name: "a quick restart, on a new socket", runner: unit, socket: 8, want: Up},
		{name: "a quick restart, and the agent hasn't looked yet", runner: unit, socket: 7, want: Starting},
		{name: "a quick restart, with an agent that doesn't say the socket", runner: unit, want: Starting},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := NewStore()
				first := 7
				if tt.socket == 0 {
					first = 0
				}
				report := func(status string, socket int) {
					t.Helper()
					var r string
					if status != none {
						r = fmt.Sprintf(tt.runner, status, socket)
					}
					if err := s.Report("laptop", []byte(`{"v":1,"runners":[`+r+`]}`), time.Now()); err != nil {
						t.Fatal(err)
					}
				}
				look := func(want string) Runner {
					t.Helper()
					v, _ := s.Device("laptop", time.Now())
					if len(v.Runners) != 1 || v.Runners[0].Status != want {
						t.Fatalf("runners = %+v, want one, %s", v.Runners, want)
					}
					return v.Runners[0]
				}

				report(Up, first)
				s.Stopped("laptop", look(Up), time.Now())
				time.Sleep(10 * time.Second)
				if tt.stopped != "" {
					report(tt.stopped, 0)
				}
				r := look(Stopped)
				if tt.slow {
					report(Up, tt.socket)
				}
				s.Started("laptop", r, time.Now())
				time.Sleep(10 * time.Second)
				if tt.started != "" {
					report(tt.started, 0)
					look(Starting)
				}
				time.Sleep(10 * time.Second)
				report(Up, tt.socket)
				look(tt.want)
				time.Sleep(lookTime)
				report(Up, tt.socket)
				look(Up)
			})
		})
	}
}

// An agent's heartbeat with the same report settles a stop that did nothing,
// and one about a device Bield doesn't know does nothing.
func TestStore_startStopBeat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := NewStore()
		s.Stopped("laptop", Runner{Port: 1}, time.Now())
		s.Drop("laptop", 1)
		if _, ok := s.Device("laptop", time.Now()); ok {
			t.Error("a stop made a device")
		}
		body := `{"v":1,"runners":[{"port":11434,"kind":"ollama","status":"up","models":[]}]}`
		if err := s.Report("laptop", []byte(body), time.Now()); err != nil {
			t.Fatal(err)
		}
		v, _ := s.Device("laptop", time.Now())
		s.Stopped("laptop", v.Runners[0], time.Now())
		for i, want := range []string{Stopped, Stopped, Stopped, Up} {
			beat, _ := json.Marshal(Beat{V: 1, Hash: hashOf(body)})
			if s.Beat("laptop", beat, time.Now()) {
				t.Error("the hub asked for a report it has")
			}
			if v, _ := s.Device("laptop", time.Now()); v.Runners[0].Status != want {
				t.Errorf("beat %d: status = %q, want %q", i, v.Runners[0].Status, want)
			}
			time.Sleep(40 * time.Second)
		}
	})
}

// The agent reports a stopped service on its kind's usual port, whichever it
// had, so Bield goes by the service, and never lists it twice.
func TestStore_startStopOtherPort(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := NewStore()
		report := func(port int, status string, pid int) {
			t.Helper()
			body := fmt.Sprintf(`{"v":1,"runners":[{"port":%d,"kind":"ollama","status":%q,"pid":%d,"unit":"ollama.service","models":[]}]}`, port, status, pid)
			if err := s.Report("laptop", []byte(body), time.Now()); err != nil {
				t.Fatal(err)
			}
		}
		check := func(when string, port int, status string) Runner {
			t.Helper()
			v, _ := s.Device("laptop", time.Now())
			if len(v.Runners) != 1 || v.Runners[0].Port != port || v.Runners[0].Status != status {
				t.Fatalf("%s: runners = %+v, want one, %s on port %d", when, v.Runners, status, port)
			}
			return v.Runners[0]
		}
		report(11500, Up, 1)
		s.Stopped("laptop", check("at first", 11500, Up), time.Now())
		check("after the stop", 11500, Stopped)
		time.Sleep(30 * time.Second)
		report(11434, Stopped, 0)
		s.Started("laptop", check("once the agent saw the stop", 11434, Stopped), time.Now())
		check("after the start", 11434, Starting)
		time.Sleep(30 * time.Second)
		report(11500, Up, 2)
		check("once the agent saw the start", 11500, Up)
	})
}
