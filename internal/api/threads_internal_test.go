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
	if strings.Contains(string(script), "/api/agent/threads") && semver.Compare("v"+agent.Version, threadsSince) < 0 {
		t.Errorf("agent.sh reports threads but is %s, before threadsSince %s", agent.Version, threadsSince)
	}
}
