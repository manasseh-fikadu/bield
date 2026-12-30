package cli_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/api/apitest"
	"github.com/manasseh-fikadu/bield/internal/cli"
	"github.com/manasseh-fikadu/bield/internal/cloud"
)

func TestRun_cloud(t *testing.T) {
	t.Parallel()
	down := false
	srv := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if down {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"name":"Home","organization":"Alice's","token":"bhub_example","heartbeat_url":"https://cloud.example.com/v1/heartbeat"}`))
	}))
	s := apitest.New(t, func(o *api.Options) {
		o.Cloud = cloud.New(cloud.Options{Store: o.Store, URL: "https://cloud.example.com", Client: srv.Client()})
	})
	bield := func(args ...string) result { return run(t, s, apitest.LaptopIP, append([]string{"cloud"}, args...)...) }

	bield("status").want(t, 0, "Not linked. Make a code at https://cloud.example.com", "")
	run(t, s, apitest.PhoneIP, "cloud", "status").want(t, cli.ExitDenied, "", "a viewer")
	bield("link").want(t, cli.ExitUsage, "", "")
	bield("link", "ABCDE-FGHJK").want(t, 0, "Linked to Alice's in Bield Cloud as Home", "")
	bield("status").want(t, 0, "Linked to Alice's in Bield Cloud as Home, by alice@example.com", "")
	bield("link", "ABCDE-FGHJK").want(t, cli.ExitFailed, "", "unlink it first")
	bield("unlink").want(t, cli.ExitUsage, "", "--yes")
	down = true
	bield("unlink", "--yes").want(t, 0, "Unlinked from Bield Cloud", "unlink it there too")
	bield("status").want(t, 0, "Not linked", "")
}
