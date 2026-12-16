// SPDX-License-Identifier: MIT

//go:build !windows

package agent_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"
)

// threadsReport is the body of POST /api/agent/threads, as threads.Report in internal/threads.
type threadsReport struct {
	V       int `json:"v"`
	Threads []struct {
		ID             string          `json:"id"`
		Tool           string          `json:"tool"`
		State          string          `json:"state"`
		Title          string          `json:"title"`
		Project        string          `json:"project"`
		StartedAt      int64           `json:"startedAt"`
		LastActivityAt int64           `json:"lastActivityAt"`
		PID            int64           `json:"pid"`
		PIDStart       json.RawMessage `json:"pidStart"`
		Tmux           string          `json:"tmux"`
	} `json:"threads"`
	LeftOut int `json:"leftOut"`
}

const threadsData = "testdata/threads"

// A threadsMachine is spec 1's fixtures laid out as one machine: the four tools' files in one
// home, a /proc made from ps.txt and cwd.txt, and ps and tmux commands on PATH that print
// ps.txt and tmux-panes.txt.
type threadsMachine struct {
	home, proc, bin string
	ps, panes       string // what the fake ps and tmux print
	ticks           map[string]string
}

func newThreadsMachine(t *testing.T) *threadsMachine {
	t.Helper()
	requireShell(t)
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("no python3 to make the OpenCode database with")
	}
	root := t.TempDir()
	m := &threadsMachine{
		home: filepath.Join(root, "home"), proc: filepath.Join(root, "proc"), bin: filepath.Join(root, "bin"),
		ps: filepath.Join(root, "ps.txt"), panes: filepath.Join(root, "tmux-panes.txt"), ticks: map[string]string{},
	}
	for _, tool := range []string{"claude", "codex", "opencode", "pi"} {
		copyTree(t, filepath.Join(threadsData, tool, "home"), m.home)
	}
	oc := filepath.Join(m.home, ".local", "share", "opencode")
	script := `import sqlite3, sys
c = sqlite3.connect(sys.argv[1]); c.executescript(open(sys.argv[2]).read()); c.commit()`
	if out, err := exec.CommandContext(t.Context(), "python3", "-I", "-c", script, filepath.Join(oc, "opencode.db"), filepath.Join(oc, "opencode.sql")).CombinedOutput(); err != nil { //nolint:gosec // G204: python3 is the one on PATH.
		t.Skipf("python3 can't make the database: %v\n%s", err, out)
	}
	if err := os.Remove(filepath.Join(oc, "opencode.sql")); err != nil {
		t.Fatal(err)
	}
	// Each file was last written at the last time in it, as the tools would have left it.
	var files []string
	err := filepath.WalkDir(m.home, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if err := os.Chtimes(f, lastTime(t, f), lastTime(t, f)); err != nil {
			t.Fatal(err)
		}
	}
	copyFile(t, filepath.Join(threadsData, "ps.txt"), m.ps)
	copyFile(t, filepath.Join(threadsData, "tmux-panes.txt"), m.panes)
	m.makeProc(t)
	writeExec(t, filepath.Join(m.bin, "ps"), "#!/bin/sh\ncat '"+m.ps+"'\n")
	writeExec(t, filepath.Join(m.bin, "tmux"), "#!/bin/sh\n[ \"$1\" = list-panes ] || exit 1\n[ -s '"+m.panes+"' ] || exit 1\ncat '"+m.panes+"'\n")
	return m
}

