package api

import (
	"testing"

	"golang.org/x/mod/semver"

	"github.com/manasseh-fikadu/bield/agent"
)

// threadsSince is a version, no later than 1.6.0, the first agent that reports
// threads. agent.sh reports them, so its version is at least threadsSince, or
// every machine would show agent-too-old.
func TestThreadsSince(t *testing.T) {
	t.Parallel()
	if !semver.IsValid(threadsSince) || semver.Compare(threadsSince, "v1.6.0") > 0 {
		t.Errorf("threadsSince = %q, want a version no later than v1.6.0", threadsSince)
	}
	if semver.Compare("v"+agent.Version, threadsSince) < 0 {
		t.Errorf("agent.sh is %s, before threadsSince %s", agent.Version, threadsSince)
	}
}
