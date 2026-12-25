// Package inference keeps the local model runners on each device, such as
// Ollama or vLLM, and the models they serve, as the device's agent finds
// them. While finding them is on, the agent sends the hash of its last report
// in every heartbeat, and the full report when the hub asks for one. A Store
// keeps the reports in memory only, so after a restart the hub asks each agent
// for a new report on its next heartbeat.
package inference

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/manasseh-fikadu/bield/internal/agents"
)

const (
	// MaxReport is the largest report Bield reads, in bytes.
	MaxReport = 1 << 20
	// MaxRunners is the most runners a device reports.
	MaxRunners = 20
	// MaxModels is the most models a runner reports.
	MaxModels = 200
	// maxID is the longest model ID, in characters.
	maxID = 256
	// maxError is the longest error a runner reports, in characters.
	maxError = 200
	// maxName is the longest process, unit, container or other name, in
	// characters.
	maxName = 120
	// maxLeftOut is the most runners and models a report can say it left
	// out.
	maxLeftOut = 1_000_000
	// DropAfter is how long a device's runners stay after its agent went
	// stale.
	DropAfter = time.Hour
)

// Kinds are the runners Bield knows, by the names the agent reports them
// with (see agent/testdata/inference/README.md), and OpenAI for any other
// server that answers like OpenAI's API.
var Kinds = []string{
	"ollama", "lmstudio", "vllm", "sglang", "llama-server", "llamafile", "llama-swap", "localai",
	"text-generation-webui", "tgi", "jan", "koboldcpp", "xinference", "mlx-lm", "tabbyapi",
	"aphrodite", "lmdeploy", "docker-model-runner", "nim", "mlc-llm", "lemonade",
	OpenAI,
}

// OpenAI is the kind of a runner the agent can't name, and of one whose
// kind this version of Bield doesn't know.
const OpenAI = "openai"

// Labels name each of Kinds for people.
var Labels = map[string]string{
	"ollama": "Ollama", "lmstudio": "LM Studio", "vllm": "vLLM", "sglang": "SGLang", "llama-server": "llama.cpp",
	"llamafile": "llamafile", "llama-swap": "llama-swap", "localai": "LocalAI", "text-generation-webui": "text-generation-webui",
	"tgi": "TGI", "jan": "Jan", "koboldcpp": "KoboldCpp", "xinference": "Xinference", "mlx-lm": "MLX LM", "tabbyapi": "TabbyAPI",
	"aphrodite": "Aphrodite", "lmdeploy": "LMDeploy", "docker-model-runner": "Docker Model Runner", "nim": "NVIDIA NIM",
	"mlc-llm": "MLC LLM", "lemonade": "Lemonade", OpenAI: "OpenAI-compatible",
}

// TypeUnknown is the type of a model the agent can't tell, and of one whose
// type this version of Bield doesn't know.
const TypeUnknown = "unknown"

// modelTypes are the model types Bield knows.
var modelTypes = []string{"text", "vision", "embedding", "image", TypeUnknown}

// A runner's states.
const (
	Up       = "up"
	NeedsKey = "needs-key" // it answers 401, so Bield can't list its models
	Stopped  = "stopped"   // its unit or container is there but not running
	Failed   = "error"
	// Starting is a runner Bield started that doesn't answer yet. Only the
	// hub says it, never an agent.
	Starting = "starting"
)

const (
	// lookTime is how long after a start or stop an agent may still report
	// what it saw before: it looks once a minute, and takes a while to.
	lookTime = 90 * time.Second
	// startTime is how long a runner may take to answer after a start, since
	// some load a model first.
	startTime = 10 * time.Minute
)

// What happened to a runner last.
const (
	EventFound    = "found"
	EventWentAway = "went-away"
	EventNeedsKey = "needs-key" // its status changed to needs-key
	EventStarted  = "started"   // by Bield
	EventStopped  = "stopped"   // by Bield
)

// A Beat is the "inference" field of a heartbeat, sent while finding runners
// is on:
//
//	"inference":{"v":1,"hash":"<hash of the last full report>"}
//
// The hash is the lowercase hex SHA-256 of the body of the last full report
// the agent sent, byte for byte.
type Beat struct {
	V    int    `json:"v"`
	Hash string `json:"hash"`
}

