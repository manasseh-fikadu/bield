package release_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/manasseh-fikadu/bield/internal/release"
)

func TestLatest(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		location string
		want     string
		wantErr  bool
	}{
		{name: "release", status: http.StatusFound, location: "/o/r/releases/tag/v0.10.0", want: "v0.10.0"},
		{name: "no redirect", status: http.StatusOK, wantErr: true},
		{name: "not a tag page", status: http.StatusFound, location: "/o/r/releases", wantErr: true},
		{name: "not a version", status: http.StatusFound, location: "/o/r/releases/tag/nightly", wantErr: true},
		{name: "prerelease", status: http.StatusFound, location: "/o/r/releases/tag/v1.0.0-rc.1", wantErr: true},
		{name: "not found", status: http.StatusNotFound, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/o/r/releases/latest" {
					t.Errorf("asked for %s", r.URL.Path)
				}
				if tt.location != "" {
					w.Header().Set("Location", tt.location)
				}
				w.WriteHeader(tt.status)
			}))
			defer srv.Close()

			got, err := release.Latest(t.Context(), srv.Client(), srv.URL+"/o/r/releases/")
			if (err != nil) != tt.wantErr {
				t.Fatalf("Latest() error = %v, want error %v", err, tt.wantErr)
			}
			if got.Version != tt.want {
				t.Errorf("Latest() = %q, want %q", got.Version, tt.want)
			}
			if !tt.wantErr && got.URL != srv.URL+tt.location {
				t.Errorf("Latest() URL = %q, want %q", got.URL, srv.URL+tt.location)
			}
		})
	}
}

func TestChecker(t *testing.T) {
	tests := []struct {
		name    string
		current string
		latest  string
		off     bool
		want    string
	}{
		{name: "newer", current: "v0.9.0", latest: "v0.10.0", want: "v0.10.0"},
		{name: "no v", current: "0.9.0", latest: "v0.9.1", want: "v0.9.1"},
		{name: "same", current: "v0.10.0", latest: "v0.10.0"},
		{name: "older", current: "v0.11.0", latest: "v0.10.0"},
		{name: "release candidate", current: "v0.10.0-rc.1", latest: "v0.10.0", want: "v0.10.0"},
		{name: "turned off", current: "v0.9.0", latest: "v0.10.0", off: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client := redirectTo(t, tt.latest, nil)
				var off atomic.Bool
				c := release.NewChecker(release.Options{
					Current: tt.current, URL: URL, Client: client,
					Enabled: func() bool { return !off.Load() },
				})
				run(t, c)
				time.Sleep(time.Minute + time.Second)
				off.Store(tt.off)
				got := ""
				if r := c.Newer(); r != nil {
					got = r.Version
				}
				if got != tt.want {
					t.Errorf("Newer() = %q, want %q", got, tt.want)
				}
			})
		})
	}
}

func TestCheckerSchedule(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var asked atomic.Int32
		client := redirectTo(t, "v1.0.0", &asked)
		run(t, release.NewChecker(release.Options{Current: "v0.9.0", URL: URL, Client: client}))

		for _, step := range []struct {
			after time.Duration
			want  int32
		}{
			{59 * time.Second, 0},
			{2 * time.Second, 1},
			{11 * time.Hour, 1},
			{time.Hour, 2},
		} {
			time.Sleep(step.after)
			synctest.Wait()
			if got := asked.Load(); got != step.want {
				t.Fatalf("asked %d times, want %d", got, step.want)
			}
		}
	})
}

func TestCheckerSkipsBuildsThatArentReleases(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var asked atomic.Int32
		client := redirectTo(t, "v1.0.0", &asked)
		c := release.NewChecker(release.Options{Current: "dev", URL: URL, Client: client})
		run(t, c)
		time.Sleep(24 * time.Hour)
		if asked.Load() != 0 || c.Newer() != nil {
			t.Errorf("a dev build asked %d times, and Newer() = %v", asked.Load(), c.Newer())
		}
	})
}

func TestDemo(t *testing.T) {
	for current, want := range map[string]string{"v0.9.0": "v0.10.0", "0.9.3": "v0.10.0", "dev": "v1.0.0"} {
		if got := release.Demo(current).Newer(); got == nil || got.Version != want {
			t.Errorf("Demo(%q).Newer() = %v, want %s", current, got, want)
		}
	}
}

func TestInstaller(t *testing.T) {
	dir := t.TempDir()
	request := filepath.Join(dir, release.RequestFile)
	if err := os.WriteFile(request, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	i, err := release.NewInstaller(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(request); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a request from before Bield started is still there: %v", err)
	}
	if !i.RequestedAt().IsZero() {
		t.Errorf("RequestedAt() = %v before a request", i.RequestedAt())
	}

	at := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	if err := i.Request(at); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(request); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("after Request, the file is %v, %v", fi, err)
	}
	if !i.RequestedAt().Equal(at) {
		t.Errorf("RequestedAt() = %v, want %v", i.RequestedAt(), at)
	}

	var none *release.Installer
	if err := none.Request(at); !errors.Is(err, release.ErrNotInstalled) {
		t.Errorf("nil Installer's Request() = %v, want ErrNotInstalled", err)
	}
}

// redirectTo returns a client whose page of releases at URL says the latest
// is tag, and counts the requests in asked if it isn't nil. It answers
// without a network, which a synctest bubble can't wait for.
func redirectTo(t *testing.T, tag string, asked *atomic.Int32) *http.Client {
	t.Helper()
	return &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if asked != nil {
			asked.Add(1)
		}
		if r.URL.String() != URL+"/latest" {
			t.Errorf("asked for %s", r.URL)
		}
		h := http.Header{"Location": {URL + "/tag/" + tag}}
		return &http.Response{StatusCode: http.StatusFound, Header: h, Body: http.NoBody, Request: r}, nil
	})}
}

// URL is the page of releases redirectTo answers for.
const URL = "https://releases.example/o/r/releases"

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func run(t *testing.T, c *release.Checker) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
}
