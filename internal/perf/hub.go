package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	// window is how long each CPU measurement of the hub takes.
	window = 30 * time.Second
	// rounds is how many times one person asks for every endpoint.
	rounds = 40
	// people is how many browsers are open, or people ask at once.
	people = 10
)

// A hub is Bield in demo mode, in a process of its own.
type hub struct {
	url string
	pid int
	// dir is where it keeps its database.
	dir  string
	stop func()
}

// startHub starts the binary with made-up devices and history, and waits until
// it answers. Seeding takes most of that.
func startHub(ctx context.Context, b *bench, devices, days int) (*hub, error) {
	dir, err := os.MkdirTemp(b.dir, "hub-")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	//nolint:gosec // G204: the binary this built.
	cmd := exec.CommandContext(ctx, b.bin, "serve", "--demo", "--demo-listen", "127.0.0.1:0",
		"--demo-devices", strconv.Itoa(devices), "--demo-days", strconv.Itoa(days))
	cmd.Env = cleanEnv("TMPDIR=" + dir)
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 20 * time.Second
	logs, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	stop := sync.OnceFunc(func() {
		cancel()
		_ = cmd.Wait()
		_ = os.RemoveAll(dir)
	})

	running := regexp.MustCompile(`bield is running.* url=(\S+)`)
	var tail []string
	sc := bufio.NewScanner(logs)
	for sc.Scan() {
		if m := running.FindStringSubmatch(sc.Text()); m != nil {
			// Nothing else reads its log, and a full pipe would block it.
			go func() { _, _ = io.Copy(io.Discard, logs) }()
			return &hub{url: m[1], pid: cmd.Process.Pid, dir: dir, stop: stop}, nil
		}
		tail = append(tail, sc.Text())
	}
	stop()
	return nil, fmt.Errorf("bield serve --demo didn't start:\n%s", strings.Join(tail[max(0, len(tail)-10):], "\n"))
}

// cleanEnv is the environment without settings of a Bield that this machine
// may run, plus extra.
func cleanEnv(extra ...string) []string {
	env := slices.DeleteFunc(os.Environ(), func(v string) bool {
		return strings.HasPrefix(v, "BIELD_") || strings.HasPrefix(v, "TS_")
	})
	return append(env, extra...)
}

func measureHubs(ctx context.Context, b *bench) error {
	for _, devices := range []int{12, 200} {
		if err := measureHub(ctx, b, devices); err != nil {
			return fmt.Errorf("%d devices: %w", devices, err)
		}
	}
	return nil
}

func measureHub(ctx context.Context, b *bench, devices int) error {
	key := fmt.Sprintf("hub%d.", devices)
	h, err := startHub(ctx, b, devices, 7)
	if err != nil {
		return err
	}
	defer h.stop()

	// Its agents and checks all report for the first time after it starts.
	if err := sleep(ctx, 10*time.Second); err != nil {
		return err
	}
	before, known := busyTime()
	idle, err := h.cpu(ctx, func() error { return sleep(ctx, window) })
	if err != nil {
		return err
	}
	if after, _ := busyTime(); known {
		own := time.Duration(idle / 100 * float64(window))
		b.noteOthers(fmt.Sprintf("the hub with %d devices", devices), after-before, own, window, runtime.NumCPU())
	}
	b.set(key+"idle", idle)

	streams, err := h.cpu(ctx, func() error { return h.watch(ctx, window) })
	if err != nil {
		return err
	}
	b.set(key+"streams", streams)

	paths, err := h.endpoints(ctx)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: time.Minute}
	times := map[string][]float64{}
	var all []float64
	for round := range rounds + 1 {
		for _, path := range paths {
			ms, err := h.get(ctx, client, path, nil)
			if err != nil {
				return err
			}
			// The first round fills SQLite's cache.
			if round > 0 {
				times[path] = append(times[path], ms)
				all = append(all, ms)
			}
		}
	}
	b.set(key+"p50", quantile(all, 0.5))
	b.set(key+"p95", quantile(all, 0.95))
	b.slowest = append(b.slowest, slowest(devices, times))

	busy, err := h.crowd(ctx, paths)
	if err != nil {
		return err
	}
	b.set(key+"busy.p95", quantile(busy, 0.95))

	_, memory, err := usage(ctx, h.pid)
	if err != nil {
		return err
	}
	b.set(key+"memory", memory)
	database, err := dirSize(h.dir)
	if err != nil {
		return err
	}
	b.set(key+"database", database/1e6)

	status, err := h.status(ctx, b.bin)
	if err != nil {
		return err
	}
	b.set(key+"status", status)
	return nil
}

