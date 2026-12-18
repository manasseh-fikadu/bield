// SPDX-License-Identifier: MIT

//go:build !windows

package agent_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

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

// An inferenceMachine is the commands and /proc agent.sh reads: ss prints ss.txt and ps
// prints ps.txt.
type inferenceMachine struct {
	root, bin, proc string
	ss, ps          strings.Builder
	usual           []string
}

func newInferenceMachine(t *testing.T) *inferenceMachine {
	t.Helper()
	requireShell(t)
	root := t.TempDir()
	m := &inferenceMachine{root: root, bin: filepath.Join(root, "bin"), proc: filepath.Join(root, "proc")}
	writeExec(t, filepath.Join(m.bin, "ss"), "#!/bin/sh\ncat '"+root+"/ss.txt'\n")
	writeExec(t, filepath.Join(m.bin, "ps"), "#!/bin/sh\ncat '"+root+"/ps.txt'\n")
	writeExec(t, filepath.Join(m.bin, "docker"), "#!/bin/sh\necho tgi-1\n")
	return m
}

// listen adds a listening socket, with its process when proc has one: "name pid ppid args",
// with _ for a space in the name.
func (m *inferenceMachine) listen(t *testing.T, addr string, port int, proc, cgroup string) {
	t.Helper()
	users := ""
	if f := strings.SplitN(proc, " ", 4); len(f) == 4 {
		users = fmt.Sprintf(` users:(("%s",pid=%s,fd=3))`, strings.ReplaceAll(f[0], "_", " "), f[1])
		fmt.Fprintf(&m.ps, "%7s %7s %s\n", f[1], f[2], f[3])
		if cgroup != "" {
			writeFile(t, filepath.Join(m.proc, f[1], "cgroup"), cgroup+"\n")
		}
	}
	fmt.Fprintf(&m.ss, "LISTEN 0      4096   %s:%d      0.0.0.0:*%s\n", addr, port, users)
}

func (m *inferenceMachine) print(t *testing.T) (inferenceReport, string) {
	t.Helper()
	writeFile(t, filepath.Join(m.root, "ss.txt"), m.ss.String())
	writeFile(t, filepath.Join(m.root, "ps.txt"), m.ps.String())
	cmd := exec.CommandContext(t.Context(), threadsBash(t), "agent.sh", "--inference-print") //nolint:gosec // G204: a bash the test picked.
	cmd.Env = agentEnv(m.root, m.root, "PATH="+m.bin+":"+os.Getenv("PATH"), "INFERENCE_PROC="+m.proc,
		"INFERENCE_PORTS="+strings.Join(m.usual, " "), "VLLM_API_KEY=sk-test", "OPENAI_API_KEY=sk-test")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("agent.sh --inference-print: %v\n%s\n%s", err, out.String(), errb.String())
	}
	if errb.Len() > 0 {
		t.Errorf("agent.sh --inference-print wrote to stderr:\n%s", errb.String())
	}
	if strings.Count(out.String(), "\n") != 1 || strings.Contains(out.String(), "sk-test") {
		t.Errorf("the report is not one line, or has the key in it:\n%s", out.String())
	}
	var r inferenceReport
	dec := json.NewDecoder(strings.NewReader(out.String()))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil || r.V != 1 || r.Runners == nil {
		t.Fatalf("the report is not in the shape of spec 3: %v\n%s", err, out.String())
	}
	return r, out.String()
}

