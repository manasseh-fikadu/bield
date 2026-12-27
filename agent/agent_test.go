// SPDX-License-Identifier: MIT

package agent_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/manasseh-fikadu/bield/agent"
)

func TestInstall(t *testing.T) {
	t.Parallel()
	script := agent.Install("https://bield.example.ts.net", "CODE234")
	for _, want := range []string{
		"\nSERVER_URL='https://bield.example.ts.net'\n",
		"\nCODE='CODE234'\n",
		`AGENT_VERSION="` + agent.Version + `"`,
		"\nBIELD_AGENT_EOF\n",
		"\nNAME=\"bield-agent\"\n",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("Install() doesn't contain %q", want)
		}
	}
	if strings.Contains(script, "__") {
		t.Error("Install() left a placeholder in the script")
	}

	// A URL can't break out of its quotes.
	script = agent.Install("https://x/'; rm -rf ~; '", "CODE234")
	if want := `SERVER_URL='https://x/'\''; rm -rf ~; '\'''`; !strings.Contains(script, want) {
		t.Errorf("Install() with a quote in the URL doesn't contain %s", want)
	}
	checkSyntax(t, script)
}

func TestRollback(t *testing.T) {
	t.Parallel()
	if script := agent.Rollback(); strings.Contains(script, "__") || !strings.Contains(script, "agent.previous.sh") {
		t.Errorf("Rollback() = %s, want the layout in it and no placeholder", script)
	}
}

func TestUninstall(t *testing.T) {
	t.Parallel()
	script := agent.Uninstall()
	for _, want := range []string{"\nNAME=\"bield-agent\"\n", "/api/agent/enrollment"} {
		if !strings.Contains(script, want) {
			t.Errorf("Uninstall() doesn't contain %q", want)
		}
	}
	if strings.Contains(script, "__") {
		t.Error("Uninstall() left a placeholder in the script")
	}
	checkSyntax(t, script)
}

// checkSyntax fails the test if bash can't read script.
func checkSyntax(t *testing.T, script string) {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash to check the script's syntax")
	}
	cmd := exec.CommandContext(t.Context(), "bash", "-n")
	cmd.Stdin = strings.NewReader(script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("bash -n = %v: %s", err, out)
	}
}

func TestOlder(t *testing.T) {
	t.Parallel()
	if agent.Version == "" {
		t.Fatal("Version is empty")
	}
	for _, tt := range []struct {
		version string
		want    bool
	}{
		{agent.Version, false},
		{"0.9.9", true},
		{"1.2.0", true},
		{"1.10.0", false},
		{"99.0.0", false},
		{"", true},
		{"1.2", true},
		{"one.two.three", true},
		{"1.2.-1", true},
	} {
		if got := agent.Older(tt.version); got != tt.want {
			t.Errorf("Older(%q) = %v, want %v (the hub serves %s)", tt.version, got, tt.want, agent.Version)
		}
	}
}

// A hostname with a control character in it must not turn the heartbeat into
// invalid JSON, which the hub would refuse every time.
func TestHeartbeat_hostnameWithControlCharacters(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("the script reads the hostname from hostname(1) on Linux only")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	bin := t.TempDir()
	fake := "#!/bin/sh\nprintf 'web\\001-\\033[31m1\\177\\037\\n'\n"
	if err := os.WriteFile(filepath.Join(bin, "hostname"), []byte(fake), 0o700); err != nil { //nolint:gosec // G306: it has to run.
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), bash, "agent.sh", "--print") //nolint:gosec // G204: bash is the one on PATH.
	cmd.Env = append(os.Environ(),
		"PATH="+bin+":"+os.Getenv("PATH"), "BIELD_AGENT_CONF=/nonexistent",
		"SERVER_URL=https://bield.example.ts.net", "SECRET=not-a-real-secret")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("agent.sh --print: %v\n%s", err, out)
	}
	var beat struct {
		Hostname string `json:"hostname"`
	}
	if err := json.Unmarshal(out, &beat); err != nil {
		t.Fatalf("the heartbeat isn't valid JSON: %v\n%.200s", err, out)
	}
	if want := "web - [31m1  "; beat.Hostname != want {
		t.Errorf("hostname = %q, want %q, with the control characters turned into spaces", beat.Hostname, want)
	}
}

