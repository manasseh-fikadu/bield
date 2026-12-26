package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"text/tabwriter"
	"time"
)

// A metric is one number the benchmark tracks. Lower is always better.
type metric struct {
	key, group, name, unit string
	// goal is the most it should be, or 0 for a number that has none.
	goal float64
	// noise is how much of it changes between two runs of the same code, as a
	// fraction. A smaller change isn't called better or worse.
	noise float64
}

var metrics = []metric{
	{"size.binary", "Binary", "Binary", "MB", 40, 0.005},
	{"size.download", "Binary", "Download, gzipped", "MB", 0, 0.005},
	{"size.web", "Binary", "Web app inside it", "MB", 0, 0.005},

	{"page.home.kb", "Pages, first visit", "Home", "KB", 250, 0.02},
	{"page.device.kb", "Pages, first visit", "Device", "KB", 0, 0.02},
	{"page.docker.kb", "Pages, first visit", "Docker", "KB", 0, 0.02},
	{"page.terminal.kb", "Pages, first visit", "Terminal", "KB", 0, 0.02},
	{"page.settings.kb", "Pages, first visit", "Settings", "KB", 0, 0.02},
	{"page.home.requests", "Pages, first visit", "Home, requests", "", 0, 0.05},
	{"page.home.fast.paint", "Pages, first visit", "Home, first paint, 10 Mbit", "ms", 0, 0.15},
	{"page.home.fast.data", "Pages, first visit", "Home, live data, 10 Mbit", "ms", 0, 0.15},
	{"page.home.slow.paint", "Pages, first visit", "Home, first paint, 2 Mbit", "ms", 0, 0.15},
	{"page.home.slow.data", "Pages, first visit", "Home, live data, 2 Mbit", "ms", 0, 0.15},

	{"hub12.idle", "Hub, 12 devices", "CPU, nobody looking", "% of a core", 0, 0.25},
	{"hub12.streams", "Hub, 12 devices", "CPU, 10 browsers open", "% of a core", 0, 0.25},
	{"hub12.memory", "Hub, 12 devices", "Memory", "MB", 0, 0.15},
	{"hub12.p50", "Hub, 12 devices", "Response, median", "ms", 0, 0.25},
	{"hub12.p95", "Hub, 12 devices", "Response, slowest 5%", "ms", 0, 0.25},
	{"hub12.busy.p95", "Hub, 12 devices", "The same, 10 people at once", "ms", 0, 0.5},
	{"hub12.database", "Hub, 12 devices", "Database, 7 days", "MB", 0, 0.05},
	{"hub12.status", "Hub, 12 devices", "bield status", "ms", 0, 0.25},

	{"hub200.idle", "Hub, 200 devices", "CPU, nobody looking", "% of a core", 5, 0.25},
	{"hub200.streams", "Hub, 200 devices", "CPU, 10 browsers open", "% of a core", 0, 0.25},
	{"hub200.memory", "Hub, 200 devices", "Memory", "MB", 160, 0.15},
	{"hub200.p50", "Hub, 200 devices", "Response, median", "ms", 0, 0.25},
	{"hub200.p95", "Hub, 200 devices", "Response, slowest 5%", "ms", 25, 0.25},
	{"hub200.busy.p95", "Hub, 200 devices", "The same, 10 people at once", "ms", 0, 0.5},
	{"hub200.database", "Hub, 200 devices", "Database, 7 days", "MB", 300, 0.05},
	{"hub200.status", "Hub, 200 devices", "bield status", "ms", 50, 0.25},

	{"agent.fresh", "Agent, on one machine", "CPU, just started", "% of a core", 0, 0.15},
	{"agent.aged", "Agent, on one machine", "CPU, after 4 days", "% of a core", 3, 0.15},
	{"agent.memory", "Agent, on one machine", "Memory, after 4 days", "MB", 0, 0.15},
	{"agent.heartbeat", "Agent, on one machine", "Heartbeat", "KB", 0, 0.1},
}

// limits are the most CI accepts, with -check. They're for numbers that come
// out the same on every machine, and leave some room above the goal or what
// was last measured.
var limits = map[string]float64{
	"size.binary":  42.5,
	"page.home.kb": 250,
}

// overLimits says which results are over their limit.
func overLimits(results map[string]float64) error {
	var errs []error
	for _, m := range metrics {
		limit, ok := limits[m.key]
		if v := results[m.key]; ok && v > limit {
			errs = append(errs, fmt.Errorf("%s: %s takes %.1f %s, and the limit is %g", m.group, m.name, v, m.unit, limit))
		}
	}
	return errors.Join(errs...)
}

func isMetric(key string) bool {
	return slices.ContainsFunc(metrics, func(m metric) bool { return m.key == key })
}

// A record is one run, as history.jsonl keeps it.
type record struct {
	Date    time.Time `json:"date"`
	Version string    `json:"version"`
	// Machine says what it ran on, without naming it.
	Machine string             `json:"machine"`
	Results map[string]float64 `json:"results"`
}

