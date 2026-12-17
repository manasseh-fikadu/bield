package cli_test

import (
	"context"
	"fmt"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/api/apitest"
	"github.com/manasseh-fikadu/bield/internal/cli"
	"github.com/manasseh-fikadu/bield/internal/ssh"
	"github.com/manasseh-fikadu/bield/internal/ssh/sshtest"
	"github.com/manasseh-fikadu/bield/internal/store"
	"github.com/manasseh-fikadu/bield/internal/threads"
)

// threadHub is Bield's own machine with three threads of Claude Code, two
// whose IDs start the same, reached over a fake SSH server that stops each
// process as asked, except 4343, which ignores SIGTERM. It keeps the signals.
type threadHub struct {
	*apitest.Server
	mu   sync.Mutex
	sent []string
}

func newThreadHub(t *testing.T) *threadHub {
	t.Helper()
	list, sshd := threads.NewStore(), sshtest.New()
	t.Cleanup(sshd.Close)
	// Bield logs in to its own machine on the loopback address.
	dial := sshtest.Route(map[string]*sshtest.Server{"127.0.0.1": sshd})
	h := &threadHub{Server: apitest.New(t, func(o *api.Options) {
		o.Threads = list
		o.SSH = ssh.NewManager(ssh.Options{KeyDir: t.TempDir(), Store: o.Store, Tailnet: o.Snapshot, Dial: dial, DialLocal: dial})
	})}
	t.Cleanup(func() {
		// Run closes every connection when it stops.
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		h.Options.SSH.Run(ctx)
	})
	var rows []string
	for i, th := range [][2]string{{"0a1b2c3d-1111", "4242"}, {"0a1b2c3d-2222", "4343"}, {"9f8e7d6c-3333", "4444"}} {
		rows = append(rows, fmt.Sprintf(`{"id":%q,"tool":"claude","state":"working","title":"Fix the build %d","startedAt":%d,"lastActivityAt":%d,"pid":%s,"pidStart":1}`,
			th[0], i+1, time.Now().Unix(), time.Now().Unix()-int64(i), th[1]))
	}
	if _, err := list.Report(store.HubID, []byte(`{"v":1,"threads":[`+strings.Join(rows, ",")+`],"leftOut":0}`), time.Now()); err != nil {
		t.Fatal(err)
	}
	key, err := h.Options.SSH.Key()
	if err != nil {
		t.Fatal(err)
	}
	sshd.Authorize(key.PublicKey())
	sshd.Handle(func(x *sshtest.Exec) int {
		if !strings.Contains(x.Command, "lstart") {
			return 0
		}
		// The script's arguments: pid, start, tool, signal and how long to wait.
		a := strings.Split(strings.Trim(x.Command[strings.LastIndex(x.Command, " sh ")+4:], "'"), "' '")
		h.mu.Lock()
		defer h.mu.Unlock()
		h.sent = append(h.sent, a[3]+" "+a[0])
		if a[0] == "4343" && a[3] == "TERM" {
			return 94
		}
		return 0
	})
	if _, err := h.Options.SSH.SetUp(t.Context(), "bield", "alice", 22, apitest.Alice); err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *threadHub) signals() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return strings.Join(h.sent, "|")
}

