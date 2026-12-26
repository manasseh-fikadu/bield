// SPDX-License-Identifier: MIT

package agent_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/agent"
	"github.com/manasseh-fikadu/bield/internal/usage"
)

// The fields of a heartbeat, which agent.sh and agent.ps1 both send.
var (
	heartbeatFields = []string{"agentVersion", "arch", "hostname", "kernel", "metrics", "model", "os", "osVersion", "usage", "v"}
	metricFields    = []string{
		"battery", "cores", "cpu", "diskTotal", "diskUsed", "disks", "drives", "fans", "gpus", "load", "mdstat", "memTotal", "memUsed", "netRxTotal", "netTxTotal",
		"procs", "sensors", "smart", "swapTotal", "swapUsed", "temp", "uptime", "zfs",
	}
)

// checkHeartbeat fails the test unless out is a heartbeat with exactly the
// fields above, each of the type Bield reads, and returns it.
func checkHeartbeat(t *testing.T, out []byte) map[string]any {
	t.Helper()
	var beat map[string]any
	if err := json.Unmarshal(out, &beat); err != nil {
		t.Fatalf("the heartbeat isn't valid JSON: %v\n%.300s", err, out)
	}
	checkKeys(t, "heartbeat", beat, heartbeatFields)
	if beat["v"] != 1.0 {
		t.Errorf("v = %v, want 1", beat["v"])
	}
	if beat["agentVersion"] != agent.Version {
		t.Errorf("agentVersion = %v, want %s", beat["agentVersion"], agent.Version)
	}
	for _, k := range []string{"hostname", "os", "osVersion", "kernel", "model", "arch"} {
		if _, ok := beat[k].(string); !ok {
			t.Errorf("%s = %#v, want a string", k, beat[k])
		}
	}
	m, ok := beat["metrics"].(map[string]any)
	if !ok {
		t.Fatalf("metrics = %#v, want an object", beat["metrics"])
	}
	checkKeys(t, "metrics", m, metricFields)
	for _, k := range metricFields {
		switch v := m[k]; k {
		case "load":
			if l, ok := v.([]any); !ok || len(l) != 3 || slices.ContainsFunc(l, notNumber) {
				t.Errorf("load = %#v, want three numbers or nulls", v)
			}
		case "disks":
			disks, ok := v.([]any)
			if !ok {
				t.Errorf("disks = %#v, want a list", v)
			}
			for _, d := range disks {
				d, _ := d.(map[string]any)
				checkKeys(t, "disk", d, []string{"mount", "total", "used"})
				if mount, _ := d["mount"].(string); mount == "" || d["used"] == nil || notNumber(d["used"]) || d["total"] == nil || notNumber(d["total"]) {
					t.Errorf("disk = %v, want a mount point and two numbers", d)
				}
			}
		case "drives":
			drives, ok := v.([]any)
			if !ok {
				t.Errorf("drives = %#v, want a list", v)
			}
			for _, d := range drives {
				d, _ := d.(map[string]any)
				checkKeys(t, "drive", d, []string{"name", "read", "write"})
				if name, _ := d["name"].(string); name == "" || d["read"] == nil || notNumber(d["read"]) || d["write"] == nil || notNumber(d["write"]) {
					t.Errorf("drive = %v, want a name and two numbers", d)
				}
			}
		case "sensors", "fans":
			list, ok := v.([]any)
			if !ok {
				t.Errorf("%s = %#v, want a list", k, v)
			}
			value := map[string]string{"sensors": "temp", "fans": "rpm"}[k]
			for _, o := range list {
				o, _ := o.(map[string]any)
				checkKeys(t, k, o, slices.Sorted(slices.Values([]string{"name", value})))
				if name, _ := o["name"].(string); name == "" || o[value] == nil || notNumber(o[value]) {
					t.Errorf("%s = %v, want a name and a number", k, o)
				}
			}
		case "gpus":
			list, ok := v.([]any)
			if !ok {
				t.Errorf("gpus = %#v, want a list", v)
			}
			for _, g := range list {
				g, _ := g.(map[string]any)
				checkKeys(t, "gpu", g, []string{"asleep", "memTotal", "memUsed", "name", "power", "temp", "usage"})
				if name, _ := g["name"].(string); name == "" || notNumber(g["usage"]) || notNumber(g["memUsed"]) || notNumber(g["power"]) {
					t.Errorf("gpu = %v, want a name and numbers", g)
				}
			}
		case "mdstat", "zfs":
			if list, ok := v.([]any); !ok || len(list) != 0 {
				t.Errorf("%s = %#v, want an empty list", k, v)
			}
		case "smart":
			if v != nil {
				t.Errorf("smart = %#v, want null", v)
			}
		case "battery":
			b, ok := v.(map[string]any)
			if v == nil || !ok {
				if v != nil {
					t.Errorf("battery = %#v, want an object or null", v)
				}
				continue
			}
			checkKeys(t, "battery", b, []string{"charging", "onAc", "pct"})
			_, c := b["charging"].(bool)
			_, a := b["onAc"].(bool)
			if notNumber(b["pct"]) || b["pct"] == nil || !c || !a {
				t.Errorf("battery = %v, want a number and two booleans", b)
			}
		default:
			if notNumber(v) {
				t.Errorf("%s = %#v, want a number or null", k, v)
			}
		}
	}
	if u := beat["usage"]; u != nil {
		raw, err := json.Marshal(u)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := usage.ParseAgent(raw, time.Now(), 4); !ok {
			t.Errorf("Bield can't read the usage: %s", raw)
		}
	}
	return beat
}

