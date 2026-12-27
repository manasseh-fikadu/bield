package cli_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/cli"
)

// rolloutStub is a Bield with three agents, whose rollout is one step further
// each time it's asked about.
func rolloutStub(t *testing.T, steps ...[]api.AgentRolloutMachine) (*stub, func() []api.SetAgentRollout) {
	t.Helper()
	var (
		mu   sync.Mutex
		sets []api.SetAgentRollout
		at   int
		// asked is how often a rollout was asked about.
		asked int
	)
	started, seen := time.Now(), time.Now()
	reply := func(w http.ResponseWriter, v any) {
		if err := json.NewEncoder(w).Encode(v); err != nil {
			t.Error(err)
		}
	}
	rollout := func() api.AgentRollout {
		r := api.AgentRollout{Action: api.AgentRolloutUpdate, StartedAt: started, Running: at < len(steps)-1, Machines: steps[at]}
		at = min(at+1, len(steps)-1)
		return r
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/snapshot", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, api.Snapshot{Devices: []api.Device{
			{ID: "nas1", Name: "NAS", Online: true, Agent: &api.Agent{Version: "1.8.1", LastSeen: &seen, Outdated: true}},
			{ID: "pi1", Name: "Pi", Online: true, Agent: &api.Agent{Version: "1.9.1", Previous: "1.8.1", LastSeen: &seen}},
			{ID: "old1", Name: "Attic", Agent: &api.Agent{Version: "1.8.1", LastSeen: &seen, Outdated: true}},
			{ID: "phone1", Name: "Phone", Online: true},
		}})
	})
	mux.HandleFunc("POST /api/agents/rollout", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var set api.SetAgentRollout
		if err := json.NewDecoder(r.Body).Decode(&set); err != nil {
			t.Error(err)
		}
		sets = append(sets, set)
		w.WriteHeader(http.StatusAccepted)
		reply(w, rollout())
	})
	mux.HandleFunc("GET /api/agents/rollout", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if asked++; asked == 1 {
			// Bield restarts meanwhile.
			w.WriteHeader(http.StatusServiceUnavailable)
			reply(w, api.ErrorBody{Error: "Bield is starting"})
			return
		}
		reply(w, rollout())
	})
	s := &stub{Server: httptest.NewServer(mux)}
	t.Cleanup(s.Close)
	return s, func() []api.SetAgentRollout {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(sets)
	}
}

func TestAgents(t *testing.T) {
	t.Parallel()
	machine := func(name string, state api.AgentRolloutState, err string) api.AgentRolloutMachine {
		return api.AgentRolloutMachine{ID: name, Name: name, State: state, From: "1.8.1", To: "1.9.1", Error: err}
	}
	s, sets := rolloutStub(t,
		[]api.AgentRolloutMachine{machine("NAS", api.AgentRolloutRunning, ""), machine("Attic", api.AgentRolloutWaiting, "")},
		[]api.AgentRolloutMachine{machine("NAS", api.AgentRolloutDone, ""), machine("Attic", api.AgentRolloutOffline, "")},
	)
	r := s.run(t, "", "agents")
	r.want(t, 0, "update available", "")
	if strings.Contains(r.stdout, "Phone") || !strings.Contains(r.stdout, "1.8.1") {
		t.Errorf("bield agents printed\n%s", r.stdout)
	}

	s.run(t, "", "agents", "update", "--all").want(t, cli.ExitUsage, "", "add --yes")
	s.run(t, "", "agents", "update", "--yes").want(t, cli.ExitUsage, "", "use --all")
	s.run(t, "", "agents", "update", "nas", "--all", "--yes").want(t, cli.ExitUsage, "", "use --all")
	r = s.run(t, "", "agents", "update", "--all", "--yes")
	r.want(t, 0, "Updated 1 agent, and 1 machine will follow when back online", "NAS: 1.8.1 to 1.9.1 ...")
	if !strings.Contains(r.stderr, "NAS: done") || !strings.Contains(r.stderr, "Attic: offline") {
		t.Errorf("bield agents update said\n%s", r.stderr)
	}
	s.run(t, "", "agents", "rollback", "pi", "--yes").want(t, 0, "", "")
	got := sets()
	if len(got) != 2 || got[0].Action != api.AgentRolloutUpdate || len(got[0].Devices) != 0 ||
		got[1].Action != api.AgentRolloutRollback || !slices.Equal(got[1].Devices, []string{"pi1"}) {
		t.Errorf("Bield was asked %+v", got)
	}

	s, _ = rolloutStub(t, []api.AgentRolloutMachine{machine("NAS", api.AgentRolloutFailed, "no curl"), machine("Attic", api.AgentRolloutSkipped, "")})
	s.run(t, "", "agents", "update", "--all", "--yes").want(t, 1, "Updated 0 agents, 1 machine failed, 1 machine left as before", "NAS: failed: no curl")
}
