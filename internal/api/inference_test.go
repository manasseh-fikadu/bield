package api_test

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/hostmetrics"
	"github.com/manasseh-fikadu/bield/internal/inference"
	"github.com/manasseh-fikadu/bield/internal/settings"
	"github.com/manasseh-fikadu/bield/internal/store"
)

// offAnswer is what an agent hears of model runners while finding them is
// off, which is all a heartbeat's answer has while coding tools aren't
// watched either.
const offAnswer = `{"inference":{"enabled":false}}`

const runnersReport = `{"v":1,"runners":[{"port":11434,"bind":"loopback","kind":"ollama","status":"up",
	"models":[{"id":"llama3.2:3b","state":"loaded","type":"text"}]}],"leftOut":0}`

func runnersHash(body string) string {
	sum := sha256.Sum256([]byte(body))
	return hex.EncodeToString(sum[:])
}

// beatFinding returns laptopBeat with an "inference" field.
func beatFinding(hash string) string {
	return strings.TrimSuffix(laptopBeat, "}") + `,"inference":{"v":1,"hash":"` + hash + `"}}`
}

// findRunners turns finding model runners on or off.
func findRunners(t *testing.T, opts api.Options, on bool) {
	t.Helper()
	if _, _, err := opts.Settings.Update(t.Context(), func(s *settings.Settings) error {
		s.Inference.Find = on
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// While finding runners is off, which it is until an admin turns it on, an
// agent hears only that, and its report is refused. While it's on, the hub
// asks for a report when it has none, or not the one the heartbeat's hash
// says, as after a restart. Turning it off drops every machine's runners.
func TestInference(t *testing.T) {
	t.Parallel()
	st := testStore(t)
	opts := withStore(t, testTailnet(), st, api.Options{Inference: inference.NewStore()})
	h := api.New(opts)
	secret := enrolled(t, st, "laptop")
	beat := func(h http.Handler, body, want string) {
		t.Helper()
		if rec := sendBeat(t, h, laptopIP, secret, body); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != want {
			t.Fatalf("heartbeat = %d %s, want 200 %s", rec.Code, rec.Body, want)
		}
	}
	report := func(body string, want int, wantBody string) {
		t.Helper()
		rec := sendAs(t, h, http.MethodPost, "/api/agent/inference", laptopIP, secret, body)
		if rec.Code != want || !strings.Contains(rec.Body.String(), wantBody) {
			t.Fatalf("report = %d %s, want %d with %s", rec.Code, rec.Body, want, wantBody)
		}
	}
	hash := runnersHash(runnersReport)

	beat(h, laptopBeat, offAnswer)
	beat(h, beatFinding(hash), offAnswer)
	report(runnersReport, http.StatusConflict, `"inference":{"enabled":false}`)
	if _, ok := opts.Inference.Device("laptop", time.Now()); ok {
		t.Fatal("Bield kept runners while finding them is off")
	}

	findRunners(t, opts, true)
	// An agent that doesn't look yet hears that it should.
	beat(h, laptopBeat, `{"inference":{"enabled":true}}`)
	beat(h, beatFinding(""), `{"inference":{"enabled":true,"report":true}}`)
	report(runnersReport, http.StatusOK, `{"inference":{"enabled":true}}`)
	beat(h, beatFinding(hash), `{"inference":{"enabled":true}}`)
	v, ok := opts.Inference.Device("laptop", time.Now())
	if !ok || len(v.Runners) != 1 || v.Runners[0].Kind != "ollama" || len(v.Runners[0].Models) != 1 || v.Runners[0].Models[0].ID != "llama3.2:3b" {
		t.Fatalf("runners = %+v, want the report's Ollama", v)
	}

	// A bad report is refused whole, and says why.
	report(strings.Replace(runnersReport, "11434", "0", 1), http.StatusBadRequest, `"error":"runner 0: port 0 isn't 1-65535","inference":{"enabled":true}`)
	report(`{"v":2,"runners":[]}`, http.StatusBadRequest, "update the agent")
	big := strings.Replace(runnersReport, `"leftOut":0`, `"leftOut":0,"pad":"`+strings.Repeat("x", inference.MaxReport)+`"`, 1)
	report(big, http.StatusBadRequest, "too large")
	if v, _ := opts.Inference.Device("laptop", time.Now()); len(v.Runners) != 1 || v.Runners[0].Port != 11434 {
		t.Errorf("runners = %+v, want the report before the refused ones", v.Runners)
	}

	if err := st.SetCoding(t.Context(), "laptop", true); err != nil {
		t.Fatal(err)
	}
	beat(h, beatFinding(hash), `{"coding":{"enabled":true},"inference":{"enabled":true}}`)

	// A restarted hub has no report, and asks for one.
	beat(api.New(withStore(t, testTailnet(), st, api.Options{Inference: inference.NewStore()})), beatFinding(hash),
		`{"coding":{"enabled":true},"inference":{"enabled":true,"report":true}}`)

	if err := opts.Inference.Report("server", []byte(runnersReport), time.Now()); err != nil {
		t.Fatal(err)
	}
	findRunners(t, opts, false)
	beat(h, beatFinding(hash), `{"coding":{"enabled":true},"inference":{"enabled":false}}`)
	for _, d := range []string{"laptop", "server"} {
		if _, ok := opts.Inference.Device(d, time.Now()); ok {
			t.Errorf("Bield kept %s's runners after finding them was turned off", d)
		}
	}
}

// The machine Bield runs on reports its runners too, though Bield measures it
// itself and refuses its heartbeats. The answer to its report says whether
// finding runners is on.
func TestInference_hub(t *testing.T) {
	t.Parallel()
	st := testStore(t)
	opts := withStore(t, testTailnet(), st, api.Options{Inference: inference.NewStore()})
	opts.Feed = api.NewFeed(api.FeedOptions{
		Tailnet: opts.Snapshot, Store: st, Agents: opts.Agents,
		Host: func() hostmetrics.Reading { return hostmetrics.Reading{} },
	})
	h := api.New(opts)
	secret := enrolled(t, st, "bield")
	findRunners(t, opts, true)

	if rec := sendBeat(t, h, bieldIP, secret, beatFinding("")); rec.Code != http.StatusConflict {
		t.Fatalf("heartbeat = %d %s, want 409", rec.Code, rec.Body)
	}
	if rec := sendAs(t, h, http.MethodPost, "/api/agent/inference", bieldIP, secret, runnersReport); rec.Code != http.StatusOK ||
		strings.TrimSpace(rec.Body.String()) != `{"inference":{"enabled":true}}` {
		t.Fatalf("report = %d %s, want 200 and enabled", rec.Code, rec.Body)
	}
	if _, ok := opts.Inference.Device(store.HubID, time.Now()); !ok {
		t.Error("Bield didn't keep the runners of its own machine")
	}
	if reports := opts.Agents.Reports(); len(reports) != 0 {
		t.Errorf("Bield kept a report of its own machine from an agent: %v", reports)
	}

	// With coding on, the hub takes its agent's heartbeats, and they ask
	// for a report as anyone else's do.
	if err := st.SetCoding(t.Context(), store.HubID, true); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ beat, want string }{
		{beatFinding(""), `{"coding":{"enabled":true},"inference":{"enabled":true,"report":true}}`},
		{beatFinding("0123"), `{"coding":{"enabled":true},"inference":{"enabled":true,"report":true}}`},
		{beatFinding(runnersHash(runnersReport)), `{"coding":{"enabled":true},"inference":{"enabled":true}}`},
	} {
		if rec := sendBeat(t, h, bieldIP, secret, tt.beat); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != tt.want {
			t.Errorf("heartbeat %s = %d %s, want 200 %s", tt.beat, rec.Code, rec.Body, tt.want)
		}
	}
	if err := st.SetCoding(t.Context(), store.HubID, false); err != nil {
		t.Fatal(err)
	}

	findRunners(t, opts, false)
	if rec := sendAs(t, h, http.MethodPost, "/api/agent/inference", bieldIP, secret, runnersReport); rec.Code != http.StatusConflict ||
		!strings.Contains(rec.Body.String(), `"inference":{"enabled":false}`) {
		t.Fatalf("report with finding off = %d %s, want 409 and not enabled", rec.Code, rec.Body)
	}
}

// Revoking an agent drops its runners, and a report that was on its way when
// it was revoked leaves none.
func TestInference_revoked(t *testing.T) {
	t.Parallel()
	st := testStore(t)
	opts := withStore(t, testTailnet(), st, api.Options{Inference: inference.NewStore()})
	h := api.New(opts)
	findRunners(t, opts, true)
	secret := enrolled(t, st, "laptop")
	if rec := sendAs(t, h, http.MethodPost, "/api/agent/inference", laptopIP, secret, runnersReport); rec.Code != http.StatusOK {
		t.Fatalf("report = %d %s, want 200", rec.Code, rec.Body)
	}
	reading, release, done := sendGated(t, h, "/api/agent/inference", laptopIP, secret, runnersReport)
	<-reading
	if rec := send(t, h, http.MethodDelete, "/api/devices/laptop/agent", laptopIP, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke = %d %s", rec.Code, rec.Body)
	}
	close(release)
	if rec := <-done; rec.Code != http.StatusUnauthorized {
		t.Errorf("the report on its way = %d %s, want 401", rec.Code, rec.Body)
	}
	if _, ok := opts.Inference.Device("laptop", time.Now()); ok {
		t.Error("Bield kept the runners of a revoked agent")
	}
}
