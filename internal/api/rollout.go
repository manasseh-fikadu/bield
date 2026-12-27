package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/manasseh-fikadu/bield/agent"
	"github.com/manasseh-fikadu/bield/internal/ssh"
	"github.com/manasseh-fikadu/bield/internal/store"
)

const (
	// rolloutKey is the kv key that holds the latest rollout, as JSON, so
	// that Bield goes on with it after a restart.
	rolloutKey = "agent_rollout"
	// rolloutAtOnce is how many machines a rollout is on at once, after the
	// first one worked.
	rolloutAtOnce = 4
	// rolloutBeat is how long a rollout waits for the agent's service to
	// report, which it does every 15 seconds.
	rolloutBeat = time.Minute
	// rolloutSweep is how often a rollout looks for machines that are back.
	rolloutSweep = 5 * time.Second
	// rolloutWait is how long a rollout waits for a machine that's offline.
	rolloutWait = 7 * 24 * time.Hour
)

// A savedRollout is an AgentRollout with what Bield needs to go on with it.
type savedRollout struct {
	AgentRollout
	// URL is where the machines download the scripts from.
	URL string `json:"url"`
}

// count returns how many machines are in one of states.
func (s *savedRollout) count(states ...AgentRolloutState) int {
	n := 0
	for _, m := range s.Machines {
		if slices.Contains(states, m.State) {
			n++
		}
	}
	return n
}

// skip leaves out the machines whose turn hasn't come.
func (s *savedRollout) skip() {
	for i := range s.Machines {
		if m := &s.Machines[i]; m.State == AgentRolloutWaiting || m.State == AgentRolloutOffline {
			m.State = AgentRolloutSkipped
		}
	}
	s.Running = s.count(AgentRolloutRunning) > 0
}

// rollouts updates the agents of many machines, or takes them back. There's
// one rollout at a time, and the latest stays until an admin dismisses it.
type rollouts struct {
	h    *handler
	ctx  context.Context //nolint:containedctx // It outlives the request that starts a rollout.
	wake chan struct{}
	// began is when Bield started.
	began time.Time

	// busy holds a value while someone uses what's below. It's a channel and
	// not a Mutex, since that's while the database stores it too, and a
	// synctest bubble only sees that a goroutine waits for a channel.
	busy chan struct{}
	// latest is nil if there's none.
	latest *savedRollout
	// looping is whether loop runs.
	looping bool
}

// newRollouts returns the rollouts of h, and goes on with one that a restart
// of Bield cut short, until stopping is closed.
func newRollouts(h *handler, stopping <-chan struct{}) *rollouts {
	ctx := context.Background()
	if stopping != nil {
		limited, cancel := context.WithCancel(ctx)
		go func() {
			<-stopping
			cancel()
		}()
		ctx = limited
	}
	r := &rollouts{h: h, ctx: ctx, began: time.Now(), wake: make(chan struct{}, 1), busy: make(chan struct{}, 1)}
	raw, ok, err := h.opts.Store.KV(ctx, rolloutKey)
	if err == nil && ok {
		err = json.Unmarshal([]byte(raw), &r.latest)
	}
	if err != nil {
		h.log.Warn("read the latest rollout of the agents", "error", err)
		return r
	}
	if s := r.latest; s != nil {
		for i := range s.Machines {
			// The script may have been done or not, and can run again.
			if m := &s.Machines[i]; m.State == AgentRolloutRunning {
				m.State = AgentRolloutWaiting
			}
		}
		if s.count(AgentRolloutWaiting, AgentRolloutOffline) > 0 {
			r.goOnLocked()
		}
	}
	return r
}

func (r *rollouts) lock()   { r.busy <- struct{}{} }
func (r *rollouts) unlock() { <-r.busy }

// view returns the latest rollout, or nil.
func (r *rollouts) view() *AgentRollout {
	r.lock()
	defer r.unlock()
	if r.latest == nil {
		return nil
	}
	out := r.latest.AgentRollout
	out.Machines = slices.Clone(out.Machines)
	return &out
}

// saveLocked stores the latest rollout.
func (r *rollouts) saveLocked() {
	raw, err := json.Marshal(r.latest)
	if err == nil {
		err = r.h.opts.Store.SetKV(r.ctx, rolloutKey, string(raw))
	}
	if err != nil && r.ctx.Err() == nil {
		r.h.log.Warn("store the rollout of the agents", "error", err)
	}
}

// goOnLocked has loop look at the latest rollout, and starts it if it ended.
func (r *rollouts) goOnLocked() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
	if !r.looping {
		r.looping = true
		go r.loop()
	}
}