// makeProc writes <pid>/stat and <pid>/cwd for every process of ps.txt, and locks as
// codex/proc-locks.txt has it, with the inodes of the copied lock files. A Claude Code process
// starts when its sessions file says; the others at 600000000 plus their pid.
func (m *threadsMachine) makeProc(t *testing.T) {
	t.Helper()
	cwd := map[string]string{}
	for _, l := range lines(t, filepath.Join(threadsData, "cwd.txt")) {
		pid, dir, _ := strings.Cut(l, " ")
		cwd[pid] = dir
	}
	procStart := regexp.MustCompile(`"procStart":"([0-9]+)"`)
	for _, l := range lines(t, filepath.Join(threadsData, "ps.txt")) {
		f := strings.Fields(l)
		pid, ppid := f[0], f[1]
		ticks := strconv.Itoa(600000000 + atoi(t, pid))
		if b, err := os.ReadFile(filepath.Join(m.home, ".claude", "sessions", pid+".json")); err == nil { //nolint:gosec // G304: a file the test made.
			ticks = procStart.FindStringSubmatch(string(b))[1]
		}
		m.ticks[pid] = ticks
		// The name in brackets can hold spaces and brackets, so the agent splits after the last one.
		stat := fmt.Sprintf("%s (%s) S %s%s %s 0 0\n", pid, "a (b) c", ppid, strings.Repeat(" 0", 17), ticks)
		writeFile(t, filepath.Join(m.proc, pid, "stat"), stat)
		if cwd[pid] == "" {
			continue
		}
		if err := os.Symlink(cwd[pid], filepath.Join(m.proc, pid, "cwd")); err != nil {
			t.Fatal(err)
		}
	}
	ino := map[string]string{}
	for _, l := range lines(t, filepath.Join(threadsData, "codex", "lock-inodes.txt")) {
		n, path, _ := strings.Cut(l, " ")
		fi, err := os.Stat(filepath.Join(m.home, ".codex", "thread-writer-locks", filepath.Base(path)))
		if err != nil {
			t.Fatal(err)
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok {
			t.Fatalf("no inode for %s", fi.Name())
		}
		ino[n] = strconv.FormatUint(st.Ino, 10)
	}
	var locks strings.Builder
	for _, l := range lines(t, filepath.Join(threadsData, "codex", "proc-locks.txt")) {
		i := strings.LastIndex(l, ":")
		n, rest, _ := strings.Cut(l[i+1:], " ")
		locks.WriteString(l[:i+1] + ino[n] + " " + rest + "\n")
	}
	writeFile(t, filepath.Join(m.proc, "locks"), locks.String())
}

func (m *threadsMachine) env(extra ...string) []string {
	return agentEnv(m.home, filepath.Join(filepath.Dir(m.home), "state"), append([]string{
		"PATH=" + m.bin + string(os.PathListSeparator) + os.Getenv("PATH"), "THREADS_PROC=" + m.proc,
	}, extra...)...)
}

// print runs --threads-print, which must work and print nothing else, and parses the report.
func (m *threadsMachine) print(t *testing.T, extra ...string) (threadsReport, string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), threadsBash(t), "agent.sh", "--threads-print") //nolint:gosec // G204: a bash the test picked.
	cmd.Env = m.env(extra...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("agent.sh --threads-print: %v\n%s\n%s", err, out.String(), errb.String())
	}
	if errb.Len() > 0 {
		t.Errorf("agent.sh --threads-print wrote to stderr:\n%s", errb.String())
	}
	if strings.Count(out.String(), "\n") != 1 {
		t.Errorf("the report is not one line:\n%s", out.String())
	}
	var r threadsReport
	dec := json.NewDecoder(strings.NewReader(out.String()))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		t.Fatalf("the report is not JSON in the shape of spec 3: %v\n%s", err, out.String())
	}
	if r.V != 1 {
		t.Errorf("v = %d, want 1", r.V)
	}
	return r, out.String()
}

// threadsBash is the bash the tests run agent.sh with: BIELD_TEST_BASH if it is set, such as a
// build of bash 3.2, else /bin/bash if it is 3.2, as on macOS, else the one on PATH.
func threadsBash(t *testing.T) string {
	t.Helper()
	if b := os.Getenv("BIELD_TEST_BASH"); b != "" {
		return b
	}
	if out, err := exec.CommandContext(t.Context(), "/bin/bash", "-c", "echo $BASH_VERSION").Output(); err == nil && strings.HasPrefix(string(out), "3.2") {
		return "/bin/bash"
	}
	return "bash"
}

