package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"github.com/manasseh-fikadu/bield/agent"
	"github.com/manasseh-fikadu/bield/internal/agents"
	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/settings"
	"github.com/manasseh-fikadu/bield/internal/ssh/sshtest"
	"github.com/manasseh-fikadu/bield/internal/store"
)

// oldAgent is older than any agent Bield has served since rollouts.
const oldAgent = "1.8.1"

// fleetIDs are the machines of a fleetEnv.
var fleetIDs = []string{"laptop", "phone", "server", "tablet"}

// fleetEnv is the API on the test tailnet, where every machine is a Linux one
// with an agent, and Bield can log in to all of them.
type fleetEnv struct {
	*sshEnv
	stopping chan struct{}
	servers  map[string]*sshtest.Server

	mu sync.Mutex
	// ran is the machines whose script ran, in order, and most how many ran
	// at once.
	ran        []string
	busy, most int
	// say is what a machine's script prints before it fails, and quiet the
	// machines whose agent reports nothing after it.
	say   map[string]string
	quiet map[string]bool
	// once is the machines whose agent only reports while the script runs.
	once map[string]bool
}

func newFleetEnv(t *testing.T, st *store.Store) *fleetEnv {
	t.Helper()
	f := &fleetEnv{stopping: make(chan struct{}), servers: map[string]*sshtest.Server{}, say: map[string]string{}, quiet: map[string]bool{}, once: map[string]bool{}}
	f.sshEnv = newSSHEnv(t, st, f.stopping)
	servers := map[string]*sshtest.Server{}
	key, err := f.opts.SSH.Key()
	if err != nil {
		t.Fatal(err)
	}
	for id, ip := range map[string]netip.Addr{"laptop": laptopIP, "phone": phoneIP, "server": serverIP, "tablet": tabletIP} {
		s := sshtest.New()
		t.Cleanup(s.Close)
		s.Authorize(key.PublicKey())
		s.Handle(func(x *sshtest.Exec) int { return f.script(t, id, x) })
		servers[ip.String()] = s
		f.servers[id] = s
	}
	f.tn.SetDialer(sshtest.Route(servers))
	f.online(t)
	f.opts.Feed = api.NewFeed(api.FeedOptions{
		Tailnet: f.opts.Snapshot, Agents: f.opts.Agents, Checks: f.opts.Checks, Alerts: f.opts.Alerts, Store: st,
		Settings: settings.NewCache(st, nil), SSH: f.opts.SSH.Access,
	})
	f.h = api.New(f.opts)
	return f
}

// online puts every machine online, but for those in off.
func (f *fleetEnv) online(t *testing.T, off ...string) {
	t.Helper()
	status, err := f.tn.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	next := *status
	next.Peers = slices.Clone(next.Peers)
	for i := range next.Peers {
		next.Peers[i].OS = "linux"
		next.Peers[i].Online = !slices.Contains(off, next.Peers[i].ID)
	}
	f.tn.SetStatus(next)
	if f.opts.Feed != nil {
		f.opts.Feed.Poke()
	}
}

// have gives machines an enrolled agent that reports version, and SSH access
// with their host key pinned.
func (f *fleetEnv) have(t *testing.T, version string, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if _, err := f.opts.SSH.SetUp(t.Context(), id, "alice", 22, alice); err != nil {
			t.Fatal(err)
		}
		// The manager pins a key with its mutex held. If SQLite is busy then,
		// it sleeps, and synctest's clock stands still while another login
		// waits for the mutex, so the test would hang.
		key := strings.TrimSpace(string(gossh.MarshalAuthorizedKey(f.servers[id].HostKey())))
		if _, err := f.st.PinHostKey(t.Context(), id, key, time.Now()); err != nil {
			t.Fatal(err)
		}
		enrolled(t, f.st, id)
		f.beat(t, id, version, "")
	}
	if err := f.opts.SSH.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func (f *fleetEnv) beat(t *testing.T, id, version, previous string) {
	t.Helper()
	var hb agents.Heartbeat
	body := fmt.Sprintf(`{"v":1,"agentVersion":%q,"previousVersion":%q,"metrics":{"cpu":1}}`, version, previous)
	if err := json.Unmarshal([]byte(body), &hb); err != nil {
		t.Error(err)
	}
	if _, err := f.opts.Agents.Record(context.Background(), id, hb, time.Now()); err != nil {
		t.Error(err)
	}
	f.opts.Feed.Poke()
}