// On Linux, the ZFS cache that ZFS gives back isn't used memory. The machine has 8 GiB, of which
// 2 GiB are available, and 2 GiB of swap, half of it used.
func TestLinuxMemory(t *testing.T) {
	t.Parallel()
	requireShell(t)
	raw, err := os.ReadFile("agent.sh")
	if err != nil {
		t.Fatal(err)
	}
	start, _, ok := strings.Cut(string(raw), "\nwhile true; do\n  delay=")
	if !ok {
		t.Fatal("agent.sh has no loop that sends heartbeats")
	}
	const gib = 1 << 30
	const meminfo = "MemTotal:        8388608 kB\nMemFree:          100000 kB\nMemAvailable:    2097152 kB\n" +
		"SwapTotal:       2097152 kB\nSwapFree:        1048576 kB\n"
	arcstats := func(size, cMin int) string {
		return "13 1 0x01 147 39984 3537295718 1290843902384\n" +
			"name                            type data\n" +
			"hits                            4    6489164\n" +
			fmt.Sprintf("c                               4    %d\n", size) +
			fmt.Sprintf("c_min                           4    %d\n", cMin) +
			"c_max                           4    16777216000\n" +
			fmt.Sprintf("size                            4    %d\n", size) +
			"compressed_size                 4    1999999999\n"
	}
	for _, tt := range []struct {
		name     string
		files    map[string]string
		wantUsed int
	}{
		{name: "no ZFS", wantUsed: 6 * gib},
		{
			name:     "4 GiB of cache, 1 GiB of it the minimum",
			files:    map[string]string{"spl/kstat/zfs/arcstats": arcstats(4*gib, gib)},
			wantUsed: 3 * gib,
		},
		{
			name:     "the cache at its minimum",
			files:    map[string]string{"spl/kstat/zfs/arcstats": arcstats(gib, gib)},
			wantUsed: 6 * gib,
		},
		{
			name:     "more cache than is used",
			files:    map[string]string{"spl/kstat/zfs/arcstats": arcstats(7*gib, 0)},
			wantUsed: 0,
		},
		{
			name: "a container whose meminfo lxcfs makes up",
			files: map[string]string{
				"spl/kstat/zfs/arcstats": arcstats(4*gib, gib),
				"self/mounts": "/dev/loop0 / ext4 rw,relatime 0 0\n" +
					"lxcfs /proc/meminfo fuse.lxcfs rw,nosuid,nodev,relatime,user_id=0,group_id=0,allow_other 0 0\n",
			},
			wantUsed: 6 * gib,
		},
		{
			name: "a container that shows the machine's meminfo",
			files: map[string]string{
				"spl/kstat/zfs/arcstats": arcstats(4*gib, gib),
				"self/mounts":            "overlay / overlay rw,relatime 0 0\nproc /proc proc rw,nosuid,nodev,noexec,relatime 0 0\n",
			},
			wantUsed: 3 * gib,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			proc := filepath.Join(dir, "proc")
			writeFile(t, filepath.Join(proc, "meminfo"), meminfo)
			for name, text := range tt.files {
				writeFile(t, filepath.Join(proc, name), text)
			}
			file := filepath.Join(dir, "agent.sh")
			writeFile(t, file, start+"\nlinux_memory \"$PROC\"\n")
			cmd := exec.CommandContext(t.Context(), "bash", file) //nolint:gosec // G204: a copy of agent.sh.
			cmd.Env = agentEnv(dir, filepath.Join(dir, "state"), "SERVER_URL=http://127.0.0.1:1", "PROC="+proc)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("linux_memory: %v\n%s", err, out)
			}
			if want := fmt.Sprintf("%d %d %d %d", 8*gib, tt.wantUsed, 2*gib, gib); string(out) != want {
				t.Errorf("linux_memory = %q, want %q (total, used, swap total, swap used)", out, want)
			}
		})
	}
}

// bash 5 keeps a finished background job in its table until something waits for it, and gets slower
// with each. The agent only ever leaves the last round of each kind there.
func TestAgent_forgetsFinishedRounds(t *testing.T) {
	t.Parallel()
	requireShell(t)
	raw, err := os.ReadFile("agent.sh")
	if err != nil {
		t.Fatal(err)
	}
	start, _, ok := strings.Cut(string(raw), "\nwhile true; do\n  delay=")
	if !ok {
		t.Fatal("agent.sh has no loop that sends heartbeats")
	}
	script := start + `
nice() { :; } # Stands in for the round.
CODING=1 INFERENCE=1 last=""
for start in start_{sessions,threads,inference}{,,,,}; do # Five of each.
  NEXT_SCAN=0 NEXT_THR=0 NEXT_INF=0
  "$start"
  [ "$!" != "$last" ] || echo "$start started no round"
  last=$!
  while kill -0 "$last" 2>/dev/null; do sleep 0.05; done # It ended.
done
jobs > "$HOME/jobs"
left=$(wc -l < "$HOME/jobs")
[ "$left" -le 3 ] || echo "$left of 15 rounds are still in the table, want at most the last of each kind"
`
	dir := t.TempDir()
	file := filepath.Join(dir, "agent.sh")
	if err := os.WriteFile(file, []byte(script), 0o600); err != nil { //nolint:gosec // G703: in a temp dir.
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "bash", file) //nolint:gosec // G204: a copy of agent.sh.
	cmd.Env = agentEnv(dir, filepath.Join(dir, "state"), "SERVER_URL=http://127.0.0.1:1")
	if out, err := cmd.CombinedOutput(); err != nil || len(out) > 0 {
		t.Errorf("err = %v, output:\n%s", err, out)
	}
}