// Each runner of find.txt alone on a usual port, against find.golden.json, with the port left
// out. The ports 8000, 8080 and 5000 of the README are random ports here, since only what the
// runners answer tells them apart.
func TestInference_kinds(t *testing.T) {
	got := map[string]any{}
	for _, r := range readFakeRunners(t) {
		m := newInferenceMachine(t)
		port := r.serve(t)
		m.usual = []string{strconv.Itoa(port)}
		m.listen(t, "0.0.0.0", port, r.proc, r.cgroup)
		rep, out := m.print(t)
		if strings.HasPrefix(r.name, "skip-") {
			if len(rep.Runners) != 0 || rep.LeftOut != 0 {
				t.Errorf("%s is not a runner, but the report says:\n%s", r.name, out)
			}
			continue
		}
		if len(rep.Runners) != 1 || rep.Runners[0].Port != port {
			t.Errorf("%s: want one runner on %d:\n%s", r.name, port, out)
			continue
		}
		rep.Runners[0].Port = 0
		if u, err := user.Current(); err == nil && rep.Runners[0].UnitUser == u.Username {
			rep.Runners[0].UnitUser = "USER"
		}
		got[r.name] = rep.Runners[0]
	}
	path := filepath.Join(inferenceData, "find.golden.json")
	pretty, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if *update {
		if err := os.WriteFile(path, append(pretty, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	raw, err := os.ReadFile(path) //nolint:gosec // G304: a golden file in testdata.
	if err != nil {
		t.Fatalf("%v (go test -update makes it)", err)
	}
	var want, have any
	if json.Unmarshal(raw, &want) != nil || json.Unmarshal(pretty, &have) != nil || !reflect.DeepEqual(have, want) {
		t.Errorf("the runners differ from %s:\ngot:\n%s", path, pretty)
	}
}

// Which ports are probed: a runner's process on any port, any process on a usual port, and
// neither a runner's own helpers nor a port only on another address.
func TestInference_candidates(t *testing.T) {
	m := newInferenceMachine(t)
	openai := &fakeRunner{name: "openai", routes: map[string]fakeRoute{
		"/v1/models": {200, `{"object":"list","data":[{"id":"m","owned_by":"someone"}]}`},
	}}
	port := func() int { return openai.serve(t) }
	usual, hidden, runner, helper, other, lan, v6 := port(), port(), port(), port(), port(), port(), port()
	closed := httptest.NewServer(http.NotFoundHandler())
	dead := portOf(closed.Listener.Addr())
	closed.Close()
	for _, p := range []int{usual, hidden, lan, v6, dead} {
		m.usual = append(m.usual, strconv.Itoa(p))
	}
	m.listen(t, "127.0.0.1", usual, "python3 201 1 python3 serve.py --api-key sk-test", "")
	m.listen(t, "[::1]", usual, "", "")
	m.listen(t, "*", hidden, "", "")
	m.listen(t, "127.0.0.1", runner, "ollama 202 1 /usr/bin/ollama serve --api-key=sk-test", "")
	m.listen(t, "127.0.0.1", helper, "llama-server 203 202 /usr/lib/ollama/llama-server --port 40001", "")
	m.listen(t, "127.0.0.1", other, "python3 204 1 python3 -m http.server", "")
	m.listen(t, "192.168.1.5", lan, "", "")
	// Only on IPv6, so probed on ::1, where the fake isn't.
	m.listen(t, "[::]", v6, "", "")
	m.listen(t, "127.0.0.1", dead, "", "")
	rep, out := m.print(t)
	want := map[int]string{usual: "loopback 201 python3", hidden: "all 0 ", runner: "loopback 202 ollama"}
	gotPorts := map[int]string{}
	for _, r := range rep.Runners {
		gotPorts[r.Port] = fmt.Sprintf("%s %d %s", r.Bind, r.PID, r.Process)
	}
	if !reflect.DeepEqual(gotPorts, want) {
		t.Errorf("runners = %v, want %v\n%s", gotPorts, want, out)
	}
}

// At most 30 ports probed and 20 runners kept, the rest counted in leftOut, and at most 200
// models each.
func TestInference_limits(t *testing.T) {
	m := newInferenceMachine(t)
	var list strings.Builder
	for i := range 205 {
		fmt.Fprintf(&list, `%s{"id":"m%d","owned_by":"someone"}`, map[bool]string{true: ",", false: ""}[i > 0], i)
	}
	big := &fakeRunner{name: "big", routes: map[string]fakeRoute{"/v1/models": {200, `{"data":[` + list.String() + `]}`}}}
	for range 32 {
		p := big.serve(t)
		m.usual = append(m.usual, strconv.Itoa(p))
		m.listen(t, "127.0.0.1", p, "", "")
	}
	rep, out := m.print(t)
	if len(rep.Runners) != 20 || rep.LeftOut != 10 {
		t.Fatalf("%d runners and %d left out, want 20 and 10:\n%.500s", len(rep.Runners), rep.LeftOut, out)
	}
	for _, r := range rep.Runners {
		if len(r.Models) != 200 || r.Models[199].ID != "m199" {
			t.Errorf("port %d has %d models, want the first 200", r.Port, len(r.Models))
		}
	}
}

// macOS: the ports come from lsof, which writes a space in a name as \x20, and there are no
// units or containers.
func TestInference_macOS(t *testing.T) {
	m := newInferenceMachine(t)
	port := (&fakeRunner{name: "lmstudio", routes: map[string]fakeRoute{
		"/v1/models": {200, "lmstudio/models.json"}, "/api/v0/models": {200, "lmstudio/api-v0-models.json"},
	}}).serve(t)
	writeExec(t, filepath.Join(m.bin, "uname"), "#!/bin/sh\necho Darwin\n")
	writeExec(t, filepath.Join(m.bin, "lsof"), fmt.Sprintf(`#!/bin/sh
cat <<'EOF'
COMMAND     PID   USER   FD   TYPE             DEVICE SIZE/OFF NODE NAME
LM\x20Studio 301   me     40u  IPv4 0x1234567890abcdef      0t0  TCP 127.0.0.1:%d (LISTEN)
ControlCe   302   me     10u  IPv6 0x1234567890abcdee      0t0  TCP *:7000 (LISTEN)
EOF
`, port))
	writeFile(t, filepath.Join(m.proc, "301", "cgroup"), "0::/system.slice/lmstudio.service\n")
	m.ps.WriteString("    301       1 /Applications/LM Studio.app/Contents/MacOS/LM Studio\n")
	rep, out := m.print(t)
	if len(rep.Runners) != 1 || rep.Runners[0].Kind != "lmstudio" || rep.Runners[0].Process != "LM Studio" ||
		rep.Runners[0].PID != 301 || rep.Runners[0].Unit != "" || len(rep.Runners[0].Models) != 3 {
		t.Errorf("want LM Studio, its process and no unit:\n%s", out)
	}
}