// script stands in for a machine, on which every command but the agent's
// scripts does nothing.
func (f *fleetEnv) script(t *testing.T, id string, x *sshtest.Exec) int {
	t.Helper()
	update, back := strings.Contains(x.Command, "/api/agent/install/"), strings.Contains(x.Command, "/api/agent/rollback.sh")
	if !update && !back {
		return 0
	}
	f.mu.Lock()
	f.ran = append(f.ran, id)
	f.busy++
	f.most = max(f.most, f.busy)
	say, quiet, once := f.say[id], f.quiet[id], f.once[id]
	f.mu.Unlock()
	report := func() {
		if update {
			f.beat(t, id, agent.Version, oldAgent)
		} else {
			f.beat(t, id, oldAgent, "")
		}
	}
	time.Sleep(2 * time.Second)
	if once {
		report()
	}
	time.Sleep(time.Second)
	f.mu.Lock()
	f.busy--
	f.mu.Unlock()
	if say != "" {
		_, _ = fmt.Fprintln(x.Stdout, say)
		return 1
	}
	if !quiet && !once {
		go func() {
			time.Sleep(time.Second)
			report()
			time.Sleep(15 * time.Second)
			report()
		}()
	}
	return 0
}

func (f *fleetEnv) scripts() ([]string, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.ran), f.most
}

func (f *fleetEnv) start(t *testing.T, body string) {
	t.Helper()
	if rec := send(t, f.h, http.MethodPost, "/api/agents/rollout", laptopIP, body); rec.Code != http.StatusAccepted {
		t.Fatalf("POST %s = %d %s, want 202", body, rec.Code, rec.Body)
	}
}

// rollout returns the latest rollout, and the state of each machine in it.
func (f *fleetEnv) rollout(t *testing.T) (api.AgentRollout, string) {
	t.Helper()
	rec := serve(f.h, newRequest(t, http.MethodGet, "/api/agents/rollout", laptopIP))
	var got api.AgentRollout
	if rec.Code == http.StatusNoContent {
		return got, "none"
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil {
		t.Fatalf("GET = %d %s, want 200", rec.Code, rec.Body)
	}
	states := make([]string, 0, len(got.Machines))
	for _, m := range got.Machines {
		states = append(states, m.ID+" "+string(m.State))
	}
	slices.Sort(states)
	return got, strings.Join(states, ", ")
}

func (f *fleetEnv) want(t *testing.T, running bool, states string) api.AgentRollout {
	t.Helper()
	got, have := f.rollout(t)
	if have != states || got.Running != running {
		t.Fatalf("the rollout is at %q, running %v; want %q, %v", have, got.Running, states, running)
	}
	return got
}

// stop stops Bield, which a synctest bubble needs before it ends.
func (f *fleetEnv) stop() {
	close(f.stopping)
	synctest.Wait()
}

const allDone = "laptop done, phone done, server done, tablet done"

func TestRollout_updateAndBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFleetEnv(t, testStore(t))
		defer f.stop()
		f.have(t, oldAgent, fleetIDs...)
		f.start(t, `{"action":"update"}`)

		// One machine goes first, and the others wait until its agent reports.
		time.Sleep(2 * time.Second)
		if ran, _ := f.scripts(); len(ran) != 1 {
			t.Errorf("%v ran at first, want one machine", ran)
		}
		if rec := send(t, f.h, http.MethodPost, "/api/agents/rollout", laptopIP, `{"action":"rollback"}`); rec.Code != http.StatusConflict {
			t.Errorf("POST during a rollout = %d, want 409", rec.Code)
		}
		time.Sleep(time.Minute)
		got := f.want(t, false, allDone)
		if got.By != alice || got.Halted || got.Machines[0].From != oldAgent || got.Machines[0].To != agent.Version {
			t.Errorf("the rollout is %+v", got)
		}
		if ran, most := f.scripts(); len(ran) != 4 || most != 3 {
			t.Errorf("%v ran, %d at once, want all 4, and 3 at once after the first", ran, most)
		}

		// Nothing is left to update.
		if rec := send(t, f.h, http.MethodPost, "/api/agents/rollout", laptopIP, `{"action":"update"}`); rec.Code != http.StatusConflict {
			t.Errorf("POST with nothing to update = %d %s, want 409", rec.Code, rec.Body)
		}
		f.start(t, `{"action":"rollback","devices":["laptop","server","laptop"]}`)
		time.Sleep(time.Minute)
		if got := f.want(t, false, "laptop done, server done"); got.Machines[0].From != agent.Version || got.Machines[0].To != oldAgent {
			t.Errorf("going back = %+v", got)
		}
		var msgs []string
		for _, e := range f.events(t, api.EventKindAgent) {
			if e.Actor != alice {
				t.Errorf("event %+v, want one by alice", e)
			}
			msgs = append(msgs, e.Message)
		}
		for _, want := range []string{"Asked to update the agent on 4 machines", "Asked to take the agent back a version on 2 machines", "Ran the agent update on tablet over SSH", "Ran the agent rollback on laptop over SSH"} {
			if !slices.Contains(msgs, want) {
				t.Errorf("the activity log is %q, want %q in it", msgs, want)
			}
		}

		// An admin dismisses it.
		if rec := send(t, f.h, http.MethodDelete, "/api/agents/rollout", laptopIP, ""); rec.Code != http.StatusNoContent {
			t.Errorf("DELETE = %d, want 204", rec.Code)
		}
		if _, states := f.rollout(t); states != "none" {
			t.Errorf("after dismissing it, the rollout is at %q", states)
		}
	})
}