type threadRow struct {
	tool, id, state, title, project string
	pid                             int64
	tmux                            string
	started, last                   int64
}

// The threads of the fixtures, as the fixture map in testdata/threads/README.md has them.
var fixtureThreads = []threadRow{
	{"claude", "7c1a0000-0000-4000-8000-000000000001", "working", "Fix the checkout total", "shop", 4101, "work:1.1", 1797411601, 1797413401},
	{"claude", "7c1a0000-0000-4000-8000-000000000002", "waiting", "Pick a colour for the banner", "shop", 4102, "work:1.2", 1797411602, 1797413402}, //nolint:misspell // the fixture's title.
	// Waiting on a permission prompt, which looks the same as working.
	{"claude", "7c1a0000-0000-4000-8000-000000000003", "working", "Rename the config loader", "shop", 4103, "", 1797411603, 1797413403},
	{"claude", "7c1a0000-0000-4000-8000-000000000004", "idle", "Add a test for refunds", "shop", 4104, "", 1797411604, 1797413409},
	{"claude", "7c1a0000-0000-4000-8000-000000000005", "idle", "notes · 7c1a0000", "notes", 4105, "", 1797411605, 1797414006},
	{"codex", "019c1000-0000-7000-8000-000000000001", "working", "Make the search faster", "shop", 4210, "", 1797415260, 1797415263},
	{"codex", "019c1000-0000-7000-8000-000000000002", "waiting", "Which port for the dev proxy", "shop", 4210, "", 1797415320, 1797415323},
	{"codex", "019c1000-0000-7000-8000-000000000003", "working", "Clean the build folder", "shop", 4202, "work:2.2", 1797415380, 1797415383},
	{"codex", "019c1000-0000-7000-8000-000000000004", "idle", "Write the 0.4 release notes", "shop", 4210, "", 1797415440, 1797415446},
	{"codex", "019c1000-0000-7000-8000-000000000005", "idle", "notes · 019c1000", "notes", 4210, "", 1797415500, 1797415506},
	{"opencode", "ses_7f3a0000000000000000000001", "working", "Fix login redirect", "shop", 4301, "", 1797415260, 1797415263},
	{"opencode", "ses_7f3a0000000000000000000002", "waiting", "Pick the database driver", "shop", 4301, "", 1797415320, 1797415323},
	{"opencode", "ses_7f3a0000000000000000000003", "working", "Move the env loader", "shop", 4301, "", 1797415380, 1797415383},
	{"opencode", "ses_7f3a0000000000000000000004", "idle", "Add a dark theme", "shop", 4301, "", 1797415440, 1797415449},
	{"opencode", "ses_7f3a0000000000000000000005", "idle", "notes · ses_7f3a", "notes", 4303, "", 1797415500, 1797415509},
	// Waiting on a question, which Pi doesn't show.
	{"pi", "019c0000-0000-7000-8000-000000000002", "working", "Choose a cache size", "shop", 4402, "", 1797415320, 1797415325},
	{"pi", "019c0000-0000-7000-8000-000000000004", "idle", "notes · 019c0000", "notes", 4404, "", 1797415440, 1797415444},
}

// checkThreads compares a report with want, in its order: the most recent activity first, then by
// tool and ID.
func checkThreads(t *testing.T, m *threadsMachine, r threadsReport, want []threadRow) {
	t.Helper()
	got := make([]threadRow, len(r.Threads))
	for i, th := range r.Threads {
		got[i] = threadRow{th.Tool, th.ID, th.State, th.Title, th.Project, th.PID, th.Tmux, th.StartedAt, th.LastActivityAt}
		if string(th.PIDStart) != m.ticks[strconv.FormatInt(th.PID, 10)] {
			t.Errorf("%s %s: pidStart = %s, want %s", th.Tool, th.ID, th.PIDStart, m.ticks[strconv.FormatInt(th.PID, 10)])
		}
	}
	sorted := append([]threadRow(nil), want...)
	sortThreads(sorted)
	if fmt.Sprint(got) != fmt.Sprint(sorted) {
		t.Errorf("threads:\n%s\nwant:\n%s", rowsText(got), rowsText(sorted))
	}
}

