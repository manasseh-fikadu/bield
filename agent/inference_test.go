// SPDX-License-Identifier: MIT

//go:build !windows

package agent_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// An inferenceMachine is the commands and /proc agent.sh reads: ss prints ss.txt, and adds a
// line to ss.calls each time, ps prints ps.txt, and systemctl lists the units of units-system.txt
// and units-user.txt, "name state active" lines.
type inferenceMachine struct {
	root, bin, proc string
	ss, ps          strings.Builder
	units           map[string]*strings.Builder
	usual           []string
}

func newInferenceMachine(t *testing.T) *inferenceMachine {
	t.Helper()
	requireShell(t)
	root := t.TempDir()
	m := &inferenceMachine{root: root, bin: filepath.Join(root, "bin"), proc: filepath.Join(root, "proc"),
		units: map[string]*strings.Builder{"system": {}, "user": {}}}
	writeExec(t, filepath.Join(m.bin, "ss"), "#!/bin/sh\necho >> '"+root+"/ss.calls'\ncat '"+root+"/ss.txt'\n")
	writeExec(t, filepath.Join(m.bin, "ps"), "#!/bin/sh\ncat '"+root+"/ps.txt'\n")
	writeExec(t, filepath.Join(m.bin, "docker"), "#!/bin/sh\ngrep -q docker-proxy '"+root+"/ps.txt' && echo \"tgi-1|0.0.0.0:${3#publish=}->80/tcp\"\n")
	writeExec(t, filepath.Join(m.bin, "systemctl"), `#!/bin/sh
scope=system
case "$1" in --user) scope=user ;; esac
shift
f="`+root+`/units-$scope.txt"
case "$1" in
  list-unit-files) awk '{ print $1, $2, "enabled" }' "$f" 2>/dev/null ;;
  is-active)
    shift
    for u; do s=$(awk -v u="$u" '$1 == u { print $3 }' "$f" 2>/dev/null); echo "${s:-inactive}"; done
    ;;
esac
`)
	return m
}

// unit adds a systemd unit of the system or the agent's user, with the state of its file, such
// as enabled or masked, and whether it is active.
func (m *inferenceMachine) unit(scope, name, state, active string) {
	fmt.Fprintf(m.units[scope], "%s %s %s\n", name, state, active)
}

// write leaves the machine's commands their output.
func (m *inferenceMachine) write(t *testing.T) {
	t.Helper()
	writeFile(t, filepath.Join(m.root, "ss.txt"), m.ss.String())
	writeFile(t, filepath.Join(m.root, "ps.txt"), m.ps.String())
	for scope, b := range m.units {
		writeFile(t, filepath.Join(m.root, "units-"+scope+".txt"), b.String())
	}
}

// env is what agent.sh runs with on the machine.
func (m *inferenceMachine) env(extra ...string) []string {
	return agentEnv(m.root, filepath.Join(m.root, "state"), append([]string{"PATH=" + m.bin + ":" + os.Getenv("PATH"),
		"INFERENCE_PROC=" + m.proc, "INFERENCE_PORTS=" + strings.Join(m.usual, " "), "VLLM_API_KEY=sk-test", "OPENAI_API_KEY=sk-test"}, extra...)...)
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
	m.write(t)
	cmd := exec.CommandContext(t.Context(), threadsBash(t), "agent.sh", "--inference-print") //nolint:gosec // G204: a bash the test picked.
	cmd.Env = m.env()
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("agent.sh --inference-print: %v\n%s\n%s", err, out.String(), errb.String())
	}
	return checkReport(t, "agent.sh --inference-print", out.String(), errb.String()), out.String()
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

// At most 30 ports probed and 20 runners kept, and at most 200 models each, with the runners and
// models left out counted in leftOut: 10 runners and 5 models of each of the 20.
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
	if len(rep.Runners) != 20 || rep.LeftOut != 10+20*5 {
		t.Fatalf("%d runners and %d left out, want 20 and %d:\n%.500s", len(rep.Runners), rep.LeftOut, 10+20*5, out)
	}
	for _, r := range rep.Runners {
		if len(r.Models) != 200 || r.Models[199].ID != "m199" {
			t.Errorf("port %d has %d models, want the first 200", r.Port, len(r.Models))
		}
	}
}