func TestRollout_failures(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFleetEnv(t, testStore(t))
		defer f.stop()
		f.have(t, oldAgent, fleetIDs...)
		f.say["laptop"] = "curl is not installed on this machine"
		f.start(t, `{"action":"update","devices":["laptop","phone","server"]}`)
		time.Sleep(time.Minute)
		// The first one failed, so the others were left alone.
		got := f.want(t, false, "laptop failed, phone skipped, server skipped")
		if !got.Halted || got.Machines[0].Error != "curl is not installed on this machine" {
			t.Errorf("the rollout is %+v, want it halted, with what the script said", got)
		}

		// The next one starts with a machine that didn't fail, and goes on when
		// a later one does.
		f.quiet["server"] = true
		f.start(t, `{"action":"update","devices":["laptop","phone","server","tablet"]}`)
		time.Sleep(2 * time.Minute)
		got = f.want(t, false, "laptop failed, phone done, server failed, tablet done")
		if ran, _ := f.scripts(); got.Halted || ran[1] != "phone" {
			t.Errorf("%v ran, halted %v; want phone first and not halted", ran, got.Halted)
		}
		for _, m := range got.Machines {
			if m.ID == "server" && !strings.Contains(m.Error, "sent no heartbeat") {
				t.Errorf("server failed with %q, want that it sent no heartbeat", m.Error)
			}
		}
	})
}

// A machine that Bield can't log in to says nothing about the new agent.
func TestRollout_unreachable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFleetEnv(t, testStore(t))
		defer f.stop()
		f.have(t, oldAgent, "phone", "server")
		if _, err := f.opts.SSH.SetUp(t.Context(), "phone", "mallory", 2222, alice); err != nil {
			t.Fatal(err)
		}
		f.tn.SetDialer(func(ctx context.Context, network, addr string) (net.Conn, error) {
			return nil, fmt.Errorf("connection refused by %s", addr)
		})
		f.start(t, `{"action":"update","devices":["phone","server"]}`)
		time.Sleep(2 * time.Minute)
		if got := f.want(t, false, "phone failed, server failed"); got.Halted {
			t.Error("the rollout halted, want it to try every machine")
		}
	})
}

// A script whose connection ends goes on, so what the agent reports next says
// how it went.
func TestRollout_dropped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFleetEnv(t, testStore(t))
		defer f.stop()
		f.have(t, oldAgent, "laptop", "phone", "server")
		f.quiet["phone"] = true
		f.start(t, `{"action":"update","devices":["laptop","phone"]}`)
		time.Sleep(time.Second)
		f.servers["laptop"].Drop()
		time.Sleep(4 * time.Second)
		f.want(t, true, "laptop done, phone running")
		f.servers["phone"].Drop()
		time.Sleep(2 * time.Minute)
		got := f.want(t, false, "laptop done, phone failed")
		if want := "The connection ended before the script did."; got.Machines[1].Error != want {
			t.Errorf("phone failed with %q, want %q", got.Machines[1].Error, want)
		}

		// When Bield stops, its connections end first, which is no failure.
		f.start(t, `{"action":"update","devices":["server"]}`)
		time.Sleep(time.Second)
		f.servers["server"].Drop()
		time.Sleep(time.Millisecond)
		close(f.stopping)
		synctest.Wait()
		f.want(t, true, "server running")
		f.stopping = make(chan struct{})
		time.Sleep(20 * time.Second)
	})
}

