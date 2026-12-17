package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/manasseh-fikadu/bield/internal/alerts"
	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/settings"
	"github.com/manasseh-fikadu/bield/internal/store"
	"github.com/manasseh-fikadu/bield/internal/tailnet"
	"github.com/manasseh-fikadu/bield/internal/threads"
)

// A threadsAgent reports a device's threads as the agent does: a full report
// once, and their states in a heartbeat every 15 seconds, until it's stopped.
type threadsAgent struct {
	mu      sync.Mutex
	list    []fakeThread
	stopped bool
}

type fakeThread struct {
	ID      string `json:"id"`
	Tool    string `json:"tool"`
	State   string `json:"state"`
	Title   string `json:"title"`
	Project string `json:"project"`
	At      int64  `json:"lastActivityAt"`
}

func (a *threadsAgent) run(ctx context.Context, t *testing.T, st *threads.Store, key string) {
	t.Helper()
	a.mu.Lock()
	body, err := json.Marshal(map[string]any{"v": 1, "threads": a.list})
	a.mu.Unlock()
	if err != nil {
		t.Error(err)
		return
	}
	if _, err := st.Report(key, body, time.Now()); err != nil {
		t.Error(err)
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(15 * time.Second):
		}
		a.mu.Lock()
		type entry struct {
			ID    string `json:"id"`
			Tool  string `json:"tool"`
			State string `json:"s"`
			At    int64  `json:"at"`
		}
		b := struct {
			V    int     `json:"v"`
			List []entry `json:"list"`
		}{V: 1}
		for _, th := range a.list {
			b.List = append(b.List, entry{th.ID, th.Tool, th.State, th.At})
		}
		stopped := a.stopped
		a.mu.Unlock()
		if raw, err := json.Marshal(b); err == nil && !stopped {
			st.Beat(key, raw, time.Now())
		}
	}
}

func (a *threadsAgent) change(f func(a *threadsAgent)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	f(a)
}