func checkKeys(t *testing.T, what string, obj map[string]any, want []string) {
	t.Helper()
	if got := slices.Sorted(maps.Keys(obj)); !slices.Equal(got, want) {
		t.Errorf("%s has the fields %v, want %v", what, got, want)
	}
}

func notNumber(v any) bool {
	_, ok := v.(float64)
	return v != nil && !ok
}

// The fields checkHeartbeat wants are the ones agent.sh sends.
func TestHeartbeat_shell(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("agent.sh runs on Linux and macOS")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	cmd := exec.CommandContext(t.Context(), bash, "agent.sh", "--print") //nolint:gosec // G204: bash is the one on PATH.
	cmd.Env = append(os.Environ(), "BIELD_AGENT_CONF=/nonexistent", "SERVER_URL=https://bield.example.ts.net", "SECRET=not-a-real-secret")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("agent.sh --print: %v\n%s", err, out)
	}
	checkHeartbeat(t, out)
}

func TestPowerShellVersion(t *testing.T) {
	t.Parallel()
	script, err := os.ReadFile("agent.ps1")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^\$AgentVersion = '([^']+)'\r?$`).FindSubmatch(script)
	if m == nil || string(m[1]) != agent.Version {
		t.Errorf("agent.ps1 has $AgentVersion %q, want %s as in agent.sh", m, agent.Version)
	}
	for i, b := range script {
		if b > 0x7e || (b < 0x20 && b != '\n' && b != '\r') {
			t.Fatalf("agent.ps1 has byte %#x at %d; keep it to ASCII, which Windows PowerShell reads the same in every code page", b, i)
		}
	}
}

// powerShell finds Windows PowerShell on Windows, and PowerShell 7, pwsh,
// elsewhere, or skips the test.
func powerShell(t *testing.T) string {
	t.Helper()
	name := "pwsh"
	if runtime.GOOS == "windows" {
		name = "powershell.exe"
	}
	pwsh, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("PowerShell (%s) isn't installed", name)
	}
	return pwsh
}

