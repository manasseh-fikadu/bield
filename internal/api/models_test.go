package api_test

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/manasseh-fikadu/bield/internal/agents"
	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/inference"
	"github.com/manasseh-fikadu/bield/internal/store"
	"github.com/manasseh-fikadu/bield/internal/tailnet/tailnettest"
)

// openAIModels is GET /v1/models as an OpenAI client reads it.
type openAIModels struct {
	Object string `json:"object"`
	Data   []struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		Created int64  `json:"created"`
		OwnedBy string `json:"owned_by"`
	} `json:"data"`
}

// openAIErr is an error from /v1, as an OpenAI client reads it.
type openAIErr struct {
	Error struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    string `json:"code"`
	} `json:"error"`
}

// gatewayOn returns a hub that finds model runners, logs in to the laptop
// and its own machine over SSH, and the store behind it.
func gatewayOn(t *testing.T) (api.Gateway, api.Options, *store.Store) {
	t.Helper()
	return gatewayOnTailnet(t, testTailnet())
}

// gatewayOnTailnet is gatewayOn on tn.
func gatewayOnTailnet(t *testing.T, tn *tailnettest.Tailnet) (api.Gateway, api.Options, *store.Store) {
	t.Helper()
	st := testStore(t)
	status, _ := tn.Status(t.Context())
	status.Peers[0].OS = "linux"
	tn.SetStatus(*status)
	opts := withStore(t, tn, st, api.Options{Inference: inference.NewStore()})
	g := api.NewGateway(opts)
	findRunners(t, opts, true)
	for _, id := range []string{"laptop", "bield"} {
		if _, err := opts.SSH.SetUp(t.Context(), id, "alice", 22, alice); err != nil {
			t.Fatal(err)
		}
	}
	return g, opts, st
}

// runner is a runner in a report, with its models as id:state pairs.
func runner(port int, bind, kind, status, process string, models ...string) string {
	var ms []string
	for _, m := range models {
		id, state, _ := strings.Cut(m, "=")
		ms = append(ms, fmt.Sprintf(`{"id":%q,"state":%q,"type":"text"}`, id, state))
	}
	return fmt.Sprintf(`{"port":%d,"bind":%q,"kind":%q,"status":%q,"process":%q,"models":[%s]}`,
		port, bind, kind, status, process, strings.Join(ms, ","))
}

func reportRunners(t *testing.T, opts api.Options, key string, runners ...string) {
	t.Helper()
	body := fmt.Sprintf(`{"v":1,"runners":[%s],"leftOut":0}`, strings.Join(runners, ","))
	if err := opts.Inference.Report(key, []byte(body), time.Now()); err != nil {
		t.Fatal(err)
	}
}

// fleet reports the runners TestModels routes between. The tablet's agent
// reports once, so it goes stale; the rest report again with fleet.
func fleet(t *testing.T, opts api.Options) {
	t.Helper()
	reportRunners(t, opts, store.HubID, runner(11434, "loopback", "ollama", "up", "ollama", "llama3.2:3b=loaded"))
	reportRunners(t, opts, "laptop",
		runner(11434, "loopback", "ollama", "up", "ollama", "llama3.2:3b=available", "qwen3:8b=available"),
		runner(11500, "loopback", "ollama", "up", "ollama", "llama3.2:3b=loaded"),
		runner(8000, "all", "vllm", "needs-key", "vllm", "locked=loaded"),
		runner(8001, "all", "sglang", "stopped", "", "stopped=loaded"),
		runner(8002, "all", "llama-server", "error", "llama-server", "broken=loaded"))
	// The server has no SSH, so Bield reaches only the runners that listen
	// on all addresses, and never a proxy, whatever kind it was reported as.
	reportRunners(t, opts, "server",
		runner(8080, "all", "llama-server", "up", "llama-server", "qwen3:8b=available", "gemma-3-4b="),
		runner(11434, "loopback", "ollama", "up", "ollama", "hidden:1b=loaded"),
		runner(4000, "all", "openai", "up", "litellm", "gpt-4o=loaded"),
		runner(3000, "all", "litellm", "up", "python3", "claude-opus=loaded"),
		strings.Replace(runner(3001, "all", "openai", "up", "node", "workspace=loaded"), `"process"`, `"container":"anythingllm","process"`, 1))
}