// One runner with 250 models, of which the same one twice and one with no plain ID, which aren't
// left out but aren't models: 200 sent and 50 left out.
func TestInference_modelsLeftOut(t *testing.T) {
	m := newInferenceMachine(t)
	list := []string{`{"id":"m0","owned_by":"someone"}`, `{"id":"bad\u0001","owned_by":"someone"}`}
	for i := range 250 {
		list = append(list, fmt.Sprintf(`{"id":"m%d","owned_by":"someone"}`, i))
	}
	p := (&fakeRunner{name: "big", routes: map[string]fakeRoute{"/v1/models": {200, `{"data":[` + strings.Join(list, ",") + `]}`}}}).serve(t)
	m.usual = []string{strconv.Itoa(p)}
	m.listen(t, "127.0.0.1", p, "", "")
	rep, out := m.print(t)
	if len(rep.Runners) != 1 || len(rep.Runners[0].Models) != 200 || rep.LeftOut != 50 {
		t.Fatalf("want 1 runner with 200 models and 50 left out:\n%.500s", out)
	}
	if got := rep.Runners[0].Models[199].ID; got != "m199" {
		t.Errorf("the last model = %q, want m199", got)
	}
}

// The runner units of systemd that are there but not running, of the system and of the agent's
// user, are "stopped" with their kind's usual port, unless a runner found has that unit or port.
// Templates, masked units and other units aren't listed, nor are units that are running.
func TestInference_stoppedUnits(t *testing.T) {
	m := newInferenceMachine(t)
	openai := &fakeRunner{name: "openai", routes: map[string]fakeRoute{
		"/v1/models": {200, `{"object":"list","data":[{"id":"m","owned_by":"someone"}]}`},
	}}
	port := openai.serve(t)
	m.usual = []string{strconv.Itoa(port)}
	m.listen(t, "127.0.0.1", port, "text-generation 401 1 text-generation-launcher --port 3000", "0::/system.slice/tgi.service")
	m.unit("system", "ollama.service", "enabled", "inactive")
	m.unit("system", "vllm-qwen.service", "enabled", "failed")
	m.unit("system", "sglang.service", "enabled", "active")
	m.unit("system", "llama-server@.service", "static", "inactive")
	m.unit("system", "localai.service", "masked", "inactive")
	m.unit("system", "sshd.service", "enabled", "inactive")
	m.unit("system", "tgi.service", "enabled", "inactive")
	// The same port as Ollama's unit above.
	m.unit("system", "ollama-2.service", "disabled", "inactive")
	m.unit("user", "koboldcpp.service", "enabled", "inactive")
	rep, out := m.print(t)
	me := ""
	if u, err := user.Current(); err == nil {
		me = u.Username
	}
	got := map[string]string{}
	for _, r := range rep.Runners {
		if len(r.Models) != 0 && r.Status == "stopped" {
			t.Errorf("stopped runner %s has models:\n%s", r.Unit, out)
		}
		got[r.Unit+" "+r.UnitUser] = fmt.Sprintf("%s %d %s %s", r.Kind, r.Port, r.Status, r.Bind)
	}
	want := map[string]string{
		"tgi.service ":            fmt.Sprintf("openai %d up loopback", port),
		"ollama.service ":         "ollama 11434 stopped ",
		"vllm-qwen.service ":      "vllm 8000 stopped ",
		"koboldcpp.service " + me: "koboldcpp 5001 stopped ",
	}
	// ollama-2.service, which has the port of ollama.service.
	if !reflect.DeepEqual(got, want) || rep.LeftOut != 1 {
		t.Errorf("runners = %v, want %v, and 1 left out\n%s", got, want, out)
	}
}

