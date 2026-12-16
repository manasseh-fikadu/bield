// Package threads keeps the live threads of each device's coding tools: the
// sessions of Claude Code, Codex, OpenCode and Pi whose process is alive. The
// agent sends their states in every heartbeat, and a full report when the hub
// asks for one. A Store keeps both in memory only, so after a restart the hub
// asks each agent for a new report on its next heartbeat.
package threads

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/manasseh-fikadu/bield/internal/agents"
)

const (
	// MaxThreads is the most threads a device reports.
	MaxThreads = 100
	// maxTitle is the longest title, project or tmux target, in characters.
	maxTitle = 120
	// maxID is the longest session ID.
	maxID = 128
	// maxPIDStart is the longest process start time.
	maxPIDStart = 32
	// maxLeftOut is the most threads a report can say it left out.
	maxLeftOut = 1_000_000
	// DropAfter is how long a device's threads stay after its agent went
	// stale.
	DropAfter = time.Hour
)

// A thread's states.
const (
	Working = "working" // busy on a turn
	Waiting = "waiting" // blocked on a permission prompt or a question to the user
	Idle    = "idle"    // the turn finished, and the process is alive
)

// A Beat is the "threads" field of a heartbeat, sent every 15 seconds:
//
//	"threads":{"v":1,"hash":"<hash of the last full report>",
//	  "list":[{"id":"…","tool":"claude","s":"working|waiting|idle","at":<unix last activity>}]}
//
// The hash is the lowercase hex SHA-256 of the body of the last full report
// the agent sent, byte for byte.
type Beat struct {
	V    int    `json:"v"`
	Hash string `json:"hash"`
	List []struct {
		ID    string `json:"id"`
		Tool  string `json:"tool"`
		State string `json:"s"`
		At    int64  `json:"at"`
	} `json:"list"`
}

// A Report is the body of POST /api/agent/threads, which the agent sends
// when the heartbeat's answer has "threads":{"report":true}:
//
//	{"v":1,"threads":[{"id","tool","state","title","project","startedAt",
//	  "lastActivityAt","pid","pidStart","tmux"}],"leftOut":N}
//
// Times are Unix seconds. pidStart is the process's start time as the agent
// reads it, a number or a string, which Bield only hands back. leftOut is how
// many threads the agent left out to send at most MaxThreads.
type Report struct {
	V       int `json:"v"`
	Threads []struct {
		ID             string          `json:"id"`
		Tool           string          `json:"tool"`
		State          string          `json:"state"`
		Title          string          `json:"title"`
		Project        string          `json:"project"`
		StartedAt      int64           `json:"startedAt"`
		LastActivityAt int64           `json:"lastActivityAt"`
		PID            int64           `json:"pid"`
		PIDStart       json.RawMessage `json:"pidStart"`
		Tmux           string          `json:"tmux"`
	} `json:"threads"`
	LeftOut int `json:"leftOut"`
}

// A Thread is one live session of a coding tool.
type Thread struct {
	ID, Tool, State, Title, Project string
	StartedAt, LastActivityAt       time.Time
	PID                             int
	PIDStart, Tmux                  string
}

// A View is what the hub knows of one device's threads.
type View struct {
	Threads []Thread
	LeftOut int
	// SeenAt is when the latest heartbeat or report came. Stale says the
	// agent went quiet, so the threads may be gone.
	SeenAt time.Time
	Stale  bool
}

// A Store keeps the latest threads of each device, by the ID its history is
// kept under. It's safe for concurrent use.
type Store struct {
	mu      sync.Mutex
	devices map[string]*device
}

type device struct {
	hash     string // "" until a report came
	report   []Thread
	leftOut  int
	reportAt time.Time
	// beat holds the latest heartbeat's states by key, which win over the
	// report's if they came after it.
	beat   map[string]beatState
	beatAt time.Time
	seenAt time.Time
}

type beatState struct {
	state string
	at    time.Time
}