// errRolloutBusy is why a rollout can't start.
var errRolloutBusy = errors.New("Bield is still changing the agents of other machines; wait until it's done, or stop it first") //nolint:staticcheck // ST1005: Bield is a name.

// start replaces the latest rollout with s, which is its own from then on,
// unless that one is still at it.
func (r *rollouts) start(s *savedRollout) error {
	r.lock()
	defer r.unlock()
	if old := r.latest; old != nil {
		if old.Running {
			return errRolloutBusy
		}
		has := func(id string) bool {
			return slices.ContainsFunc(s.Machines, func(m AgentRolloutMachine) bool { return m.ID == id })
		}
		failed := map[string]int{}
		for _, m := range old.Machines {
			switch {
			case m.State == AgentRolloutFailed:
				failed[m.ID] = 1
			case m.State == AgentRolloutOffline && old.Action == s.Action && !has(m.ID):
				// Its turn still comes when it's back.
				s.Machines = append(s.Machines, m)
			}
		}
		// The first machine decides about the rest, so one that failed
		// before isn't it.
		slices.SortStableFunc(s.Machines, func(a, b AgentRolloutMachine) int { return failed[a.ID] - failed[b.ID] })
	}
	s.Running = true
	r.latest = s
	r.saveLocked()
	r.goOnLocked()
	return nil
}

// stop leaves out the machines whose turn hasn't come, or if there are none,
// forgets the rollout.
func (r *rollouts) stop() {
	r.lock()
	defer r.unlock()
	switch s := r.latest; {
	case s == nil:
		return
	case s.count(AgentRolloutWaiting, AgentRolloutOffline, AgentRolloutRunning) == 0:
		r.latest = nil
	default:
		s.skip()
	}
	r.saveLocked()
}

// loop gives each machine its turn, until none is left.
func (r *rollouts) loop() {
	var wg sync.WaitGroup
	defer wg.Wait()
	ticker := time.NewTicker(rolloutSweep)
	defer ticker.Stop()
	for {
		turns, more := r.next()
		for _, m := range turns {
			wg.Go(func() {
				state, why := r.change(m)
				r.done(m.ID, state, why)
			})
		}
		if !more {
			return
		}
		select {
		case <-r.ctx.Done():
			return
		case <-ticker.C:
		case <-r.wake:
		}
	}
}

// A turn is a machine whose agent a rollout changes now.
type turn struct {
	Device
	action AgentRolloutAction
	to     string
	url    string
	by     string
	// there says the agent already has the version, so it only has to report.
	there bool
}

// next returns the machines whose turn it is, and marks them as running. more
// is false if loop has nothing left to do.
func (r *rollouts) next() (turns []turn, more bool) {
	devices := map[string]Device{}
	for _, d := range r.h.opts.Feed.fresh(r.ctx).snap.Devices {
		devices[d.ID] = d
	}
	r.lock()
	defer r.unlock()
	s := r.latest
	if s == nil || r.ctx.Err() != nil {
		r.looping = false
		return nil, false
	}
	before := slices.Clone(s.Machines)
	wasRunning := s.Running
	atOnce := 1
	if s.count(AgentRolloutDone) > 0 {
		atOnce = rolloutAtOnce
	}
	free := atOnce - s.count(AgentRolloutRunning)
	for i := range s.Machines {
		m := &s.Machines[i]
		if m.State != AgentRolloutWaiting && m.State != AgentRolloutOffline {
			continue
		}
		d, known := devices[m.ID]
		switch {
		case (!known || !d.Online) && time.Since(s.StartedAt) > rolloutWait:
			m.State, m.Error = AgentRolloutSkipped, "It stayed offline for a week."
		case !known || !d.Online:
			m.State = AgentRolloutOffline
		case free <= 0 || r.unheard(d):
			m.State = AgentRolloutWaiting
		case d.Agent != nil && d.Agent.Version == m.To:
			// Such as by a script that a restart of Bield cut short. What Bield
			// heard can be the script's own heartbeat, so the agent has to send
			// another one.
			free--
			m.State = AgentRolloutRunning
			turns = append(turns, turn{Device: d, to: m.To, there: true})
		default:
			to, why := rolloutTo(d, s.Action)
			if why != "" {
				m.State, m.Error = AgentRolloutSkipped, d.Name+" "+why+"."
				continue
			}
			if s.Action == AgentRolloutRollback && (d.Agent.Version != m.From || to != m.To) {
				m.State, m.Error = AgentRolloutSkipped, "Its agent has changed since you asked for this, so Bield left it alone."
				continue
			}
			free--
			m.State, m.Name, m.From, m.To = AgentRolloutRunning, d.Name, d.Agent.Version, to
			turns = append(turns, turn{Device: d, action: s.Action, to: to, url: s.URL, by: s.By})
		}
	}
	s.Running = s.count(AgentRolloutWaiting, AgentRolloutRunning) > 0
	if !slices.Equal(before, s.Machines) || wasRunning != s.Running {
		r.saveLocked()
	}
	more = s.Running || s.count(AgentRolloutOffline) > 0
	r.looping = more
	return turns, more
}

