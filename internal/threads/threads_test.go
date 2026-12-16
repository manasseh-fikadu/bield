package threads

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/agents"
)

func TestReport_clean(t *testing.T) {
	t.Parallel()
	thread := func(fields string) string {
		return `{"v":1,"threads":[{"id":"s1","tool":"claude","state":"idle"` + fields + `}],"leftOut":0}`
	}
	many := `{"v":1,"threads":[` + strings.Repeat(`{"id":"s","tool":"claude","state":"idle"},`, MaxThreads) + `{}]}`
	for _, tt := range []struct {
		name, body, wantErr string
		want                Thread
	}{
		{name: "a thread", body: thread(`,"title":" Fix\nthe build ","pid":4242,"pidStart":"12:01","tmux":"main:1.0"`),
			want: Thread{ID: "s1", Tool: "claude", State: Idle, Title: "Fix the build", PID: 4242, PIDStart: "12:01", Tmux: "main:1.0"}},
		{name: "a long title", body: thread(`,"title":"` + strings.Repeat("é", 200) + `"`),
			want: Thread{ID: "s1", Tool: "claude", State: Idle, Title: strings.Repeat("é", maxTitle)}},
		{name: "a start time that's a number", body: thread(`,"pidStart":1733,"startedAt":1700000000`),
			want: Thread{ID: "s1", Tool: "claude", State: Idle, PIDStart: "1733", StartedAt: time.Unix(1700000000, 0)}},
		{name: "another version", body: `{"v":2,"threads":[]}`, wantErr: "format"},
		{name: "an unknown state", body: `{"v":1,"threads":[{"id":"s1","tool":"claude","state":"thinking"}]}`, wantErr: "state"},
		{name: "a tool in capitals", body: `{"v":1,"threads":[{"id":"s1","tool":"Claude","state":"idle"}]}`, wantErr: "tool"},
		{name: "no session ID", body: `{"v":1,"threads":[{"tool":"claude","state":"idle"}]}`, wantErr: "session"},
		{name: "a session ID with a space", body: `{"v":1,"threads":[{"id":"s 1","tool":"claude","state":"idle"}]}`, wantErr: "session"},
		{name: "a thread twice", body: `{"v":1,"threads":[{"id":"s1","tool":"pi","state":"idle"},{"id":"s1","tool":"pi","state":"working"}]}`, wantErr: "twice"},
		{name: "too many", body: many, wantErr: "at most"},
		{name: "a negative count left out", body: `{"v":1,"threads":[],"leftOut":-1}`, wantErr: "leftOut"},
		{name: "a negative pid", body: thread(`,"pid":-1`), wantErr: "pid"},
		{name: "a long start time", body: thread(`,"pidStart":"` + strings.Repeat("1", 40) + `"`), wantErr: "pidStart"},
		{name: "a start time that's a list", body: thread(`,"pidStart":[1]`), wantErr: "pidStart"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := NewStore()
			now := time.Unix(1800000000, 0)
			_, err := s.Report("laptop", []byte(tt.body), now)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Report = %v, want an error about %s", err, tt.wantErr)
				}
				if _, ok := s.Device("laptop", now); ok {
					t.Error("the store kept a report it refused")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			v, _ := s.Device("laptop", now)
			if len(v.Threads) != 1 || v.Threads[0] != tt.want {
				t.Errorf("threads = %+v, want %+v", v.Threads, tt.want)
			}
		})
	}
}

func TestStore(t *testing.T) {
	t.Parallel()
	s := NewStore()
	now := time.Unix(1800000000, 0)
	beat := func(hash, list string) (bool, bool) {
		return s.Beat("laptop", []byte(`{"v":1,"hash":"`+hash+`","list":[`+list+`]}`), now)
	}
	if report, _ := beat("", ""); !report {
		t.Error("a first heartbeat didn't ask for a report")
	}
	body := fmt.Sprintf(`{"v":1,"threads":[{"id":"s1","tool":"codex","state":"working","lastActivityAt":%d}],"leftOut":3}`, now.Unix()-60)
	if changed, err := s.Report("laptop", []byte(body), now); err != nil || !changed {
		t.Fatalf("Report = %v, %v; want a change", changed, err)
	}
	sum := sha256.Sum256([]byte(body))
	hash := hex.EncodeToString(sum[:])
	if report, changed := beat(hash, fmt.Sprintf(`{"id":"s1","tool":"codex","s":"waiting","at":%d},{"id":"s2","tool":"codex","s":"idle"}`, now.Unix())); report || !changed {
		t.Errorf("a heartbeat that matches the report: report %v, changed %v; want false, true", report, changed)
	}
	v, _ := s.Device("laptop", now)
	if len(v.Threads) != 1 || v.Threads[0].State != Waiting || !v.Threads[0].LastActivityAt.Equal(now) || v.LeftOut != 3 || v.Stale {
		t.Errorf("view = %+v, want s1 waiting from the heartbeat, 3 left out", v)
	}
	if _, changed := beat(hash, `{"id":"s1","tool":"codex","s":"waiting"}`); changed {
		t.Error("the same states again counted as a change")
	}
	if report, _ := beat("other", ""); !report {
		t.Error("a heartbeat with another hash didn't ask for a report")
	}
	if report, changed := s.Beat("laptop", []byte(`{"v":1,"list":"nope"}`), now); report || changed {
		t.Errorf("a heartbeat field Bield can't read: report %v, changed %v; want neither", report, changed)
	}

	if v, _ := s.Device("laptop", now.Add(agents.StaleAfter+time.Second)); !v.Stale {
		t.Error("threads aren't stale once the agent is")
	}
	if _, ok := s.Device("laptop", now.Add(agents.StaleAfter+DropAfter+time.Second)); ok {
		t.Error("threads stayed an hour after the agent went stale")
	}
	// A heartbeat after that, with the old hash, doesn't bring them back.
	s = NewStore()
	if _, err := s.Report("laptop", []byte(body), now); err != nil {
		t.Fatal(err)
	}
	later := now.Add(agents.StaleAfter + DropAfter + time.Second)
	if report, _ := s.Beat("laptop", []byte(`{"v":1,"hash":"`+hash+`","list":[]}`), later); !report {
		t.Error("a heartbeat an hour after the agent went stale didn't ask for a new report")
	}
	if _, ok := s.Device("laptop", later); ok {
		t.Error("a heartbeat an hour after the agent went stale brought its old threads back")
	}
}
