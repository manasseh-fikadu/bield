package apitest_test

import (
	"strings"
	"testing"

	"github.com/manasseh-fikadu/bield/internal/api/apitest"
)

// A test server's SSH manager connects to nothing real, on the machine Bield
// runs on or across the tailnet, so no test logs in to a real sshd.
func TestNew_sshDialsNothing(t *testing.T) {
	t.Parallel()
	s := apitest.New(t)
	for device, want := range map[string]string{"bield": "apitest: dial tcp 127.0.0.1:22", "server": "tailnettest: dial tcp"} {
		if _, err := s.Options.SSH.SetUp(t.Context(), device, "alice", 22, apitest.Alice); err != nil {
			t.Fatal(err)
		}
		_, err := s.Options.SSH.Exec(t.Context(), device, "true")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("exec on %s = %v, want an error with %q", device, err, want)
		}
	}
}