// NewStore returns an empty Store.
func NewStore() *Store { return &Store{devices: map[string]*device{}} }

func key(tool, id string) string { return tool + "\x00" + id }

// Beat takes the threads field of a heartbeat that came at now. It reports
// whether the hub needs a full report, because it has none or the hash
// differs, and whether the device's threads changed. A field it can't read,
// or of another version, is left out; so are entries it can't read.
func (s *Store) Beat(deviceID string, raw json.RawMessage, now time.Time) (needReport, changed bool) {
	var b Beat
	if len(raw) == 0 || json.Unmarshal(raw, &b) != nil || b.V != 1 {
		return false, false
	}
	states := make(map[string]beatState, len(b.List))
	for _, e := range b.List {
		if len(states) == MaxThreads {
			break
		}
		if validID(e.ID) && validTool(e.Tool) && validState(e.State) {
			states[key(e.Tool, e.ID)] = beatState{e.State, unix(e.At, now)}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.devices[deviceID]
	if d == nil || now.Sub(d.seenAt) > agents.StaleAfter+DropAfter {
		// A device back after DropAfter starts again, and is asked for a
		// new report.
		d = &device{}
		s.devices[deviceID] = d
	}
	before := d.view(now)
	d.beat, d.beatAt, d.seenAt = states, now, now
	return d.hash == "" || d.hash != b.Hash, d.hash != "" && !sameStates(before, d.view(now))
}

// Report takes the body of a full report that came at now, and reports
// whether the device's threads changed. It fails if the report isn't one
// Bield takes, and keeps the one before.
func (s *Store) Report(deviceID string, body []byte, now time.Time) (changed bool, err error) {
	var rep Report
	if err := json.Unmarshal(body, &rep); err != nil {
		return false, fmt.Errorf("can't read the report: %w", err)
	}
	list, err := rep.clean(now)
	if err != nil {
		return false, err
	}
	sum := sha256.Sum256(body)
	hash := hex.EncodeToString(sum[:])
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.devices[deviceID]
	if d == nil {
		d = &device{}
		s.devices[deviceID] = d
	}
	stale := d.seenAt.IsZero() || now.Sub(d.seenAt) > agents.StaleAfter
	changed = stale || d.hash != hash
	d.hash, d.report, d.leftOut, d.reportAt, d.seenAt = hash, list, rep.LeftOut, now, now
	return changed, nil
}

// Forget drops what a device reported, such as when watching its coding
// tools is turned off or its agent is revoked.
func (s *Store) Forget(deviceID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.devices, deviceID)
}

// Device returns a device's threads at now, if it has any report. A device
// whose agent has been stale for DropAfter has none.
func (s *Store) Device(deviceID string, now time.Time) (View, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.devices[deviceID]
	if d == nil || d.hash == "" {
		return View{}, false
	}
	if now.Sub(d.seenAt) > agents.StaleAfter+DropAfter {
		delete(s.devices, deviceID)
		return View{}, false
	}
	return d.view(now), true
}

// view merges the report with the heartbeat's states that came after it.
func (d *device) view(now time.Time) View {
	v := View{LeftOut: d.leftOut, SeenAt: d.seenAt, Stale: now.Sub(d.seenAt) > agents.StaleAfter}
	v.Threads = make([]Thread, len(d.report))
	for i, t := range d.report {
		if b, ok := d.beat[key(t.Tool, t.ID)]; ok && !d.beatAt.Before(d.reportAt) {
			t.State = b.state
			if b.at.After(t.LastActivityAt) {
				t.LastActivityAt = b.at
			}
		}
		v.Threads[i] = t
	}
	return v
}

// sameStates reports whether two views show the same threads in the same
// states and staleness. Times of last activity don't count.
func sameStates(a, b View) bool {
	if a.Stale != b.Stale || len(a.Threads) != len(b.Threads) {
		return false
	}
	for i := range a.Threads {
		x, y := a.Threads[i], b.Threads[i]
		if x.Tool != y.Tool || x.ID != y.ID || x.State != y.State {
			return false
		}
	}
	return true
}

// clean checks a report and returns its threads, with text on one line and
// cut to length.
func (rep Report) clean(now time.Time) ([]Thread, error) {
	switch {
	case rep.V != 1:
		return nil, errors.New("this report's format isn't one Bield knows; update the agent")
	case len(rep.Threads) > MaxThreads:
		return nil, fmt.Errorf("a report has at most %d threads, not %d", MaxThreads, len(rep.Threads))
	case rep.LeftOut < 0 || rep.LeftOut > maxLeftOut:
		return nil, fmt.Errorf("leftOut %d isn't a count of threads", rep.LeftOut)
	}
	list := make([]Thread, 0, len(rep.Threads))
	seen := make(map[string]bool, len(rep.Threads))
	for i, t := range rep.Threads {
		k := key(t.Tool, t.ID)
		switch {
		case !validID(t.ID):
			return nil, fmt.Errorf("thread %d has no session ID Bield takes", i)
		case !validTool(t.Tool):
			return nil, fmt.Errorf("thread %d has no tool Bield takes", i)
		case !validState(t.State):
			return nil, fmt.Errorf("thread %d has state %q, not working, waiting or idle", i, cut(t.State, maxShort))
		case t.PID < 0 || t.PID > 1<<31-1:
			return nil, fmt.Errorf("thread %d has pid %d", i, t.PID)
		case seen[k]:
			return nil, fmt.Errorf("thread %d is in the report twice", i)
		}
		seen[k] = true
		start, err := pidStart(t.PIDStart)
		if err != nil {
			return nil, fmt.Errorf("thread %d: %w", i, err)
		}
		list = append(list, Thread{
			ID: t.ID, Tool: t.Tool, State: t.State,
			Title: cut(t.Title, maxTitle), Project: cut(t.Project, maxTitle), Tmux: cut(t.Tmux, maxTitle),
			StartedAt: unix(t.StartedAt, now), LastActivityAt: unix(t.LastActivityAt, now),
			PID: int(t.PID), PIDStart: start,
		})
	}
	return list, nil
}

const maxShort = 32

func validState(s string) bool { return s == Working || s == Waiting || s == Idle }

// validTool says whether s could be a tool's name, such as claude: a short
// word in lowercase. Tools Bield doesn't know yet are taken, for newer agents.
func validTool(s string) bool {
	if s == "" || len(s) > maxShort {
		return false
	}
	for _, c := range s {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

// validID says whether s could be a session ID: printable, with no spaces.
func validID(s string) bool {
	if s == "" || len(s) > maxID {
		return false
	}
	for _, c := range s {
		if c > unicode.MaxASCII || !unicode.IsGraphic(c) || unicode.IsSpace(c) {
			return false
		}
	}
	return true
}

// pidStart reads a process start time, which can be a number or a string.
func pidStart(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		var n json.Number
		if json.Unmarshal(raw, &n) != nil {
			return "", errors.New("pidStart is neither a number nor a string")
		}
		s = n.String()
	}
	if s = cut(s, maxPIDStart+1); len(s) > maxPIDStart {
		return "", errors.New("pidStart is too long")
	}
	return s, nil
}

// unix returns a time in Unix seconds, or the zero time for none. A time
// after now is now, so a machine's fast clock can't put a thread ahead.
func unix(sec int64, now time.Time) time.Time {
	if sec <= 0 {
		return time.Time{}
	}
	t := time.Unix(sec, 0)
	if t.After(now) {
		return now.Truncate(time.Second)
	}
	return t
}

// cut returns s on one line, trimmed and cut to at most n characters.
func cut(s string, n int) string {
	s = strings.TrimSpace(strings.Join(strings.FieldsFunc(s, unicode.IsControl), " "))
	if r := []rune(s); len(r) > n {
		s = strings.TrimSpace(string(r[:n]))
	}
	return s
}
