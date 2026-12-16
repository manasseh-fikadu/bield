package api_test

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/manasseh-fikadu/bield/internal/agents"
	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/hostmetrics"
	"github.com/manasseh-fikadu/bield/internal/store"
	"github.com/manasseh-fikadu/bield/internal/threads"
)

// beatWith returns laptopBeat with a "threads" field.
func beatWith(hash, list string) string {
	return strings.TrimSuffix(laptopBeat, "}") + `,"threads":{"v":1,"hash":"` + hash + `","list":[` + list + `]}}`
}

func threadsReport(state string) (body, hash string) {
	body = fmt.Sprintf(`{"v":1,"threads":[{"id":"s1","tool":"claude","state":%q,"title":"Fix the build","startedAt":%d}],"leftOut":0}`,
		state, time.Now().Unix())
	sum := sha256.Sum256([]byte(body))
	return body, hex.EncodeToString(sum[:])
}

// An agent says its threads' states in every heartbeat, and sends them in
// full when Bield asks, which it does when it has no report or the hash in
// the heartbeat isn't that of its report. They go stale with the agent, and
// are dropped an hour after.
func TestThreads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := testStore(t)
		synctest.Wait()
		opts := withStore(t, testTailnet(), st, api.Options{Threads: threads.NewStore()})
		h := api.New(opts)
		secret := enrolled(t, st, "laptop")
		if err := st.SetCoding(t.Context(), "laptop", true); err != nil {
			t.Fatal(err)
		}
		beat := func(body, want string) {
			t.Helper()
			if rec := sendBeat(t, h, laptopIP, secret, body); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != want {
				t.Fatalf("heartbeat = %d %s, want %s", rec.Code, rec.Body, want)
			}
		}

		// An agent older than threads doesn't hear of them.
		beat(laptopBeat, `{"coding":{"enabled":true}}`)
		beat(beatWith("", ""), `{"coding":{"enabled":true},"threads":{"report":true}}`)
		body, hash := threadsReport("working")
		if rec := sendAs(t, h, http.MethodPost, "/api/agent/threads", laptopIP, secret, body); rec.Code != http.StatusNoContent {
			t.Fatalf("report = %d %s, want 204", rec.Code, rec.Body)
		}
		beat(beatWith(hash, `{"id":"s1","tool":"claude","s":"waiting"}`), `{"coding":{"enabled":true},"threads":{"report":false}}`)
		v, ok := opts.Threads.Device("laptop", time.Now())
		if !ok || len(v.Threads) != 1 || v.Threads[0].State != threads.Waiting || v.Threads[0].Title != "Fix the build" {
			t.Fatalf("threads = %+v, want s1 waiting, as the heartbeat says", v)
		}
		beat(beatWith("an older one", ""), `{"coding":{"enabled":true},"threads":{"report":true}}`)

		bad, _ := threadsReport("thinking")
		if rec := sendAs(t, h, http.MethodPost, "/api/agent/threads", laptopIP, secret, bad); rec.Code != http.StatusBadRequest {
			t.Errorf("a report with an unknown state = %d %s, want 400", rec.Code, rec.Body)
		}

		time.Sleep(agents.StaleAfter + time.Second)
		if v, _ := opts.Threads.Device("laptop", time.Now()); !v.Stale {
			t.Error("threads aren't stale once the agent is")
		}
		time.Sleep(threads.DropAfter)
		if _, ok := opts.Threads.Device("laptop", time.Now()); ok {
			t.Error("threads stayed an hour after the agent went stale")
		}
	})
}

// Bield ignores threads from a device whose coding tools aren't watched, and
// forgets them when watching is turned off.
func TestThreads_watchOff(t *testing.T) {
	t.Parallel()
	st := testStore(t)
	opts := withStore(t, testTailnet(), st, api.Options{Threads: threads.NewStore()})
	h := api.New(opts)
	secret := enrolled(t, st, "laptop")
	body, hash := threadsReport("idle")

	if rec := sendBeat(t, h, laptopIP, secret, beatWith(hash, "")); rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Errorf("heartbeat = %d %s, want 204 and nothing about threads", rec.Code, rec.Body)
	}
	if rec := sendAs(t, h, http.MethodPost, "/api/agent/threads", laptopIP, secret, body); rec.Code != http.StatusConflict {
		t.Errorf("report = %d %s, want 409", rec.Code, rec.Body)
	}
	if _, ok := opts.Threads.Device("laptop", time.Now()); ok {
		t.Fatal("Bield kept threads of a device that isn't watched")
	}

	for _, off := range []func(){
		func() { send(t, h, http.MethodPut, "/api/devices/laptop/coding", laptopIP, `{"enabled":false}`) },
		func() { send(t, h, http.MethodPost, "/api/coding/watch", laptopIP, `{"enabled":false}`) },
	} {
		if err := st.SetCoding(t.Context(), "laptop", true); err != nil {
			t.Fatal(err)
		}
		if rec := sendAs(t, h, http.MethodPost, "/api/agent/threads", laptopIP, secret, body); rec.Code != http.StatusNoContent {
			t.Fatalf("report = %d %s, want 204", rec.Code, rec.Body)
		}
		off()
		if _, ok := opts.Threads.Device("laptop", time.Now()); ok {
			t.Error("Bield kept threads after watching was turned off")
		}
	}
}