func readHistory(file string) ([]record, error) {
	b, err := os.ReadFile(file) //nolint:gosec // G304: always historyFile.
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []record
	sc := bufio.NewScanner(bytes.NewReader(b))
	for line := 1; sc.Scan(); line++ {
		var r record
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", file, line, err)
		}
		out = append(out, r)
	}
	return out, sc.Err()
}

func appendHistory(file string, r record) error {
	rounded := make(map[string]float64, len(r.Results))
	for k, v := range r.Results {
		rounded[k] = math.Round(v*100) / 100
	}
	r.Results = rounded
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644) //nolint:gosec // G302, G304: a file in the repository.
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	return errors.Join(err, f.Close())
}

// last returns the latest saved run on the same machine that has key.
func last(history []record, machine, key string) (record, bool) {
	for _, r := range slices.Backward(history) {
		if _, ok := r.Results[key]; ok && r.Machine == machine {
			return r, true
		}
	}
	return record{}, false
}

// table lays out a run next to the latest saved one on the same machine.
func table(now record, history []record) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Bield %s on %s\n", now.Version, now.Machine)
	w := tabwriter.NewWriter(&out, 0, 0, 2, ' ', 0)
	group := ""
	compared := map[string]bool{}
	for _, m := range metrics {
		v, ok := now.Results[m.key]
		if !ok {
			continue
		}
		if m.group != group {
			group = m.group
			_, _ = fmt.Fprintf(w, "\n%s\tNow\tLast\tChange\tGoal\n", group)
		}
		before, change := "-", "-"
		if r, ok := last(history, now.Machine, m.key); ok {
			old := r.Results[m.key]
			before, change = m.format(old), m.change(old, v)
			compared[fmt.Sprintf("%s of %s", r.Version, r.Date.Format(time.DateOnly))] = true
		}
		goal := "-"
		if m.goal > 0 {
			goal = m.format(m.goal) + ", met"
			if v > m.goal {
				goal = m.format(m.goal) + ", over"
			}
		}
		_, _ = fmt.Fprintf(w, "  %s\t%s\t%s\t%s\t%s\n", m.name, m.format(v), before, change, goal)
	}
	_ = w.Flush()
	switch {
	case len(compared) > 0:
		names := make([]string, 0, len(compared))
		for name := range compared {
			names = append(names, name)
		}
		slices.Sort(names)
		fmt.Fprintf(&out, "\nLast is %s.\n", strings.Join(names, " and "))
	case len(history) > 0:
		out.WriteString("\nNo saved run is from this machine, so there's nothing to compare with.\n")
	default:
		out.WriteString("\nThere's no saved run to compare with. SAVE=1 saves one.\n")
	}
	return out.String()
}

func (m metric) format(v float64) string {
	digits := 0
	if v < 100 && m.unit != "KB" && m.unit != "" {
		digits = 1
	}
	if m.key == "agent.heartbeat" {
		digits = 1
	}
	space := " "
	if strings.HasPrefix(m.unit, "%") {
		space = ""
	}
	return strings.TrimSpace(fmt.Sprintf("%.*f%s%s", digits, v, space, m.unit))
}

// change says how far now is from old, and which way if it's more than noise.
func (m metric) change(old, now float64) string {
	if old == 0 {
		return "-"
	}
	d := now/old - 1
	s := fmt.Sprintf("%+.0f%%", d*100)
	if math.Abs(d) < 0.1 {
		s = fmt.Sprintf("%+.1f%%", d*100)
	}
	switch {
	case d > m.noise:
		return s + " worse"
	case d < -m.noise:
		return s + " better"
	}
	return s
}

// quantile returns the value that a share of q of values don't exceed.
func quantile(values []float64, q float64) float64 {
	if len(values) == 0 {
		return 0
	}
	s := slices.Sorted(slices.Values(values))
	return s[max(0, int(math.Ceil(q*float64(len(s))))-1)]
}

func version(ctx context.Context) string {
	b, err := exec.CommandContext(ctx, "git", "describe", "--tags", "--always", "--dirty").Output()
	if err != nil {
		return "dev"
	}
	return strings.TrimSpace(string(b))
}

// machine describes the hardware, since times only compare on the same one.
// It leaves out the machine's name, because the history is public.
func machine(ctx context.Context) string {
	cpu := "unknown CPU"
	switch runtime.GOOS {
	case "linux":
		b, _ := os.ReadFile("/proc/cpuinfo")
		for line := range strings.Lines(string(b)) {
			if name, value, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(name) == "model name" {
				cpu = strings.TrimSpace(value)
				break
			}
		}
	case "darwin":
		if b, err := exec.CommandContext(ctx, "sysctl", "-n", "machdep.cpu.brand_string").Output(); err == nil {
			cpu = strings.TrimSpace(string(b))
		}
	}
	return fmt.Sprintf("%s/%s, %s, %d cores", runtime.GOOS, runtime.GOARCH, cpu, runtime.NumCPU())
}