// A Report is the body of POST /api/agent/inference, which the agent sends
// when the heartbeat's answer has "inference":{"report":true}:
//
//	{"v":1,"runners":[{"port":11434,"bind":"loopback|all","kind":"ollama","version","status":"up|needs-key|stopped|error",
//	  "error","pid","process","unit","unitUser","container",
//	  "models":[{"id":"llama3.2:3b","state":"loaded|available","type":"text|vision|embedding|image|unknown","ctx","size","quant"}]}],
//	  "leftOut":0}
//
// Every field but port, kind, status and models can be left out. A kind or
// type Bield doesn't know is kept as openai or unknown, so that a newer agent
// is never refused by an older Bield; any other field it can't take refuses
// the whole report. leftOut is how many runners or models the agent left
// out to send at most MaxRunners runners and MaxModels models a runner.
type Report struct {
	V       int `json:"v"`
	Runners []struct {
		Port      int64  `json:"port"`
		Bind      string `json:"bind"`
		Kind      string `json:"kind"`
		Version   string `json:"version"`
		Status    string `json:"status"`
		Error     string `json:"error"`
		PID       int64  `json:"pid"`
		Socket    int64  `json:"socket"`
		Process   string `json:"process"`
		Unit      string `json:"unit"`
		UnitUser  string `json:"unitUser"`
		Container string `json:"container"`
		Models    []struct {
			ID    string `json:"id"`
			State string `json:"state"`
			Type  string `json:"type"`
			Ctx   int64  `json:"ctx"`
			Size  int64  `json:"size"`
			Quant string `json:"quant"`
		} `json:"models"`
	} `json:"runners"`
	LeftOut int `json:"leftOut"`
}

// A Runner is one program on a device that serves models.
type Runner struct {
	Port                               int
	Bind, Kind, Version, Status, Error string
	PID                                int
	// Socket is the inode of the socket it listens on, which a new run has
	// another of, from an agent that can't see its PID.
	Socket                             int64
	Process, Unit, UnitUser, Container string
	Models                             []Model
	Last                               Event
	// UnknownKind says the agent reported a kind this Bield doesn't know,
	// kept as OpenAI, which may be a proxy to paid cloud APIs.
	UnknownKind bool
}

// A Model is one model a runner serves.
type Model struct {
	ID, State, Type string
	Ctx, Size       int64
	Quant           string
}

// An Event is what happened to a runner last, and when.
type Event struct {
	What string
	At   time.Time
}

// A Gone runner is one a device reported before and no longer does. Its last
// event is always EventWentAway.
type Gone struct {
	Port int
	Kind string
	Last Event
}

// A View is what the hub knows of one device's runners.
type View struct {
	Runners []Runner
	// Gone are the runners that went away in the last DropAfter.
	Gone    []Gone
	LeftOut int
	// SeenAt is when the latest heartbeat or report came. Stale says the
	// agent went quiet, so the runners may be gone.
	SeenAt time.Time
	Stale  bool
}

// A Store keeps the latest runners of each device, by the ID its history is
// kept under. It's safe for concurrent use.
type Store struct {
	mu      sync.Mutex
	devices map[string]*device
	counts  map[countKey]*tally
	// changes counts what changed, so a reader can tell its copy is old.
	changes atomic.Uint64
}

// A countKey is one model of one runner of a device.
type countKey struct {
	device string
	port   int
	model  string
}

// A tally counts the requests Bield sent one model in each of the last 60
// minutes, and those that failed.
type tally struct {
	minute          [60]int64 // the Unix minute each slot counts
	requests, fails [60]int
}

type device struct {
	hash    string // "" until a report came
	runners []Runner
	gone    map[int]Gone
	leftOut int
	seenAt  time.Time
	// acted are the runners Bield started or stopped, by port, until the
	// agent reports what became of them. A stopped one stays, since an agent
	// sees no stopped container, and Bield couldn't start it again.
	acted map[int]action
}