// The machine Bield runs on reports its threads too, though Bield measures it
// itself.
func TestThreads_hub(t *testing.T) {
	t.Parallel()
	st := testStore(t)
	opts := withStore(t, testTailnet(), st, api.Options{Threads: threads.NewStore()})
	opts.Feed = api.NewFeed(api.FeedOptions{
		Tailnet: opts.Snapshot, Store: st, Agents: opts.Agents,
		Host: func() hostmetrics.Reading { return hostmetrics.Reading{} },
	})
	h := api.New(opts)
	if err := st.SetCoding(t.Context(), store.HubID, true); err != nil {
		t.Fatal(err)
	}
	secret := enrolled(t, st, "bield")
	if rec := sendBeat(t, h, bieldIP, secret, beatWith("", "")); !strings.Contains(rec.Body.String(), `"threads":{"report":true}`) {
		t.Fatalf("heartbeat = %d %s, want it to ask for a report", rec.Code, rec.Body)
	}
	body, _ := threadsReport("idle")
	if rec := sendAs(t, h, http.MethodPost, "/api/agent/threads", bieldIP, secret, body); rec.Code != http.StatusNoContent {
		t.Fatalf("report = %d %s, want 204", rec.Code, rec.Body)
	}
	if _, ok := opts.Threads.Device(store.HubID, time.Now()); !ok {
		t.Error("Bield didn't keep the threads of its own machine")
	}
	if reports := opts.Agents.Reports(); len(reports) != 0 {
		t.Errorf("Bield kept a report of its own machine from an agent: %v", reports)
	}
}

// sendGated sends an agent's request whose body waits for release once the
// handler starts to read it, and returns the response when it's done.
func sendGated(t *testing.T, h http.Handler, target string, from netip.Addr, secret, body string) (reading, release chan struct{}, done chan *httptest.ResponseRecorder) {
	t.Helper()
	g := &gatedReader{r: strings.NewReader(body), reading: make(chan struct{}), release: make(chan struct{})}
	req := newRequestBody(t, http.MethodPost, target, from, g)
	req.Header.Set("Authorization", "Bearer "+secret)
	done = make(chan *httptest.ResponseRecorder)
	go func() { done <- serve(h, req) }()
	return g.reading, g.release, done
}

// A report that was on its way when watching was turned off, or its agent
// revoked, leaves nothing; so does one that came before.
func TestThreads_forgotten(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name         string
		method, path string
		agentSecret  bool // the request is the agent's own
		wantOnTheWay int
	}{
		{"watching turned off", http.MethodPut, "/api/devices/laptop/coding", false, http.StatusConflict},
		{"the agent revoked", http.MethodDelete, "/api/devices/laptop/agent", false, http.StatusUnauthorized},
		{"the agent uninstalled", http.MethodDelete, "/api/agent/enrollment", true, http.StatusUnauthorized},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			st := testStore(t)
			opts := withStore(t, testTailnet(), st, api.Options{Threads: threads.NewStore()})
			h := api.New(opts)
			if err := st.SetCoding(t.Context(), "laptop", true); err != nil {
				t.Fatal(err)
			}
			secret := enrolled(t, st, "laptop")
			body, _ := threadsReport("idle")
			if rec := sendAs(t, h, http.MethodPost, "/api/agent/threads", laptopIP, secret, body); rec.Code != http.StatusNoContent {
				t.Fatalf("report = %d %s, want 204", rec.Code, rec.Body)
			}
			reading, release, done := sendGated(t, h, "/api/agent/threads", laptopIP, secret, body)
			<-reading
			var rec *httptest.ResponseRecorder
			if tt.agentSecret {
				rec = sendAs(t, h, tt.method, tt.path, laptopIP, secret, "")
			} else {
				rec = send(t, h, tt.method, tt.path, laptopIP, `{"enabled":false}`)
			}
			if rec.Code >= 300 {
				t.Fatalf("%s %s = %d %s", tt.method, tt.path, rec.Code, rec.Body)
			}
			close(release)
			if rec := <-done; rec.Code != tt.wantOnTheWay {
				t.Errorf("the report on its way = %d %s, want %d", rec.Code, rec.Body, tt.wantOnTheWay)
			}
			if _, ok := opts.Threads.Device("laptop", time.Now()); ok {
				t.Error("Bield kept the laptop's threads")
			}
		})
	}
}

// A heartbeat from the machine Bield runs on that was on its way when its
// agent was revoked doesn't bring threads back.
func TestThreads_hubRevokedOnTheWay(t *testing.T) {
	t.Parallel()
	st := testStore(t)
	opts := withStore(t, testTailnet(), st, api.Options{Threads: threads.NewStore()})
	opts.Feed = api.NewFeed(api.FeedOptions{
		Tailnet: opts.Snapshot, Store: st, Agents: opts.Agents,
		Host: func() hostmetrics.Reading { return hostmetrics.Reading{} },
	})
	h := api.New(opts)
	if err := st.SetCoding(t.Context(), store.HubID, true); err != nil {
		t.Fatal(err)
	}
	reading, release, done := sendGated(t, h, "/api/agent/heartbeat", bieldIP, enrolled(t, st, "bield"), beatWith("", ""))
	<-reading
	if rec := send(t, h, http.MethodDelete, "/api/devices/bield/agent", laptopIP, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE the hub's agent = %d %s, want 204", rec.Code, rec.Body)
	}
	close(release)
	if rec := <-done; rec.Code != http.StatusUnauthorized {
		t.Errorf("the heartbeat = %d %s, want 401", rec.Code, rec.Body)
	}
}
