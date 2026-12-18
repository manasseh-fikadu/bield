package api

import (
	"testing"

	"github.com/manasseh-fikadu/bield/internal/inference"
	"github.com/manasseh-fikadu/bield/internal/ssh"
	"github.com/manasseh-fikadu/bield/internal/store"
)

// served goes by the plan's order: Bield's own machine, then an SSH login
// that works, then the tailnet address for a runner on every address.
func TestServed(t *testing.T) {
	t.Parallel()
	const failing = "Bield's SSH login to this machine is failing"
	for _, tt := range []struct {
		name, key, bind, status string
		state                   ssh.State
		want                    InferenceServed
		reason                  string
	}{
		{"on Bield's machine, which it logs in to", store.HubID, "all", inference.Up, ssh.StateOK, InferenceServedLocal, ""},
		{"with SSH, on every address", "laptop", "all", inference.Up, ssh.StateOK, InferenceServedSSH, ""},
		{"with SSH not checked yet", "laptop", "loopback", inference.Up, ssh.StateUnchecked, InferenceServedSSH, ""},
		{"with a failing login", "laptop", "loopback", inference.Up, ssh.StateFailing, InferenceServedNo, failing},
		{"with a changed host key", "laptop", "loopback", inference.Up, ssh.StateHostKeyChanged, InferenceServedNo, failing},
		{"with a failing login, on every address", "laptop", "all", inference.Up, ssh.StateFailing, InferenceServedTailnet, ""},
		{"without SSH, on every address", "server", "all", inference.Up, "", InferenceServedTailnet, ""},
		{"without SSH", "server", "loopback", inference.Up, "", InferenceServedNo, "set up SSH for this machine"},
		{"needing a key", store.HubID, "all", inference.NeedsKey, ssh.StateOK, InferenceServedNo, "it needs its own key"},
		{"stopped", "laptop", "all", inference.Stopped, ssh.StateOK, InferenceServedNo, "it isn't running"},
		{"answering with an error", "laptop", "all", "error", ssh.StateOK, InferenceServedNo, "it answers with an error"},
	} {
		access := map[string]ssh.Access{}
		if tt.state != "" {
			access[tt.key] = ssh.Access{State: tt.state}
		}
		got, reason := served(inference.Runner{Bind: tt.bind, Status: tt.status}, tt.key, access)
		if got != tt.want || reason != tt.reason {
			t.Errorf("a runner %s is served %q, for %q; want %q, for %q", tt.name, got, reason, tt.want, tt.reason)
		}
	}
}
