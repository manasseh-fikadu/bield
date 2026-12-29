package api_test

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/ssh/sshtest"
	"github.com/manasseh-fikadu/bield/internal/store"
	"github.com/manasseh-fikadu/bield/internal/usage"
)

const (
	webKey     = "container:aaaaaaaaaaaa" // webID, as a cgroup names it
	unknownKey = "container:ffffffffffff"
	syncKey    = "user-service:syncthing"
)

// recordUsage records three minutes of a device that runs the groups with the
// given keys, so there's a latest sample and a history.
func recordUsage(t *testing.T, e *sshEnv, historyID, user string, keys ...string) {
	t.Helper()
	for ago := 2; ago >= 0; ago-- {
		s := usage.Sample{At: time.Now().Add(-time.Duration(ago) * time.Minute), Source: usage.SourceAgent}
		for i, key := range keys {
			kind, name := usage.SplitKey(key)
			s.Groups = append(s.Groups, usage.Group{Key: key, Kind: kind, Name: name, CPU: float64(10 - i), Mem: 1000, Procs: 1})
			s.Procs = append(s.Procs, usage.Proc{PID: 100 + i, Name: "x", User: user, CPU: float64(10 - i), Mem: 1000, Group: key})
		}
		e.opts.Usage.Record(t.Context(), historyID, s)
	}
}

// groupNames returns each group's name by key.
func groupNames(u api.DeviceUsage) map[string]string {
	out := map[string]string{}
	if u.Sample != nil {
		for _, g := range u.Sample.Groups {
			out[g.Key] = g.Name
		}
	}
	return out
}

func TestUsage_containerNames(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, device, historyID string }{
		{"the machine Bield runs on", "bield", store.HubID},
		{"over SSH", "laptop", "laptop"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newDockerEnv(t, testStore(t), false)
			recordUsage(t, e.sshEnv, tt.historyID, "root", webKey, unknownKey, "service:nginx")

			// Viewers get the names too, as they see the list of containers.
			var u api.DeviceUsage
			get(t, e.h, "/api/devices/"+tt.device+"/usage", phoneIP, &u)
			got := groupNames(u)
			if len(got) != 3 || got[webKey] != "web" || got[unknownKey] != "ffffffffffff" || got["service:nginx"] != "nginx" {
				t.Errorf("groups = %v, want web, the unknown container's short ID and nginx", got)
			}

			var past api.DeviceUsage
			get(t, e.h, fmt.Sprintf("/api/devices/%s/usage?at=%d", tt.device, time.Now().Add(-time.Minute).UnixMilli()), phoneIP, &past)
			if got := groupNames(past); got[webKey] != "web" {
				t.Errorf("groups a minute ago = %v, want web", got)
			}

			var hist api.UsageHistory
			get(t, e.h, "/api/devices/"+tt.device+"/usage/history?range=1h", phoneIP, &hist)
			if len(hist.Consumers) != 3 || hist.Consumers[0].Key != webKey || hist.Consumers[0].Name != "web" || hist.Consumers[1].Name != "ffffffffffff" {
				t.Errorf("consumers = %+v, want web first and then the unknown container", hist.Consumers)
			}
			if len(hist.CPU) == 0 || hist.CPU[0].Name != "web" || len(hist.Mem) == 0 || !strings.Contains(fmt.Sprint(hist.Mem), " web ") {
				t.Errorf("series = %+v and %+v, want web in both", hist.CPU, hist.Mem)
			}
		})
	}
}

// A machine whose Docker Bield can't use keeps the short IDs.
func TestUsage_containerNamesWithoutDocker(t *testing.T) {
	t.Parallel()
	e := newDockerEnv(t, testStore(t), true)
	for device, historyID := range map[string]string{"bield": store.HubID, "phone": "phone"} {
		recordUsage(t, e.sshEnv, historyID, "root", webKey)
		var u api.DeviceUsage
		get(t, e.h, "/api/devices/"+device+"/usage", laptopIP, &u)
		if got := groupNames(u); got[webKey] != "aaaaaaaaaaaa" {
			t.Errorf("groups of %s = %v, want the short ID", device, got)
		}
	}
	if n := e.laptop.total(); n != 0 {
		t.Errorf("another machine's Docker was asked %d times, want 0", n)
	}
}

func TestUsage_descriptions(t *testing.T) {
	t.Parallel()
	e := newSSHEnv(t, testStore(t), nil)
	e.setUp(t)
	var asked atomic.Int32
	e.sshd.Handle(func(x *sshtest.Exec) int {
		if strings.Contains(x.Command, "Id,Description") {
			asked.Add(1)
			_, _ = fmt.Fprint(x.Stdout, "Id=syncthing.service\nDescription=Syncthing file sync\n")
		}
		return 0
	})
	recordUsage(t, e, "laptop", "bob", syncKey, "service:nginx")

	describe := func() map[string]string {
		t.Helper()
		var u api.DeviceUsage
		get(t, e.h, "/api/devices/laptop/usage", phoneIP, &u)
		out := map[string]string{}
		if u.Sample != nil {
			for _, g := range u.Sample.Groups {
				out[g.Key] = g.Description
			}
		}
		return out
	}
	// Until a check has logged in, Bield doesn't try to for this.
	if got := describe(); got[syncKey] != "" || asked.Load() != 0 {
		t.Errorf("descriptions = %q after %d lookups, want none before a check", got, asked.Load())
	}
	if _, err := e.opts.SSH.Check(t.Context(), "laptop"); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if got := describe(); got[syncKey] != "Syncthing file sync" || got["service:nginx"] != "" {
			t.Errorf("descriptions = %q, want syncthing's only", got)
		}
	}
	if n := asked.Load(); n != 1 {
		t.Errorf("asked systemd %d times, want 1", n)
	}
}

// Only root can ask about another user's services, so Bield asks again once an
// admin has it log in as root. It remembers whose they are while they're too
// small for a sample to list their processes.
func TestUsage_descriptionsOfAnotherUser(t *testing.T) {
	t.Parallel()
	e := newSSHEnv(t, testStore(t), nil)
	e.setUp(t)
	e.sshd.Handle(func(x *sshtest.Exec) int {
		if x.User == "root" && strings.Contains(x.Command, "Id,Description") && strings.Contains(x.Command, "bob") {
			_, _ = fmt.Fprint(x.Stdout, "Id=syncthing.service\nDescription=Syncthing file sync\n")
		}
		return 0
	})
	recordUsage(t, e, "laptop", "bob", syncKey)
	check := func(when, want string) {
		t.Helper()
		if _, err := e.opts.SSH.Check(t.Context(), "laptop"); err != nil {
			t.Fatal(err)
		}
		var u api.DeviceUsage
		get(t, e.h, "/api/devices/laptop/usage", phoneIP, &u)
		if u.Sample == nil || len(u.Sample.Groups) != 1 || u.Sample.Groups[0].Description != want {
			t.Errorf("%s: %+v, want the description %q", when, u.Sample, want)
		}
	}
	check("as alice", "")
	if _, err := e.opts.SSH.SetUp(t.Context(), "laptop", "root", 22, alice); err != nil {
		t.Fatal(err)
	}
	check("as root", "Syncthing file sync")
	kind, name := usage.SplitKey(syncKey)
	e.opts.Usage.Record(t.Context(), "laptop", usage.Sample{
		At: time.Now(), Source: usage.SourceAgent,
		Groups: []usage.Group{{Key: syncKey, Kind: kind, Name: name, Mem: 1, Procs: 1}},
	})
	check("without its process", "Syncthing file sync")
}