// A thread that asks a question alerts after 2 minutes, and one that works
// with no activity, as on a permission prompt or in Pi, after 10. A finished
// turn never does. The alert names the tool, the machine and the project but
// not the title, and resolves when the thread has new activity, the rule is
// turned off, or the device's agent goes stale.
func TestThreads_waitingAlerts(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		st := checksStore(t)
		synctest.Wait()
		start := time.Now()
		at := start.Unix()
		laptop := &threadsAgent{list: []fakeThread{
			{"q1", "claude", threads.Waiting, "Fix the login test", "bield", at},
			{"w1", "codex", threads.Working, "Add retries", "api", at},
			{"i1", "opencode", threads.Idle, "Tidy the docs", "site", at},
			{"p1", "pi", threads.Working, "", "", at},
		}}
		server := &threadsAgent{list: []fakeThread{{"q2", "claude", threads.Waiting, "Deploy", "web", at}}}
		status := &tailnet.Status{
			State: tailnet.StateRunning,
			Self:  tailnet.Device{ID: "bield", HostName: "bield", Online: true},
			Peers: []tailnet.Device{
				{ID: "laptop", HostName: "laptop", Online: true},
				{ID: "server", HostName: "server", Online: true},
			},
		}
		prefs := settings.NewCache(st, nil)
		ts := threads.NewStore()
		feed := api.NewFeed(api.FeedOptions{
			Tailnet: func() tailnet.Snapshot { return tailnet.Snapshot{Status: status, StatusAt: time.Now()} },
			Alerts:  alerts.NewEngine(st, nil), Store: st, Settings: prefs, Threads: ts,
		})
		go laptop.run(t.Context(), t, ts, "laptop")
		go server.run(t.Context(), t, ts, "server")
		go feed.Run(t.Context())
		until := func(d time.Duration) []string {
			t.Helper()
			time.Sleep(time.Until(start.Add(d)))
			return alertSummary(feed.Latest().Alerts)
		}
		question := "warning: Claude Code on laptop is waiting on you (project bield)"
		// Viewers get the same alerts without their project, so a new wording
		// has to be one the viewers' matcher knows.
		asViewer := func(want ...string) {
			t.Helper()
			as, ok := api.Redact(feed.Latest().Alerts).([]api.Alert)
			if got := alertSummary(as); !ok || !slices.Equal(got, want) {
				t.Errorf("viewers get alerts\n%q\nwant\n%q", got, want)
			}
		}

		if got := until(110 * time.Second); len(got) != 0 {
			t.Errorf("before 2 minutes, alerts = %q, want none", got)
		}
		want := []string{question, "warning: Claude Code on server is waiting on you (project web)"}
		if got := until(2*time.Minute + 20*time.Second); !slices.Equal(got, want) {
			t.Fatalf("after 2 minutes, alerts =\n%q\nwant\n%q", got, want)
		}
		asViewer("warning: Claude Code on laptop is waiting on you", "warning: Claude Code on server is waiting on you")
		for _, a := range feed.Latest().Alerts {
			if a.Source != api.AlertSourceThread || a.Severity != api.AlertSeverityWarning || a.DeviceID != strings.Fields(a.Title)[3] {
				t.Errorf("%q has source %q, severity %q and device %q", a.Title, a.Source, a.Severity, a.DeviceID)
			}
		}

		// The server's agent stops, so its threads go stale and their alert
		// resolves. A thread that works for under 10 minutes is fine.
		server.change(func(a *threadsAgent) { a.stopped = true })
		if got := until(9*time.Minute + 50*time.Second); !slices.Equal(got, []string{question}) {
			t.Fatalf("after the server stopped, before 10 minutes, alerts = %q, want only %q", got, question)
		}

		// At 10 minutes the working ones may be waiting, Pi's too. The idle one
		// never alerts.
		want = []string{
			question,
			"warning: Codex on laptop may be waiting on you: no activity for 10 min (project api)",
			"warning: Pi on laptop may be waiting on you: no activity for 10 min",
		}
		got := until(10*time.Minute + 20*time.Second)
		if !slices.Equal(got, want) {
			t.Fatalf("after 10 minutes, alerts =\n%q\nwant\n%q", got, want)
		}
		asViewer(
			"warning: Claude Code on laptop is waiting on you",
			"warning: Codex on laptop may be waiting on you: no activity for 10 min",
			"warning: Pi on laptop may be waiting on you: no activity for 10 min",
		)
		for _, a := range feed.Latest().Alerts {
			if strings.Contains(a.Title+a.Detail, "Fix the login test") || strings.Contains(a.Title+a.Detail, "Add retries") {
				t.Errorf("%q, %q has the thread's title", a.Title, a.Detail)
			}
		}

		// New activity resolves the codex alert a minute later.
		laptop.change(func(a *threadsAgent) { a.list[1].At = time.Now().Unix() })
		want = []string{question, "warning: Pi on laptop may be waiting on you: no activity for 11 min"}
		if got := until(11*time.Minute + 50*time.Second); !slices.Equal(got, want) {
			t.Fatalf("after new activity, alerts =\n%q\nwant\n%q", got, want)
		}

		rule := func(on bool) {
			t.Helper()
			if _, _, err := prefs.Update(context.Background(), func(s *settings.Settings) error { s.Rules.ThreadWaiting = on; return nil }); err != nil {
				t.Fatal(err)
			}
			feed.Poke()
		}
		rule(false)
		if got := until(13*time.Minute + 30*time.Second); len(got) != 0 {
			t.Errorf("with the rule off, alerts = %q, want none", got)
		}
		rule(true)
		want = []string{question, "warning: Pi on laptop may be waiting on you: no activity for 13 min"}
		if got := until(13*time.Minute + 55*time.Second); !slices.Equal(got, want) {
			t.Fatalf("with the rule back on, alerts =\n%q\nwant\n%q", got, want)
		}

		// The laptop's agent stops too.
		laptop.change(func(a *threadsAgent) { a.stopped = true })
		if got := until(17 * time.Minute); len(got) != 0 {
			t.Errorf("after the laptop's agent stopped, alerts = %q, want none", got)
		}
	})
}