// Runners whose process the agent can't see, since it isn't root: ss still says each socket's
// cgroup and inode, and Docker says which container publishes a port. Docker's own service is never the
// runner's, since stopping it would stop every container.
func TestInference_withoutRoot(t *testing.T) {
	t.Parallel()
	id := strings.Repeat("0123456789abcdef", 4)
	me, uid := "", strconv.Itoa(os.Getuid())
	if u, err := user.Current(); err == nil {
		me = u.Username
	}
	for _, tt := range []struct {
		name, socket, docker string
		// want is the unit, its user and the container.
		want string
	}{
		{name: "a system service", socket: "uid:997 ino:7 sk:1 cgroup:/system.slice/ollama.service <->", want: "ollama.service||"},
		{name: "a user's service", socket: "uid:" + uid + " ino:7 sk:1 cgroup:/user.slice/user-" + uid + ".slice/user@" + uid + ".service/app.slice/ollama.service <->", want: "ollama.service|" + me + "|"},
		{name: "a published port", socket: "ino:7 sk:e cgroup:/system.slice/docker.service <->", docker: "ollama|127.0.0.1:PORT->11434/tcp", want: "||ollama"},
		{name: "a published port on every address", socket: "ino:7 sk:e cgroup:/system.slice/docker.service v6only:1 <->", docker: "ollama|0.0.0.0:PORT->11434/tcp, [::]:PORT->11434/tcp", want: "||ollama"},
		{name: "a port of a published range", socket: "ino:7 sk:e cgroup:/system.slice/docker.service <->", docker: "ollama|0.0.0.0:1-65535->1-65535/tcp", want: "||ollama"},
		{name: "Docker from a snap", socket: "ino:7 sk:e cgroup:/system.slice/snap.docker.dockerd.service <->", docker: "ollama|127.0.0.1:PORT->11434/tcp", want: "||ollama"},
		{name: "a container on the host's network", socket: "ino:7 sk:e cgroup:/system.slice/docker-" + id + ".scope <->", want: "||" + id[:12]},
		{name: "a container that Docker doesn't name", socket: "ino:7 sk:e cgroup:/system.slice/docker.service <->", want: "||"},
		{name: "an ss that doesn't say the cgroup", socket: "ino:7 sk:e <->", docker: "ollama|127.0.0.1:PORT->11434/tcp", want: "||ollama"},
		{name: "a container on another address", socket: "ino:7 sk:e <->", docker: "web|192.168.1.5:PORT->80/tcp\nother|10.127.0.1:PORT->80/tcp\ndns|0.0.0.0:PORT->53/udp", want: "||"},
		{name: "a container on another loopback address", socket: "ino:7 sk:e <->", docker: "other|127.0.0.2:PORT->11434/tcp\nsix|[::1]:PORT->11434/tcp", want: "||"},
		{name: "the second container has it", socket: "ino:7 sk:e cgroup:/system.slice/docker.service <->", docker: "web|127.0.0.2:PORT->80/tcp\nollama|127.0.0.1:PORT->11434/tcp", want: "||ollama"},
		{name: "no service", socket: "uid:1001 ino:7 sk:1 cgroup:/user.slice/user-1001.slice/session-3.scope <->", want: "||"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := newInferenceMachine(t)
			port := (&fakeRunner{name: "ollama", routes: map[string]fakeRoute{
				"/": {200, "ollama/root.txt"}, "/api/tags": {200, "ollama/api-tags.json"},
				"/api/ps": {200, "ollama/api-ps.json"}, "/v1/models": {200, "ollama/v1-models.json"},
			}}).serve(t)
			m.usual = []string{strconv.Itoa(port)}
			fmt.Fprintf(&m.ss, "LISTEN 0      4096   127.0.0.1:%d      0.0.0.0:* %s\n", port, tt.socket)
			writeFile(t, filepath.Join(m.root, "docker.txt"), strings.ReplaceAll(tt.docker, "PORT", strconv.Itoa(port))+"\n")
			writeExec(t, filepath.Join(m.bin, "docker"), "#!/bin/sh\ncat '"+m.root+"/docker.txt'\n")
			rep, out := m.print(t)
			if len(rep.Runners) != 1 || rep.Runners[0].Kind != "ollama" || rep.Runners[0].PID != 0 || rep.Runners[0].Socket != 7 {
				t.Fatalf("want Ollama with no process, on socket 7:\n%s", out)
			}
			if r := rep.Runners[0]; r.Unit+"|"+r.UnitUser+"|"+r.Container != tt.want {
				t.Errorf("unit, user and container = %q, want %q", r.Unit+"|"+r.UnitUser+"|"+r.Container, tt.want)
			}
		})
	}
}

