package cloud_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/manasseh-fikadu/bield/internal/cloud"
	"github.com/manasseh-fikadu/bield/internal/store"
)

type memory struct {
	mu     sync.Mutex
	kv     map[string]string
	events []store.Event
	broken error
}

func (m *memory) KV(_ context.Context, key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.kv[key]
	return v, ok, nil
}

func (m *memory) SetKV(_ context.Context, key, value string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.broken != nil {
		return m.broken
	}
	if m.kv == nil {
		m.kv = map[string]string{}
	}
	m.kv[key] = value
	return nil
}

func (m *memory) AddEvents(_ context.Context, events ...store.Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, events...)
	return nil
}

func (m *memory) dump() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var b strings.Builder
	for v := range maps.Values(m.kv) {
		b.WriteString(v)
	}
	return b.String()
}

const (
	goodCode = "ABCDE-FGHJK"
	token    = "bhub_example"
	// The test server answers for every host.
	address = "https://cloud.example.com"
)

type fakeCloud struct {
	*httptest.Server
	mu       sync.Mutex
	linked   bool
	down     bool
	refuse   string
	beatsURL string
	beats    []time.Time
	bodies   []string
	agents   []string
}

func newCloud(t *testing.T) *fakeCloud {
	t.Helper()
	c := &fakeCloud{}
	refuse := func(w http.ResponseWriter, status int, code string) {
		w.WriteHeader(status)
		if err := json.NewEncoder(w).Encode(map[string]string{"error": "no, because of " + code, "code": code}); err != nil {
			t.Error(err)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/hub/v1/link", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Code, Version string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		switch {
		case c.refuse != "":
			refuse(w, http.StatusTooManyRequests, c.refuse)
		case in.Code != goodCode || in.Version != "v1.2.3":
			refuse(w, http.StatusBadRequest, "code_invalid")
		default:
			c.linked = true
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"hub_id": "1", "name": "Home", "organization": "Alice's", "token": token,
				"heartbeat_url": c.beatsURL, "heartbeat_seconds": 120,
			})
		}
	})
	known := func(w http.ResponseWriter, r *http.Request) bool {
		if c.linked && r.Header.Get("Authorization") == "Bearer "+token {
			return true
		}
		refuse(w, http.StatusUnauthorized, "unlinked")
		return false
	}
	mux.HandleFunc("POST /api/hub/v1/unlink", func(w http.ResponseWriter, r *http.Request) {
		if known(w, r) {
			c.linked = false
			w.WriteHeader(http.StatusNoContent)
		}
	})
	mux.HandleFunc("POST /v1/heartbeat", func(w http.ResponseWriter, r *http.Request) {
		if !known(w, r) {
			return
		}
		var body bytes.Buffer
		_, _ = body.ReadFrom(r.Body)
		c.beats, c.bodies, c.agents = append(c.beats, time.Now()), append(c.bodies, body.String()), append(c.agents, r.UserAgent())
		w.WriteHeader(http.StatusNoContent)
	})
	c.Server = httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.down {
			http.Error(w, "<html>bad gateway</html>", http.StatusBadGateway)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	c.beatsURL = address + "/v1/heartbeat"
	return c
}

func (c *fakeCloud) set(change func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	change()
}

func (c *fakeCloud) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.beats)
}

func newLink(t *testing.T, c *fakeCloud, st cloud.Store, logs *bytes.Buffer) *cloud.Link {
	t.Helper()
	opts := cloud.Options{Store: st, URL: address, Version: "v1.2.3", Client: c.Client()}
	if logs != nil {
		opts.Logger = slog.New(slog.NewTextHandler(logs, nil))
	}
	l := cloud.New(opts)
	if err := l.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	return l
}

func TestLink(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var logs bytes.Buffer
		c, st := newCloud(t), &memory{}
		l := newLink(t, c, st, &logs)
		go l.Run(t.Context())
		time.Sleep(time.Hour)
		if n := c.count(); n != 0 || l.Status().Linked {
			t.Fatalf("%d heartbeats before linking, linked %v, want none", n, l.Status().Linked)
		}

		s, err := l.Link(t.Context(), " "+goodCode+"\n", "alice@example.com")
		if err != nil {
			t.Fatal(err)
		}
		if !s.Linked || s.Name != "Home" || s.Organization != "Alice's" || s.LinkedBy != "alice@example.com" || !s.LinkedAt.Equal(time.Now()) {
			t.Errorf("Link() = %+v", s)
		}
		start := time.Now()
		time.Sleep(4*time.Minute + time.Second)
		if n := c.count(); n != 3 {
			t.Errorf("%d heartbeats in 4 minutes, want 3", n)
		}
		if got, want := c.bodies[0], `{"sent_at":"`+start.UTC().Format(time.RFC3339)+`","version":"v1.2.3"}`; got != want {
			t.Errorf("a heartbeat = %s, want only %s", got, want)
		}
		if c.agents[0] != "bield/v1.2.3" {
			t.Errorf("User-Agent = %q", c.agents[0])
		}
		if s := l.Status(); s.Err != nil || time.Since(s.SentAt) != time.Second {
			t.Errorf("Status() = %+v, want a heartbeat a second ago", s)
		}
		if _, err := l.Link(t.Context(), goodCode, "bob"); !errors.Is(err, cloud.ErrLinked) {
			t.Errorf("Link() while linked = %v, want ErrLinked", err)
		}

		// A Bield that restarts goes on.
		if again := newLink(t, c, st, nil).Status(); !again.Linked || again.Name != "Home" {
			t.Errorf("Status() after a restart = %+v, want it linked", again)
		}

		if err := l.Unlink(t.Context()); err != nil {
			t.Fatal(err)
		}
		before := c.count()
		time.Sleep(time.Hour)
		if n := c.count(); n != before || c.linked || l.Status() != (cloud.Status{URL: address}) {
			t.Errorf("after Unlink(), %d more heartbeats, linked in the cloud %v, Status() = %+v", n-before, c.linked, l.Status())
		}
		if strings.Contains(st.dump(), token) || strings.Contains(logs.String(), token) {
			t.Error("the token is still in the store, or in the logs")
		}
		if err := l.Unlink(t.Context()); !errors.Is(err, cloud.ErrNotLinked) {
			t.Errorf("Unlink() twice = %v, want ErrNotLinked", err)
		}
	})
}

