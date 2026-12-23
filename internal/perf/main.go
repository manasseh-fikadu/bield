// Command perf measures Bield from the outside and compares it with earlier
// runs: how big the binary is, what the pages weigh, how fast the API and the
// command line answer, and what the hub and an agent cost to run. Run it with
// `make perf`. docs/benchmark.md says what each number means.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

// historyFile has every saved run, one JSON object a line.
const historyFile = "internal/perf/history.jsonl"

// A bench is one run: where it works, and what it has measured so far.
type bench struct {
	// dir is a directory of its own on disk, deleted at the end.
	dir string
	// bin is the binary it measures, built the way a release is.
	bin     string
	results map[string]float64
	// slowest are the slowest endpoints of each hub, to show under the table.
	slowest []string
	// warnings are reasons not to trust the numbers.
	warnings []string
}

func (b *bench) set(key string, value float64) {
	if !isMetric(key) {
		panic("perf: no metric " + key)
	}
	b.results[key] = value
}

type part struct {
	name    string
	measure func(context.Context, *bench) error
}

var parts = []part{
	{"size", measureSize},
	{"pages", measurePages},
	{"hub", measureHubs},
	{"agent", measureAgent},
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "perf:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	only := flag.String("only", "", "measure only these `parts`, separated by commas: size, pages, hub, agent")
	save := flag.Bool("save", false, "add the run to "+historyFile+", for later runs to compare with")
	check := flag.Bool("check", false, "fail if the binary or the home page is over its limit, as CI does")
	flag.Parse()

	var wanted []string
	if *only != "" {
		wanted = strings.Split(*only, ",")
	}
	for _, name := range wanted {
		if !slices.ContainsFunc(parts, func(p part) bool { return p.name == name }) {
			return fmt.Errorf("there's no part %q: use size, pages, hub or agent", name)
		}
	}
	if _, err := os.Stat("cmd/bield"); err != nil {
		return errors.New("run it from the repository's root, with make perf")
	}
	history, err := readHistory(historyFile)
	if err != nil {
		return err
	}

	// Not the system's temporary directory, which is often in memory: the
	// databases take hundreds of megabytes, and should be on a disk.
	cache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp(cache, "bield-perf-run-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	b := &bench{dir: dir, bin: filepath.Join(dir, "bield"), results: map[string]float64{}}
	now := record{Date: time.Now().UTC().Truncate(time.Second), Version: version(ctx), Machine: machine(ctx), Results: b.results}
	progress("building")
	if err := build(ctx, b.bin, now.Version); err != nil {
		return err
	}
	for _, p := range parts {
		if len(wanted) > 0 && !slices.Contains(wanted, p.name) {
			continue
		}
		start := time.Now()
		progress("measuring: " + p.name)
		if err := p.measure(ctx, b); err != nil {
			return fmt.Errorf("%s: %w", p.name, err)
		}
		progress(fmt.Sprintf("measured %s in %v", p.name, time.Since(start).Round(time.Second)))
	}

	fmt.Println()
	fmt.Print(table(now, history))
	for _, s := range b.slowest {
		fmt.Print("\n", s)
	}
	for _, w := range b.warnings {
		fmt.Printf("\nWarning: %s\n", w)
	}
	if *check {
		if err := overLimits(b.results); err != nil {
			return err
		}
	}
	if !*save {
		return nil
	}
	if err := appendHistory(historyFile, now); err != nil {
		return err
	}
	fmt.Printf("\nSaved to %s.\n", historyFile)
	return nil
}

func progress(s string) { fmt.Fprintln(os.Stderr, "perf:", s) }

// releaseTags returns the build tags in .goreleaser.yaml, for go build -tags.
func releaseTags(config string) (string, error) {
	m := regexp.MustCompile(`(?m)^    tags: \[(.+)\]$`).FindStringSubmatch(config)
	if m == nil {
		return "", errors.New(".goreleaser.yaml has no line with the build's tags")
	}
	return strings.ReplaceAll(m[1], " ", ""), nil
}

// build makes the binary with the flags of a release (.goreleaser.yaml). The
// web app has to be in web/build already.
func build(ctx context.Context, out, version string) error {
	config, err := os.ReadFile(".goreleaser.yaml")
	if err != nil {
		return err
	}
	tags, err := releaseTags(string(config))
	if err != nil {
		return err
	}
	//nolint:gosec // G204: the go command, on this repository.
	cmd := exec.CommandContext(ctx, "go", "build", "-tags", tags, "-trimpath",
		"-ldflags", "-s -w -X main.version="+version, "-o", out, "./cmd/bield")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("go build: %w\n%s", err, b)
	}
	return nil
}