// cpu says how much of a core the hub used while run ran, in percent.
func (h *hub) cpu(ctx context.Context, run func() error) (float64, error) {
	before, _, err := usage(ctx, h.pid)
	if err != nil {
		return 0, err
	}
	start := time.Now()
	if err := run(); err != nil {
		return 0, err
	}
	took := time.Since(start)
	after, _, err := usage(ctx, h.pid)
	if err != nil {
		return 0, err
	}
	return (after - before).Seconds() / took.Seconds() * 100, nil
}

// watch holds the live stream for a while, as open browsers do.
func (h *hub) watch(ctx context.Context, d time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	errs := make(chan error, people)
	for range people {
		go func() {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.url+"/api/stream", nil)
			if err != nil {
				errs <- err
				return
			}
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				errs <- err
				return
			}
			defer func() { _ = res.Body.Close() }()
			n, err := io.Copy(io.Discard, res.Body)
			switch {
			case res.StatusCode != http.StatusOK || n == 0:
				err = fmt.Errorf("GET /api/stream: %s, %d bytes", res.Status, n)
			case errors.Is(err, context.DeadlineExceeded):
				err = nil
			case err == nil:
				err = errors.New("GET /api/stream: it ended early")
			}
			errs <- err
		}()
	}
	var all error
	for range people {
		all = errors.Join(all, <-errs)
	}
	return all
}

// endpoints returns what the web app asks for, for a device, a check and a
// container of this hub.
func (h *hub) endpoints(ctx context.Context) ([]string, error) {
	client := &http.Client{Timeout: time.Minute}
	var snap struct {
		Devices []struct {
			ID string `json:"id"`
		} `json:"devices"`
		Checks []struct {
			ID string `json:"id"`
		} `json:"checks"`
		Containers []struct {
			ID string `json:"id"`
		} `json:"containers"`
	}
	if _, err := h.get(ctx, client, "/api/snapshot", &snap); err != nil {
		return nil, err
	}
	if len(snap.Devices) < 2 || len(snap.Checks) == 0 || len(snap.Containers) == 0 {
		return nil, errors.New("the demo has no devices, checks or containers")
	}
	paths := []string{
		"/api/health", "/api/me", "/api/snapshot", "/api/coding?range=7d", "/api/coding?range=90d", "/api/threads",
		"/api/inference", "/api/checks/recent", "/api/health/history?range=24h", "/api/health/history?range=7d",
		"/api/alerts", "/api/events", "/api/settings", "/api/access", "/api/tokens", "/api/notifications/channels",
		"/api/debug/tailnet",
	}
	check := "/api/checks/" + snap.Checks[0].ID
	paths = append(paths, check+"/history?range=24h", check+"/history?range=7d")
	for _, p := range []string{
		"/history?range=1h", "/history?range=24h", "/history?range=7d", "/history?range=30d", "/usage",
		"/usage/history?range=24h", "/usage/history?range=7d", "/coding", "/ssh",
	} {
		paths = append(paths, "/api/devices/"+snap.Devices[1].ID+p)
	}
	// The snapshot's containers are the ones on Bield's own machine, the first.
	container := "/containers/" + snap.Containers[0].ID
	for _, p := range []string{
		"/overview", "/containers", container, container + "/history?range=24h", "/volumes", "/images", "/networks",
	} {
		paths = append(paths, "/api/devices/"+snap.Devices[0].ID+"/docker"+p)
	}
	return paths, nil
}

// get asks for path, reads all of the answer (into v, unless it's nil), and
// says how many milliseconds that took.
func (h *hub) get(ctx context.Context, client *http.Client, path string, v any) (float64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.url+path, nil)
	if err != nil {
		return 0, err
	}
	start := time.Now()
	res, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	took := time.Since(start)
	if err != nil {
		return 0, err
	}
	if res.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("GET %s: %s: %.200s", path, res.Status, body)
	}
	if v != nil {
		if err := json.Unmarshal(body, v); err != nil {
			return 0, fmt.Errorf("GET %s: %w", path, err)
		}
	}
	return float64(took.Microseconds()) / 1000, nil
}