func sortThreads(rows []threadRow) {
	for i := 1; i < len(rows); i++ {
		for j := i; j > 0 && threadBefore(rows[j], rows[j-1]); j-- {
			rows[j], rows[j-1] = rows[j-1], rows[j]
		}
	}
}

func threadBefore(a, b threadRow) bool {
	if a.last != b.last {
		return a.last > b.last
	}
	if a.tool != b.tool {
		return a.tool < b.tool
	}
	return a.id < b.id
}

func rowsText(rows []threadRow) string {
	var b strings.Builder
	for _, r := range rows {
		fmt.Fprintf(&b, "  %+v\n", r)
	}
	return b.String()
}

func TestThreads_fixtures(t *testing.T) {
	m := newThreadsMachine(t)
	r, _ := m.print(t)
	checkThreads(t, m, r, fixtureThreads)
	if r.LeftOut != 0 {
		t.Errorf("leftOut = %d, want 0", r.LeftOut)
	}
}

// Run with BIELD_TEST_BASH set to a bash 3.2, as macOS has, this checks that the reader keeps to
// what that bash knows.
func TestThreads_bash32(t *testing.T) {
	out, err := exec.CommandContext(t.Context(), threadsBash(t), "-c", "echo $BASH_VERSION").Output() //nolint:gosec // G204: a bash the test picked.
	if err != nil || !strings.HasPrefix(string(out), "3.2") {
		t.Skip("no bash 3.2: set BIELD_TEST_BASH to one")
	}
	m := newThreadsMachine(t)
	r, _ := m.print(t)
	checkThreads(t, m, r, fixtureThreads)
}

func TestThreads_goneProcess(t *testing.T) {
	m := newThreadsMachine(t)
	// 4101 has ended, and 4102's pid now belongs to a claude started later, so its sessions file
	// is stale. The OpenCode server has ended, so only the session a TUI names stays.
	var keep []string
	for _, l := range lines(t, m.ps) {
		if f := strings.Fields(l); f[0] != "4101" && f[0] != "4301" {
			keep = append(keep, l)
		}
	}
	writeFile(t, m.ps, strings.Join(keep, "\n")+"\n")
	stat := filepath.Join(m.proc, "4102", "stat")
	b, err := os.ReadFile(stat) //nolint:gosec // G304: a file the test made.
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, stat, strings.Replace(string(b), m.ticks["4102"], "510599999", 1))
	var want []threadRow
	for _, th := range fixtureThreads {
		if th.pid != 4101 && th.pid != 4102 && th.pid != 4301 {
			want = append(want, th)
		}
	}
	r, _ := m.print(t)
	checkThreads(t, m, r, want)
}

func TestThreads_noTmux(t *testing.T) {
	m := newThreadsMachine(t)
	writeFile(t, m.panes, "")
	r, _ := m.print(t)
	for _, th := range r.Threads {
		if th.Tmux != "" {
			t.Errorf("%s %s: tmux = %q with no tmux server", th.Tool, th.ID, th.Tmux)
		}
	}
	if len(r.Threads) != len(fixtureThreads) {
		t.Errorf("%d threads, want %d", len(r.Threads), len(fixtureThreads))
	}
}

