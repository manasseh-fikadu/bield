package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/cloud"
)

func TestCloud(t *testing.T) {
	t.Parallel()
	const secret = "bhub_example"
	down := false
	srv := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case down:
			w.WriteHeader(http.StatusBadGateway)
		case r.URL.Path == "/api/hub/v1/unlink":
			w.WriteHeader(http.StatusNoContent)
		default:
			var in struct{ Code string }
			_ = json.NewDecoder(r.Body).Decode(&in)
			if in.Code != "ABCDE-FGHJK" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"no","code":"code_invalid"}`))
				return
			}
			_, _ = w.Write([]byte(`{"name":"Home","organization":"Alice's","token":"` + secret + `","heartbeat_url":"https://cloud.example.com/v1/heartbeat"}`))
		}
	}))
	st := testStore(t)
	link := cloud.New(cloud.Options{Store: st, URL: "https://cloud.example.com", Client: srv.Client()})
	h := api.New(withStore(t, testTailnet(), st, api.Options{Cloud: link}))

	for _, step := range []struct {
		name, method, path, body string
		down                     bool
		status                   int
		want                     string
	}{
		{name: "not linked", method: http.MethodGet, path: "/api/cloud", status: http.StatusOK, want: `"linked":false`},
		{name: "unlink nothing", method: http.MethodDelete, path: "/api/cloud/link", status: http.StatusConflict, want: "isn't linked"},
		{name: "a wrong code", method: http.MethodPost, path: "/api/cloud/link", body: `{"code":"x"}`, status: http.StatusBadRequest, want: "that code is wrong"},
		{name: "an outage", method: http.MethodPost, path: "/api/cloud/link", body: `{"code":"ABCDE-FGHJK"}`, down: true, status: http.StatusBadGateway, want: "502"},
		{name: "link", method: http.MethodPost, path: "/api/cloud/link", body: `{"code":"ABCDE-FGHJK"}`, status: http.StatusOK, want: `"linkedBy":"` + alice + `"`},
		{name: "linked", method: http.MethodGet, path: "/api/cloud", status: http.StatusOK, want: `"name":"Home"`},
		{name: "link twice", method: http.MethodPost, path: "/api/cloud/link", body: `{"code":"ABCDE-FGHJK"}`, status: http.StatusConflict, want: "already"},
		{name: "unlink in an outage", method: http.MethodDelete, path: "/api/cloud/link", down: true, status: http.StatusOK, want: "unlink it there too"},
		{name: "unlinked", method: http.MethodGet, path: "/api/cloud", status: http.StatusOK, want: `"linked":false`},
		{name: "link again", method: http.MethodPost, path: "/api/cloud/link", body: `{"code":"ABCDE-FGHJK"}`, status: http.StatusOK, want: `"linked":true`},
		{name: "unlink", method: http.MethodDelete, path: "/api/cloud/link", status: http.StatusOK, want: "{}"},
		{name: "the activity log", method: http.MethodGet, path: "/api/events", status: http.StatusOK, want: "Linked this Bield to Bield Cloud as Home"},
	} {
		down = step.down
		rec := send(t, h, step.method, step.path, laptopIP, step.body)
		if rec.Code != step.status || !strings.Contains(rec.Body.String(), step.want) {
			t.Errorf("%s: %d %s, want %d with %s", step.name, rec.Code, rec.Body, step.status, step.want)
		}
		if strings.Contains(rec.Body.String(), secret) {
			t.Errorf("%s: the answer has the token", step.name)
		}
	}
}
