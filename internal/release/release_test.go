package release_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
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
			{5 * time.Hour, 1},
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

// After a check fails, Run looks again an hour later, and then every 6
// hours once it works.
func TestCheckerRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var asked atomic.Int32
		redirect := redirectTo(t, "v1.0.0", nil).Transport
		client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			if asked.Add(1) == 1 {
				return nil, errors.New("no network")
			}
			return redirect.RoundTrip(r)
		})}
		run(t, release.NewChecker(release.Options{Current: "v0.9.0", URL: URL, Client: client}))

		for _, step := range []struct {
			after time.Duration
			want  int32
		}{
			{time.Minute + time.Second, 1},
			{time.Hour - 2*time.Second, 1},
			{2 * time.Second, 2},
			{6*time.Hour - 2*time.Second, 2},
			{2 * time.Second, 3},
		} {
			time.Sleep(step.after)
			synctest.Wait()
			if got := asked.Load(); got != step.want {
				t.Fatalf("asked %d times, want %d", got, step.want)
			}
		}
	})
}

// Admins clicking Check for updates make at most one request a minute
// between them.
func TestCheckNow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var asked atomic.Int32
		redirect := redirectTo(t, "v0.10.0", &asked).Transport
		// GitHub takes a second to answer, so clicks at the same time
		// overlap.
		client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			time.Sleep(time.Second)
			return redirect.RoundTrip(r)
		})}
		c := release.NewChecker(release.Options{Current: "v0.9.0", URL: URL, Client: client})

		var wg sync.WaitGroup
		checks := make([]release.Check, 2)
		for i := range checks {
			wg.Go(func() { checks[i] = c.CheckNow(t.Context()) })
		}
		wg.Wait()
		first := checks[0]
		if n := asked.Load(); n != 1 {
			t.Fatalf("two clicks at once asked %d times, want 1", n)
		}
		for _, got := range checks {
			if got.Latest == nil || got.Latest.Version != "v0.10.0" || !got.At.Equal(first.At) || got.Err != nil || got.Off {
				t.Errorf("CheckNow() = %+v, want v0.10.0, checked at %v", got, first.At)
			}
		}

		time.Sleep(30 * time.Second)
		if got := c.CheckNow(t.Context()); asked.Load() != 1 || !got.At.Equal(first.At) || got.Latest == nil {
			t.Errorf("a click inside the minute asked %d times in all and got %+v, want 1 and the last check", asked.Load(), got)
		}

		time.Sleep(30 * time.Second)
		if got := c.CheckNow(t.Context()); asked.Load() != 2 || !got.At.After(first.At) {
			t.Errorf("a click after the minute asked %d times in all and got %+v, want 2 and a new check", asked.Load(), got)
		}
		if r := c.Newer(); r == nil || r.Version != "v0.10.0" {
			t.Errorf("Newer() = %v, want v0.10.0", r)
		}
	})
}

// Turned off, or in a demo, CheckNow makes no request.
func TestCheckNow_noRequest(t *testing.T) {
	var asked atomic.Int32
	off := release.NewChecker(release.Options{
		Current: "v0.9.0", URL: URL, Client: redirectTo(t, "v0.10.0", &asked),
		Enabled: func() bool { return false },
	})
	if got := off.CheckNow(t.Context()); !got.Off || got.Latest != nil || asked.Load() != 0 {
		t.Errorf("turned off, CheckNow() = %+v and asked %d times, want off and none", got, asked.Load())
	}
	dev := release.NewChecker(release.Options{Current: "dev", URL: URL, Client: redirectTo(t, "v1.0.0", &asked)})
	if got := dev.CheckNow(t.Context()); !got.NotRelease || got.Latest != nil || asked.Load() != 0 {
		t.Errorf("a dev build's CheckNow() = %+v and asked %d times, want not a release and none", got, asked.Load())
	}
	var none *release.Checker
	if got := none.CheckNow(t.Context()); !got.Off {
		t.Errorf("a nil Checker's CheckNow() = %+v, want off", got)
	}
	// A demo has no client, so a request would fail.
	if got := release.Demo("v0.9.0").CheckNow(t.Context()); got.Off || got.Err != nil || got.Latest == nil || got.Latest.Version != "v0.10.0" || got.At.IsZero() {
		t.Errorf("a demo's CheckNow() = %+v, want its v0.10.0", got)
	}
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
	i, err := release.NewInstaller(release.InstallerOptions{DataDir: dir, StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(request); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a request from before Bield started is still there: %v", err)
	}
	if got, _ := i.Requested(); !got.IsZero() {
		t.Errorf("Requested() = %v before a request", got)
	}

	at := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	if err := i.Request(at); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(request); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("after Request, the file is %v, %v", fi, err)
	}
	if got, rollback := i.Requested(); !got.Equal(at) || rollback {
		t.Errorf("Requested() = %v, %v, want %v and an upgrade", got, rollback, at)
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