// Only admins get the project a thread alert names. Viewers and viewer tokens
// get the alert without it wherever they read it: the alert, the list of
// resolved ones, the snapshot, the stream and the activity log. That holds for
// what was saved before Bield hid it, as titles are saved with the project.
func TestThreadAlerts_projectForAdminsOnly(t *testing.T) {
	t.Parallel()
	const (
		waiting = "Claude Code on alice-laptop is waiting on you"
		quiet   = "Codex on web-1 may be waiting on you: no activity for 12 min"
		project = " (project acme-payroll (v2))"
		folder  = "acme-payroll"
	)
	// The store's goroutines start outside the bubble, so it can end without them.
	st := checksStore(t)
	ctx := t.Context()
	now := time.Now()
	// A resolved alert and lines of the activity log, saved as Bield saved
	// them before.
	old, err := st.AddAlert(ctx, store.Alert{
		Key: "thread:server:codex:019a", Source: "thread", DeviceID: "server", Severity: "warning",
		Title: quiet + project, Detail: "A permission prompt looks like this.", OpenedAt: now, LastSeen: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	old.ResolvedAt = now
	if err := st.SaveAlert(ctx, old); err != nil {
		t.Fatal(err)
	}
	line := func(kind, msg string) store.Event {
		return store.Event{At: now, Level: "info", Kind: kind, Message: msg, DeviceID: "server"}
	}
	if err := st.AddEvents(ctx,
		line("alert", quiet+project),
		line("alert", "Resolved: "+quiet+project),
		line("alert", "Acknowledged: "+waiting+project),
		line("notification", "Notified Ops about: "+waiting+project),
		line("notification", "Couldn't notify Ops about: "+waiting+project+" (timeout; gave up after 5 tries)"),
		line("alert", "Snoozed for 4h: Disk 91% full on web-1 (/var)"),
	); err != nil {
		t.Fatal(err)
	}
	viewerToken := newToken(t, st, "status", store.Viewer, alice)

	synctest.Test(t, func(t *testing.T) {
		tn := testTailnet()
		engine := alerts.NewEngine(st, nil)
		engine.Apply(t.Context(), []alerts.Condition{{
			Key: "thread:laptop:claude:01", Source: string(api.AlertSourceThread), DeviceID: "laptop", Severity: alerts.Warning,
			Title: waiting + project, Detail: "It asked a question 3 min ago.",
		}}, func(string, string, string) bool { return true }, time.Now())
		open := engine.Open()[0].ID
		opts := withStore(t, tn, st, api.Options{Alerts: engine})
		go opts.Feed.Run(t.Context())
		h := api.New(opts)
		stream := openStream(t, tn, h, phoneIP, false)
		synctest.Wait()
		if s := nextSnapshot(t, stream); len(s.Alerts) != 1 || s.Alerts[0].Title != waiting {
			t.Errorf("a viewer's stream has alerts %+v, want %q", s.Alerts, waiting)
		}

		callers := []struct {
			name  string
			admin bool
			get   func(target string) *httptest.ResponseRecorder
		}{
			{"an admin", true, func(target string) *httptest.ResponseRecorder {
				return send(t, h, http.MethodGet, target, laptopIP, "")
			}},
			{"a viewer", false, func(target string) *httptest.ResponseRecorder {
				return send(t, h, http.MethodGet, target, phoneIP, "")
			}},
			{"a viewer token", false, func(target string) *httptest.ResponseRecorder {
				return withToken(t, h, http.MethodGet, target, serverIP, viewerToken, "")
			}},
		}
		for _, c := range callers {
			for _, target := range []string{
				fmt.Sprintf("/api/alerts/%d", open), fmt.Sprintf("/api/alerts/%d", old.ID), "/api/alerts", "/api/snapshot", "/api/events",
			} {
				rec := c.get(target)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET %s by %s = %d %s", target, c.name, rec.Code, rec.Body)
				}
				if got := strings.Contains(rec.Body.String(), folder); got != c.admin {
					t.Errorf("GET %s by %s names the project: %v, want %v\n%s", target, c.name, got, c.admin, rec.Body)
				}
			}
			if c.admin {
				continue
			}
			if a := decodeAlert(t, c.get(fmt.Sprintf("/api/alerts/%d", open)).Body.Bytes()); a.Title != waiting || a.Detail == "" {
				t.Errorf("the open alert for %s = %q, %q, want %q and its detail", c.name, a.Title, a.Detail, waiting)
			}
			if a := decodeAlert(t, c.get(fmt.Sprintf("/api/alerts/%d", old.ID)).Body.Bytes()); a.Title != quiet {
				t.Errorf("the alert saved before for %s = %q, want %q", c.name, a.Title, quiet)
			}
			var list api.EventList
			if err := json.Unmarshal(c.get("/api/events").Body.Bytes(), &list); err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, e := range list.Events {
				got = append(got, e.Message)
			}
			want := []string{
				waiting,
				"Snoozed for 4h: Disk 91% full on web-1 (/var)",
				"Couldn't notify Ops about: " + waiting,
				"Notified Ops about: " + waiting,
				"Acknowledged: " + waiting,
				"Resolved: " + quiet,
				quiet,
			}
			if !slices.Equal(got, want) {
				t.Errorf("the activity log for %s =\n%q\nwant\n%q", c.name, got, want)
			}
		}
	})
}