// An action is a runner as Bield left it when it started or stopped it.
type action struct {
	Runner
	// down says that the agent has looked since the stop and it wasn't
	// running, so if it answers now, it's the new run.
	down bool
}

// NewStore returns an empty Store.
func NewStore() *Store {
	return &Store{devices: map[string]*device{}, counts: map[countKey]*tally{}}
}

// Count adds requests that Bield sent to a model of the runner on port of a
// device in the minute of at, failed of which failed.
func (s *Store) Count(deviceID string, port int, model string, requests, failed int, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := countKey{deviceID, port, model}
	t := s.counts[k]
	if t == nil {
		t = &tally{}
		s.counts[k] = t
	}
	m := at.Unix() / 60
	i := m % 60
	if t.minute[i] != m {
		t.minute[i], t.requests[i], t.fails[i] = m, 0, 0
	}
	t.requests[i] += requests
	t.fails[i] += failed
}

// Requests returns how many requests Bield sent a model of the runner on
// port of a device in the hour before now, and how many of them failed.
func (s *Store) Requests(deviceID string, port int, model string, now time.Time) (requests, failed int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.counts[countKey{deviceID, port, model}]
	if t == nil {
		return 0, 0
	}
	m := now.Unix() / 60
	for i, at := range t.minute {
		if at > m-60 && at <= m {
			requests += t.requests[i]
			failed += t.fails[i]
		}
	}
	return requests, failed
}

// Changes returns a number that changes whenever what the Store holds does,
// except when a device was last seen, which SeenAt says. It does change when
// a device that went quiet is back.
func (s *Store) Changes() uint64 { return s.changes.Load() }

// SeenAt returns when the latest heartbeat or report of a device came, or the
// zero time for one the Store has nothing of.
func (s *Store) SeenAt(deviceID string) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := s.devices[deviceID]; d != nil {
		return d.seenAt
	}
	return time.Time{}
}

// Beat takes the inference field of a heartbeat that came at now, and reports
// whether the hub needs a full report, because it has none or the hash
// differs. A field it can't read, or of another version, is left out.
func (s *Store) Beat(deviceID string, raw json.RawMessage, now time.Time) (needReport bool) {
	var b Beat
	if len(raw) == 0 || json.Unmarshal(raw, &b) != nil || b.V != 1 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.devices[deviceID]
	if d == nil || dropped(d, now) {
		// A device back after DropAfter starts again, and is asked for a
		// new report.
		d = s.restart(deviceID, d)
	}
	if stale(d, now) {
		s.changes.Add(1)
	}
	d.seenAt = now
	if d.settle(now) {
		s.changes.Add(1)
	}
	return d.hash == "" || d.hash != b.Hash
}

// Started records that Bield started r, a runner of a device, at now, so
// that it shows as starting before the agent looks again.
func (s *Store) Started(deviceID string, r Runner, now time.Time) {
	r.Status, r.Last = Starting, Event{EventStarted, now}
	s.act(deviceID, r)
}

// Stopped records that Bield stopped r, a runner of a device, at now, so that
// it shows as stopped before the agent looks again, and can be started again.
func (s *Store) Stopped(deviceID string, r Runner, now time.Time) {
	r.Status, r.Last = Stopped, Event{EventStopped, now}
	s.act(deviceID, r)
}

// Drop forgets that Bield started or stopped the runner on port of a device,
// as when its container isn't there anymore.
func (s *Store) Drop(deviceID string, port int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := s.devices[deviceID]; d != nil {
		delete(d.acted, port)
		s.changes.Add(1)
	}
}

func (s *Store) act(deviceID string, r Runner) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.devices[deviceID]
	if d == nil {
		return
	}
	if d.acted == nil {
		d.acted = map[int]action{}
	}
	r.Error, r.Models = "", []Model{}
	d.acted[r.Port] = action{Runner: r, down: d.down(r)}
	s.changes.Add(1)
}

