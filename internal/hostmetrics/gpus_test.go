package hostmetrics_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/manasseh-fikadu/bield/internal/hostmetrics"
)

const gpuDir = "sys/bus/pci/devices/"

// gpuFiles puts a made-up machine's files from testdata in sys. agent.sh is
// tested with the same ones. After a name comes its content on one line, or
// where it links to.
func gpuFiles(t *testing.T, sys *fakeSystem, file string) {
	t.Helper()
	files := map[string]string{}
	for line := range strings.Lines(read(t, file)) {
		name, value, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		if target, ok := strings.CutPrefix(value, "-> "); ok {
			sys.link(name, target)
			continue
		}
		files[name] = strings.NewReplacer(`\n`, "\n", `\t`, "\t", `\0`, "\x00", `\1`, "\x01", `\2`, "\x02", `\3`, "\x03", `\4`, "\x04").Replace(value) + "\n"
	}
	sys.change(files)
}

// gpuLines returns GPUs as in testdata/gpus-want.
func gpuLines(gpus []hostmetrics.GPU) string {
	var out strings.Builder
	for _, g := range gpus {
		var is []string
		if g.Usage != nil {
			is = append(is, fmt.Sprintf("usage %v", *g.Usage))
		}
		if g.Mem != nil {
			is = append(is, fmt.Sprintf("memory %d/%d", g.Mem.Used, g.Mem.Total))
		}
		if g.Power != nil {
			is = append(is, fmt.Sprintf("%v W", *g.Power))
		}
		if g.Temp != nil {
			is = append(is, fmt.Sprintf("%v°C", *g.Temp))
		}
		if g.Asleep {
			is = append(is, "asleep")
		}
		fmt.Fprintf(&out, "%s: %s\n", g.Name, strings.Join(is, ", "))
	}
	return out.String()
}

func TestCollector_gpus(t *testing.T) {
	t.Parallel()
	sys := newFake()
	gpuFiles(t, sys, "gpus")
	sys.nvidia = func(context.Context) (string, error) { return read(t, "nvidia-smi"), nil }
	readings := collect(t, sys, 2, func(i int) {
		if i == 0 {
			gpuFiles(t, sys, "gpus-later")
		}
	})
	if got, want := gpuLines(readings[1].Sample.GPUs), read(t, "gpus-want"); got != want {
		t.Errorf("GPUs =\n%swant\n%s", got, want)
	}
	for _, name := range sys.opened() {
		if strings.HasPrefix(name, gpuDir+"0000:04:00.0/") && !strings.HasSuffix(name, "/uevent") && !strings.HasSuffix(name, "/revision") && !strings.Contains(name, "/power/") && !strings.HasSuffix(name, "/drm") {
			t.Errorf("read %s, which would wake the GPU", name)
		}
	}
	if gpus := collect(t, newFake(), 1, nil)[0].Sample.GPUs; len(gpus) != 0 {
		t.Errorf("GPUs of a machine without one = %+v", gpus)
	}
}

// An AMD GPU that shares the machine's memory has that too, and its revision
// tells its model. The cases come from Beszel's tests: see LICENSE-Beszel.
func TestCollector_amdGPUs(t *testing.T) {
	t.Parallel()
	sys := newFake()
	gpuFiles(t, sys, "gpus-amd")
	readings := collect(t, sys, 2, nil)
	for _, r := range readings {
		if got, want := gpuLines(r.Sample.GPUs), read(t, "gpus-amd-want"); got != want {
			t.Errorf("GPUs =\n%swant\n%s", got, want)
		}
	}
	reads := 0
	for _, name := range sys.opened() {
		if name == gpuDir+"0000:01:00.0/gpu_metrics" {
			reads++
		}
	}
	if reads != 1 {
		t.Errorf("read gpu_metrics %d times, want once", reads)
	}
}