// unheard says whether Bield just started and the device's agent hasn't
// reported since, so that what Bield knows of its version can be old.
func (r *rollouts) unheard(d Device) bool {
	return time.Since(r.began) < rolloutBeat && d.Agent != nil && d.Agent.LastSeen != nil && d.Agent.LastSeen.Before(r.began)
}

// done records how a machine's turn went. If no machine has worked yet and its
// script failed, the others are left out.
func (r *rollouts) done(id string, state AgentRolloutState, why rolloutError) {
	if r.ctx.Err() != nil {
		// Bield stops, and gives it another turn after it starts.
		return
	}
	r.lock()
	defer r.unlock()
	s := r.latest
	for i := range s.Machines {
		if m := &s.Machines[i]; m.ID == id {
			m.State, m.Error = state, why.text
		}
	}
	if state == AgentRolloutFailed && !why.unreachable && s.count(AgentRolloutDone) == 0 && s.count(AgentRolloutWaiting, AgentRolloutOffline) > 0 {
		s.Halted = true
		s.skip()
	}
	r.saveLocked()
	if state != AgentRolloutOffline {
		r.goOnLocked()
	}
}

// A rolloutError is why a machine's turn failed. Without text, it worked.
type rolloutError struct {
	text string
	// unreachable says Bield couldn't log in, which says nothing about the
	// agent it would have installed.
	unreachable bool
}

// change runs the script that updates or takes back a machine's agent, and
// waits for the agent to report.
func (r *rollouts) change(t turn) (AgentRolloutState, rolloutError) {
	h := r.h
	d, historyID, ok := h.deviceByID(t.ID)
	if !ok {
		return AgentRolloutOffline, rolloutError{}
	}
	if t.there {
		if !h.reportsVersion(r.ctx, historyID, t.to, time.Now()) {
			return AgentRolloutFailed, rolloutError{text: fmt.Sprintf("Version %s of the agent is installed, but sent no heartbeat for %v.", t.to, rolloutBeat)}
		}
		return AgentRolloutDone, rolloutError{}
	}
	windows := h.onWindows(d)
	path := "/api/agent/rollback.sh"
	if windows {
		path = "/api/agent/windows/rollback"
	}
	if t.action == AgentRolloutUpdate {
		code, _, err := h.opts.Store.NewEnrollmentCode(r.ctx, t.by, time.Now())
		if err != nil {
			h.log.Error("make an enrollment code", "error", err)
			return AgentRolloutFailed, rolloutError{text: "Bield couldn't make an enrollment code: " + err.Error()}
		}
		path = installPath(windows) + code
	}
	res, err := h.execOnDevice(r.ctx, d, string(t.action), t.url+path, t.url)
	ended := time.Now()
	var why rolloutError
	switch {
	case errors.Is(err, ssh.ErrOffline):
		return AgentRolloutOffline, why
	case err != nil:
		why = rolloutError{text: err.Error(), unreachable: !errors.Is(err, context.DeadlineExceeded)}
	case res.Code < 0:
		// The connection ended before the script did, which may have gone on.
		if !h.reportsVersion(r.ctx, historyID, t.to, ended) {
			why = rolloutError{text: "The connection ended before the script did.", unreachable: true}
		}
	case res.Code != 0:
		why.text = cmp.Or(tail(strings.TrimSpace(string(res.Stdout))), fmt.Sprintf("the script ended with exit code %d", res.Code))
	case !h.reportsVersion(r.ctx, historyID, t.to, ended):
		why.text = fmt.Sprintf("The script worked, but version %s of the agent sent no heartbeat in the %v after it.", t.to, rolloutBeat)
	}
	if why.text != "" {
		// When Bield stops, its connections end a moment before r.ctx does.
		select {
		case <-r.ctx.Done():
		case <-time.After(time.Second):
		}
	}
	if r.ctx.Err() != nil {
		return AgentRolloutRunning, why
	}
	h.logRun(r.ctx, t.ID, t.Name, t.by, string(t.action), why.text == "")
	if why.text != "" {
		return AgentRolloutFailed, why
	}
	return AgentRolloutDone, why
}