// Report takes the body of a full report that came at now. It fails if the
// report isn't one Bield takes, and keeps the one before.
func (s *Store) Report(deviceID string, body []byte, now time.Time) error {
	var rep Report
	if err := json.Unmarshal(body, &rep); err != nil {
		return fmt.Errorf("can't read the report: %w", err)
	}
	runners, err := rep.clean()
	if err != nil {
		return err
	}
	sum := sha256.Sum256(body)
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.devices[deviceID]
	if d == nil || dropped(d, now) {
		d = s.restart(deviceID, d)
	}
	d.update(runners, now)
	d.settle(now)
	s.pruneCounts(deviceID, runners)
	d.hash, d.leftOut, d.seenAt = hex.EncodeToString(sum[:]), rep.LeftOut, now
	s.changes.Add(1)
	return nil
}

// restart starts a device's runners again, with s.mu held, dropping its
// counts too if old, what it had, is there.
func (s *Store) restart(deviceID string, old *device) *device {
	if old != nil {
		s.forget(deviceID)
	}
	d := &device{}
	s.devices[deviceID] = d
	return d
}

// pruneCounts drops a device's counts of the models that aren't among its
// runners now, with s.mu held, so a model that left keeps no tally.
func (s *Store) pruneCounts(deviceID string, runners []Runner) {
	for k := range s.counts {
		if k.device == deviceID && !slices.ContainsFunc(runners, func(r Runner) bool {
			return r.Port == k.port && slices.ContainsFunc(r.Models, func(m Model) bool { return m.ID == k.model })
		}) {
			delete(s.counts, k)
		}
	}
}

// update replaces the device's runners with a new report's, and works out
// what happened to each.
func (d *device) update(runners []Runner, now time.Time) {
	before := make(map[int]Runner, len(d.runners))
	for _, r := range d.runners {
		before[r.Port] = r
	}
	if d.gone == nil {
		d.gone = map[int]Gone{}
	}
	for i, r := range runners {
		old, ok := before[r.Port]
		delete(before, r.Port)
		delete(d.gone, r.Port)
		switch {
		case !ok || old.Kind != r.Kind:
			r.Last = Event{EventFound, now}
		case r.Status == NeedsKey && old.Status != NeedsKey:
			r.Last = Event{EventNeedsKey, now}
		default:
			r.Last = old.Last
		}
		runners[i] = r
	}
	for port, r := range before {
		d.gone[port] = Gone{Port: port, Kind: r.Kind, Last: Event{EventWentAway, now}}
	}
	d.runners = runners
	d.pruneGone(now)
}

// settle forgets the runners Bield started or stopped that the agent's report
// says enough about at now, and reports whether there were any.
func (d *device) settle(now time.Time) (changed bool) {
	for port, a := range d.acted {
		i := d.find(a.Runner)
		if !a.down && d.down(a.Runner) {
			a.down = true
			d.acted[port] = a
		}
		var done bool
		switch age := now.Sub(a.Last.At); {
		case i < 0:
			// Nothing answers there: what a stop does, and a start until the
			// runner is ready. One that never gets there has stopped, which
			// the agent can't see of a container, or of a service with a name
			// it doesn't know.
			if a.Status == Starting && age > startTime {
				a.Status, changed = Stopped, true
				d.acted[port] = a
			}
		case a.Status == Starting:
			// The agent may still say what it saw before Bield stopped it.
			done = age > lookTime || (d.runners[i].Status != Stopped && (a.down || !sameRunner(d.runners[i], a.Runner)))
		case d.runners[i].Status == Stopped:
			done = true
		default:
			// Either the agent hasn't looked since the stop, or it runs again.
			done = age > lookTime || !sameRunner(d.runners[i], a.Runner)
		}
		if done {
			delete(d.acted, port)
			changed = true
		}
	}
	return changed
}

// find returns the index of what the agent reports about a, a runner Bield
// started or stopped: what's on its port, or else its service or container on
// another port, or -1. The agent reports a stopped service on the usual port of
// its kind, whichever it had.
func (d *device) find(a Runner) int {
	if i := slices.IndexFunc(d.runners, func(r Runner) bool { return r.Port == a.Port }); i >= 0 {
		return i
	}
	return slices.IndexFunc(d.runners, func(r Runner) bool {
		return (a.Unit != "" || a.Container != "") && r.Unit == a.Unit && r.UnitUser == a.UnitUser && r.Container == a.Container
	})
}

