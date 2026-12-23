package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/ssh/sshtest"
	"github.com/manasseh-fikadu/bield/internal/usage"
)

// machineScripts answers the scripts Bield runs to stop things as a machine
// would: systemctl works, unless sudo wants a password, and processes are
// whatever procs says, as "age\ncomm\nargs".
type machineScripts struct {
	mu       sync.Mutex
	ran      []string
	password bool
	procs    map[string]string
}

func (m *machineScripts) handle(x *sshtest.Exec) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if x.Pty != nil || x.Command == "" {
		return 0
	}
	args := x.Command[strings.LastIndex(x.Command, " sh ")+4:]
	switch {
	case strings.Contains(x.Command, "systemctl"):
		m.ran = append(m.ran, "systemctl "+args)
		if m.password {
			_, _ = fmt.Fprintln(x.Stderr, "sudo: a password is required")
			return 1
		}
	case strings.Contains(x.Command, "/proc/uptime"):
		f := strings.Fields(args)
		pid := strings.Trim(f[0], "'")
		look, ok := m.procs[pid]
		if !ok {
			return 90
		}
		_, _ = fmt.Fprint(x.Stdout, look)
		if f[1] != "''" {
			m.ran = append(m.ran, "kill "+args)
		}
	}
	return 0
}

func (m *machineScripts) commands() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.ran...)
}

func controlEnv(t *testing.T) (*sshEnv, *machineScripts) {
	t.Helper()
	e := newSSHEnv(t, testStore(t), nil)
	e.setUp(t)
	m := &machineScripts{procs: map[string]string{}}
	e.sshd.Handle(m.handle)
	return e, m
}

func TestServiceAction(t *testing.T) {
	t.Parallel()
	e, m := controlEnv(t)

	var res api.ServiceActionResult
	rec := send(t, e.h, http.MethodPost, "/api/devices/laptop/services/stop", laptopIP, `{"unit":"nginx"}`)
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &res) != nil || res.Unit != "nginx.service" {
		t.Fatalf("stop = %d %s, want 200 for nginx.service", rec.Code, rec.Body)
	}
	rec = send(t, e.h, http.MethodPost, "/api/devices/laptop/services/restart", laptopIP, `{"unit":"syncthing","user":"bob"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("restart = %d %s, want 200", rec.Code, rec.Body)
	}
	want := []string{"systemctl 'nginx.service' 'stop' ''", "systemctl 'syncthing.service' 'restart' 'bob'"}
	if got := m.commands(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("ran %q, want %q", got, want)
	}
	var msgs []string
	for _, ev := range e.events(t, api.EventKindProcess) {
		if ev.Actor != alice || ev.DeviceID != "laptop" {
			t.Errorf("event %+v, want one by alice about the laptop", ev)
		}
		msgs = append(msgs, ev.Message)
	}
	if want := "Restarted syncthing.service (bob's) on laptop|Stopped nginx.service on laptop"; strings.Join(msgs, "|") != want {
		t.Errorf("events = %q, want %q", msgs, want)
	}

	for _, tt := range []struct {
		name, id, body string
		want           int
		says           string
	}{
		{name: "protected", id: "laptop", body: `{"unit":"tailscaled"}`, want: http.StatusConflict, says: "confirm"},
		{name: "bad unit", id: "laptop", body: `{"unit":"a b"}`, want: http.StatusBadRequest},
		{name: "bad user", id: "laptop", body: `{"unit":"x","user":"a b"}`, want: http.StatusBadRequest},
		{name: "no SSH", id: "bield", body: `{"unit":"nginx"}`, want: http.StatusConflict},
		{name: "no such device", id: "nope", body: `{"unit":"nginx"}`, want: http.StatusNotFound},
	} {
		rec := send(t, e.h, http.MethodPost, "/api/devices/"+tt.id+"/services/stop", laptopIP, tt.body)
		if rec.Code != tt.want || !strings.Contains(rec.Body.String(), tt.says) {
			t.Errorf("%s: stop = %d %s, want %d saying %q", tt.name, rec.Code, rec.Body, tt.want, tt.says)
		}
	}
	if rec := send(t, e.h, http.MethodPost, "/api/devices/laptop/services/stop", phoneIP, `{"unit":"nginx"}`); rec.Code != http.StatusForbidden {
		t.Errorf("stop as a viewer = %d, want 403", rec.Code)
	}
	if len(m.commands()) != 2 {
		t.Errorf("ran %q, want nothing more", m.commands())
	}

	rec = send(t, e.h, http.MethodPost, "/api/devices/laptop/services/restart", laptopIP, `{"unit":"tailscaled","allowProtected":true}`)
	if rec.Code != http.StatusOK {
		t.Errorf("restart tailscaled, confirmed = %d %s, want 200", rec.Code, rec.Body)
	}

	m.password = true
	rec = send(t, e.h, http.MethodPost, "/api/devices/laptop/services/stop", laptopIP, `{"unit":"nginx"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "password") {
		t.Errorf("stop when sudo wants a password = %d %s, want 409 saying so", rec.Code, rec.Body)
	}
}

