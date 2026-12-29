package api_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/manasseh-fikadu/bield/internal/agents"
	"github.com/manasseh-fikadu/bield/internal/alerts"
	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/checks"
	"github.com/manasseh-fikadu/bield/internal/docker"
	"github.com/manasseh-fikadu/bield/internal/settings"
	"github.com/manasseh-fikadu/bield/internal/ssh"
	"github.com/manasseh-fikadu/bield/internal/tailnet"
	"github.com/manasseh-fikadu/bield/internal/tailnet/tailnettest"
	"github.com/manasseh-fikadu/bield/internal/usage"
)

func TestStream(t *testing.T) {
	for _, tt := range []struct {
		name string
		from netip.Addr
		gzip bool
		// What the caller gets of the tailnet's name and of the failing
		// collector's error.
		tailnet, netcheckErr string
	}{
		{name: "admin", from: laptopIP, gzip: true, tailnet: "example.com", netcheckErr: "no DERP map"},
		// A personal tailnet is named after its owner's email address, and an
		// error can name paths and addresses on Bield's machine.
		{name: "viewer", from: phoneIP, gzip: true},
		{name: "without gzip", from: laptopIP, tailnet: "example.com", netcheckErr: "no DERP map"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// The store's goroutines start outside the bubble, so it can end without them.
			st := testStore(t)
			synctest.Test(t, func(t *testing.T) {
				tn := testTailnet()
				polledAt := time.Now()
				snapshot := func() tailnet.Snapshot {
					status, _ := tn.Status(context.Background())
					status.Tailnet = "example.com"
					return tailnet.Snapshot{Status: status, StatusAt: polledAt, ConnectivityErr: errors.New("no DERP map")}
				}
				changed := make(chan struct{}, 1)
				feed := api.NewFeed(api.FeedOptions{Version: "v1.2.3", Tailnet: snapshot, TailnetChanged: changed, Store: st})
				go feed.Run(t.Context())
				h := api.New(api.Options{
					Version: "v1.2.3", WhoIs: tn.WhoIs, Snapshot: snapshot, Feed: feed, Store: st,
					Agents: agents.NewRegistry(st, nil), Usage: usage.NewRecorder(st, nil),
					Checks: checks.NewRunner(st, checks.Options{Dial: tn.Dial}), Alerts: alerts.NewEngine(st, nil),
					SSH:    ssh.NewManager(ssh.Options{KeyDir: t.TempDir(), Store: st, Tailnet: snapshot, Dial: tn.Dial}),
					Docker: docker.NewFleet(nil, nil), Settings: settings.NewCache(st, nil),
					Notify: newNotifier(st, alerts.NewEngine(st, nil), settings.NewCache(st, nil), nil),
				})
				events := openStream(t, tn, h, tt.from, tt.gzip)

				synctest.Wait()
				first := nextSnapshot(t, events)
				want := api.Hub{
					Name: "Bield", Version: "v1.2.3", DNSName: bieldHost, Network: api.NetworkTailscale, Tailnet: tt.tailnet,
					Thresholds: api.Thresholds(settings.Defaults().Thresholds), Features: api.FeatureSettings(settings.AllFeatures()),
				}
				if first.Hub != want {
					t.Errorf("hub = %+v, want %+v", first.Hub, want)
				}
				if !first.GeneratedAt.Equal(time.Now()) {
					t.Errorf("generatedAt = %v, want %v", first.GeneratedAt, time.Now())
				}
				wantCollectors := []api.Collector{
					{Name: "Tailscale status", State: api.CollectorStateOK, LastOK: &polledAt},
					{Name: "Tailscale netcheck", State: api.CollectorStateFailing, Error: tt.netcheckErr},
				}
				if len(first.Collectors) != len(wantCollectors) {
					t.Fatalf("collectors = %+v, want %+v", first.Collectors, wantCollectors)
				}
				for i, c := range first.Collectors {
					want := wantCollectors[i]
					if c.Name != want.Name || c.State != want.State || c.Error != want.Error ||
						(c.LastOK == nil) != (want.LastOK == nil) || c.LastOK != nil && !c.LastOK.Equal(*want.LastOK) {
						t.Errorf("collector %d = %+v, want %+v", i, c, want)
					}
				}
				// Bield's node, then servers, laptops and the rest, by name.
				if got, want := deviceIDs(first), []string{"bield", "server", "laptop", "phone", "tablet"}; !slices.Equal(got, want) {
					t.Fatalf("devices = %q, want %q", got, want)
				}
				if d := first.Devices[0]; d.Name != "bield" || !d.Self || strings.Join(d.IPs, ",") != bieldIP.String()+","+bieldIPv6.String() {
					t.Errorf("first device = %+v, want Bield's node", d)
				}

				// Nothing more until something changes.
				time.Sleep(api.FeedHeartbeat / 2)
				synctest.Wait()
				select {
				case e := <-events:
					t.Fatalf("got event %+v before anything changed", e)
				default:
				}
				status, _ := tn.Status(context.Background())
				status.Peers[0].Online = false // the laptop
				tn.SetStatus(*status)
				changed <- struct{}{}
				synctest.Wait()
				second := nextSnapshot(t, events)
				if d := findDevice(t, second, "laptop"); d.Online || d.Status != api.StatusOffline {
					t.Errorf("laptop after it left = %+v, want it offline", d)
				}

				// With nothing changing, a snapshot still comes now and then,
				// so the client knows the stream is alive.
				time.Sleep(api.FeedHeartbeat)
				synctest.Wait()
				third := nextSnapshot(t, events)
				if got := third.GeneratedAt.Sub(second.GeneratedAt); got != api.FeedHeartbeat {
					t.Errorf("the next snapshot came %v later, want %v", got, api.FeedHeartbeat)
				}
			})
		})
	}
}