// A file that takes long to fail is left alone, longer every time, until it can
// be read again.
func TestCollector_slowFiles(t *testing.T) {
	t.Parallel()
	const file = gpuDir + "0000:03:00.0/gpu_busy_percent"
	for _, tt := range []struct {
		name          string
		takes         time.Duration
		reads, usages int
	}{
		// At 0, 35 and 100 seconds, and once it works, every time from 225. The
		// last sample is after the last reading.
		{"slow to fail", 3 * time.Second, 3 + 6, 5},
		{"quick to fail", time.Millisecond, 51, 25},
	} {
		sys := newFake()
		sys.change(card("amdgpu", "1002:747E", "on", map[string]string{"gpu_busy_percent": "50"}))
		sys.fail(file, tt.takes)
		readings := collect(t, sys, 50, func(i int) {
			if i == 24 {
				sys.fail(file, 0)
			}
		})
		reads, usages := 0, 0
		for _, name := range sys.opened() {
			if name == file {
				reads++
			}
		}
		for _, r := range readings {
			if r.Sample.GPUs[0].Usage != nil {
				usages++
			}
		}
		if reads != tt.reads || usages != tt.usages {
			t.Errorf("%s: read %d times with %d usages, want %d with %d", tt.name, reads, usages, tt.reads, tt.usages)
		}
	}
}

// Intel's cards count energy, which says their power from the second sample on,
// and starts over at times.
func TestCollector_gpuEnergy(t *testing.T) {
	t.Parallel()
	const file = "hwmon/hwmon2/energy1_input"
	sys := newFake()
	sys.change(card("xe", "8086:E20B", "on", map[string]string{file: "1000000"}))
	readings := collect(t, sys, 4, func(i int) {
		sys.change(map[string]string{gpuDir + "0000:03:00.0/" + file: []string{"6000000\n", "1000000\n", "3000000\n", "3000000\n"}[i]})
	})
	var got strings.Builder
	for _, r := range readings {
		got.WriteString(gpuLines(r.Sample.GPUs))
	}
	if want := "Intel GPU: \nIntel GPU: 1 W\nIntel GPU: \nIntel GPU: 0.4 W\n"; got.String() != want {
		t.Errorf("GPUs = %q, want %q", got.String(), want)
	}
}

func card(driver, id, control string, more map[string]string) map[string]string {
	out := map[string]string{
		"uevent": "DRIVER=" + driver + "\nPCI_CLASS=30000\nPCI_ID=" + id + "\n", "power/runtime_status": "active\n", "power/control": control + "\n",
	}
	for name, v := range more {
		out[name] = v + "\n"
	}
	files := map[string]string{}
	for name, v := range out {
		files[gpuDir+"0000:03:00.0/"+name] = v
	}
	return files
}

// An idle GPU that can go to sleep is read once a minute, and its sensors not at
// all, so Bield doesn't keep it awake.
func TestCollector_gpuRests(t *testing.T) {
	t.Parallel()
	const dir = gpuDir + "0000:03:00.0/"
	busy := func(sys *fakeSystem) (n int) {
		for _, name := range sys.opened() {
			if name == dir+"gpu_busy_percent" {
				n++
			}
		}
		return n
	}
	display := func(dpms string) map[string]string {
		return map[string]string{"gpu_busy_percent": "0", "drm/card0/card0-DP-1/status": "connected", "drm/card0/card0-DP-1/dpms": dpms}
	}
	for _, tt := range []struct {
		name  string
		files map[string]string
		reads int
	}{
		{"idle", card("amdgpu", "1002:747E", "auto", map[string]string{"gpu_busy_percent": "0"}), 2},
		{"busy", card("amdgpu", "1002:747E", "auto", map[string]string{"gpu_busy_percent": "50"}), 14},
		{"never sleeps", card("amdgpu", "1002:747E", "on", map[string]string{"gpu_busy_percent": "0"}), 14},
		{"with a display", card("amdgpu", "1002:747E", "auto", display("On")), 14},
		{"with a display that's off", card("amdgpu", "1002:747E", "auto", display("Off")), 2},
	} {
		sys := newFake()
		sys.change(tt.files)
		readings := collect(t, sys, 13, nil)
		if n := busy(sys); n != tt.reads {
			t.Errorf("%s: read %d times in 65 seconds, want %d", tt.name, n, tt.reads)
		}
		if g := readings[5].Sample.GPUs; len(g) != 1 || g[0].Name != "AMD GPU" || g[0].Usage == nil {
			t.Errorf("%s: GPUs = %+v, want one with its usage", tt.name, g)
		}
	}

	// The next GPU keeps its name.
	for control, want := range map[string][]string{"auto": {"amdgpu 2"}, "on": {"amdgpu", "amdgpu 2"}} {
		sys := newFake()
		sys.change(map[string]string{
			"sys/class/hwmon/hwmon2/name": "amdgpu\n", "sys/class/hwmon/hwmon2/temp1_input": "50000\n",
			"sys/class/hwmon/hwmon2/device/uevent":        "DRIVER=amdgpu\nPCI_CLASS=30000\n",
			"sys/class/hwmon/hwmon2/device/power/control": control + "\n",
			"sys/class/hwmon/hwmon3/name":                 "amdgpu\n", "sys/class/hwmon/hwmon3/temp1_input": "51000\n",
		})
		var got []string
		for _, s := range collect(t, sys, 1, nil)[0].Sample.Sensors {
			got = append(got, s.Name)
		}
		if !slices.Equal(got, want) {
			t.Errorf("power control %s: sensors = %q, want %q", control, got, want)
		}
	}
}

