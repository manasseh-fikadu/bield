package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/api/apitest"
	"github.com/manasseh-fikadu/bield/internal/cli"
	"github.com/manasseh-fikadu/bield/internal/inference"
	"github.com/manasseh-fikadu/bield/internal/settings"
	"github.com/manasseh-fikadu/bield/internal/ssh"
	"github.com/manasseh-fikadu/bield/internal/ssh/sshtest"
	"github.com/manasseh-fikadu/bield/internal/store"
)

func newInferenceHub(t *testing.T, find bool) *apitest.Server {
	t.Helper()
	s := apitest.New(t, func(o *api.Options) {
		o.Inference = inference.NewStore()
	})
	if _, _, err := s.Options.Settings.Update(t.Context(), func(st *settings.Settings) error {
		st.Inference.Find = find
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !find {
		return s
	}
	now := time.Now()
	hubReport := `{"v":1,"runners":[{"port":11434,"bind":"loopback","kind":"ollama","status":"up","process":"ollama","models":[` +
		`{"id":"llama3.2:3b","state":"available","type":"text"},` +
		`{"id":"mistral-nemo:12b-instruct-2407-q4_K_M","state":"available","type":"text"},` +
		`{"id":"deepseek-r1:14b-qwen-distill-q4_K_M","state":"available","type":"text"},` +
		`{"id":"nomic-embed-text:latest","state":"available","type":"embedding"},` +
		`{"id":"qwen2.5-coder:32b-instruct-q4_K_M","state":"loaded","type":"text"}` +
		`]}],"leftOut":3}`
	if err := s.Options.Inference.Report(store.HubID, []byte(hubReport), now); err != nil {
		t.Fatal(err)
	}
	laptopReport := `{"v":1,"runners":[` +
		`{"port":8000,"bind":"all","kind":"vllm","status":"needs-key","process":"vllm","models":[{"id":"qwen3:8b","state":"available","type":"text"}]},` +
		`{"port":8080,"bind":"loopback","kind":"llama-server","status":"error","error":"HTTP 502 from /v1/models","process":"llama-server","models":[]}` +
		`],"leftOut":0}`
	if err := s.Options.Inference.Report("laptop", []byte(laptopReport), now); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRun_inference(t *testing.T) {
	t.Parallel()
	// With finding turned off, the table explains why there are no runners.
	off := newInferenceHub(t, false)
	run(t, off, apitest.LaptopIP, "inference").want(t, 0, "Finding model runners is turned off.", "")

	s := newInferenceHub(t, true)
	r := run(t, s, apitest.LaptopIP, "inference")
	r.want(t, 0, "STATE", "")
	// Every model on a multi-model runner gets its own row without truncation.
	for _, want := range []string{
		"Ollama",
		"llama3.2:3b",
		"mistral-nemo:12b-instruct-2407-q4_K_M",
		"deepseek-r1:14b-qwen-distill-q4_K_M",
		"nomic-embed-text:latest",
		"qwen2.5-coder:32b-instruct-q4_K_M",
		"loaded",
		"vLLM",
		"qwen3:8b",
		"available",
		"llama.cpp",
		"HTTP 502 from /v1/models",
		"3 more left out",
	} {
		r.want(t, 0, want, "")
	}
	// Each of the 5 Ollama models, 1 vLLM model, and 1 error runner with no models gets its own row.
	if rows := len(strings.Split(strings.TrimSpace(r.stdout), "\n")) - 1; rows != 8 {
		// 7 data rows + 1 leftOut line below the table.
		t.Errorf("inference output has %d lines after header, want 8:\n%s", rows, r.stdout)
	}
	// Runner with no models shows "-" for MODEL and STATE.
	var foundErrorRow bool
	for line := range strings.SplitSeq(r.stdout, "\n") {
		if strings.Contains(line, "llama.cpp") {
			foundErrorRow = true
			if !strings.Contains(line, "error (HTTP 502 from /v1/models)") {
				t.Errorf("error runner row = %q, want error detail", line)
			}
			fields := strings.Fields(line)
			if len(fields) < 2 || fields[len(fields)-2] != "-" || fields[len(fields)-1] != "-" {
				t.Errorf("error runner row fields = %q, want trailing - -", fields)
			}
		}
	}
	if !foundErrorRow {
		t.Errorf("inference output missing llama.cpp error row:\n%s", r.stdout)
	}

	// A viewer can read runners and models too.
	r = run(t, s, apitest.PhoneIP, "inference", "--device", "laptop")
	r.want(t, 0, "qwen3:8b", "")
	r.want(t, 0, "HTTP 502 from /v1/models", "")
	if strings.Contains(r.stdout, "llama3.2:3b") || strings.Contains(r.stdout, "more left out") {
		t.Errorf("inference --device laptop = %q, want only laptop's runners", r.stdout)
	}

	// --json returns the API payload.
	r = run(t, s, apitest.LaptopIP, "inference", "--json")
	r.want(t, 0, `"find": true`, "")
	r.want(t, 0, `"qwen2.5-coder:32b-instruct-q4_K_M"`, "")
	r.want(t, 0, `"HTTP 502 from /v1/models"`, "")
	r.want(t, 0, `"count": 3`, "")

	run(t, s, apitest.LaptopIP, "inference", "--device", "no-such-device").want(t, cli.ExitNotFound, "", "")
}

func TestMCP_inference(t *testing.T) {
	t.Parallel()
	s := newInferenceHub(t, true)
	if tools := toolNames(t, connectMCP(t, s, apitest.LaptopIP, "")); tools["inference"] == nil || tools["inference_start"] != nil || tools["inference_stop"] != nil {
		t.Fatalf("tools without --allow-changes should have inference only (not start/stop)")
	}
	if tools := toolNames(t, connectMCP(t, s, apitest.LaptopIP, "", "--allow-changes")); tools["inference_start"] == nil || tools["inference_stop"] == nil {
		t.Fatalf("tools with --allow-changes missing inference_start or inference_stop")
	}
	cs := connectMCP(t, s, apitest.LaptopIP, "")
	if text, isErr := callTool(t, cs, "inference", map[string]any{"device": "bield"}); isErr || !strings.Contains(text, "llama3.2:3b") || strings.Contains(text, "qwen3:8b") {
		t.Errorf("inference = %q, error %v", text, isErr)
	}
}

type inferenceActionHub struct {
	*apitest.Server
	mu   sync.Mutex
	cmds []string
}

func newInferenceActionHub(t *testing.T) *inferenceActionHub {
	t.Helper()
	storeInf, sshd := inference.NewStore(), sshtest.New()
	t.Cleanup(sshd.Close)
	dial := sshtest.Route(map[string]*sshtest.Server{"127.0.0.1": sshd})
	h := &inferenceActionHub{Server: apitest.New(t, func(o *api.Options) {
		o.Inference = storeInf
		o.SSH = ssh.NewManager(ssh.Options{KeyDir: t.TempDir(), Store: o.Store, Tailnet: o.Snapshot, Dial: dial, DialLocal: dial})
	})}
	t.Cleanup(func() {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		h.Options.SSH.Run(ctx)
	})
	if _, _, err := h.Options.Settings.Update(t.Context(), func(st *settings.Settings) error {
		st.Inference.Find = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	key, err := h.Options.SSH.Key()
	if err != nil {
		t.Fatal(err)
	}
	sshd.Authorize(key.PublicKey())
	sshd.Handle(func(x *sshtest.Exec) int {
		h.mu.Lock()
		h.cmds = append(h.cmds, x.Command)
		h.mu.Unlock()
		return 0
	})
	if _, err := h.Options.SSH.SetUp(t.Context(), "bield", "alice", 22, apitest.Alice); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	report := `{"v":1,"runners":[` +
		`{"port":11434,"bind":"loopback","kind":"ollama","status":"up","unit":"ollama.service","unitUser":"alice","models":[{"id":"llama3.2:3b","state":"loaded","type":"text"}]},` +
		`{"port":8080,"bind":"loopback","kind":"llama-server","status":"up","process":"llama-server","models":[]}` +
		`],"leftOut":0}`
	if err := h.Options.Inference.Report(store.HubID, []byte(report), now); err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *inferenceActionHub) ranStopStart(t *testing.T) {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	joined := strings.Join(h.cmds, "\n")
	if !strings.Contains(joined, "ollama.service") || !strings.Contains(joined, "alice") || !strings.Contains(joined, "stop") || !strings.Contains(joined, "start") {
		t.Errorf("SSH commands = %q, want ollama.service with user alice stopped and started", joined)
	}
}

func TestRun_inferenceStartStop(t *testing.T) {
	t.Parallel()
	off := newInferenceHub(t, false)
	run(t, off, apitest.LaptopIP, "inference", "stop", "bield", "Ollama", "--yes").want(t, cli.ExitNotFound, "", "finding model runners is turned off")

	h := newInferenceActionHub(t)

	// stop requires --yes.
	run(t, h.Server, apitest.LaptopIP, "inference", "stop", "bield", "Ollama").want(t, cli.ExitUsage, "", "inference stop interrupts a running service; add --yes")

	// Viewers cannot start or stop runners (and get 403 even though unit/port are secret).
	run(t, h.Server, apitest.PhoneIP, "inference", "stop", "bield", "ollama.service", "--yes").want(t, cli.ExitDenied, "", "only admins")
	run(t, h.Server, apitest.PhoneIP, "inference", "start", "bield", "ollama.service").want(t, cli.ExitDenied, "", "only admins")

	// Unknown runner returns not found.
	run(t, h.Server, apitest.LaptopIP, "inference", "stop", "bield", "no-such-runner", "--yes").want(t, cli.ExitNotFound, "", "no model runner")

	// Stop by runner name (sends unit + unitUser back), then start by unit name with --json.
	run(t, h.Server, apitest.LaptopIP, "inference", "stop", "bield", "Ollama", "--yes").want(t, 0, "Stopped Ollama (ollama.service) on bield", "")
	r := run(t, h.Server, apitest.LaptopIP, "inference", "start", "bield", "ollama.service", "--json")
	r.want(t, 0, `"action": "start"`, "")
	r.want(t, 0, `"control": "service"`, "")
	r.want(t, 0, `"name": "ollama.service"`, "")
	h.ranStopStart(t)

	// Stopping a runner that is neither a service nor a container is refused by the server.
	run(t, h.Server, apitest.LaptopIP, "inference", "stop", "bield", "8080", "--yes").want(t, cli.ExitFailed, "", "isn't a systemd service or Docker container")
}

func TestRun_inferenceStartStop_containerPayloadAndAmbiguous(t *testing.T) {
	t.Parallel()
	var gotPath string
	var gotBody api.InferenceAction
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/me":
			_ = json.NewEncoder(w).Encode(api.Me{Role: api.RoleAdmin, Login: "alice@example.com"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/snapshot":
			_ = json.NewEncoder(w).Encode(api.Snapshot{Devices: []api.Device{{ID: "gpu", Name: "gpu"}}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/inference":
			_ = json.NewEncoder(w).Encode(api.InferenceList{
				Find: true,
				Runners: []api.InferenceRunner{
					{Device: "gpu", DeviceName: "gpu", Name: "Ollama", Kind: "ollama", Status: "up", Port: 11434, Container: "ollama-gpu", Control: api.InferenceControlContainer},
					{Device: "gpu", DeviceName: "gpu", Name: "Ollama 2", Kind: "ollama", Status: "up", Port: 11435, Container: "ollama-gpu"},
				},
			})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/devices/gpu/inference/"):
			gotPath = r.URL.Path
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			_ = json.NewEncoder(w).Encode(api.InferenceActionResult{Runner: "Ollama", Control: api.InferenceControlContainer, Name: gotBody.Container})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	// Shared container name matches two runners and is refused cleanly.
	var stdout, stderr bytes.Buffer
	env := cli.Env{Stdout: &stdout, Stderr: &stderr, HTTP: srv.Client()}
	if code := cli.Run(t.Context(), env, []string{"--url", srv.URL, "inference", "stop", "gpu", "ollama-gpu", "--yes"}); code != cli.ExitUsage || !strings.Contains(stderr.String(), "matches several") {
		t.Fatalf("ambiguous match = %d stderr=%q, want %d mentioning matches several", code, stderr.String(), cli.ExitUsage)
	}
	// Exact runner name resolves uniquely and sends the container name back.
	stdout.Reset()
	stderr.Reset()
	if code := cli.Run(t.Context(), env, []string{"--url", srv.URL, "inference", "stop", "gpu", "Ollama", "--yes"}); code != 0 || !strings.Contains(stdout.String(), "Stopped Ollama (ollama-gpu) on gpu") {
		t.Fatalf("stop container = %d stdout=%q stderr=%q, want 0", code, stdout.String(), stderr.String())
	}
	if gotPath != "/api/devices/gpu/inference/11434/stop" || gotBody != (api.InferenceAction{Container: "ollama-gpu"}) {
		t.Errorf("POST %s body=%+v, want /api/devices/gpu/inference/11434/stop {Container:ollama-gpu}", gotPath, gotBody)
	}
}

func TestMCP_inferenceStartStop(t *testing.T) {
	t.Parallel()
	h := newInferenceActionHub(t)
	cs := connectMCP(t, h.Server, apitest.LaptopIP, "", "--allow-changes")
	if text, isErr := callTool(t, cs, "inference_stop", map[string]any{"device": "bield", "runner": "Ollama"}); isErr || !strings.Contains(text, `"action": "stop"`) || !strings.Contains(text, `"name": "ollama.service"`) {
		t.Fatalf("inference_stop = %q, error %v", text, isErr)
	}
	if text, isErr := callTool(t, cs, "inference_start", map[string]any{"device": "bield", "runner": "11434"}); isErr || !strings.Contains(text, `"action": "start"`) {
		t.Fatalf("inference_start = %q, error %v", text, isErr)
	}
	h.ranStopStart(t)
}
