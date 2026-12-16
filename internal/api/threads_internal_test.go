package api

import (
	"os"
	"strings"
	"testing"

	"golang.org/x/mod/semver"

	"github.com/manasseh-fikadu/bield/agent"
)

// threadsSince is a version, no later than 1.6.0, the first agent planned to
// report threads. An agent.sh that reports threads is at least threadsSince,
// or every machine would show agent-too-old.
func TestThreadsSince(t *testing.T) {
	t.Parallel()
	if !semver.IsValid(threadsSince) || semver.Compare(threadsSince, "v1.6.0") > 0 {
		t.Errorf("threadsSince = %q, want a version no later than v1.6.0", threadsSince)
	}
	script, err := os.ReadFile("../../agent/agent.sh")
	if err != nil {
		t.Fatal(err)
	}
	if reportsThreads(string(script)) && semver.Compare("v"+agent.Version, threadsSince) < 0 {
		t.Errorf("agent.sh reports threads but is %s, before threadsSince %s", agent.Version, threadsSince)
	}
}

// reportsThreads says whether a script's code, not its comments, names the
// threads route.
func reportsThreads(script string) bool {
	for line := range strings.Lines(script) {
		if !strings.HasPrefix(strings.TrimSpace(line), "#") && strings.Contains(line, "/api/agent/threads") {
			return true
		}
	}
	return false
}

func TestReportsThreads(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		script string
		want   bool
	}{
		{"", false},
		{"post /api/agent/heartbeat\n", false},
		{"# The report is the body of POST /api/agent/threads:\n", false},
		{"\t  # posts to /api/agent/threads\n", false},
		{"# comment\npost /api/agent/threads \"$body\"\n", true},
		{"  curl \"$hub/api/agent/threads\" # report\n", true},
	} {
		if got := reportsThreads(tt.script); got != tt.want {
			t.Errorf("reportsThreads(%q) = %v, want %v", tt.script, got, tt.want)
		}
	}
}
