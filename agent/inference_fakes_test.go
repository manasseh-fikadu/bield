// SPDX-License-Identifier: MIT

package agent_test

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The fakes the inference tests of agent.sh and agent.ps1 share.

// inferenceReport is what --inference-print prints, as inference.Report in internal/inference.
type inferenceReport struct {
	V       int `json:"v"`
	Runners []struct {
		Port      int    `json:"port,omitempty"`
		Bind      string `json:"bind"`
		Kind      string `json:"kind"`
		Version   string `json:"version,omitempty"`
		Status    string `json:"status"`
		Error     string `json:"error,omitempty"`
		PID       int    `json:"pid,omitempty"`
		Socket    int64  `json:"socket,omitempty"`
		Process   string `json:"process,omitempty"`
		Unit      string `json:"unit,omitempty"`
		UnitUser  string `json:"unitUser,omitempty"`
		Container string `json:"container,omitempty"`
		Models    []struct {
			ID    string `json:"id"`
			State string `json:"state,omitempty"`
			Type  string `json:"type,omitempty"`
			Ctx   int64  `json:"ctx,omitempty"`
			Size  int64  `json:"size,omitempty"`
			Quant string `json:"quant,omitempty"`
		} `json:"models"`
	} `json:"runners"`
	LeftOut int `json:"leftOut"`
}

const inferenceData = "testdata/inference"

// A fakeRunner is one runner of find.txt.
type fakeRunner struct {
	name, proc, cgroup string
	headers            [][2]string
	never              []string
	routes             map[string]fakeRoute
}

type fakeRoute struct {
	status int
	body   string
}

func readFakeRunners(t *testing.T) []*fakeRunner {
	t.Helper()
	f, err := os.Open(filepath.Join(inferenceData, "find.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var all []*fakeRunner
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "" || strings.HasPrefix(line, "#"):
		case strings.HasPrefix(line, "== "):
			name, proc, _ := strings.Cut(line[3:], " ")
			all = append(all, &fakeRunner{name: name, proc: proc, routes: map[string]fakeRoute{}})
		case strings.HasPrefix(line, "H "):
			k, v, _ := strings.Cut(line[2:], ": ")
			all[len(all)-1].headers = append(all[len(all)-1].headers, [2]string{k, v})
		case strings.HasPrefix(line, "never "):
			all[len(all)-1].never = strings.Fields(line[6:])
		case strings.HasPrefix(line, "cgroup "):
			all[len(all)-1].cgroup = strings.ReplaceAll(line[7:], "UID", strconv.Itoa(os.Getuid()))
		default:
			f := strings.SplitN(line, " ", 3)
			status, err := strconv.Atoi(f[1])
			if err != nil || len(f) != 3 {
				t.Fatalf("find.txt: %q", line)
			}
			all[len(all)-1].routes[f[0]] = fakeRoute{status, f[2]}
		}
	}
	return all
}