// crowd has several people ask for everything at the same time, each in an
// order of their own, and returns how long each request took.
func (h *hub) crowd(ctx context.Context, paths []string) ([]float64, error) {
	var (
		mu   sync.Mutex
		wg   sync.WaitGroup
		all  []float64
		errs error
	)
	for person := range people {
		wg.Go(func() {
			client := &http.Client{Timeout: time.Minute, Transport: &http.Transport{}}
			defer client.CloseIdleConnections()
			for i := range 5 * len(paths) {
				ms, err := h.get(ctx, client, paths[(i*11+person*5)%len(paths)], nil)
				mu.Lock()
				all, errs = append(all, ms), errors.Join(errs, err)
				mu.Unlock()
				if err != nil {
					return
				}
			}
		})
	}
	wg.Wait()
	return all, errs
}

// status says how many milliseconds `bield status` takes, start to end.
func (h *hub) status(ctx context.Context, bin string) (float64, error) {
	var times []float64
	for range 20 {
		cmd := exec.CommandContext(ctx, bin, "status")
		cmd.Env = cleanEnv("BIELD_URL=" + h.url)
		start := time.Now()
		if out, err := cmd.CombinedOutput(); err != nil {
			return 0, fmt.Errorf("bield status: %w\n%s", err, out)
		}
		times = append(times, float64(time.Since(start).Microseconds())/1000)
	}
	return quantile(times, 0.5), nil
}

// slowest lists the endpoints with the slowest 5% of answers.
func slowest(devices int, times map[string][]float64) string {
	paths := make([]string, 0, len(times))
	for p := range times {
		paths = append(paths, p)
	}
	slices.SortFunc(paths, func(a, b string) int {
		if quantile(times[a], 0.95) > quantile(times[b], 0.95) {
			return -1
		}
		return 1
	})
	var out strings.Builder
	fmt.Fprintf(&out, "Slowest endpoints with %d devices (slowest 5%%, median):\n", devices)
	for _, p := range paths[:min(5, len(paths))] {
		fmt.Fprintf(&out, "  %6.1f ms %6.1f ms  %s\n", quantile(times[p], 0.95), quantile(times[p], 0.5), p)
	}
	return out.String()
}

// usage returns the CPU time a process has used and its resident memory in
// megabytes.
func usage(ctx context.Context, pid int) (time.Duration, float64, error) {
	//nolint:gosec // G204: a number.
	out, err := exec.CommandContext(ctx, "ps", "-o", "rss=,time=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return 0, 0, fmt.Errorf("ps: %w", err)
	}
	fields := strings.Fields(string(out))
	if len(fields) != 2 {
		return 0, 0, fmt.Errorf("ps said %q", out)
	}
	kb, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0, 0, err
	}
	if runtime.GOOS != "linux" {
		cpu, err := parseCPUTime(fields[1])
		return cpu, kb * 1024 / 1e6, err
	}
	// ps on Linux rounds the time to a second.
	b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0, 0, err
	}
	// The name in parentheses can have spaces. utime and stime are the 12th
	// and 13th fields after it, in hundredths of a second.
	stat := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+1:]))
	var ticks int64
	for _, f := range stat[11:13] {
		n, err := strconv.ParseInt(f, 10, 64)
		if err != nil {
			return 0, 0, err
		}
		ticks += n
	}
	return time.Duration(ticks) * 10 * time.Millisecond, kb * 1024 / 1e6, nil
}

// parseCPUTime reads the time macOS's ps prints, such as 1:02.34 or 1:00:02.34.
func parseCPUTime(s string) (time.Duration, error) {
	var total float64
	for part := range strings.SplitSeq(s, ":") {
		n, err := strconv.ParseFloat(part, 64)
		if err != nil {
			return 0, fmt.Errorf("CPU time %q: %w", s, err)
		}
		total = total*60 + n
	}
	return time.Duration(total * float64(time.Second)), nil
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