// The fixtures mark every prompt, reply and tool output PROMPT-LEAK. Here the user also pasted
// something that looks like a key, in every place a tool keeps what was typed, and wrote prompts
// that look like the lines the reader looks for.
func TestThreads_noPromptText(t *testing.T) {
	m := newThreadsMachine(t)
	const pasted = "PROMPT-LEAK-sk-made-up-0000-not-a-key"
	claude := filepath.Join(m.home, ".claude", "projects", "-home-demo-shop", "7c1a0000-0000-4000-8000-000000000004.jsonl")
	appendKeep(t, claude,
		`{"parentUuid":"a2","isSidechain":false,"type":"user","message":{"role":"user","content":"`+pasted+` {\"type\":\"custom-title\",\"customTitle\":\"PROMPT-LEAK\"} \"type\":\"tool_use\",\"id\":\"x\",\"name\":\"AskUserQuestion\""},"uuid":"u9","timestamp":"2026-12-16T09:30:10.000Z"}`,
		`{"parentUuid":"u9","isSidechain":false,"message":{"role":"assistant","content":[{"type":"text","text":"`+pasted+`"}],"stop_reason":"end_turn"},"type":"assistant","uuid":"a9","timestamp":"2026-12-16T09:30:11.000Z"}`,
		`{"type":"last-prompt","lastPrompt":"`+pasted+`","sessionId":"7c1a0000-0000-4000-8000-000000000004"}`)
	appendKeep(t, filepath.Join(m.home, ".codex", "sessions", "2026", "12", "16", "rollout-2026-12-16T10-01-00-019c1000-0000-7000-8000-000000000001.jsonl"),
		`{"timestamp":"2026-12-16T10:01:03.000Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"`+pasted+` \"thread_name\":\"PROMPT-LEAK\""}]}}`)
	appendKeep(t, filepath.Join(m.home, ".pi", "agent", "sessions", "--home-demo-notes--", "2026-12-16T10-04-00-000Z_019c0000-0000-7000-8000-000000000004.jsonl"),
		`{"type":"message","id":"e4000005","parentId":"e4000004","timestamp":"2026-12-16T10:04:04.000Z","message":{"role":"user","content":"`+pasted+` {\"type\":\"session_info\",\"name\":\"PROMPT-LEAK\"}","timestamp":1797415444000}}`,
		`{"type":"message","id":"e4000006","parentId":"e4000005","timestamp":"2026-12-16T10:04:04.000Z","message":{"role":"assistant","content":[{"type":"text","text":"`+pasted+`"}],"stopReason":"stop","timestamp":1797415444000}}`)
	r, raw := m.print(t)
	if strings.Contains(raw, "PROMPT-LEAK") {
		t.Errorf("the report has prompt or reply text in it:\n%s", raw)
	}
	checkThreads(t, m, r, fixtureThreads)
}

// Claude Code adds line types often. Lines of a type the reader doesn't know, and lines that
// aren't JSON, are skipped, even when they hold what looks like an open question.
func TestThreads_unknownLines(t *testing.T) {
	m := newThreadsMachine(t)
	appendKeep(t, filepath.Join(m.home, ".claude", "projects", "-home-demo-shop", "7c1a0000-0000-4000-8000-000000000001.jsonl"),
		`{"type":"made-up-kind","request":{"messages":[{"role":"assistant","content":[{"type":"tool_use","id":"toolu_z","name":"AskUserQuestion","input":{}}]}]}}`,
		`not JSON at all`,
		`{"type":"made-up-kind-2"}`)
	r, _ := m.print(t)
	checkThreads(t, m, r, fixtureThreads)
}