func TestLink_pasted(t *testing.T) {
	t.Parallel()
	for _, pasted := range []string{"bield cloud link " + goodCode, " $ sudo bield cloud link  " + goodCode + "\n"} {
		l := newLink(t, newCloud(t), &memory{}, nil)
		if s, err := l.Link(t.Context(), pasted, "alice@example.com"); err != nil || !s.Linked {
			t.Errorf("Link(%q) = %+v, %v, want it linked", pasted, s, err)
		}
	}
}

func TestLink_refused(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, code string
		change     func(*fakeCloud, *memory)
		want       error
	}{
		{name: "a wrong code", code: "nope", want: cloud.ErrCode},
		{name: "too many wrong codes", code: goodCode, change: func(c *fakeCloud, _ *memory) { c.refuse = "too_many_requests" }, want: cloud.ErrTooMany},
		{name: "an outage", code: goodCode, change: func(c *fakeCloud, _ *memory) { c.down = true }},
		{name: "heartbeats elsewhere, without TLS", code: goodCode, change: func(c *fakeCloud, _ *memory) { c.beatsURL = "ftp://example.com/beat" }},
		{name: "a full disk", code: goodCode, change: func(_ *fakeCloud, m *memory) { m.broken = errors.New("disk full") }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, st := newCloud(t), &memory{}
			if tt.change != nil {
				tt.change(c, st)
			}
			l := newLink(t, c, st, nil)
			_, err := l.Link(t.Context(), tt.code, "alice@example.com")
			if err == nil || (tt.want != nil && !errors.Is(err, tt.want)) {
				t.Fatalf("Link() = %v, want %v", err, tt.want)
			}
			if strings.Contains(err.Error(), "<html>") || strings.Contains(err.Error(), token) {
				t.Errorf("Link() = %v, want no page or token in it", err)
			}
			if l.Status().Linked {
				t.Error("linked all the same")
			}
			if st.broken != nil && c.linked {
				t.Error("Bield Cloud still expects a Bield that couldn't keep its token")
			}
		})
	}
}

func TestLink_outage(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var logs bytes.Buffer
		c := newCloud(t)
		l := newLink(t, c, &memory{}, &logs)
		go l.Run(t.Context())
		if _, err := l.Link(t.Context(), goodCode, "alice@example.com"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		c.set(func() { c.down = true })
		time.Sleep(time.Hour)
		if err := l.Status().Err; err == nil || !strings.Contains(err.Error(), "502") {
			t.Errorf("Status().Err in an outage = %v, want the 502", err)
		}
		before := c.count()
		c.set(func() { c.down = false })
		time.Sleep(2*time.Minute + time.Second)
		if n := c.count(); n == before || l.Status().Err != nil {
			t.Errorf("%d heartbeats in the 2 minutes after an outage, Status().Err = %v", n-before, l.Status().Err)
		}
		if n := strings.Count(logs.String(), "\n"); n != 2 {
			t.Errorf("an outage of an hour logged %d lines, want 2:\n%s", n, logs.String())
		}

		// A short one is over long before Bield Cloud would call it quiet.
		c.set(func() { c.down = true })
		time.Sleep(2 * time.Minute)
		before = c.count()
		c.set(func() { c.down = false })
		time.Sleep(time.Minute + 30*time.Second)
		if c.count() == before {
			t.Error("no heartbeat in the 90 seconds after a short outage")
		}
	})
}

func TestLink_unlinkedInTheCloud(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		c, st := newCloud(t), &memory{}
		l := newLink(t, c, st, nil)
		go l.Run(t.Context())
		if _, err := l.Link(t.Context(), goodCode, "alice@example.com"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		c.set(func() { c.linked = false })
		time.Sleep(2 * time.Minute)
		s := l.Status()
		if s.Linked || s.EndedAt.IsZero() || s.Name != "Home" || s.Err != nil {
			t.Errorf("Status() = %+v, want it to say someone unlinked it", s)
		}
		if strings.Contains(st.dump(), token) {
			t.Error("the token is still in the store")
		}
		if len(st.events) != 1 {
			t.Errorf("%d lines in the activity log, want 1", len(st.events))
		}
		if _, err := l.Link(t.Context(), goodCode, "alice@example.com"); err != nil {
			t.Errorf("Link() again = %v", err)
		}
		if s := l.Status(); !s.Linked || !s.EndedAt.IsZero() {
			t.Errorf("Status() after linking again = %+v", s)
		}
	})
}

func TestUnlink_outage(t *testing.T) {
	t.Parallel()
	c, st := newCloud(t), &memory{}
	l := newLink(t, c, st, nil)
	if _, err := l.Link(t.Context(), goodCode, "alice@example.com"); err != nil {
		t.Fatal(err)
	}
	c.set(func() { c.down = true })
	err := l.Unlink(t.Context())
	if _, ok := errors.AsType[*cloud.UnavailableError](err); !ok {
		t.Errorf("Unlink() in an outage = %v, want an UnavailableError", err)
	}
	if l.Status().Linked || strings.Contains(st.dump(), token) {
		t.Error("an outage kept Bield linked")
	}
}