// GET /v1/models lists each model name once, with the machines that serve
// it, and leaves out what Bield can't send a request to: models of runners
// that need a key, stopped or fail, that Bield can't reach, that are proxies,
// or on machines whose agents went quiet.
func TestModels(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, opts, _ := gatewayOn(t)
		synctest.Wait()
		reportRunners(t, opts, "tablet", runner(8080, "all", "llama-server", "up", "llama-server", "old-model=loaded"))
		fleet(t, opts)

		list := func() (ids []string, entries map[string]string) {
			t.Helper()
			rec := serve(g, newRequest(t, http.MethodGet, "/v1/models", phoneIP))
			var l struct {
				Object string `json:"object"`
				Data   []struct {
					ID      string         `json:"id"`
					Object  string         `json:"object"`
					Created int64          `json:"created"`
					OwnedBy string         `json:"owned_by"`
					Bield   map[string]any `json:"bield"`
				} `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &l); rec.Code != http.StatusOK || err != nil || l.Object != "list" {
				t.Fatalf("GET /v1/models = %d %s", rec.Code, rec.Body)
			}
			entries = map[string]string{}
			for _, m := range l.Data {
				if m.Object != "model" || m.Created != 0 || m.OwnedBy != "bield" {
					t.Errorf("model %s = %+v, want an OpenAI model owned by bield", m.ID, m)
				}
				ids = append(ids, m.ID)
				entries[m.ID] = fmt.Sprint(m.Bield["machines"], " ", m.Bield["runner"], " ", m.Bield["state"], " ", m.Bield["type"])
			}
			return ids, entries
		}
		ids, entries := list()
		want := map[string]string{
			"gemma-3-4b":  "[server] llama-server available text",
			"llama3.2:3b": "[bield laptop] ollama loaded text",
			"old-model":   "[tablet] llama-server loaded text",
			"qwen3:8b":    "[laptop server] ollama available text",
		}
		if !slices.Equal(ids, slices.Sorted(maps.Keys(want))) || !maps.Equal(entries, want) {
			t.Errorf("GET /v1/models = %q\n%v\nwant\n%v", ids, entries, want)
		}

		// One model, pinned to a machine or not.
		for target, want := range map[string]string{
			"/v1/models/llama3.2:3b":        "[bield laptop] ollama loaded text",
			"/v1/models/llama3.2:3b@LAPTOP": "[laptop] ollama loaded text",
			"/v1/models/qwen3:8b@server":    "[server] llama-server available text",
		} {
			var m struct {
				ID    string         `json:"id"`
				Bield map[string]any `json:"bield"`
			}
			get(t, g, target, phoneIP, &m)
			got := fmt.Sprint(m.Bield["machines"], " ", m.Bield["runner"], " ", m.Bield["state"], " ", m.Bield["type"])
			if m.ID != strings.TrimPrefix(target, "/v1/models/") || got != want {
				t.Errorf("GET %s = %s %s, want %s", target, m.ID, got, want)
			}
		}

		// A machine whose agent went quiet takes its models with it.
		time.Sleep(agents.StaleAfter + time.Second)
		fleet(t, opts)
		ids, _ = list()
		if want := []string{"gemma-3-4b", "llama3.2:3b", "qwen3:8b"}; !slices.Equal(ids, want) {
			t.Errorf("GET /v1/models once the tablet went quiet = %q, want %q", ids, want)
		}
		for _, name := range []string{"old-model", "old-model@tablet", "locked", "stopped", "broken", "hidden:1b", "gpt-4o", "claude-opus",
			"workspace", "nope", "llama3.2:3b@phone", "gemma-3-4b@laptop", "llama3.2:3b@"} {
			rec := serve(g, newRequest(t, http.MethodGet, "/v1/models/"+name, phoneIP))
			var e openAIErr
			wantMsg := `model "` + name + `" isn't running on any machine Bield can see`
			if err := json.Unmarshal(rec.Body.Bytes(), &e); rec.Code != http.StatusNotFound || err != nil ||
				e.Error.Message != wantMsg || e.Error.Code != "model_not_found" || e.Error.Type != "invalid_request_error" {
				t.Errorf("GET /v1/models/%s = %d %s, want 404 %q", name, rec.Code, rec.Body, wantMsg)
			}
			if got := g.Route(newRequest(t, http.MethodGet, "/", phoneIP), name); got != "" {
				t.Errorf("route %s = %s, want nowhere", name, got)
			}
		}
	})
}