// Titles, folder names and tmux targets are cut to 120 characters, counting a character of
// several bytes, or an escape, as one.
func TestThreads_cut(t *testing.T) {
	m := newThreadsMachine(t)
	long := strings.Repeat("é", 100) + `\"` + strings.Repeat("ü", 40)
	appendKeep(t, filepath.Join(m.home, ".claude", "projects", "-home-demo-shop", "7c1a0000-0000-4000-8000-000000000001.jsonl"),
		`{"type":"custom-title","customTitle":"`+long+`","sessionId":"7c1a0000-0000-4000-8000-000000000001"}`)
	folder := strings.Repeat("ö", 130)
	sessions := filepath.Join(m.home, ".claude", "sessions", "4105.json")
	b, err := os.ReadFile(sessions) //nolint:gosec // G304: a file the test made.
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, sessions, strings.Replace(string(b), "/home/demo/notes", "/home/demo/"+folder, 1))
	writeFile(t, m.panes, "4001 "+strings.Repeat("w", 130)+":1.1\n")
	r, _ := m.print(t)
	found := 0
	for _, th := range r.Threads {
		switch th.ID {
		case "7c1a0000-0000-4000-8000-000000000001":
			found++
			if want := strings.Repeat("é", 100) + `"` + strings.Repeat("ü", 19); th.Title != want {
				t.Errorf("title = %q (%d characters), want %q", th.Title, utf8.RuneCountInString(th.Title), want)
			}
			if want := strings.Repeat("w", 120); th.Tmux != want {
				t.Errorf("tmux = %q, want %q", th.Tmux, want)
			}
		case "7c1a0000-0000-4000-8000-000000000005":
			found++
			if want := strings.Repeat("ö", 120); th.Project != want {
				t.Errorf("project = %q, want %q", th.Project, want)
			}
			if want := strings.Repeat("ö", 120); th.Title != want {
				t.Errorf("fallback title = %q, want %q", th.Title, want)
			}
		}
	}
	if found != 2 {
		t.Errorf("found %d of the 2 threads:\n%+v", found, r.Threads)
	}
}

// A machine with more threads than a report holds sends the 100 most recently active, and says
// how many it left out.
func TestThreads_cap(t *testing.T) {
	m := newThreadsMachine(t)
	ps := lines(t, m.ps)
	for i := range 105 {
		pid := strconv.Itoa(5000 + i)
		id := fmt.Sprintf("7c1a0000-0000-4000-8000-%012d", 1000+i)
		writeFile(t, filepath.Join(m.home, ".claude", "sessions", pid+".json"), fmt.Sprintf(
			`{"pid":%s,"sessionId":%q,"cwd":"/home/demo/many","startedAt":1797400000000,"name":"Thread %d","updatedAt":%d000,"status":"idle"}`,
			pid, id, i, 1797500000+i))
		writeFile(t, filepath.Join(m.proc, pid, "stat"), pid+" (claude) S 3901"+strings.Repeat(" 0", 17)+" 700000000 0 0\n")
		m.ticks[pid] = "700000000"
		ps = append(ps, pid+"  3901 Wed Dec 16 09:00:01 2026 claude")
	}
	writeFile(t, m.ps, strings.Join(ps, "\n")+"\n")
	r, _ := m.print(t)
	if len(r.Threads) != 100 || r.LeftOut != len(fixtureThreads)+5 {
		t.Fatalf("%d threads and %d left out, want 100 and %d", len(r.Threads), r.LeftOut, len(fixtureThreads)+5)
	}
	for i, th := range r.Threads {
		if want := fmt.Sprintf("Thread %d", 104-i); th.Title != want || th.LastActivityAt != int64(1797500104-i) {
			t.Fatalf("thread %d is %q at %d, want %q", i, th.Title, th.LastActivityAt, want)
		}
	}
}

