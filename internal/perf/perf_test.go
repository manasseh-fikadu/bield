package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMetricChange(t *testing.T) {
	t.Parallel()
	m := metric{noise: 0.1}
	for _, tc := range []struct {
		name     string
		old, now float64
		want     string
	}{
		{"the same", 50, 50, "+0.0%"},
		{"within the noise", 50, 54, "+8.0%"},
		{"worse", 50, 60, "+20% worse"},
		{"better", 50, 25, "-50% better"},
		{"nothing before", 0, 5, "-"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := m.change(tc.old, tc.now); got != tc.want {
				t.Errorf("change(%v, %v) = %q, want %q", tc.old, tc.now, got, tc.want)
			}
		})
	}
}

func TestOverLimits(t *testing.T) {
	t.Parallel()
	for key := range limits {
		if !isMetric(key) {
			t.Errorf("limits has %q, which isn't a metric", key)
		}
	}
	if err := overLimits(map[string]float64{"size.binary": 42.5, "size.download": 1000}); err != nil {
		t.Errorf("overLimits() at the limit = %v, want none", err)
	}
	err := overLimits(map[string]float64{"size.binary": 42.6, "page.home.kb": 251})
	if want := "Binary: Binary takes 42.6 MB, and the limit is 42.5\nPages, first visit: Home takes 251.0 KB, and the limit is 250"; err == nil || err.Error() != want {
		t.Errorf("overLimits() = %v, want %s", err, want)
	}
}

func TestQuantile(t *testing.T) {
	t.Parallel()
	hundred := make([]float64, 100)
	for i := range hundred {
		hundred[i] = float64(100 - i)
	}
	for _, tc := range []struct {
		name   string
		values []float64
		q      float64
		want   float64
	}{
		{"none", nil, 0.5, 0},
		{"one", []float64{7}, 0.95, 7},
		{"median", hundred, 0.5, 50},
		{"slowest 5%", hundred, 0.95, 95},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := quantile(tc.values, tc.q); got != tc.want {
				t.Errorf("quantile(%v) = %v, want %v", tc.q, got, tc.want)
			}
		})
	}
}

// A run compares each number with the latest saved one from the same machine,
// since a faster machine would look like an improvement.
func TestTable_comparesSameMachine(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "history.jsonl")
	day := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, r := range []record{
		{day, "v1", "slow", map[string]float64{"size.binary": 50, "hub200.p95": 20}},
		{day.AddDate(0, 0, 1), "v2", "slow", map[string]float64{"size.binary": 80}},
		{day.AddDate(0, 0, 2), "v3", "fast", map[string]float64{"size.binary": 10, "hub200.p95": 1}},
	} {
		if err := appendHistory(file, r); err != nil {
			t.Fatal(err)
		}
	}
	history, err := readHistory(file)
	if err != nil {
		t.Fatal(err)
	}
	got := table(record{day.AddDate(0, 0, 3), "v4", "slow", map[string]float64{"size.binary": 40, "hub200.p95": 30}}, history)
	for _, want := range []string{"40.0 MB 80.0 MB -50% better 40.0 MB, met", "30.0 ms 20.0 ms +50% worse 25.0 ms, over", "Last is v1 of 2026-12-01 and v2 of 2026-12-02."} {
		if !strings.Contains(strings.Join(strings.Fields(got), " "), want) {
			t.Errorf("table() has no %q:\n%s", want, got)
		}
	}
}

func TestParseCPUTime(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]time.Duration{
		"0:00.05":    50 * time.Millisecond,
		"1:02.50":    62500 * time.Millisecond,
		"1:00:02.00": time.Hour + 2*time.Second,
	} {
		if got, err := parseCPUTime(in); err != nil || got != want {
			t.Errorf("parseCPUTime(%q) = %v, %v, want %v", in, got, err, want)
		}
	}
}