// down reports whether the agent's report has r, a runner Bield started or
// stopped, as not running.
func (d *device) down(r Runner) bool {
	i := d.find(r)
	return i < 0 || d.runners[i].Status == Stopped
}

// sameRunner reports whether a and b are the same run of the
// same program.
func sameRunner(a, b Runner) bool {
	return a.Kind == b.Kind && a.PID == b.PID && a.Socket == b.Socket && a.Unit == b.Unit && a.UnitUser == b.UnitUser && a.Container == b.Container
}

// pruneGone forgets runners that went away more than DropAfter ago, and keeps
// at most MaxRunners of the others, the latest.
func (d *device) pruneGone(now time.Time) {
	for port, g := range d.gone {
		if now.Sub(g.Last.At) > DropAfter {
			delete(d.gone, port)
		}
	}
	for len(d.gone) > MaxRunners {
		oldest := -1
		for port, g := range d.gone {
			if oldest == -1 || g.Last.At.Before(d.gone[oldest].Last.At) || g.Last.At.Equal(d.gone[oldest].Last.At) && port < oldest {
				oldest = port
			}
		}
		delete(d.gone, oldest)
	}
}

// Forget drops what a device reported, such as when its agent is revoked.
func (s *Store) Forget(deviceID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forget(deviceID)
}

// forget drops a device's runners and counts, with s.mu held.
func (s *Store) forget(deviceID string) {
	delete(s.devices, deviceID)
	s.changes.Add(1)
	for k := range s.counts {
		if k.device == deviceID {
			delete(s.counts, k)
		}
	}
}

// Clear drops what every device reported, such as when finding runners is
// turned off.
func (s *Store) Clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.devices) > 0 {
		s.devices = map[string]*device{}
		s.changes.Add(1)
	}
	if len(s.counts) > 0 {
		s.counts = map[countKey]*tally{}
	}
}

// Device returns a device's runners at now, if it has any report. A device
// whose agent has been stale for DropAfter has none.
func (s *Store) Device(deviceID string, now time.Time) (View, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.devices[deviceID]
	if d == nil || d.hash == "" {
		return View{}, false
	}
	if dropped(d, now) {
		s.forget(deviceID)
		return View{}, false
	}
	d.pruneGone(now)
	v := View{Runners: make([]Runner, 0, len(d.runners)+len(d.acted)), LeftOut: d.leftOut, SeenAt: d.seenAt, Stale: stale(d, now)}
	for _, r := range d.runners {
		if _, ok := d.acted[r.Port]; !ok {
			v.Runners = append(v.Runners, r)
		}
	}
	for _, a := range d.acted {
		v.Runners = append(v.Runners, a.Runner)
	}
	slices.SortStableFunc(v.Runners, func(a, b Runner) int { return a.Port - b.Port })
	for port, g := range d.gone {
		if _, ok := d.acted[port]; !ok {
			v.Gone = append(v.Gone, g)
		}
	}
	slices.SortFunc(v.Gone, func(a, b Gone) int { return a.Port - b.Port })
	return v, true
}

// stale reports whether a device's agent went quiet.
func stale(d *device, now time.Time) bool {
	return now.Sub(d.seenAt) > agents.StaleAfter
}

// dropped reports whether a device's agent has been stale for DropAfter.
func dropped(d *device, now time.Time) bool {
	return now.Sub(d.seenAt) > agents.StaleAfter+DropAfter
}