func TestRollout_offlineAndRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFleetEnv(t, testStore(t))
		defer f.stop()
		f.have(t, oldAgent, fleetIDs...)
		f.online(t, "phone", "tablet")
		f.start(t, `{"action":"update"}`)
		time.Sleep(time.Minute)
		f.want(t, false, "laptop done, phone offline, server done, tablet offline")

		// Another one can start meanwhile, and phone still gets its turn.
		f.beat(t, "server", oldAgent, "")
		f.start(t, `{"action":"update","devices":["server"]}`)
		time.Sleep(time.Minute)
		f.want(t, false, "phone offline, server done, tablet offline")

		// Bield restarts while phone's agent updates.
		f.online(t, "tablet")
		for range 10 {
			if got, _ := f.rollout(t); got.Running {
				break
			}
			time.Sleep(time.Second)
		}
		// It's running before its script has started.
		synctest.Wait()
		f.want(t, true, "phone running, server done, tablet offline")
		close(f.stopping)
		synctest.Wait()
		f.stopping = make(chan struct{})
		f.opts.Stopping = f.stopping
		time.Sleep(time.Millisecond)
		f.h = api.New(f.opts)
		// The script on phone goes on, so Bield waits to hear which version it
		// has instead of running it again.
		time.Sleep(30 * time.Second)
		f.want(t, false, "phone done, server done, tablet offline")
		ran, _ := f.scripts()
		if n := len(slices.DeleteFunc(ran, func(id string) bool { return id != "phone" })); n != 1 {
			t.Errorf("phone's script ran %d times, want once", n)
		}

		// An admin stops waiting for the last one, which then stays as it is.
		send(t, f.h, http.MethodDelete, "/api/agents/rollout", laptopIP, "")
		f.want(t, false, "phone done, server done, tablet skipped")
		f.online(t)
		time.Sleep(time.Minute)
		f.want(t, false, "phone done, server done, tablet skipped")
		if ran, _ := f.scripts(); slices.Contains(ran, "tablet") {
			t.Errorf("%v ran, want tablet left alone", ran)
		}
	})
}

// The heartbeat a script sends doesn't say that the agent works after it, also
// if Bield restarts in between.
func TestRollout_silentAfterRestart(t *testing.T) {
	for _, tt := range []struct {
		name string
		// after is how long after the start of the script Bield restarts.
		after time.Duration
	}{
		{"before the script's heartbeat", 1500 * time.Millisecond},
		{"after the script's heartbeat", 10 * time.Second},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFleetEnv(t, testStore(t))
				defer f.stop()
				f.have(t, oldAgent, fleetIDs...)
				f.once["laptop"] = true
				f.start(t, `{"action":"update","devices":["laptop","phone","server","tablet"]}`)
				time.Sleep(tt.after)
				f.want(t, true, "laptop running, phone waiting, server waiting, tablet waiting")
				close(f.stopping)
				synctest.Wait()
				f.stopping = make(chan struct{})
				f.opts.Stopping = f.stopping
				time.Sleep(time.Millisecond)
				f.h = api.New(f.opts)
				time.Sleep(3 * time.Minute)
				got := f.want(t, false, "laptop failed, phone skipped, server skipped, tablet skipped")
				if !got.Halted {
					t.Error("the rollout went on after the first machine's agent went silent, want it halted")
				}
				if ran, _ := f.scripts(); len(ran) != 1 {
					t.Errorf("%v ran, want only the first machine", ran)
				}
			})
		})
	}
}