// Changes that come close together share one snapshot.
func TestStream_gathersChanges(t *testing.T) {
	st := testStore(t)
	synctest.Test(t, func(t *testing.T) {
		tn := testTailnet()
		changed := make(chan struct{}, 1)
		opts := withStore(t, tn, st, api.Options{})
		opts.Feed = api.NewFeed(api.FeedOptions{Tailnet: opts.Snapshot, TailnetChanged: changed, Store: st})
		go opts.Feed.Run(t.Context())
		events := openStream(t, tn, api.New(opts), laptopIP, true)
		synctest.Wait()
		first := nextSnapshot(t, events)

		for range 5 {
			// Like the poller, tell of a change without waiting.
			select {
			case changed <- struct{}{}:
			default:
			}
			time.Sleep(api.FeedGap / 10)
		}
		time.Sleep(api.FeedGap)
		synctest.Wait()
		second := nextSnapshot(t, events)
		if got := second.GeneratedAt.Sub(first.GeneratedAt); got != api.FeedGap {
			t.Errorf("the second snapshot came %v after the first, want %v", got, api.FeedGap)
		}
		select {
		case e := <-events:
			t.Errorf("got a third event %+v, want the changes to share the second", e)
		default:
		}
	})
}

// A caller whose role changes is cut off, so that their client connects
// again and Bield checks them again.
func TestStream_roleChange(t *testing.T) {
	st := testStore(t)
	synctest.Test(t, func(t *testing.T) {
		tn := testTailnet()
		h := api.New(withStore(t, tn, st, api.Options{}))
		events := openStream(t, tn, h, phoneIP, true)
		synctest.Wait()
		nextSnapshot(t, events)

		if _, err := st.RemoveUser(context.Background(), bob); err != nil {
			t.Fatal(err)
		}
		time.Sleep(api.RoleCheckInterval)
		synctest.Wait()
		if e, ok := <-events; ok {
			t.Errorf("got event %+v after bob lost his role, want the stream to end", e)
		}
	})
}

