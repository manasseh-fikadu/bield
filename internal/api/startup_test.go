package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/api"
)

func TestStarting(t *testing.T) {
	t.Parallel()
	started := time.Now().Add(-75 * time.Second).UTC().Truncate(time.Second)
	want := api.Startup{Label: "Converting <metrics>", Done: 1, Total: 5, StartedAt: started}
	h := api.Starting(func() api.Startup { return want })
	ask := func(method, path, accept string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), method, path, nil)
		req.Header.Set("Accept", accept)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	rec := ask(http.MethodGet, api.StartupPath, "*/*")
	var got api.Startup
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK || got != want {
		t.Errorf("startup = %d %s, want %+v", rec.Code, rec.Body, want)
	}

	rec = ask(http.MethodGet, "/devices/d1", "text/html,application/xhtml+xml")
	body := rec.Body.String()
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" ||
		!strings.Contains(body, "Converting &lt;metrics&gt; (2 of 5)") || !strings.Contains(body, `http-equiv="refresh"`) {
		t.Errorf("a page = %d %s, want 503 and how far it is", rec.Code, body)
	}

	for _, r := range [][2]string{
		{http.MethodPost, "/api/agent/heartbeat"}, {http.MethodGet, "/api/snapshot"},
		{http.MethodPost, "/v1/chat/completions"}, {http.MethodPost, api.StartupPath},
	} {
		rec := ask(r[0], r[1], "application/json")
		var e api.ErrorBody
		if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil || rec.Code != http.StatusServiceUnavailable || e.Error == "" {
			t.Errorf("%s %s = %d %s, want 503 and why", r[0], r[1], rec.Code, rec.Body)
		}
	}
}