// The router picks a machine where the model is loaded, then the runner with
// the fewest requests in flight, then the first machine by name, unless the
// name pins one.
func TestModels_route(t *testing.T) {
	t.Parallel()
	g, opts, _ := gatewayOn(t)
	fleet(t, opts)
	req := newRequest(t, http.MethodGet, "/", phoneIP)
	route := func(name, want string) {
		t.Helper()
		if got := g.Route(req, name); got != want {
			t.Errorf("route %s = %q, want %q", name, got, want)
		}
	}
	// Loaded on two machines: by name, and never where it's only available.
	route("llama3.2:3b", "bield:11434 llama3.2:3b")
	bield := g.Begin(req, "llama3.2:3b")
	route("llama3.2:3b", "laptop:11500 llama3.2:3b")
	laptop := g.Begin(req, "llama3.2:3b")
	route("llama3.2:3b", "bield:11434 llama3.2:3b")
	bield2 := g.Begin(req, "llama3.2:3b")
	route("llama3.2:3b", "laptop:11500 llama3.2:3b")
	bield()
	bield2()
	laptop()
	route("llama3.2:3b", "bield:11434 llama3.2:3b")
	// Available on two: by name, then fewest in flight.
	route("qwen3:8b", "laptop:11434 qwen3:8b")
	done := g.Begin(req, "qwen3:8b")
	route("qwen3:8b", "server:8080 qwen3:8b")
	// Pinned, it goes there however busy that runner is.
	route("qwen3:8b@laptop", "laptop:11434 qwen3:8b")
	done()
	// Pinned, in any case, where it's loaded on that machine.
	route("llama3.2:3b@Laptop", "laptop:11500 llama3.2:3b")
	route("llama3.2:3b@bield", "bield:11434 llama3.2:3b")
	route("gemma-3-4b", "server:8080 gemma-3-4b")
	route("gemma-3-4b@laptop", "")
	route("llama3.2:3b@phone", "")
	route("nope", "")
}

// The table of models is built again when a report changes it, while
// requests read it.
func TestModels_concurrent(t *testing.T) {
	t.Parallel()
	g, opts, _ := gatewayOn(t)
	fleet(t, opts)
	a := runner(11434, "loopback", "ollama", "up", "ollama", "llama3.2:3b=loaded")
	b := runner(11434, "loopback", "ollama", "up", "ollama", "phi4:14b=loaded")
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := range 200 {
			body := `{"v":1,"runners":[` + []string{a, b}[i%2] + `],"leftOut":0}`
			if err := opts.Inference.Report(store.HubID, []byte(body), time.Now()); err != nil {
				t.Error(err)
			}
		}
	})
	for range 4 {
		wg.Go(func() {
			for range 100 {
				req := newRequest(t, http.MethodGet, "/v1/models", phoneIP)
				if got := g.Route(req, "llama3.2:3b@bield"); got != "" && got != "bield:11434 llama3.2:3b" {
					t.Errorf("route = %q", got)
				}
				if got := g.Route(req, "qwen3:8b"); got != "laptop:11434 qwen3:8b" {
					t.Errorf("route qwen3:8b = %q", got)
				}
				if rec := serve(g, req); rec.Code != http.StatusOK {
					t.Errorf("GET /v1/models = %d", rec.Code)
				}
			}
		})
	}
	wg.Wait()
	reportRunners(t, opts, store.HubID, b)
	if got := g.Route(newRequest(t, http.MethodGet, "/", phoneIP), "phi4:14b"); got != "bield:11434 phi4:14b" {
		t.Errorf("route phi4:14b after the last report = %q", got)
	}
}