// reportsVersion waits for a heartbeat that arrives after at from an agent of
// this version, on the device whose history is kept under id.
func (h *handler) reportsVersion(ctx context.Context, id, version string, at time.Time) bool {
	ctx, cancel := context.WithTimeout(ctx, rolloutBeat)
	defer cancel()
	for {
		report := h.opts.Agents.Reports()[id]
		last, has := report.ReceivedAt, report.Version
		if id == store.HubID && h.opts.Feed.measuresHub() {
			hub := h.opts.Agents.Hub()
			last, has = hub.ReceivedAt, hub.Version
		}
		if last.After(at) && has == version {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// rolloutTo returns the version that action takes a machine's agent to, or why
// it can't.
func rolloutTo(d Device, action AgentRolloutAction) (to, why string) {
	switch a := d.Agent; {
	case a == nil || a.Version == "":
		return "", "has no agent that reports"
	case action == AgentRolloutUpdate && !a.Outdated:
		return "", "already has version " + a.Version + " of the agent"
	case action == AgentRolloutRollback && a.Previous == "":
		return "", "has no earlier version of the agent to go back to"
	case d.SSH == nil || d.SSH.State == SSHStateNotSetUp:
		return "", "has no SSH access set up, so change its agent there"
	case d.SSH.State == SSHStateHostKeyChanged:
		return "", "has another host key than the one Bield knows, so Bield won't log in"
	case action == AgentRolloutRollback:
		return a.Previous, ""
	default:
		return agent.Version, ""
	}
}

// getRollout answers GET /api/agents/rollout with the latest rollout, or a 204
// if there's none.
func (h *handler) getRollout(w http.ResponseWriter, r *http.Request) {
	if s := h.rollouts.view(); s != nil {
		h.writeJSON(w, r, http.StatusOK, s)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// startRollout answers POST /api/agents/rollout, which updates the agents of
// many machines over SSH, or takes them back. The answer only says it started.
func (h *handler) startRollout(w http.ResponseWriter, r *http.Request) {
	var body SetAgentRollout
	if !h.readJSON(w, r, &body) {
		return
	}
	if body.Action != AgentRolloutUpdate && body.Action != AgentRolloutRollback {
		h.writeJSON(w, r, http.StatusBadRequest, ErrorBody{Error: "action must be update or rollback"})
		return
	}
	s := &savedRollout{
		Action: body.Action, By: callerOf(r).login(), StartedAt: time.Now(),
		URL: h.agentURL(r),
	}
	devices := h.opts.Feed.fresh(r.Context()).snap.Devices
	add := func(d Device, to string) {
		s.Machines = append(s.Machines, AgentRolloutMachine{ID: d.ID, Name: d.Name, State: AgentRolloutWaiting, From: d.Agent.Version, To: to})
	}
	for i, id := range body.Devices {
		at := slices.IndexFunc(devices, func(d Device) bool { return d.ID == id })
		if at < 0 {
			h.notFound(w, r)
			return
		}
		if slices.Contains(body.Devices[:i], id) {
			continue
		}
		to, why := rolloutTo(devices[at], body.Action)
		if why != "" {
			h.writeJSON(w, r, http.StatusConflict, ErrorBody{Error: devices[at].Name + " " + why})
			return
		}
		add(devices[at], to)
	}
	if len(body.Devices) == 0 {
		for _, d := range devices {
			// One that's online and that Bield can't log in to would only fail.
			if to, why := rolloutTo(d, body.Action); why == "" && (!d.Online || d.SSH.State != SSHStateFailing) {
				add(d, to)
			}
		}
	}
	if len(s.Machines) == 0 {
		msg := "Bield can log in to no machine whose agent is old"
		if body.Action == AgentRolloutRollback {
			msg = "Bield can log in to no machine that has an earlier version of the agent to go back to"
		}
		h.writeJSON(w, r, http.StatusConflict, ErrorBody{Error: msg})
		return
	}
	machines := fmt.Sprintf("%d machines", len(s.Machines))
	if len(s.Machines) == 1 {
		machines = s.Machines[0].Name
	}
	if err := h.rollouts.start(s); err != nil {
		h.writeJSON(w, r, http.StatusConflict, ErrorBody{Error: err.Error()})
		return
	}
	msg := "Asked to update the agent on " + machines
	if body.Action == AgentRolloutRollback {
		msg = "Asked to take the agent back a version on " + machines
	}
	h.logAction(r, EventKindAgent, "", msg)
	h.writeJSON(w, r, http.StatusAccepted, h.rollouts.view())
}

// stopRollout answers DELETE /api/agents/rollout, which leaves out the
// machines whose turn hasn't come. If the rollout is over, Bield forgets it.
func (h *handler) stopRollout(w http.ResponseWriter, _ *http.Request) {
	h.rollouts.stop()
	w.WriteHeader(http.StatusNoContent)
}