// A role the store can't look up isn't a role taken away, so the stream
// carries on.
func TestStream_roleLookupFails(t *testing.T) {
	st := testStore(t)
	synctest.Test(t, func(t *testing.T) {
		tn := testTailnet()
		h := api.New(withStore(t, tn, st, api.Options{}))
		events := openStream(t, tn, h, phoneIP, true)
		synctest.Wait()
		nextSnapshot(t, events)

		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(api.RoleCheckInterval)
		synctest.Wait()
		select {
		case e, ok := <-events:
			if !ok {
				t.Error("the stream ended when the store couldn't say what bob's role is")
			} else {
				t.Errorf("got event %+v, want nothing", e)
			}
		default:
		}
	})
}

func TestStream_stopping(t *testing.T) {
	st := testStore(t)
	synctest.Test(t, func(t *testing.T) {
		tn := testTailnet()
		stopping := make(chan struct{})
		h := api.New(withStore(t, tn, st, api.Options{Stopping: stopping}))
		events := openStream(t, tn, h, laptopIP, true)
		synctest.Wait()
		nextSnapshot(t, events)

		close(stopping)
		synctest.Wait()
		if e, ok := <-events; ok {
			t.Errorf("got event %+v after the server began to stop, want the stream to end", e)
		}
	})
}

// An event is a server-sent event.
type event struct {
	name, data string
}

// openStream serves h on tn, opens GET /api/stream from the device at from,
// and returns the events it sends. The channel is closed when the stream
// ends. If gzip is true, the client asks for gzip, and the stream must use
// it.
func openStream(t *testing.T, tn *tailnettest.Tailnet, h http.Handler, from netip.Addr, gzip bool) <-chan event {
	t.Helper()
	return openEvents(t, tn, h, from, "/api/stream", gzip)
}

// openEvents is openStream for the stream at a path.
func openEvents(t *testing.T, tn *tailnettest.Tailnet, h http.Handler, from netip.Addr, path string, gzip bool) <-chan event {
	t.Helper()
	serveOn(t, tn, h)
	return readEvents(t, tn, from, path, gzip)
}

// serveOn serves h on the tailnet, which it can do once.
func serveOn(t *testing.T, tn *tailnettest.Tailnet, h http.Handler) {
	t.Helper()
	ln, _, err := tn.Listen(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
}

// readEvents opens the stream at a path on a tailnet that serves the API, and
// returns the events it sends.
func readEvents(t *testing.T, tn *tailnettest.Tailnet, from netip.Addr, path string, gzip bool) <-chan event {
	t.Helper()
	return readEventsWith(t, tn, from, path, gzip, nil)
}

// readEventsWith is readEvents for a request with header.
func readEventsWith(t *testing.T, tn *tailnettest.Tailnet, from netip.Addr, path string, gzip bool, header http.Header) <-chan event {
	t.Helper()
	client := tn.Client(from)
	t.Cleanup(client.CloseIdleConnections)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, tailnettest.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	maps.Copy(req.Header, header)
	if !gzip {
		// The client asks for gzip and decodes it unless told otherwise.
		req.Header.Set("Accept-Encoding", "identity")
	}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })
	if res.Uncompressed != gzip {
		t.Errorf("the stream used gzip: %v, want %v", res.Uncompressed, gzip)
	}
	if res.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(res.Body)
		t.Fatalf("GET %s = %d %s, want 200", path, res.StatusCode, body)
	}
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("Content-Type = %q, want text/event-stream", ct)
	}

	events := make(chan event, 10)
	go func() {
		defer close(events)
		var e event
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			switch line := sc.Text(); {
			case line == "":
				events <- e
				e = event{}
			case strings.HasPrefix(line, "event: "):
				e.name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				e.data = strings.TrimPrefix(line, "data: ")
			}
		}
	}()
	return events
}

