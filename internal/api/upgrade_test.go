package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/release"
	"github.com/manasseh-fikadu/bield/internal/store"
)

// The snapshot tells everyone about a newer release, and how it gets
// installed.
func TestSnapshot_update(t *testing.T) {
	t.Parallel()
	installer, err := release.NewInstaller(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name     string
		feed     api.FeedOptions
		want     api.UpdateInstall
		noUpdate bool
	}{
		{name: "doesn't look", feed: api.FeedOptions{}, noUpdate: true},
		{name: "by hand", feed: api.FeedOptions{Releases: release.Demo("v0.9.0")}, want: api.UpdateInstallManual},
		{name: "Docker", feed: api.FeedOptions{Releases: release.Demo("v0.9.0"), InDocker: true}, want: api.UpdateInstallDocker},
		{name: "install.sh", feed: api.FeedOptions{Releases: release.Demo("v0.9.0"), Upgrades: installer}, want: api.UpdateInstallService},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := api.New(upgradeOptions(t, testStore(t), tt.feed))
			var snap api.Snapshot
			get(t, h, "/api/snapshot", phoneIP, &snap)
			u := snap.Hub.Update
			if tt.noUpdate {
				if u != nil {
					t.Errorf("update = %+v, want none", u)
				}
				return
			}
			if u == nil || u.Version != "v0.10.0" || u.URL == "" || u.Install != tt.want || u.RequestedAt != nil || u.Failed {
				t.Errorf("update = %+v, want v0.10.0, installed by %s", u, tt.want)
			}
		})
	}
}

// An admin asks install.sh's upgrade service to install a newer release,
// which leaves the file its path unit waits for, and a line in the activity
// log.
func TestUpgrade(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	installer, err := release.NewInstaller(dir)
	if err != nil {
		t.Fatal(err)
	}
	st := testStore(t)
	h := api.New(upgradeOptions(t, st, api.FeedOptions{Version: "v0.9.0", Releases: release.Demo("v0.9.0"), Upgrades: installer}))

	if rec := send(t, h, http.MethodPost, "/api/upgrade", phoneIP, ""); rec.Code != http.StatusForbidden {
		t.Errorf("a viewer's upgrade = %d %s, want 403", rec.Code, rec.Body)
	}
	if _, err := os.Stat(filepath.Join(dir, release.RequestFile)); err == nil {
		t.Fatal("a viewer asked for an upgrade")
	}

	rec := send(t, h, http.MethodPost, "/api/upgrade", laptopIP, "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("upgrade = %d %s, want 202", rec.Code, rec.Body)
	}
	var u api.HubUpdate
	if err := json.Unmarshal(rec.Body.Bytes(), &u); err != nil {
		t.Fatal(err)
	}
	if u.Version != "v0.10.0" || u.RequestedAt == nil || u.Failed {
		t.Errorf("upgrade answered %+v, want v0.10.0, asked for", u)
	}
	if _, err := os.Stat(filepath.Join(dir, release.RequestFile)); err != nil {
		t.Errorf("no request for the upgrade service: %v", err)
	}
	events, err := st.Events(t.Context(), store.EventQuery{Kind: string(api.EventKindUpgrade), Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Actor != alice || events[0].Message != "Asked to upgrade Bield from v0.9.0 to v0.10.0" {
		t.Errorf("activity log = %+v, want alice's upgrade", events)
	}
}

// Without a newer release, or install.sh's upgrade service, there's nothing
// to ask for.
func TestUpgrade_refused(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		feed api.FeedOptions
		want string
	}{
		{name: "no newer release", feed: api.FeedOptions{Version: "v0.9.0"}, want: "doesn't know of a newer release"},
		{name: "not installed by install.sh", feed: api.FeedOptions{Releases: release.Demo("v0.9.0")}, want: "install.sh"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := api.New(upgradeOptions(t, testStore(t), tt.feed))
			rec := send(t, h, http.MethodPost, "/api/upgrade", laptopIP, "")
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), tt.want) {
				t.Errorf("upgrade = %d %s, want 409 saying %q", rec.Code, rec.Body, tt.want)
			}
		})
	}
}

// An admin's Check for updates asks GitHub right away, and the snapshot shows
// the newer release it finds. Viewers can't ask.
func TestCheckUpdates(t *testing.T) {
	t.Parallel()
	var asked atomic.Int32
	client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		asked.Add(1)
		h := http.Header{"Location": {"https://releases.example/tag/v0.10.0"}}
		return &http.Response{StatusCode: http.StatusFound, Header: h, Body: http.NoBody, Request: r}, nil
	})}
	var on atomic.Bool
	on.Store(true)
	releases := release.NewChecker(release.Options{
		Current: "v0.9.0", URL: "https://releases.example", Client: client, Enabled: on.Load,
	})
	st := testStore(t)
	h := api.New(upgradeOptions(t, st, api.FeedOptions{Version: "v0.9.0", Releases: releases}))
	check := func() (u api.UpdateCheck) {
		t.Helper()
		rec := send(t, h, http.MethodPost, "/api/update-check", laptopIP, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("check = %d %s, want 200", rec.Code, rec.Body)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &u); err != nil {
			t.Fatal(err)
		}
		return u
	}

	on.Store(false)
	if u := check(); !u.Off || u.Latest != "" || u.Update != nil || u.CheckedAt != nil || asked.Load() != 0 {
		t.Errorf("turned off, check = %+v and asked %d times, want off and none", u, asked.Load())
	}
	on.Store(true)

	var snap api.Snapshot
	get(t, h, "/api/snapshot", phoneIP, &snap)
	if snap.Hub.Update != nil {
		t.Fatalf("update before a check = %+v, want none", snap.Hub.Update)
	}

	viewerToken := newToken(t, st, "status", store.Viewer, alice)
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"a viewer":       send(t, h, http.MethodPost, "/api/update-check", phoneIP, ""),
		"a viewer token": withToken(t, h, http.MethodPost, "/api/update-check", laptopIP, viewerToken, ""),
	} {
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s's check = %d %s, want 403", name, rec.Code, rec.Body)
		}
	}
	if n := asked.Load(); n != 0 {
		t.Fatalf("viewers asked GitHub %d times", n)
	}

	u := check()
	if u.Current != "v0.9.0" || u.Off || u.Latest != "v0.10.0" || u.Update == nil || u.Update.Version != "v0.10.0" || u.CheckedAt == nil || u.Error != "" {
		t.Errorf("check = %+v, want v0.10.0 found now", u)
	}
	get(t, h, "/api/snapshot", phoneIP, &snap)
	if snap.Hub.Update == nil || snap.Hub.Update.Version != "v0.10.0" {
		t.Errorf("update after the check = %+v, want v0.10.0", snap.Hub.Update)
	}
	if again := check(); asked.Load() != 1 || again.CheckedAt == nil || !again.CheckedAt.Equal(*u.CheckedAt) {
		t.Errorf("a second check asked %d times in all, at %v, want 1 and the first one's", asked.Load(), again.CheckedAt)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// upgradeOptions returns the options of a Bield on the test tailnet whose
// feed has feed's options for releases.
func upgradeOptions(t *testing.T, st *store.Store, feed api.FeedOptions) api.Options {
	t.Helper()
	opts := withStore(t, testTailnet(), st, api.Options{})
	feed.Tailnet, feed.Agents, feed.Checks, feed.Alerts, feed.Store, feed.Settings =
		opts.Snapshot, opts.Agents, opts.Checks, opts.Alerts, st, opts.Settings
	opts.Feed = api.NewFeed(feed)
	return opts
}