// Two programs can have the same port on different loopback addresses. The runner is the one that
// answers on 127.0.0.1, whichever ss lists first, and whether the agent sees its process or not.
func TestInference_sharedPort(t *testing.T) {
	t.Parallel()
	const (
		others = `LISTEN 0 4096 127.0.0.2:PORT 0.0.0.0:* users:(("other",pid=501,fd=3)) ino:5 cgroup:/system.slice/other.service <->
LISTEN 0 4096 [::1]:PORT [::]:* users:(("six",pid=502,fd=3)) ino:6 cgroup:/system.slice/six.service v6only:1 <->
`
		hidden  = "LISTEN 0 4096 127.0.0.1:PORT 0.0.0.0:* uid:997 ino:8 cgroup:/system.slice/ollama.service <->\n"
		visible = `LISTEN 0 4096 127.0.0.1:PORT 0.0.0.0:* users:(("ollama",pid=503,fd=3)) ino:9 cgroup:/system.slice/ollama.service <->` + "\n"
		every   = "LISTEN 0 4096 0.0.0.0:PORT 0.0.0.0:* uid:997 ino:8 cgroup:/system.slice/ollama.service <->\n"
	)
	for name, tt := range map[string]struct {
		ss, want string
	}{
		"hidden, listed last":     {others + hidden, "0  ollama.service 8"},
		"hidden, listed first":    {hidden + others, "0  ollama.service 8"},
		"visible, listed last":    {others + visible, "503 ollama ollama.service 0"},
		"on every address":        {others + every, "0  ollama.service 8"},
		"closer than every other": {strings.ReplaceAll(every, "ollama", "wide") + hidden, "0  ollama.service 8"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newInferenceMachine(t)
			port := (&fakeRunner{name: "ollama", routes: map[string]fakeRoute{
				"/": {200, "ollama/root.txt"}, "/api/tags": {200, "ollama/api-tags.json"},
				"/api/ps": {200, "ollama/api-ps.json"}, "/v1/models": {200, "ollama/v1-models.json"},
			}}).serve(t)
			m.usual = []string{strconv.Itoa(port)}
			m.ss.WriteString(strings.ReplaceAll(tt.ss, "PORT", strconv.Itoa(port)))
			for pid, unit := range map[string]string{"501": "other", "502": "six", "503": "ollama"} {
				writeFile(t, filepath.Join(m.proc, pid, "cgroup"), "0::/system.slice/"+unit+".service\n")
			}
			rep, out := m.print(t)
			if len(rep.Runners) != 1 {
				t.Fatalf("want one runner:\n%s", out)
			}
			if r := rep.Runners[0]; fmt.Sprintf("%d %s %s %d", r.PID, r.Process, r.Unit, r.Socket) != tt.want {
				t.Errorf("process, unit and socket = %d %q %q %d, want %q", r.PID, r.Process, r.Unit, r.Socket, tt.want)
			}
		})
	}
}

// Two stopped units with the same usual port, one of the system and one of the agent's user: the
// report has each port once, so the second is left out, and counted.
func TestInference_stoppedSamePort(t *testing.T) {
	m := newInferenceMachine(t)
	m.unit("system", "ollama.service", "enabled", "inactive")
	m.unit("user", "ollama.service", "enabled", "inactive")
	rep, out := m.print(t)
	if len(rep.Runners) != 1 || rep.Runners[0].Port != 11434 || rep.Runners[0].UnitUser != "" || rep.LeftOut != 1 {
		t.Errorf("want the system's ollama.service alone on 11434, and 1 left out:\n%s", out)
	}
}

// A model ID that is a path, as llama-server and others give the file they were started with, is
// cut to the file's name, so no path leaves the machine. A name with a /, such as Qwen/Qwen3-8B,
// stays.
func TestInference_modelPaths(t *testing.T) {
	m := newInferenceMachine(t)
	ids := map[string]string{
		"/srv/models/a.gguf":       "a.gguf",
		"models/7B/llama.gguf":     "llama.gguf",
		"../w/x.gguf":              "x.gguf",
		"./y.bin":                  "y.bin",
		"~/models/z.safetensors":   "z.safetensors",
		"~":                        "",
		"dir/q.llamafile":          "q.llamafile",
		"weights/W.GGUF":           "W.GGUF",
		"Qwen/Qwen3-8B":            "Qwen/Qwen3-8B",
		"TheBloke/Mistral-7B-GGUF": "TheBloke/Mistral-7B-GGUF",
		"llama3.2:3b":              "llama3.2:3b",
	}
	var list []string
	for id := range ids {
		list = append(list, fmt.Sprintf(`{"id":%q,"owned_by":"someone"}`, id))
	}
	p := (&fakeRunner{name: "paths", routes: map[string]fakeRoute{"/v1/models": {200, `{"data":[` + strings.Join(list, ",") + `]}`}}}).serve(t)
	m.usual = []string{strconv.Itoa(p)}
	m.listen(t, "127.0.0.1", p, "", "")
	rep, out := m.print(t)
	if len(rep.Runners) != 1 {
		t.Fatalf("want one runner:\n%s", out)
	}
	got := map[string]bool{}
	for _, md := range rep.Runners[0].Models {
		got[md.ID] = true
	}
	want := map[string]bool{}
	for _, id := range ids {
		if id != "" {
			want[id] = true
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("models = %v, want %v", got, want)
	}
	for _, leak := range []string{"/srv", "models/", "../", "./", "~", "weights/", "dir/"} {
		if strings.Contains(out, leak) {
			t.Errorf("the report has %q in it:\n%s", leak, out)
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