// nextSnapshot takes a snapshot event that has already arrived.
func nextSnapshot(t *testing.T, events <-chan event) api.Snapshot {
	t.Helper()
	var e event
	select {
	case got, ok := <-events:
		if !ok {
			t.Fatal("the stream ended, want a snapshot")
		}
		e = got
	default:
		t.Fatal("no event yet, want a snapshot")
	}
	if e.name != "snapshot" {
		t.Fatalf("event = %q, want snapshot", e.name)
	}
	var s api.Snapshot
	if err := json.Unmarshal([]byte(e.data), &s); err != nil {
		t.Fatalf("decode snapshot %q: %v", e.data, err)
	}
	return s
}

func deviceIDs(s api.Snapshot) []string {
	ids := make([]string, len(s.Devices))
	for i, d := range s.Devices {
		ids[i] = d.ID
	}
	return ids
}

func findDevice(t *testing.T, s api.Snapshot, id string) api.Device {
	t.Helper()
	for _, d := range s.Devices {
		if d.ID == id {
			return d
		}
	}
	t.Fatalf("no device %q in the snapshot", id)
	return api.Device{}
}

// GET /api/snapshot answers with the snapshot the stream sends first, without
// what only admins see for a viewer, and not at all for anyone else.
func TestSnapshotRoute(t *testing.T) {
	t.Parallel()
	tn := testTailnet()
	status, err := tn.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	status.Tailnet = "example.com"
	tn.SetStatus(*status)
	h := api.New(withTailnet(t, tn, api.Options{Version: "v1.2.3"}))

	var admin, viewer api.Snapshot
	get(t, h, "/api/snapshot", laptopIP, &admin)
	get(t, h, "/api/snapshot", phoneIP, &viewer)
	if admin.Hub.Tailnet != "example.com" || viewer.Hub.Tailnet != "" {
		t.Errorf("tailnet name = %q for an admin and %q for a viewer, want it for the admin only", admin.Hub.Tailnet, viewer.Hub.Tailnet)
	}
	want := []string{"bield", "server", "laptop", "phone", "tablet"}
	if got := deviceIDs(admin); !slices.Equal(got, want) {
		t.Errorf("admin's devices = %q, want %q", got, want)
	}
	if got := deviceIDs(viewer); !slices.Equal(got, want) {
		t.Errorf("viewer's devices = %q, want %q", got, want)
	}
	for name, from := range map[string]netip.Addr{"a tagged device": serverIP, "someone with no role": tabletIP, "a stranger": strangerIP} {
		if rec := serve(h, newRequest(t, http.MethodGet, "/api/snapshot", from)); rec.Code != http.StatusForbidden {
			t.Errorf("GET /api/snapshot from %s = %d, want %d", name, rec.Code, http.StatusForbidden)
		}
	}
}

// A change made a moment ago is in the snapshot a caller asks for next, and in
// the first one a stream sends, without waiting for the next to be built.
func TestSnapshotRoute_fresh(t *testing.T) {
	t.Parallel()
	h, _, _, id := openAlert(t)
	var before api.Snapshot
	get(t, h, "/api/snapshot", phoneIP, &before)
	if len(before.Alerts) != 1 || before.Alerts[0].State != api.AlertStateOpen {
		t.Fatalf("alerts before = %+v, want the one open alert", before.Alerts)
	}
	if rec := send(t, h, http.MethodPut, fmt.Sprintf("/api/alerts/%d/ack", id), laptopIP, ""); rec.Code != http.StatusOK {
		t.Fatalf("PUT ack = %d %s", rec.Code, rec.Body)
	}
	var after api.Snapshot
	get(t, h, "/api/snapshot", phoneIP, &after)
	if len(after.Alerts) != 1 || after.Alerts[0].State != api.AlertStateAcknowledged {
		t.Errorf("alerts after = %+v, want the alert acknowledged", after.Alerts)
	}
	if after.LastEventID <= before.LastEventID {
		t.Errorf("last event ID = %d after, %d before, want the activity log's new line in it", after.LastEventID, before.LastEventID)
	}
}