// powerShellCmd is the command that runs agent.ps1 with args and env, on the
// made-up Windows machine in testdata/windows.ps1 if fake is set.
func powerShellCmd(ctx context.Context, pwsh string, fake bool, env []string, args ...string) *exec.Cmd {
	windows := runtime.GOOS == "windows"
	ps := []string{"-NoLogo", "-NoProfile", "-NonInteractive"}
	if windows {
		ps = append(ps, "-ExecutionPolicy", "Bypass")
	}
	if fake {
		ps = append(ps, "-Command", ". ./testdata/windows.ps1; & ./agent.ps1 "+strings.Join(args, " ")+"; exit $LASTEXITCODE")
	} else {
		ps = append(ps, append([]string{"-File", "agent.ps1"}, args...)...)
	}
	cmd := exec.CommandContext(ctx, pwsh, ps...)
	cmd.WaitDelay = 5 * time.Second
	// Windows PowerShell started from PowerShell 7 would get its PSModulePath, and fail to load its own modules.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(e string) bool { return strings.HasPrefix(strings.ToUpper(e), "PSMODULEPATH=") })
	cmd.Env = append(cmd.Env, "BIELD_AGENT_CONF=nonexistent", "SERVER_URL=", "SECRET=")
	if !windows {
		cmd.Env = append(cmd.Env, "PROCESSOR_ARCHITECTURE=AMD64")
	}
	cmd.Env = append(cmd.Env, env...)
	return cmd
}

// runPowerShell runs agent.ps1 as powerShellCmd does, and returns what it
// wrote and its exit code.
func runPowerShell(ctx context.Context, t *testing.T, pwsh string, fake bool, env []string, args ...string) (stdout []byte, stderr string, code int) {
	t.Helper()
	cmd := powerShellCmd(ctx, pwsh, fake, env, args...)
	var errOut strings.Builder
	cmd.Stderr = &errOut
	out, err := cmd.Output()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return out, errOut.String(), code
}

// TestPowerShellHeartbeat runs agent.ps1 -Print in Windows PowerShell on
// Windows. Elsewhere it runs it in PowerShell 7, pwsh, if this machine has
// it, on the made-up Windows machine in testdata/windows.ps1.
func TestPowerShellHeartbeat(t *testing.T) {
	t.Parallel()
	windows := runtime.GOOS == "windows"
	pwsh := powerShell(t)
	run := func(fake bool, args ...string) ([]byte, int) {
		t.Helper()
		out, stderr, code := runPowerShell(t.Context(), t, pwsh, fake, nil, args...)
		if code == 0 && stderr != "" {
			t.Errorf("agent.ps1 %s wrote to stderr: %s", strings.Join(args, " "), stderr)
		}
		return out, code
	}

	out, code := run(!windows, "-Print")
	if code != 0 {
		t.Fatalf("agent.ps1 -Print = %d: %s", code, out)
	}
	beat := checkHeartbeat(t, out)
	m, _ := beat["metrics"].(map[string]any)
	if beat["os"] != "windows" || beat["hostname"] == "" || beat["arch"] == "" {
		t.Errorf("os, hostname, arch = %q, %q, %q; want windows, the host name and the architecture", beat["os"], beat["hostname"], beat["arch"])
	}
	for _, k := range []string{"cpu", "cores", "memUsed", "memTotal", "diskUsed", "diskTotal", "uptime", "procs"} {
		if m[k] == nil {
			t.Errorf("%s is missing", k)
		}
	}
	raw, err := json.Marshal(beat["usage"])
	if err != nil {
		t.Fatal(err)
	}
	u, ok := usage.ParseAgent(raw, time.Now(), 4)
	if !ok || len(u.Groups) == 0 || len(u.Procs) == 0 {
		t.Fatalf("usage = %s, want the processes", raw)
	}

	if !windows {
		// What testdata/windows.ps1 makes up.
		const gib = 1 << 30
		want := map[string]float64{
			"cpu": 25, "cores": 4, "memUsed": 12 * gib, "memTotal": 16 * gib, "swapUsed": gib / 2, "swapTotal": 2 * gib,
			"diskUsed": 300 * gib, "diskTotal": 500 * gib, "temp": 47.9, "procs": 4,
		}
		for k, v := range want {
			if m[k] != v {
				t.Errorf("%s = %v, want %v", k, m[k], v)
			}
		}
		if b, err := json.Marshal(m["disks"]); err != nil || string(b) != `[{"mount":"D:","total":4398046511104,"used":1099511627776}]` {
			t.Errorf("disks = %s, want D:, with 1 of 4 TB used", b)
		}
		if b, err := json.Marshal(m["drives"]); err != nil || string(b) != `[{"name":"C: D:","read":3221225472,"write":5368709120},{"name":"Disk 2","read":7,"write":0}]` {
			t.Errorf("drives = %s, want the one with C: and D:, and the third", b)
		}
		if up, _ := m["uptime"].(float64); up < 3590 || up > 3700 {
			t.Errorf("uptime = %v, want about an hour", m["uptime"])
		}
		if b, err := json.Marshal(m["battery"]); err != nil || string(b) != `{"charging":false,"onAc":true,"pct":80}` {
			t.Errorf("battery = %s, want 80%%, on AC and not charging", b)
		}
		info := []any{beat["osVersion"], beat["kernel"], beat["model"], beat["arch"]}
		if want := []any{"Windows 11 Pro 24H2", "10.0.26100.2605", "Test PC", "x86_64"}; !slices.Equal(info, want) {
			t.Errorf("osVersion, kernel, model, arch = %q, want %q", info, want)
		}
		groups := map[string][2]float64{}
		for _, g := range u.Groups {
			groups[g.Key] = [2]float64{g.CPU, float64(g.Procs)}
		}
		wantGroups := map[string][2]float64{
			"other:chrome": {60, 2}, "service:Dnscache, NlaSvc": {2.5, 1}, "kernel:Kernel": {1, 1}, "other:newproc": {5, 1},
		}
		if len(groups) != len(wantGroups) {
			t.Errorf("groups = %v, want %v", groups, wantGroups)
		}
		for k, v := range wantGroups {
			if groups[k] != v {
				t.Errorf("group %s has CPU and processes %v, want %v", k, groups[k], v)
			}
		}
		for _, p := range u.Procs {
			if p.PID == 101 && (p.Name != "chrome" || p.User != "alice" || p.CPU != 10 || !strings.HasSuffix(p.Cmd, "--type=renderer")) {
				t.Errorf("process 101 = %+v, want chrome's renderer, alice's, at 10%%", p)
			}
			if p.PID == 300 && (p.Name != "newproc" || p.Cmd != "[newproc]" || p.CPU != 5) {
				t.Errorf("process 300 = %+v, want newproc from its counter, at 5%%", p)
			}
		}
		if u.Total == nil || u.Total.CPU != 68.5 || u.Total.Procs != 5 {
			t.Errorf("total = %+v, want 68.5%% over 5 processes", u.Total)
		}
	}

	if out, code := run(false, "--print"); code != 0 {
		t.Errorf("agent.ps1 --print = %d: %s", code, out)
	} else {
		checkHeartbeat(t, out)
	}
	if _, code := run(false, "-Bogus"); code != 2 {
		t.Errorf("agent.ps1 -Bogus = %d, want 2", code)
	}
	if _, code := run(false, "-Once"); code != 1 {
		t.Errorf("agent.ps1 -Once without SERVER_URL = %d, want 1", code)
	}
}