// A session whose files don't say what it is doing is working if they changed in the last 30
// seconds, else idle.
func TestThreads_recentFiles(t *testing.T) {
	for _, tc := range []struct {
		age  time.Duration
		want string
	}{{5 * time.Second, "working"}, {10 * time.Minute, "idle"}} {
		t.Run(tc.want, func(t *testing.T) {
			m := newThreadsMachine(t)
			sessions := filepath.Join(m.home, ".claude", "sessions", "4103.json")
			b, err := os.ReadFile(sessions) //nolint:gosec // G304: a file the test made.
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, sessions, strings.Replace(string(b), `"status":"busy",`, "", 1))
			transcript := filepath.Join(m.home, ".claude", "projects", "-home-demo-shop", "7c1a0000-0000-4000-8000-000000000003.jsonl")
			writeFile(t, transcript, `{"type":"custom-title","customTitle":"Rename the config loader","sessionId":"7c1a0000-0000-4000-8000-000000000003"}`+"\n")
			at := time.Now().Add(-tc.age)
			if err := os.Chtimes(transcript, at, at); err != nil {
				t.Fatal(err)
			}
			r, _ := m.print(t)
			for _, th := range r.Threads {
				if th.ID == "7c1a0000-0000-4000-8000-000000000003" {
					if th.State != tc.want {
						t.Errorf("state = %s, want %s", th.State, tc.want)
					}
					return
				}
			}
			t.Errorf("no thread for session 3:\n%+v", r.Threads)
		})
	}
}

// The reader finds the tools where the session reader does: in each home of BIELD_SESSION_HOMES,
// and where the tools' own variables say for the agent's own home.
func TestThreads_homes(t *testing.T) {
	m := newThreadsMachine(t)
	other := filepath.Join(filepath.Dir(m.home), "other")
	if err := os.Rename(m.home, other); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(m.home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Run("BIELD_SESSION_HOMES", func(t *testing.T) {
		r, _ := m.print(t, "BIELD_SESSION_HOMES="+m.home+" "+other)
		checkThreads(t, m, r, fixtureThreads)
	})
	t.Run("own variables", func(t *testing.T) {
		r, _ := m.print(t, "CLAUDE_CONFIG_DIR="+filepath.Join(other, ".claude"), "CODEX_HOME="+filepath.Join(other, ".codex"),
			"XDG_DATA_HOME="+filepath.Join(other, ".local", "share"), "PI_CODING_AGENT_DIR="+filepath.Join(other, ".pi", "agent"))
		checkThreads(t, m, r, fixtureThreads)
	})
}

// The time of the last "timestamp" in a file, or of the last startedAt or updatedAt of a Claude
// Code sessions file. It is 2026-12-16T09:00:00Z for a file with neither.
func lastTime(t *testing.T, path string) time.Time {
	t.Helper()
	last := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	iso := regexp.MustCompile(`"timestamp":"([0-9T:.-]+Z)"`)
	for _, l := range lines(t, path) {
		if mm := iso.FindStringSubmatch(l); mm != nil {
			if at, err := time.Parse(time.RFC3339Nano, mm[1]); err == nil {
				last = at
			}
		}
	}
	return last
}

// appendKeep adds lines to a file and keeps its time.
func appendKeep(t *testing.T, path string, add ...string) {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	appendTo(t, path, strings.Join(add, "\n")+"\n")
	if err := os.Chtimes(path, fi.ModTime(), fi.ModTime()); err != nil {
		t.Fatal(err)
	}
}

func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o700)
		}
		copyFile(t, path, filepath.Join(dst, rel))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	b, err := os.ReadFile(src) //nolint:gosec // G304: a fixture in testdata.
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, dst, string(b))
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil { //nolint:gosec // G703: the path is in a temp dir.
		t.Fatal(err)
	}
}

func writeExec(t *testing.T, path, text string) {
	t.Helper()
	writeFile(t, path, text)
	if err := os.Chmod(path, 0o700); err != nil { //nolint:gosec // G302: a test command.
		t.Fatal(err)
	}
}

func lines(t *testing.T, path string) []string {
	t.Helper()
	f, err := os.Open(path) //nolint:gosec // G304: a fixture or a file the test made.
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []string
	s := bufio.NewScanner(f)
	s.Buffer(nil, 1<<20)
	for s.Scan() {
		if s.Text() != "" {
			out = append(out, s.Text())
		}
	}
	if err := s.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func atoi(t *testing.T, s string) int {
	t.Helper()
	n, err := strconv.Atoi(s)
	if err != nil {
		t.Fatal(err)
	}
	return n
}