// The table is built again when the store forgets a device, when the
// tailnet changes, and at once when an admin turns finding runners off.
func TestModels_changes(t *testing.T) {
	t.Parallel()
	tn := testTailnet()
	g, opts, _ := gatewayOnTailnet(t, tn)
	fleet(t, opts)
	req := newRequest(t, http.MethodGet, "/", phoneIP)
	route := func(name, want string) {
		t.Helper()
		if got := g.Route(req, name); got != want {
			t.Errorf("route %s = %q, want %q", name, got, want)
		}
	}
	route("qwen3:8b", "laptop:11434 qwen3:8b")

	opts.Inference.Forget("laptop")
	route("qwen3:8b", "server:8080 qwen3:8b")

	status, _ := tn.Status(t.Context())
	for i, p := range status.Peers {
		if p.ID == "server" {
			status.Peers[i].DNSName = "box.example.ts.net"
		}
	}
	tn.SetStatus(*status)
	opts.Feed.Poke()
	if rec := serve(g, newRequest(t, http.MethodGet, "/api/inference", laptopIP)); rec.Code != http.StatusOK {
		t.Fatalf("GET /api/inference = %d", rec.Code)
	}
	route("qwen3:8b@box", "box:8080 qwen3:8b")
	route("qwen3:8b@server", "")

	rec := serve(g, newRequestBody(t, http.MethodPatch, "/api/settings", laptopIP, strings.NewReader(`{"inference":{"find":false}}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/settings = %d %s", rec.Code, rec.Body)
	}
	route("qwen3:8b", "")
	var l openAIModels
	if rec := serve(g, newRequest(t, http.MethodGet, "/v1/models", phoneIP)); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &l) != nil || len(l.Data) != 0 {
		t.Errorf("GET /v1/models after finding was turned off = %d %s", rec.Code, rec.Body)
	}
}

// A machine that only sends heartbeats, with nothing new to report, stays in
// the table, because each heartbeat counts as seeing it.
func TestModels_beats(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, opts, _ := gatewayOn(t)
		synctest.Wait()
		fleet(t, opts)
		req := newRequest(t, http.MethodGet, "/", phoneIP)
		if got := g.Route(req, "qwen3:8b"); got != "laptop:11434 qwen3:8b" {
			t.Fatalf("route qwen3:8b = %q", got)
		}
		changes := opts.Inference.Changes()
		for range 2 * agents.StaleAfter / time.Minute {
			time.Sleep(time.Minute)
			for _, key := range []string{store.HubID, "laptop", "server"} {
				opts.Inference.Beat(key, json.RawMessage(`{"v":1}`), time.Now())
			}
		}
		if got := g.Route(req, "qwen3:8b"); got != "laptop:11434 qwen3:8b" {
			t.Errorf("route qwen3:8b after %v of heartbeats = %q", 2*agents.StaleAfter, got)
		}
		if n := opts.Inference.Changes() - changes; n != 0 {
			t.Errorf("heartbeats with nothing new made %d changes, which each build the table again", n)
		}

		// Every machine goes quiet, a request finds none, and one is back.
		time.Sleep(agents.StaleAfter + time.Second)
		if got := g.Route(req, "qwen3:8b"); got != "" {
			t.Errorf("route qwen3:8b with every agent quiet = %q, want nowhere", got)
		}
		opts.Feed.Poke()
		// This publishes the snapshot, so the next request builds the table.
		if rec := serve(g, newRequest(t, http.MethodGet, "/api/inference", laptopIP)); rec.Code != http.StatusOK {
			t.Fatalf("GET /api/inference = %d", rec.Code)
		}
		if rec := serve(g, newRequest(t, http.MethodGet, "/v1/models", phoneIP)); strings.Contains(rec.Body.String(), "qwen3") {
			t.Errorf("GET /v1/models with every agent quiet = %s", rec.Body)
		}
		opts.Inference.Beat("laptop", json.RawMessage(`{"v":1}`), time.Now())
		if got := g.Route(req, "qwen3:8b"); got != "laptop:11434 qwen3:8b" {
			t.Errorf("route qwen3:8b once laptop is back = %q", got)
		}
	})
}

// Viewers and admins may use /v1, people and API tokens alike. A caller
// Tailscale can't name gets a 401, which OpenAI's clients take to mean a key
// is missing, and every error has OpenAI's shape. Nothing has CORS headers.
func TestModels_auth(t *testing.T) {
	t.Parallel()
	g, opts, st := gatewayOn(t)
	fleet(t, opts)
	viewer, admin := newToken(t, st, "v", store.Viewer, alice), newToken(t, st, "a", store.Admin, alice)
	for _, tt := range []struct {
		name  string
		from  netip.Addr
		token string
		want  int
	}{
		{"bob, a viewer", phoneIP, "", http.StatusOK},
		{"alice, an admin", laptopIP, "", http.StatusOK},
		{"a viewer token", strangerIP, viewer, http.StatusOK},
		{"an admin token", serverIP, admin, http.StatusOK},
		{"an unknown device", strangerIP, "", http.StatusUnauthorized},
		{"a tagged device", serverIP, "", http.StatusUnauthorized},
		{"Bield's own node", bieldIP, "", http.StatusUnauthorized},
		{"a token Bield doesn't know", strangerIP, store.TokenPrefix + "nope", http.StatusUnauthorized},
		{"carol, who has no role", tabletIP, "", http.StatusForbidden},
	} {
		for _, target := range []string{"/v1/models", "/v1/models/qwen3:8b", "/v1/nope"} {
			req := newRequest(t, http.MethodGet, target, tt.from)
			if tt.token != "" {
				req.Header.Set("Authorization", "Bearer "+tt.token)
			}
			rec := serve(g, req)
			want := tt.want
			if want == http.StatusOK && target == "/v1/nope" {
				want = http.StatusNotFound
			}
			if rec.Code != want {
				t.Errorf("%s: GET %s = %d %s, want %d", tt.name, target, rec.Code, rec.Body, want)
			}
			if want == http.StatusUnauthorized && !strings.HasPrefix(rec.Header().Get("WWW-Authenticate"), "Bearer") {
				t.Errorf("%s: GET %s has no WWW-Authenticate: Bearer", tt.name, target)
			}
			var e openAIErr
			if want != http.StatusOK && (json.Unmarshal(rec.Body.Bytes(), &e) != nil || e.Error.Message == "" || e.Error.Type == "" || e.Error.Code == "") {
				t.Errorf("%s: GET %s = %s, want an error in OpenAI's shape", tt.name, target, rec.Body)
			}
			for name := range rec.Header() {
				if strings.HasPrefix(name, "Access-Control-") {
					t.Errorf("%s: GET %s has %s", tt.name, target, name)
				}
			}
		}
	}
}

// A plain HTTP client, as OpenAI's libraries send requests, lists the models
// of every fake runner through Bield, from the reports the agent makes of
// them (agent/testdata/inference/find.golden.json). Every answer, a 401 and
// a 404 too, says it's Bield's, so an agent never lists Bield as a runner.
func TestModels_openAIClient(t *testing.T) {
	t.Parallel()
	g, opts, st := gatewayOn(t)
	b, err := os.ReadFile(filepath.Join("..", "..", "agent", "testdata", "inference", "find.golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	var found map[string]json.RawMessage
	if err := json.Unmarshal(b, &found); err != nil {
		t.Fatal(err)
	}
	reports := map[string][]string{}
	var want []string
	for i, name := range slices.Sorted(maps.Keys(found)) {
		var run struct {
			Status string `json:"status"`
			Models []struct {
				ID string `json:"id"`
			} `json:"models"`
		}
		if err := json.Unmarshal(found[name], &run); err != nil {
			t.Fatal(err)
		}
		for _, m := range run.Models {
			if run.Status == inference.Up && !slices.Contains(want, m.ID) {
				want = append(want, m.ID)
			}
		}
		// At most 20 runners a machine: the rest on Bield's own.
		key := []string{"laptop", store.HubID}[i/inference.MaxRunners]
		reports[key] = append(reports[key], `{"port":`+strconv.Itoa(10000+i)+`,`+strings.TrimPrefix(strings.TrimSpace(string(found[name])), "{"))
	}
	for key, runners := range reports {
		reportRunners(t, opts, key, runners...)
	}
	slices.Sort(want)

	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	do := func(path, token string) (int, []byte) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = bieldHost
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.Header.Get(api.CSRFHeader) == "" {
			t.Errorf("GET %s = %d without an %s header", path, resp.StatusCode, api.CSRFHeader)
		}
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, b
	}
	token := newToken(t, st, "chat", store.Viewer, bob)
	status, body := do("/v1/models", token)
	var l openAIModels
	if err := json.Unmarshal(body, &l); status != http.StatusOK || err != nil || l.Object != "list" {
		t.Fatalf("GET /v1/models = %d, %v", status, err)
	}
	var got []string
	for _, m := range l.Data {
		got = append(got, m.ID)
	}
	if !slices.Equal(got, want) {
		t.Errorf("GET /v1/models =\n%q\nwant\n%q", got, want)
	}
	for path, want := range map[string]int{
		"/v1/models":         http.StatusUnauthorized,
		"/api/me":            http.StatusOK,
		"/api/nope":          http.StatusNotFound,
		"/v1/models/nothing": http.StatusUnauthorized,
	} {
		if status, _ := do(path, ""); status != want {
			t.Errorf("GET %s with no caller = %d, want %d", path, status, want)
		}
	}
	if status, _ := do("/v1/models/nothing", token); status != http.StatusNotFound {
		t.Errorf("GET /v1/models/nothing = %d, want 404", status)
	}
}