// TestPowerShellCutOffAnswer checks that agent.ps1 keeps sending heartbeats
// after an answer from the hub breaks off halfway, as agent.sh does.
func TestPowerShellCutOffAnswer(t *testing.T) {
	t.Parallel()
	pwsh := powerShell(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	var beats atomic.Int32
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			t.Error(err)
		}
		if beats.Add(1) >= 2 {
			// It's still going, which is all this test wants to know.
			cancel()
		}
		// Promise 100 bytes, send a few and hang up.
		conn, buf, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		if _, err := buf.WriteString("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 100\r\n\r\n{\"coding\""); err != nil {
			t.Error(err)
		}
		if err := buf.Flush(); err != nil {
			t.Error(err)
		}
	}))
	defer hub.Close()

	env := []string{"SERVER_URL=" + hub.URL, "SECRET=not-a-real-secret", "INTERVAL=1"}
	_, stderr, _ := runPowerShell(ctx, t, pwsh, runtime.GOOS != "windows", env)
	if n := beats.Load(); n < 2 {
		t.Fatalf("agent.ps1 sent %d heartbeats after a cut-off answer, want it to keep going: %s", n, stderr)
	}
	if !strings.Contains(stderr, "heartbeat failed: couldn't read the answer from "+hub.URL) {
		t.Errorf("stderr = %q, want it to say it couldn't read the answer", stderr)
	}
}