func TestStopProcess(t *testing.T) {
	t.Parallel()
	e, m := controlEnv(t)
	m.procs["4242"] = "600\nnode\n/usr/bin/node server.js\n"
	m.procs["77"] = "600\nsshd\n/usr/sbin/sshd -D\n"
	m.procs["78"] = "600\nsshd\nsshd: /usr/sbin/sshd -D [listener] 0 of 10-100 startups\n"
	e.opts.Usage.Record(t.Context(), "laptop", usage.Sample{
		At: time.Now(), Source: usage.SourceAgent,
		Procs: []usage.Proc{
			{PID: 4242, Name: "node", Group: "service:web"},
			{PID: 77, Name: "sshd", Group: "service:ssh"},
			{PID: 78, Name: "sshd:", Group: "other:web"},
			{PID: 1, Name: "systemd", Group: "service:systemd"},
			{PID: 500, Name: "gone", Group: "other:gone"},
		},
	})

	var u api.DeviceUsage
	get(t, e.h, "/api/devices/laptop/usage", laptopIP, &u)
	protected := map[int]bool{}
	for _, p := range u.Sample.Procs {
		protected[p.PID] = p.Protected
	}
	if !protected[77] || !protected[1] || protected[4242] {
		t.Errorf("protected = %v, want sshd and PID 1 only", protected)
	}

	var res api.ProcessStopResult
	rec := send(t, e.h, http.MethodPost, "/api/devices/laptop/processes/4242/stop", laptopIP, "")
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &res) != nil || res.Signal != "TERM" || res.Name != "node" {
		t.Fatalf("stop = %d %s, want 200 and SIGTERM to node", rec.Code, rec.Body)
	}
	rec = send(t, e.h, http.MethodPost, "/api/devices/laptop/processes/4242/stop", laptopIP, `{"force":true}`)
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &res) != nil || res.Signal != "KILL" {
		t.Fatalf("force stop = %d %s, want 200 and SIGKILL", rec.Code, rec.Body)
	}
	got := m.commands()
	if len(got) != 2 || !strings.HasPrefix(got[0], "kill '4242' 'TERM' 'node' ") || !strings.HasPrefix(got[1], "kill '4242' 'KILL' 'node' ") {
		t.Errorf("ran %q, want SIGTERM and then SIGKILL to 4242", got)
	}

	for _, tt := range []struct {
		name, pid, body string
		want            int
	}{
		{name: "not in the sample", pid: "999", want: http.StatusNotFound},
		{name: "gone", pid: "500", want: http.StatusNotFound},
		{name: "PID 1", pid: "1", body: `{"allowProtected":true}`, want: http.StatusConflict},
		{name: "sshd", pid: "77", want: http.StatusConflict},
		{name: "sshd, which the agent calls something else", pid: "78", want: http.StatusConflict},
		{name: "not a PID", pid: "x", want: http.StatusBadRequest},
	} {
		rec := send(t, e.h, http.MethodPost, "/api/devices/laptop/processes/"+tt.pid+"/stop", laptopIP, tt.body)
		if rec.Code != tt.want {
			t.Errorf("%s: stop = %d %s, want %d", tt.name, rec.Code, rec.Body, tt.want)
		}
	}
	if rec := send(t, e.h, http.MethodPost, "/api/devices/laptop/processes/77/stop", laptopIP, `{"allowProtected":true}`); rec.Code != http.StatusOK {
		t.Errorf("stop sshd, confirmed = %d %s, want 200", rec.Code, rec.Body)
	}

	// A process with that PID that started after the sample is another.
	m.procs["4242"] = "0\nnode\n/usr/bin/node other.js\n"
	e.opts.Usage.Record(t.Context(), "laptop", usage.Sample{
		At: time.Now().Add(-time.Minute), Source: usage.SourceAgent,
		Procs: []usage.Proc{{PID: 4242, Name: "node", Group: "service:web"}},
	})
	rec = send(t, e.h, http.MethodPost, "/api/devices/laptop/processes/4242/stop", laptopIP, "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "another process") {
		t.Errorf("stop a reused PID = %d %s, want 409", rec.Code, rec.Body)
	}

	var msgs []string
	for _, ev := range e.events(t, api.EventKindProcess) {
		msgs = append(msgs, ev.Message)
	}
	if want := "Stopped sshd (PID 77) on laptop|Force stopped node (PID 4242) on laptop|Stopped node (PID 4242) on laptop"; strings.Join(msgs, "|") != want {
		t.Errorf("events = %q, want %q", msgs, want)
	}
}

func TestContainerProtected(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, image string
		want        bool
	}{
		{"bield", "ghcr.io/manasseh-fikadu/bield:latest", true},
		{"monitor", "ghcr.io/manasseh-fikadu/bield:0.8.0", true},
		{"roost-bield-1", "", true},
		{"ts", "tailscale/tailscale:stable", true},
		{"vpn", "tailscale/tailscale@sha256:abc", true},
		{"web", "nginx:1.27", false},
		{"bield-docs", "nginx", false},
	} {
		if got := api.ContainerProtected(tt.name, tt.image); got != tt.want {
			t.Errorf("containerProtected(%q, %q) = %v, want %v", tt.name, tt.image, got, tt.want)
		}
	}
}