func TestCollector_nvidiaSMI(t *testing.T) {
	t.Parallel()
	const status = gpuDir + "0000:03:00.0/power/runtime_status"
	line := func(usage string) string {
		return "00000000:03:00.0, NVIDIA GeForce RTX 3060, " + usage + ", 100, 12288, 20.5, 40\n"
	}
	for _, tt := range []struct {
		name          string
		files         map[string]string
		usage         string
		between       map[int]map[string]string
		calls, asleep int
	}{
		{"idle on a server", card("nvidia", "10DE:2504", "on", nil), "0", nil, 5, 0},
		{"idle, and can sleep", card("nvidia", "10DE:2504", "auto", nil), "0", nil, 2, 0},
		{"busy, and can sleep", card("nvidia", "10DE:2504", "auto", nil), "80", nil, 5, 0},
		{"asleep", card("nvidia", "10DE:2504", "auto", map[string]string{"power/runtime_status": "suspended"}), "0", nil, 0, 13},
		{"falls asleep and wakes", card("nvidia", "10DE:2504", "auto", nil), "0", map[int]map[string]string{
			1: {status: "suspended\n"}, 8: {status: "active\n"},
		}, 2, 7},
		{"another driver", card("nouveau", "10DE:2504", "on", nil), "0", nil, 0, 0},
		{"WSL", map[string]string{"dev/dxg": "\n"}, "0", nil, 5, 0},
	} {
		sys := newFake()
		sys.change(tt.files)
		calls, asleep := 0, 0
		sys.nvidia = func(context.Context) (string, error) { calls++; return line(tt.usage), nil }
		readings := collect(t, sys, 13, func(i int) { sys.change(tt.between[i]) })
		for _, r := range readings {
			if g := r.Sample.GPUs; len(g) == 1 && g[0].Asleep {
				asleep++
				if g[0].Mem != nil || *g[0].Usage != 0 {
					t.Errorf("%s: asleep GPU = %+v, want no numbers", tt.name, g[0])
				}
			}
		}
		if calls != tt.calls || asleep != tt.asleep {
			t.Errorf("%s: nvidia-smi ran %d times and the GPU slept in %d samples, want %d and %d", tt.name, calls, asleep, tt.calls, tt.asleep)
		}
		if g := readings[12].Sample.GPUs; tt.calls > 0 && (len(g) != 1 || g[0].Name != "NVIDIA GeForce RTX 3060" || g[0].Mem == nil) {
			t.Errorf("%s: GPUs = %+v, want the RTX 3060 with its memory", tt.name, g)
		}
	}
}