// clean checks a report and returns its runners. A report with anything
// Bield doesn't take is refused whole, with why.
func (rep Report) clean() ([]Runner, error) {
	switch {
	case rep.V != 1:
		return nil, errors.New("this report's format isn't one Bield knows; update the agent")
	case len(rep.Runners) > MaxRunners:
		return nil, fmt.Errorf("a report has at most %d runners, not %d", MaxRunners, len(rep.Runners))
	case rep.LeftOut < 0 || rep.LeftOut > maxLeftOut:
		return nil, fmt.Errorf("leftOut %d isn't a count of runners or models", rep.LeftOut)
	}
	out := make([]Runner, 0, len(rep.Runners))
	ports := make(map[int64]bool, len(rep.Runners))
	for i, r := range rep.Runners {
		bad := func(format string, a ...any) error {
			return fmt.Errorf("runner %d: "+format, append([]any{i}, a...)...)
		}
		switch {
		case r.Port < 1 || r.Port > 65535:
			return nil, bad("port %d isn't 1-65535", r.Port)
		case ports[r.Port]:
			return nil, bad("port %d is in the report twice", r.Port)
		case r.Kind == "":
			return nil, bad("has no kind")
		case r.Status != Up && r.Status != NeedsKey && r.Status != Stopped && r.Status != Failed:
			return nil, bad("status %q isn't up, needs-key, stopped or error", cut(r.Status))
		case r.Bind != "" && r.Bind != "loopback" && r.Bind != "all":
			return nil, bad("bind %q isn't loopback or all", cut(r.Bind))
		case r.Models == nil:
			return nil, bad("has no models list")
		case len(r.Models) > MaxModels:
			return nil, bad("has %d models, and a runner has at most %d", len(r.Models), MaxModels)
		case !text(r.Error, maxError):
			return nil, bad("error isn't printable text of at most %d characters", maxError)
		case r.PID < 0 || r.PID > 1<<31-1:
			return nil, bad("pid %d isn't a process ID", r.PID)
		case r.Socket < 0 || r.Socket > 1<<32-1:
			return nil, bad("socket %d isn't an inode", r.Socket)
		}
		for _, f := range [][2]string{
			{"version", r.Version}, {"process", r.Process}, {"unit", r.Unit}, {"unitUser", r.UnitUser}, {"container", r.Container},
		} {
			if !text(f[1], maxName) {
				return nil, bad("%s isn't printable text of at most %d characters", f[0], maxName)
			}
		}
		ports[r.Port] = true
		kind := r.Kind
		if !slices.Contains(Kinds, kind) {
			// A kind from a newer agent: keeping the runner as one that
			// answers like OpenAI, rather than refusing the report, means a
			// newer agent never blanks its machine on an older Bield. Agents
			// still send only Kinds.
			kind = OpenAI
		}
		run := Runner{
			Port: int(r.Port), Bind: r.Bind, Kind: kind, Version: r.Version, Status: r.Status, Error: r.Error,
			PID: int(r.PID), Socket: r.Socket, Process: r.Process, Unit: r.Unit, UnitUser: r.UnitUser, Container: r.Container,
			Models: make([]Model, 0, len(r.Models)), UnknownKind: kind != r.Kind,
		}
		ids := make(map[string]bool, len(r.Models))
		for j, m := range r.Models {
			switch {
			case m.ID == "" || !text(m.ID, maxID):
				return nil, bad("model %d has no ID of at most %d printable characters", j, maxID)
			case ids[m.ID]:
				return nil, bad("model %q is in the report twice", cut(m.ID))
			case m.State != "" && m.State != "loaded" && m.State != "available":
				return nil, bad("model %d has state %q, not loaded or available", j, cut(m.State))
			case m.Ctx < 0 || m.Size < 0:
				return nil, bad("model %d has a negative ctx or size", j)
			case !text(m.Quant, maxName):
				return nil, bad("model %d has a quant that isn't printable text of at most %d characters", j, maxName)
			}
			ids[m.ID] = true
			typ := m.Type
			if typ != "" && !slices.Contains(modelTypes, typ) {
				// A type from a newer agent, kept for the same reason as a
				// kind.
				typ = TypeUnknown
			}
			run.Models = append(run.Models, Model{ID: m.ID, State: m.State, Type: typ, Ctx: m.Ctx, Size: m.Size, Quant: m.Quant})
		}
		out = append(out, run)
	}
	return out, nil
}

// text says whether s is printable text, with no line breaks or other
// control characters, of at most n characters. "" is.
func text(s string, n int) bool {
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > n {
		return false
	}
	for _, c := range s {
		if !unicode.IsPrint(c) {
			return false
		}
	}
	return true
}

// cut returns the start of a value that a refusal quotes.
func cut(s string) string {
	if r := []rune(s); len(r) > 32 {
		return string(r[:32]) + "…"
	}
	return s
}
