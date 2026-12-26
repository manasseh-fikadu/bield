// SPDX-License-Identifier: MIT

//go:build !windows

package agent_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

type gpuReport []struct {
	Name     string
	Usage    *float64
	MemUsed  *uint64
	MemTotal *uint64
	Power    *float64
	Temp     *float64
	Asleep   bool
}

// lines returns the GPUs as in the hub's testdata/gpus-want.
func (r gpuReport) lines() string {
	var out strings.Builder
	for _, g := range r {
		var is []string
		if g.Usage != nil {
			is = append(is, fmt.Sprintf("usage %v", *g.Usage))
		}
		if g.MemUsed != nil && g.MemTotal != nil {
			is = append(is, fmt.Sprintf("memory %d/%d", *g.MemUsed, *g.MemTotal))
		}
		if g.Power != nil {
			// nvidia-smi has hundredths, which the hub cuts off.
			is = append(is, fmt.Sprintf("%v W", float64(int(*g.Power*10))/10))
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

func gpuData(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "internal", "hostmetrics", "testdata", name)) //nolint:gosec // G304: a file of the test's.
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// writeGPUs writes a file of the hub's testdata under root, as gpuFiles does
// there.
func writeGPUs(t *testing.T, root, text string) {
	t.Helper()
	for line := range strings.Lines(text) {
		name, value, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		if target, ok := strings.CutPrefix(value, "-> "); ok {
			link := filepath.Join(root, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			continue
		}
		writeFile(t, filepath.Join(root, filepath.FromSlash(name)), strings.NewReplacer(`\n`, "\n", `\t`, "\t", `\0`, "\x00", `\1`, "\x01", `\2`, "\x02", `\3`, "\x03", `\4`, "\x04").Replace(value)+"\n")
	}
}

// agent.sh reads the same GPUs as the hub does on the machine it runs on: it's
// the same made-up machine, and the same answer.
func TestLinuxGPUs(t *testing.T) {
	t.Parallel()
	root, later := t.TempDir(), t.TempDir()
	writeGPUs(t, root, gpuData(t, "gpus"))
	writeGPUs(t, later, gpuData(t, "gpus-later"))
	smi := map[string]string{"nvidia-smi": "cat <<'EOF'\n" + gpuData(t, "nvidia-smi") + "EOF\n"}
	var got gpuReport
	runAgentFunc(t, smi, &got, `linux_gpus "$1" 100000; cp -R "$2/." "$1/"; linux_gpus "$1" 105000; printf '%s' "$gpus"`, root, later)
	if want := gpuData(t, "gpus-want"); got.lines() != want {
		t.Errorf("GPUs =\n%swant\n%s", got.lines(), want)
	}
	runAgentFunc(t, smi, &got, `linux_gpus "$1" 100000; printf '%s' "$gpus"`, t.TempDir())
	if got == nil || len(got) != 0 {
		t.Errorf("GPUs of a machine without one = %+v, want an empty list", got)
	}
}

// An AMD GPU that shares the machine's memory has that too, and its revision
// tells its model, as on the hub.
func TestLinuxGPUs_amd(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeGPUs(t, root, gpuData(t, "gpus-amd"))
	var got gpuReport
	runAgentFunc(t, nil, &got, `linux_gpus "$1" 100000; rm "$1"/sys/bus/pci/devices/0000:0[1-3]:00.0/gpu_metrics; linux_gpus "$1" 115000; printf '%s' "$gpus"`, root)
	if want := gpuData(t, "gpus-amd-want"); got.lines() != want {
		t.Errorf("GPUs =\n%swant\n%s", got.lines(), want)
	}
}

// A file that takes long to fail is left alone, longer every time, until it can
// be read again.
func TestLinuxGPUs_slowFiles(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeGPUs(t, root, gpuCard("amdgpu", "on", "active", ""))
	// Reading a pipe takes until something opened it to write, and closed it.
	const pipe = `f=$1/sys/bus/pci/devices/0000:03:00.0/gpu_busy_percent; mkfifo "$f"
{ sleep 2.2; : > "$f"; } > /dev/null &
linux_gpus "$1" 100000; wait; rm "$f"; echo 70 > "$f"; `
	for after, want := range map[string]string{"0": "AMD GPU: \n", "30": "AMD GPU: usage 70\n"} {
		var got gpuReport
		runAgentFunc(t, nil, &got, pipe+`SECONDS=$((SECONDS + $2)); linux_gpus "$1" 115000; rm "$f"; printf '%s' "$gpus"`, root, after)
		if got.lines() != want {
			t.Errorf("GPUs %s seconds after a slow read = %q, want %q", after, got.lines(), want)
		}
	}
	var waits []int
	runAgentFunc(t, nil, &waits, `for how in "" "" "" "" "" "" works "" quick; do
  REPLY="" at=$((SECONDS - 2)); case "$how" in works) REPLY=1 ;; quick) at=$SECONDS ;; esac
  slow_done /sys/a "$at"; out="${out:-}${out:+,}${SLOW_WAIT[0]}"
done; echo "[$out]"`)
	if want := []int{30, 60, 120, 240, 480, 600, 0, 30, 30}; !slices.Equal(waits, want) {
		t.Errorf("waits = %v, want %v", waits, want)
	}
}

// Intel's cards count energy, which says their power from the second heartbeat
// on, and starts over at times.
func TestLinuxGPUs_energy(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeGPUs(t, root, gpuCard("xe", "on", "active", "hwmon/hwmon2/energy1_input 1000000\n"))
	var got []gpuReport
	runAgentFunc(t, nil, &got, `now=100000 out=""; for e in 1000000 6000000 1000000 3000000; do
  echo "$e" > "$1/sys/bus/pci/devices/0000:03:00.0/hwmon/hwmon2/energy1_input"; linux_gpus "$1" "$now"; out="$out${out:+,}$gpus" now=$((now + 5000))
done; echo "[$out]"`, root)
	var lines strings.Builder
	for _, g := range got {
		lines.WriteString(g.lines())
	}
	if want := "Intel GPU: \nIntel GPU: 1 W\nIntel GPU: \nIntel GPU: 0.4 W\n"; lines.String() != want {
		t.Errorf("GPUs = %q, want %q", lines.String(), want)
	}
}

// gpuCard is the files of a GPU at 0000:03:00.0, as the hub's test has them.
func gpuCard(driver, control, status, more string) string {
	const dir = "sys/bus/pci/devices/0000:03:00.0/"
	var out strings.Builder
	out.WriteString(dir + `uevent DRIVER=` + driver + `\nPCI_CLASS=30000\nPCI_ID=10DE:2504` + "\n" + dir + "power/control " + control + "\n" + dir + "power/runtime_status " + status + "\n")
	for line := range strings.Lines(more) {
		out.WriteString(dir + line)
	}
	return out.String()
}

func TestLinuxGPUs_rest(t *testing.T) {
	t.Parallel()
	const display = "drm/card0/card0-DP-1/status connected\ndrm/card0/card0-DP-1/dpms "
	for _, tt := range []struct {
		name, files string
		after       int
		want        string
	}{
		{"idle", gpuCard("amdgpu", "auto", "active", "gpu_busy_percent 0\n"), 59000, "AMD GPU: usage 0\n"},
		{"idle for a minute", gpuCard("amdgpu", "auto", "active", "gpu_busy_percent 0\n"), 60000, "AMD GPU: usage 70\n"},
		{"busy", gpuCard("amdgpu", "auto", "active", "gpu_busy_percent 50\n"), 15000, "AMD GPU: usage 70\n"},
		{"never sleeps", gpuCard("amdgpu", "on", "active", "gpu_busy_percent 0\n"), 15000, "AMD GPU: usage 70\n"},
		{"with a display", gpuCard("amdgpu", "auto", "active", "gpu_busy_percent 0\n"+display+"On\n"), 15000, "AMD GPU: usage 70\n"},
		{"with a display that's off", gpuCard("amdgpu", "auto", "active", "gpu_busy_percent 0\n"+display+"Off\n"), 15000, "AMD GPU: usage 0\n"},
		{"asleep", gpuCard("amdgpu", "auto", "suspended", "gpu_busy_percent 0\n"), 90000, "AMD GPU: usage 0, asleep\n"},
	} {
		root := t.TempDir()
		writeGPUs(t, root, tt.files)
		var got gpuReport
		runAgentFunc(t, nil, &got, `linux_gpus "$1" 100000; echo 70 > "$1/sys/bus/pci/devices/0000:03:00.0/gpu_busy_percent"; linux_gpus "$1" $((100000 + $2)); printf '%s' "$gpus"`,
			root, strconv.Itoa(tt.after))
		if got.lines() != tt.want {
			t.Errorf("%s: GPUs = %q, want %q", tt.name, got.lines(), tt.want)
		}
	}

	// The next GPU keeps its name.
	for control, want := range map[string]string{"auto": "amdgpu 2: 51°C\n", "on": "amdgpu 2: 51°C\namdgpu: 50°C\n"} {
		root := t.TempDir()
		writeGPUs(t, root, `class/hwmon/hwmon2/device/uevent DRIVER=amdgpu\nPCI_CLASS=30000`+
			"\nclass/hwmon/hwmon3/name amdgpu\nclass/hwmon/hwmon3/temp1_input 51000\nclass/hwmon/hwmon2/name amdgpu\nclass/hwmon/hwmon2/temp1_input 50000\nclass/hwmon/hwmon2/device/power/control "+control+"\n")
		var got sensorReport
		runAgentFunc(t, nil, &got, printSensors, root)
		if got.lines() != want {
			t.Errorf("power control %s: sensors = %q, want %q", control, got.lines(), want)
		}
	}
}

func TestLinuxGPUs_nvidiaSMI(t *testing.T) {
	t.Parallel()
	const known = "NVIDIA GeForce RTX 3060: usage 0, memory 104857600/12884901888, 20.5 W, 40°C\n"
	for _, tt := range []struct {
		name, files, call string
		want              string
		runs              int
	}{
		{"on a server", gpuCard("nvidia", "on", "active", ""), `linux_gpus "$1" 100000; linux_gpus "$1" 115000`, known, 2},
		{"can sleep", gpuCard("nvidia", "auto", "active", ""), `linux_gpus "$1" 100000; linux_gpus "$1" 115000; linux_gpus "$1" 130000`, known, 1},
		{"asleep", gpuCard("nvidia", "auto", "suspended", ""), `linux_gpus "$1" 100000; linux_gpus "$1" 190000`, "NVIDIA GPU: usage 0, asleep\n", 0},
		{"falls asleep", gpuCard("nvidia", "auto", "active", ""),
			`linux_gpus "$1" 100000; echo suspended > "$1/sys/bus/pci/devices/0000:03:00.0/power/runtime_status"; linux_gpus "$1" 190000`, "NVIDIA GeForce RTX 3060: usage 0, asleep\n", 1},
		{"another driver", gpuCard("nouveau", "on", "active", ""), `linux_gpus "$1" 100000`, "NVIDIA GPU: \n", 0},
		{"WSL", "dev/dxg \n", `linux_gpus "$1" 100000`, known, 1},
	} {
		root := t.TempDir()
		writeGPUs(t, root, tt.files)
		runs := filepath.Join(t.TempDir(), "runs")
		smi := map[string]string{"nvidia-smi": "echo run >> '" + runs + "'\necho '00000000:03:00.0, NVIDIA GeForce RTX 3060, 0, 100, 12288, 20.5, 40'\n"}
		var got gpuReport
		runAgentFunc(t, smi, &got, tt.call+`; printf '%s' "$gpus"`, root)
		b, _ := os.ReadFile(runs) //nolint:gosec // G304: a file of the test's.
		if n := strings.Count(string(b), "run"); got.lines() != tt.want || n != tt.runs {
			t.Errorf("%s: GPUs = %q after %d runs of nvidia-smi, want %q after %d", tt.name, got.lines(), n, tt.want, tt.runs)
		}
	}
}

// nvidia-smi asks every GPU, so one that's idle and can go to sleep has the
// others wait too, with the numbers they had.
func TestLinuxGPUs_nvidiaSMITwoGPUs(t *testing.T) {
	t.Parallel()
	const (
		idle = "NVIDIA GeForce RTX 3060: usage 0, memory 104857600/12884901888, 20.5 W, 40°C\n"
		busy = "NVIDIA GeForce RTX 4090: usage 80, memory 209715200/25769803776, 300 W, 60°C\n"
		dir  = `"$1/sys/bus/pci/devices/0000:03:00.0/power/runtime_status"`
	)
	for _, tt := range []struct {
		name, call, want string
		runs             int
	}{
		{"within a minute", `linux_gpus "$1" 100000; linux_gpus "$1" 115000; linux_gpus "$1" 159000`, idle + busy, 1},
		{"after a minute", `linux_gpus "$1" 100000; linux_gpus "$1" 115000; linux_gpus "$1" 160000`, idle + busy, 2},
		{"the idle one sleeps and wakes", `linux_gpus "$1" 100000; echo suspended > ` + dir + `; linux_gpus "$1" 115000; echo active > ` + dir + `; linux_gpus "$1" 130000`, idle + busy, 2},
	} {
		root := t.TempDir()
		writeGPUs(t, root, gpuCard("nvidia", "auto", "active", "")+strings.ReplaceAll(gpuCard("nvidia", "auto", "active", ""), "0000:03:", "0000:04:"))
		runs := filepath.Join(t.TempDir(), "runs")
		smi := map[string]string{"nvidia-smi": "echo run >> '" + runs + "'\necho '00000000:03:00.0, NVIDIA GeForce RTX 3060, 0, 100, 12288, 20.5, 40'\n" +
			"echo '00000000:04:00.0, NVIDIA GeForce RTX 4090, 80, 200, 24576, 300, 60'\n"}
		var got gpuReport
		runAgentFunc(t, smi, &got, tt.call+`; printf '%s' "$gpus"`, root)
		b, _ := os.ReadFile(runs) //nolint:gosec // G304: a file of the test's.
		if n := strings.Count(string(b), "run"); got.lines() != tt.want || n != tt.runs {
			t.Errorf("%s: GPUs =\n%safter %d runs of nvidia-smi, want\n%safter %d", tt.name, got.lines(), n, tt.want, tt.runs)
		}
	}
}

// A hung nvidia-smi holds up one heartbeat, and isn't run again while it's there.
func TestLinuxGPUs_nvidiaSMIHangs(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeGPUs(t, root, gpuCard("nvidia", "on", "active", ""))
	runs := filepath.Join(t.TempDir(), "runs")
	smi := map[string]string{"nvidia-smi": "trap '' TERM\necho run >> '" + runs + "'\nn=0; while [ $n -lt 60 ]; do sleep 0.1; n=$((n + 1)); done\n"}
	var got gpuReport
	start := time.Now()
	runAgentFunc(t, smi, &got, `NVIDIA_WAIT=1; linux_gpus "$1" 100000; linux_gpus "$1" 115000; linux_gpus "$1" 130000; printf '%s' "$gpus"`, root)
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("3 heartbeats took %v, want little over a second", d)
	}
	b, err := os.ReadFile(runs) //nolint:gosec // G304: a file of the test's.
	if err != nil || strings.Count(string(b), "run") != 1 || got.lines() != "NVIDIA GPU: \n" {
		t.Errorf("GPUs = %q after %q, %v, want one with no numbers after one run", got.lines(), b, err)
	}
}

func TestLinuxGPUs_intelIdle(t *testing.T) {
	t.Parallel()
	for driver, file := range map[string]string{"i915": "drm/card0/gt/gt0/rc6_residency_ms", "xe": "tile0/gt0/gtidle/idle_residency_ms"} {
		for idle, want := range map[string]string{"15990": "Intel GPU: usage 0\n", "9000": "Intel GPU: \n"} {
			root := t.TempDir()
			writeGPUs(t, root, gpuCard(driver, "on", "active", file+" 1000\n"))
			var got gpuReport
			runAgentFunc(t, nil, &got, `linux_gpus "$1" 100000; echo "$3" > "$1/sys/bus/pci/devices/0000:03:00.0/$2"; linux_gpus "$1" 115000; printf '%s' "$gpus"`, root, file, idle)
			if got.lines() != want {
				t.Errorf("%s idle for %s ms: GPUs = %q, want %q", driver, idle, got.lines(), want)
			}
		}
	}
}