// nvidia-smi asks every GPU, so one that's idle and can go to sleep has the
// others wait too, with the numbers they had.
func TestCollector_nvidiaSMITwoGPUs(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, control, usage string
		calls                int
	}{
		{"one idle, one busy", "auto", "80", 2},
		{"one idle, one that never sleeps", "on", "0", 2},
	} {
		sys := newFake()
		sys.change(card("nvidia", "10DE:2504", "auto", nil))
		other := map[string]string{}
		for name, v := range card("nvidia", "10DE:2684", tt.control, nil) {
			other[strings.Replace(name, "0000:03:", "0000:04:", 1)] = v
		}
		sys.change(other)
		calls := 0
		sys.nvidia = func(context.Context) (string, error) {
			calls++
			return "00000000:03:00.0, NVIDIA GeForce RTX 3060, 0, 100, 12288, 20.5, 40\n" +
				"00000000:04:00.0, NVIDIA GeForce RTX 4090, " + tt.usage + ", 200, 24576, 300, 60\n", nil
		}
		readings := collect(t, sys, 13, nil)
		if calls != tt.calls {
			t.Errorf("%s: nvidia-smi ran %d times in 65 seconds, want %d", tt.name, calls, tt.calls)
		}
		want := "NVIDIA GeForce RTX 3060: usage 0, memory 104857600/12884901888, 20.5 W, 40°C\n" +
			"NVIDIA GeForce RTX 4090: usage " + tt.usage + ", memory 209715200/25769803776, 300 W, 60°C\n"
		if got := gpuLines(readings[11].Sample.GPUs); got != want {
			t.Errorf("%s: GPUs =\n%swant\n%s", tt.name, got, want)
		}
	}
}

// A hung nvidia-smi doesn't hold up the samples, and what it said last goes.
func TestCollector_nvidiaSMIHangs(t *testing.T) {
	t.Parallel()
	sys := newFake()
	sys.change(card("nvidia", "10DE:2504", "on", nil))
	calls := 0
	sys.nvidia = func(ctx context.Context) (string, error) {
		if calls++; calls > 1 {
			<-ctx.Done()
			return "", ctx.Err()
		}
		return "00000000:03:00.0, NVIDIA GeForce RTX 3060, 5, 100, 12288, 20.5, 40\n", nil
	}
	readings := collect(t, sys, 30, nil)
	if d := readings[29].Sample.At.Sub(readings[0].Sample.At); d != 29*hostmetrics.Interval {
		t.Errorf("30 samples took %v", d)
	}
	if g := readings[10].Sample.GPUs; len(g) != 1 || g[0].Usage == nil {
		t.Errorf("GPUs after 50 seconds = %+v, want the last numbers", g)
	}
	if g := readings[29].Sample.GPUs; len(g) != 1 || g[0].Usage != nil || g[0].Name != "NVIDIA GeForce RTX 3060" {
		t.Errorf("GPUs after 145 seconds = %+v, want the name alone", g)
	}

	sys.nvidia = func(context.Context) (string, error) { return "", errors.New("no driver") }
	if g := collect(t, sys, 2, nil)[1].Sample.GPUs; len(g) != 1 || g[0].Name != "NVIDIA GPU" || g[0].Usage != nil {
		t.Errorf("GPUs without nvidia-smi = %+v, want one with no numbers", g)
	}
}

// Without a program it can see on an Intel GPU, Bield only knows that the GPU
// was idle, if the driver says so.
func TestCollector_intelIdle(t *testing.T) {
	t.Parallel()
	for name, file := range map[string]string{
		"i915": "drm/card0/gt/gt0/rc6_residency_ms", "an older i915": "drm/card0/power/rc6_residency_ms", "xe": "tile0/gt0/gtidle/idle_residency_ms",
	} {
		driver := "i915"
		if name == "xe" {
			driver = name
		}
		sys := newFake()
		sys.change(card(driver, "8086:5917", "on", map[string]string{file: "1000"}))
		readings := collect(t, sys, 3, func(i int) {
			sys.change(map[string]string{gpuDir + "0000:03:00.0/" + file: []string{"5990\n", "8000\n", "9000\n"}[i]})
		})
		var got []*float64
		for _, r := range readings {
			got = append(got, r.Sample.GPUs[0].Usage)
		}
		if got[0] != nil || got[1] == nil || *got[1] != 0 || got[2] != nil {
			t.Errorf("%s: usage = %v, want none, 0 and none", name, got)
		}
	}
}

// fail makes reading a file fail after a while, or work again if that's 0.
func (f *fakeSystem) fail(name string, takes time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failing = map[string]time.Duration{name: takes}
}

func (f *fakeSystem) link(name, target string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fsys = with(f.fsys, nil)
	f.fsys[name] = &fstest.MapFile{Data: []byte(target), Mode: fs.ModeSymlink | 0o777}
}

// opened returns the names of the files that were opened, in order.
func (f *fakeSystem) opened() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.opens)
}