// Going back is from the version an admin saw, and not from a newer one that
// someone installed while the machine was offline.
func TestRollout_changedMeanwhile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFleetEnv(t, testStore(t))
		defer f.stop()
		f.have(t, oldAgent, "phone", "tablet")
		f.beat(t, "phone", oldAgent, "1.7.0")
		f.beat(t, "tablet", oldAgent, "1.7.0")
		f.online(t, "phone", "tablet")
		f.start(t, `{"action":"rollback"}`)
		time.Sleep(10 * time.Second)
		f.want(t, false, "phone offline, tablet offline")
		// The tablet's agent is updated, and the phone's to the same version
		// from another one.
		f.beat(t, "tablet", agent.Version, oldAgent)
		f.beat(t, "phone", oldAgent, "1.6.0")
		f.online(t)
		time.Sleep(time.Minute)
		got := f.want(t, false, "phone skipped, tablet skipped")
		for _, m := range got.Machines {
			if !strings.Contains(m.Error, "has changed since") {
				t.Errorf("%s was skipped with %q, want that its agent has changed", m.ID, m.Error)
			}
		}
		if ran, _ := f.scripts(); len(ran) != 0 {
			t.Errorf("%v ran, want none", ran)
		}
	})
}

func TestRollout_waiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFleetEnv(t, testStore(t))
		defer f.stop()
		f.have(t, oldAgent, "phone", "tablet")
		f.online(t, "phone", "tablet")
		f.start(t, `{"action":"update"}`)
		// Someone updates the tablet's agent by hand, before it's back.
		f.beat(t, "tablet", agent.Version, oldAgent)
		time.Sleep(time.Minute)
		f.online(t, "phone")
		time.Sleep(10 * time.Second)
		f.beat(t, "tablet", agent.Version, oldAgent)
		time.Sleep(time.Minute)
		f.want(t, false, "phone offline, tablet done")

		// Bield gives up on one that stays away for a week.
		raw, ok, err := f.st.KV(t.Context(), "agent_rollout")
		var saved map[string]any
		if err != nil || !ok || json.Unmarshal([]byte(raw), &saved) != nil {
			t.Fatalf("the stored rollout is %q, %v", raw, err)
		}
		saved["startedAt"] = time.Now().Add(-8 * 24 * time.Hour)
		aged, err := json.Marshal(saved)
		if err != nil {
			t.Fatal(err)
		}
		close(f.stopping)
		synctest.Wait()
		if err := f.st.SetKV(t.Context(), "agent_rollout", string(aged)); err != nil {
			t.Fatal(err)
		}
		f.stopping = make(chan struct{})
		f.opts.Stopping = f.stopping
		f.h = api.New(f.opts)
		time.Sleep(time.Minute)
		if got := f.want(t, false, "phone skipped, tablet done"); !strings.Contains(got.Machines[0].Error+got.Machines[1].Error, "stayed offline for a week") {
			t.Errorf("the rollout is %+v", got)
		}
		if ran, _ := f.scripts(); len(ran) != 0 {
			t.Errorf("%v ran, want none", ran)
		}
	})
}

func TestRollout_refusals(t *testing.T) {
	t.Parallel()
	f := newFleetEnv(t, testStore(t))
	f.have(t, agent.Version, "laptop")
	enrolled(t, f.st, "server")
	f.beat(t, "server", oldAgent, "")
	for _, tt := range []struct {
		name, body, want string
		status           int
	}{
		{"what it does", `{"action":"wipe"}`, "action must be", http.StatusBadRequest},
		{"unknown device", `{"action":"update","devices":["nas"]}`, "no device with this ID", http.StatusNotFound},
		{"up to date", `{"action":"update","devices":["laptop"]}`, "laptop already has version " + agent.Version, http.StatusConflict},
		{"nothing to go back to", `{"action":"rollback","devices":["laptop"]}`, "laptop has no earlier version", http.StatusConflict},
		{"no agent", `{"action":"update","devices":["tablet"]}`, "tablet has no agent", http.StatusConflict},
		{"no SSH", `{"action":"update","devices":["server"]}`, "server has no SSH access", http.StatusConflict},
		{"none to update", `{"action":"update"}`, "no machine whose agent is old", http.StatusConflict},
		{"none to take back", `{"action":"rollback"}`, "no machine that has an earlier version", http.StatusConflict},
	} {
		rec := send(t, f.h, http.MethodPost, "/api/agents/rollout", laptopIP, tt.body)
		if rec.Code != tt.status || !strings.Contains(rec.Body.String(), tt.want) {
			t.Errorf("%s: POST = %d %s, want %d and %q", tt.name, rec.Code, rec.Body, tt.status, tt.want)
		}
	}
	if rec := serve(f.h, newRequest(t, http.MethodGet, "/api/agents/rollout", phoneIP)); rec.Code != http.StatusForbidden {
		t.Errorf("GET as a viewer = %d, want 403", rec.Code)
	}
}