func TestParseNotes(t *testing.T) {
	t.Parallel()
	got, err := parseNotes("at 3\n0m0.100s 0m0.200s\n1m0.000s 0m0.500s\nat 18\n0m0.200s 0m0.200s\n1m1.000s 0m0.600s\nat 33\n0m0.3")
	if err != nil {
		t.Fatal(err)
	}
	want := []note{{3 * time.Second, 60800 * time.Millisecond}, {18 * time.Second, 62 * time.Second}}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("parseNotes() = %v, want %v", got, want)
	}
}

// The benchmark changes a copy of agent.sh, so a change to the agent's loop
// can break it. This runs the start of that copy: it has to age through the
// agent's own functions, and note its CPU time before it first sends.
func TestInstrument(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("../../agent/agent.sh")
	if err != nil {
		t.Fatal(err)
	}
	script, err := instrument(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	notes, starts := filepath.Join(dir, "notes"), filepath.Join(dir, "starts")
	// Counts the rounds that start, and stops before the loop.
	script = strings.Replace(script, "nice() { :; }", `nice() { echo x >> "$STARTS"; }`, 1)
	script = strings.Replace(script, "perf_note\n\nwhile true; do\n", "perf_note\nwait\nexit 0\nwhile true; do\n", 1)
	file := filepath.Join(dir, "agent.sh")
	if err := os.WriteFile(file, []byte(script), 0o600); err != nil { //nolint:gosec // G703: in a temp dir.
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "/bin/bash", file) //nolint:gosec // G204: a copy of agent.sh.
	cmd.Env = append(os.Environ(), "HOME="+dir, "SERVER_URL=http://127.0.0.1:1", "SECRET=none", "BIELD_AGENT_STATE="+filepath.Join(dir, "state"),
		"BIELD_PERF_NOTES="+notes, "BIELD_PERF_ROUNDS=20", "STARTS="+starts)
	if out, err := cmd.CombinedOutput(); err != nil || len(out) > 0 {
		t.Fatalf("the copy of agent.sh: %v\n%s", err, out)
	}
	text, err := os.ReadFile(notes) //nolint:gosec // G304: in a temp dir.
	if err != nil {
		t.Fatal(err)
	}
	if got, err := parseNotes(string(text)); err != nil || len(got) != 1 {
		t.Errorf("parseNotes(%q) = %v, %v, want one note", text, got, err)
	}
	if b, _ := os.ReadFile(starts); strings.Count(string(b), "x") != 20 { //nolint:gosec // G304: in a temp dir.
		t.Errorf("it started %d rounds, want 20", strings.Count(string(b), "x"))
	}
}

func TestNoteOthers(t *testing.T) {
	t.Parallel()
	before, ok := parseBusy("cpu  1000 0 500 90000 700 0 100 50 0 0")
	after, ok2 := parseBusy("cpu  1600 0 900 99000 900 0 100 50 0 0")
	if !ok || !ok2 || after-before != 10*time.Second {
		t.Fatalf("parseBusy() says %v passed (%v, %v), want 10s", after-before, ok, ok2)
	}
	for _, tc := range []struct {
		name string
		own  time.Duration
		want int
	}{
		{"all of it was measured", 10 * time.Second, 0},
		{"a little was not", 5 * time.Second, 0},
		{"most was not", time.Second, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var b bench
			b.noteOthers("a test", after-before, tc.own, 30*time.Second, 4)
			if len(b.warnings) != tc.want {
				t.Errorf("noteOthers() left %q, want %d warnings", b.warnings, tc.want)
			}
		})
	}
}

func TestReleaseTags(t *testing.T) {
	t.Parallel()
	if got, err := releaseTags("builds:\n  - id: x\n    tags: [ui, other]\n"); err != nil || got != "ui,other" {
		t.Errorf("releaseTags() = %q, %v, want ui,other", got, err)
	}
	config, err := os.ReadFile("../../.goreleaser.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := releaseTags(string(config)); err != nil || !strings.HasPrefix(got, "ui") {
		t.Errorf("releaseTags(.goreleaser.yaml) = %q, %v, want ui first", got, err)
	}
}