// stops returns the activity log's lines about Stop, oldest first, each with
// how it came.
func (h *threadHub) stops(t *testing.T) string {
	t.Helper()
	events, err := h.Store.Events(t.Context(), store.EventQuery{Kind: string(api.EventKindProcess), Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, ev := range events {
		out = append([]string{ev.Message + " via " + ev.Via}, out...)
	}
	return strings.Join(out, "|")
}

func TestRun_threads(t *testing.T) {
	t.Parallel()
	h := newThreadHub(t)
	r := run(t, h.Server, apitest.LaptopIP, "threads")
	r.want(t, 0, "0a1b2c3d  claude  working", "")
	r.want(t, 0, "Fix the build 2", "")
	// A viewer gets no titles.
	r = run(t, h.Server, apitest.PhoneIP, "threads", "--device", "bield")
	r.want(t, 0, "9f8e7d6c", "")
	if strings.Contains(r.stdout, "TITLE") || strings.Contains(r.stdout, "Fix the build") {
		t.Errorf("threads for a viewer = %q, want no titles", r.stdout)
	}
	run(t, h.Server, apitest.LaptopIP, "threads", "--state", "idle").want(t, 0, "No threads.", "")
	run(t, h.Server, apitest.LaptopIP, "threads", "--tool", "codex").want(t, 0, "No threads.", "")
	run(t, h.Server, apitest.LaptopIP, "threads", "--state", "asleep").want(t, cli.ExitFailed, "", "working, waiting or idle")
}

func TestRun_threadsStop(t *testing.T) {
	t.Parallel()
	h := newThreadHub(t)
	stop := func(from netip.Addr, args ...string) result {
		return run(t, h.Server, from, append([]string{"threads", "stop"}, args...)...)
	}
	// Nothing happens without --yes, before any request.
	stop(apitest.LaptopIP, "0a1b2c3d-1111").want(t, cli.ExitUsage, "", "add --yes")
	// A prefix two threads share stops neither, and says which they are.
	r := stop(apitest.LaptopIP, "0a1b2c3d", "--yes")
	r.want(t, cli.ExitUsage, "", "matches several threads, so Bield stopped none")
	r.want(t, cli.ExitUsage, "", "0a1b2c3d-2222 (claude on bield: Fix the build 2)")
	stop(apitest.LaptopIP, "0a1b", "--yes").want(t, cli.ExitUsage, "", "at least its first 8 characters")
	stop(apitest.LaptopIP, "12345678", "--yes").want(t, cli.ExitNotFound, "", "no thread has the ID")
	stop(apitest.PhoneIP, "9f8e7d6c", "--yes").want(t, cli.ExitDenied, "", "")
	// A viewer is refused even with a prefix two threads share.
	stop(apitest.PhoneIP, "0a1b2c3d", "--yes").want(t, cli.ExitDenied, "", "only admins can stop a thread")
	if got := h.signals(); got != "" {
		t.Fatalf("sent %q before a stop that should go through", got)
	}

	stop(apitest.LaptopIP, "0a1b2c3d-1111", "--yes").want(t, 0, "Stopped Fix the build 1 on bield", "")
	stop(apitest.LaptopIP, "0a1b2c3d-2", "--yes").want(t, 0, "still running after SIGTERM; stop it again to force it with SIGKILL", "")
	run(t, h.Server, apitest.LaptopIP, "threads").want(t, 0, "working SIGKILL next", "")
	stop(apitest.LaptopIP, "0a1b2c3d-2222", "--yes", "--device", "bield").want(t, 0, "Force stopped Fix the build 2 on bield with SIGKILL", "")
	if got, want := h.signals(), "TERM 4242|TERM 4343|KILL 4343"; got != want {
		t.Errorf("sent %q, want %q", got, want)
	}
	want := "Stopped the thread Fix the build 1 (claude · 0a1b2c3d) on bield via cli|" +
		"Sent the thread Fix the build 2 (claude · 0a1b2c3d) on bield SIGTERM, and it's still running via cli|" +
		"Force stopped the thread Fix the build 2 (claude · 0a1b2c3d) on bield via cli"
	if got := h.stops(t); got != want {
		t.Errorf("activity = %q, want %q", got, want)
	}
}

// The tools list threads to anyone, and stop them only with --allow-changes.
func TestMCP_threads(t *testing.T) {
	t.Parallel()
	h := newThreadHub(t)
	if tools := toolNames(t, connectMCP(t, h.Server, apitest.LaptopIP, "")); tools["threads"] == nil || tools["threads_stop"] != nil {
		t.Errorf("tools without --allow-changes have threads %v and threads_stop %v, want only threads", tools["threads"] != nil, tools["threads_stop"] != nil)
	}
	cs := connectMCP(t, h.Server, apitest.LaptopIP, "", "--allow-changes")
	if text, isErr := callTool(t, cs, "threads", map[string]any{"state": "working"}); isErr || !strings.Contains(text, "9f8e7d6c-3333") {
		t.Errorf("threads = %q, error %v", text, isErr)
	}
	if text, isErr := callTool(t, cs, "threads_stop", map[string]any{"thread": "0a1b2c3d"}); !isErr || !strings.Contains(text, "matches several threads") {
		t.Errorf("threads_stop with a shared prefix = %q, error %v", text, isErr)
	}
	if text, isErr := callTool(t, cs, "threads_stop", map[string]any{"thread": "9f8e7d6c"}); isErr || !strings.Contains(text, `"signal": "TERM"`) {
		t.Errorf("threads_stop = %q, error %v", text, isErr)
	}
	if got, want := h.stops(t), "Stopped the thread Fix the build 3 (claude · 9f8e7d6c) on bield via mcp"; got != want {
		t.Errorf("activity = %q, want %q", got, want)
	}
}