// serve starts the runner on a port of 127.0.0.1 and returns the port.
func (r *fakeRunner) serve(t *testing.T) int {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet || req.Header.Get("Authorization") != "" || req.URL.RawQuery != "" {
			t.Errorf("%s: got %s %s with Authorization %q", r.name, req.Method, req.URL, req.Header.Get("Authorization"))
		}
		for _, p := range r.never {
			if req.URL.Path == p || strings.HasSuffix(p, "/") && p != "/" && strings.HasPrefix(req.URL.Path, p) {
				t.Errorf("%s: got GET %s, which the README says never to send", r.name, req.URL)
			}
		}
		for _, h := range r.headers {
			w.Header().Set(h[0], h[1])
		}
		rt, ok := r.routes[req.URL.Path]
		if !ok {
			rt, ok = r.routes["*"]
		}
		if !ok {
			http.NotFound(w, req)
			return
		}
		body := rt.body
		if raw, err := os.ReadFile(filepath.Join(inferenceData, body)); err == nil { //nolint:gosec // G304: a sample in testdata.
			body = string(raw)
		}
		switch {
		case strings.HasSuffix(rt.body, ".json") || strings.ContainsAny(rt.body[:1], `{["`):
			w.Header().Set("Content-Type", "application/json")
		case rt.body[0] == '<':
			w.Header().Set("Content-Type", "text/html")
		default:
			w.Header().Set("Content-Type", "text/plain")
		}
		w.WriteHeader(rt.status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return portOf(srv.Listener.Addr())
}

func portOf(a net.Addr) int { return int(netip.MustParseAddrPort(a.String()).Port()) }

// inferenceBeat is the heartbeat's inference field, as inference.Beat in internal/inference.
type inferenceBeat struct {
	V    int    `json:"v"`
	Hash string `json:"hash"`
}

// inferenceHub answers heartbeats and runner reports as Bield does: every answer to a heartbeat
// says whether finding runners is on, and while it is, a heartbeat whose hash isn't that of the
// last report taken asks for a report. An older hub says nothing about runners and has no route.
type inferenceHub struct {
	mu         sync.Mutex
	find       bool
	older      bool
	refuse     int    // the status of every heartbeat's answer, with no inference key, when not 0
	status     int    // the answer to a report
	hash       string // of the last report taken
	ports      string // the extra ports in every answer to a heartbeat, such as 9000,9001, when not ""
	heartbeats [][]byte
	reports    [][]byte
	// While slowPost is set, the hub keeps a report as it comes in but waits 4 s, longer than
	// between heartbeats, before it answers.
	slowPost bool
}

func newInferenceHub(t *testing.T) (*inferenceHub, string) {
	t.Helper()
	h := &inferenceHub{status: http.StatusOK}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		h.mu.Lock()
		defer h.mu.Unlock()
		kept := false
		if r.URL.Path == "/api/agent/inference" && h.slowPost {
			h.reports = append(h.reports, b)
			kept = true
			h.mu.Unlock()
			select {
			case <-time.After(4 * time.Second):
			case <-r.Context().Done():
			}
			h.mu.Lock()
		}
		switch {
		case r.URL.Path == "/api/agent/heartbeat":
			h.heartbeats = append(h.heartbeats, b)
			if h.refuse != 0 {
				w.WriteHeader(h.refuse)
				_, _ = io.WriteString(w, `{"error":"this agent's secret isn't one Bield knows"}`)
				return
			}
			if h.older {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			var hb struct {
				Inference *inferenceBeat `json:"inference"`
			}
			_ = json.Unmarshal(b, &hb)
			report := h.find && hb.Inference != nil && hb.Inference.V == 1 && (h.hash == "" || h.hash != hb.Inference.Hash)
			answer := fmt.Sprintf(`"enabled":%t`, h.find)
			if report {
				answer += `,"report":true`
			}
			if h.find && h.ports != "" {
				answer += `,"ports":[` + h.ports + `]`
			}
			_, _ = io.WriteString(w, `{"inference":{`+answer+`}}`)
		case r.URL.Path == "/api/agent/inference" && !h.older:
			if !kept {
				h.reports = append(h.reports, b)
			}
			if !h.find {
				w.WriteHeader(http.StatusConflict)
				_, _ = io.WriteString(w, `{"error":"Bield isn't finding model runners","inference":{"enabled":false}}`)
				return
			}
			if h.status/100 == 2 {
				h.hash = sha(b)
			}
			w.WriteHeader(h.status)
			if h.status == http.StatusBadRequest {
				_, _ = io.WriteString(w, `{"error":"a runner's status must be up, needs-key, stopped or error","inference":{"enabled":true}}`)
				return
			}
			_, _ = io.WriteString(w, `{"inference":{"enabled":true}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return h, srv.URL
}

func (h *inferenceHub) set(f func(h *inferenceHub)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	f(h)
}

func (h *inferenceHub) counts() (heartbeats, reports int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.heartbeats), len(h.reports)
}

func (h *inferenceHub) report(i int) []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.reports[i]
}

func (h *inferenceHub) heartbeat(i int) []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.heartbeats[i]
}

// A countedRunner is a runner like OpenAI's API on a port of 127.0.0.1 that counts the requests
// it gets, and takes 1.5 s to answer each one while slow is set.
type countedRunner struct {
	port int
	got  atomic.Int64
	slow atomic.Bool
}

func newCountedRunner(t *testing.T, models string) *countedRunner {
	t.Helper()
	r := &countedRunner{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.got.Add(1)
		if r.slow.Load() {
			select {
			case <-time.After(1500 * time.Millisecond):
			case <-req.Context().Done():
				return
			}
		}
		if req.URL.Path != "/v1/models" {
			http.NotFound(w, req)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[`+models+`]}`)
	}))
	t.Cleanup(srv.Close)
	r.port = portOf(srv.Listener.Addr())
	return r
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func sha(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// checkReport fails the test unless out, what the agent printed for --inference-print, is a
// report in the shape of spec 3 on one line, and stderr is empty, and returns the report.
func checkReport(t *testing.T, what, out, stderr string) inferenceReport {
	t.Helper()
	if stderr != "" {
		t.Errorf("%s wrote to stderr:\n%s", what, stderr)
	}
	if strings.Count(out, "\n") != 1 || !strings.HasSuffix(out, "\n") || strings.Contains(out, "sk-test") {
		t.Errorf("the report of %s is not one line, or has the key in it:\n%s", what, out)
	}
	// Bield shows a runner's error to viewers, so the agent sends none: one could name ports,
	// processes, paths or arguments.
	if strings.Contains(out, `"error":`) {
		t.Errorf("the report of %s has an error in it:\n%s", what, out)
	}
	var r inferenceReport
	dec := json.NewDecoder(strings.NewReader(out))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil || r.V != 1 || r.Runners == nil {
		t.Fatalf("the report of %s is not in the shape of spec 3: %v\n%s", what, err, out)
	}
	return r
}