// Someone who asks while the snapshot with a change is being built waits for
// it, instead of getting the one from before the change.
func TestSnapshotRoute_freshDuringBuild(t *testing.T) {
	t.Parallel()
	tn, st := testTailnet(), testStore(t)
	opts := withStore(t, tn, st, api.Options{})
	building, finish := make(chan struct{}), make(chan struct{})
	var hold atomic.Bool
	opts.Feed = api.NewFeed(api.FeedOptions{
		Store: st, Tailnet: opts.Snapshot,
		SSH: func() map[string]ssh.Access {
			if hold.CompareAndSwap(true, false) {
				close(building)
				<-finish
			}
			return nil
		},
	})
	h := api.New(opts)
	online := func() bool {
		var snap api.Snapshot
		// Not get, which can't end the test from another goroutine.
		if rec := serve(h, newRequest(t, http.MethodGet, "/api/snapshot", laptopIP)); json.Unmarshal(rec.Body.Bytes(), &snap) != nil {
			t.Errorf("GET /api/snapshot = %d %s", rec.Code, rec.Body)
		}
		return slices.ContainsFunc(snap.Devices, func(d api.Device) bool { return d.ID == "phone" && d.Online })
	}
	setOnline := func(on bool) {
		status, err := tn.Status(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		next := *status
		next.Peers = slices.Clone(next.Peers)
		for i := range next.Peers {
			next.Peers[i].Online = on
		}
		tn.SetStatus(next)
		opts.Feed.Poke()
	}
	setOnline(false)
	if online() {
		t.Fatal("phone is online at first, want it offline")
	}

	setOnline(true)
	hold.Store(true)
	first, second := make(chan bool, 1), make(chan bool, 1)
	go func() { first <- online() }()
	<-building
	go func() { second <- online() }()
	select {
	case on := <-second:
		t.Errorf("a request during the build got phone online = %v before the build was done", on)
		close(finish)
	case <-time.After(100 * time.Millisecond):
		close(finish)
		if !<-second {
			t.Error("a request during the build says phone is offline, want the change in it")
		}
	}
	if !<-first {
		t.Error("the request that built the snapshot says phone is offline, want it online")
	}
}

// A feed that starts after a request built the first snapshot doesn't build
// another at once, which a client of the stream would get as a second event.
func TestStream_feedStartedAfterTheFirstSnapshot(t *testing.T) {
	st := testStore(t)
	synctest.Test(t, func(t *testing.T) {
		tn := testTailnet()
		opts := withStore(t, tn, st, api.Options{})
		opts.Feed = api.NewFeed(api.FeedOptions{Tailnet: opts.Snapshot, Store: st})
		events := openStream(t, tn, api.New(opts), laptopIP, true)
		synctest.Wait()
		nextSnapshot(t, events)

		go opts.Feed.Run(t.Context())
		time.Sleep(api.FeedHeartbeat / 2)
		synctest.Wait()
		select {
		case e := <-events:
			t.Fatalf("got event %+v before anything changed, want the one snapshot", e)
		default:
		}
	})
}

// Requests that all come before there's a snapshot share the first one.
func TestFeed_buildsTheFirstSnapshotOnce(t *testing.T) {
	st := testStore(t)
	tn := testTailnet()
	opts := withStore(t, tn, st, api.Options{})
	for range 50 {
		var builds atomic.Int32
		feed := api.NewFeed(api.FeedOptions{Store: st, Tailnet: func() tailnet.Snapshot {
			builds.Add(1)
			return opts.Snapshot()
		}})
		start := make(chan struct{})
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				<-start
				feed.Latest()
			})
		}
		close(start)
		wg.Wait()
		if n := builds.Load(); n != 1 {
			t.Fatalf("built %d snapshots, want 1", n)
		}
	}
}
