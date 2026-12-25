package client_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/alerts"
	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/api/apitest"
	"github.com/manasseh-fikadu/bield/internal/client"
	"github.com/manasseh-fikadu/bield/internal/inference"
)

// newClient returns a client for the test API that acts as the device at from.
func newClient(t *testing.T, s *apitest.Server, from netip.Addr) *client.Client {
	t.Helper()
	c, err := client.New(client.Options{URL: apitest.URL, Version: "9.9.9", HTTP: s.Client(from)})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestParseURL(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ in, want, wantErr string }{
		{in: "bield.example.ts.net", want: "https://bield.example.ts.net"},
		{in: "https://bield.example.ts.net/", want: "https://bield.example.ts.net"},
		{in: "http://100.64.0.1:4700/some/path?x=1", want: "http://100.64.0.1:4700"},
		{in: "  bield  ", want: "https://bield"},
		{in: "", wantErr: "no Bield address"},
		{in: "ftp://bield", wantErr: "isn't a Bield address"},
		{in: "https://user:pw@bield", wantErr: "isn't a Bield address"}, //nolint:gosec // G101: a made-up address.
		{in: "https://", wantErr: "isn't a Bield address"},
	} {
		u, err := client.ParseURL(tt.in)
		switch {
		case tt.wantErr != "":
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("ParseURL(%q) error = %v, want one with %q", tt.in, err, tt.wantErr)
			}
		case err != nil || u.String() != tt.want:
			t.Errorf("ParseURL(%q) = %v, %v, want %s", tt.in, u, err, tt.want)
		}
	}
}

func TestClient_whoIsAsking(t *testing.T) {
	t.Parallel()
	s := apitest.New(t)
	for _, tt := range []struct {
		name      string
		from      netip.Addr
		want      api.Me
		wantSnap  bool
		wantAdmin bool
	}{
		{"an admin", apitest.LaptopIP, api.Me{SignedIn: true, Login: apitest.Alice, Name: "", Device: "alice-laptop.example.ts.net", Role: api.RoleAdmin}, true, true},
		{"a viewer", apitest.PhoneIP, api.Me{SignedIn: true, Login: apitest.Bob, Device: "bob-phone.example.ts.net", Role: api.RoleViewer}, true, false},
		{"someone with no role", apitest.TabletIP, api.Me{SignedIn: true, Login: apitest.Carol, Device: "carol-tablet.example.ts.net"}, false, false},
		{"a tagged server", apitest.ServerIP, api.Me{Reason: api.ReasonTaggedDevice}, false, false},
		{"a stranger", apitest.StrangerIP, api.Me{Reason: api.ReasonUnknownDevice}, false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := newClient(t, s, tt.from)
			me, err := c.Me(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if me.SignedIn != tt.want.SignedIn || me.Login != tt.want.Login || me.Role != tt.want.Role || me.Reason != tt.want.Reason {
				t.Errorf("Me() = %+v, want %+v", me, tt.want)
			}
			snap, err := c.Snapshot(t.Context())
			if (err == nil) != tt.wantSnap {
				t.Fatalf("Snapshot() error = %v, want an error: %v", err, !tt.wantSnap)
			}
			if err == nil && len(snap.Devices) != 5 {
				t.Errorf("Snapshot() has %d devices, want 5", len(snap.Devices))
			}
			if err == nil && (snap.Hub.Tailnet != "") != tt.wantAdmin {
				t.Errorf("Snapshot().Hub.Tailnet = %q, want it only for an admin", snap.Hub.Tailnet)
			}
		})
	}
}

// A refusal says why the caller is refused, in words that tell them what to do.
func TestClient_explain(t *testing.T) {
	t.Parallel()
	s := apitest.New(t)
	for _, tt := range []struct {
		name string
		from netip.Addr
		want string
	}{
		{"a viewer", apitest.PhoneIP, "bob@example.com, a viewer; this needs an admin"},
		{"someone with no role", apitest.TabletIP, "no role in Bield; ask one of its admins"},
		{"a tagged server", apitest.ServerIP, "tagged in Tailscale"},
		{"a stranger", apitest.StrangerIP, "Tailscale doesn't know the machine"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := newClient(t, s, tt.from)
			// Changing settings needs an admin.
			_, err := c.ChangeSettings(t.Context(), api.ChangeSettings{})
			var e *client.Error
			if !errors.As(err, &e) || e.Status != http.StatusForbidden || !e.Denied() {
				t.Fatalf("ChangeSettings() error = %v, want a 403", err)
			}
			err = c.Explain(t.Context(), err)
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("explained error = %q, want it to say %q", err, tt.want)
			}
			if got := e.Message; strings.Contains(got, tt.want) {
				t.Errorf("Bield's own message %q already has the hint", got)
			}
		})
	}
	admin := newClient(t, s, apitest.LaptopIP)
	if _, err := admin.ChangeSettings(t.Context(), api.ChangeSettings{}); err != nil {
		t.Errorf("an admin's ChangeSettings() = %v", err)
	}
	// An error that isn't a refusal comes back as it is.
	_, err := admin.Alert(t.Context(), 999)
	var e *client.Error
	if !errors.As(err, &e) || !e.NotFound() || !errors.Is(admin.Explain(t.Context(), err), err) {
		t.Errorf("Alert(999) error = %v, want a 404 that Explain leaves as it is", err)
	}
}

func TestClient_unreachable(t *testing.T) {
	t.Parallel()
	c, err := client.New(client.Options{URL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Health(t.Context())
	var un *client.UnreachableError
	if !errors.As(err, &un) || !strings.Contains(err.Error(), "can't reach Bield at http://127.0.0.1:1") {
		t.Errorf("Health() error = %v, want it to say Bield is unreachable", err)
	}
}

// Changes made through the client show up in the activity log as coming from
// the command line, for the person who made them.
func TestClient_alerts(t *testing.T) {
	t.Parallel()
	s := apitest.New(t)
	s.Alerts.Apply(t.Context(), []alerts.Condition{{
		Key: "disk:bield", Source: "metrics", DeviceID: "bield", Severity: alerts.Warning, Title: "Disk 90% full on bield",
	}}, func(string, string, string) bool { return true }, time.Now())
	id := s.Alerts.Open()[0].ID
	admin, viewer := newClient(t, s, apitest.LaptopIP), newClient(t, s, apitest.PhoneIP)
	ctx := t.Context()

	if _, err := viewer.AckAlert(ctx, id); err == nil {
		t.Fatal("a viewer acknowledged an alert")
	}
	a, err := admin.AckAlert(ctx, id)
	if err != nil || a.State != api.AlertStateAcknowledged || a.AckedBy != apitest.Alice {
		t.Fatalf("AckAlert() = %+v, %v, want it acknowledged by alice", a, err)
	}
	if a, err = admin.SnoozeAlert(ctx, id, 30); err != nil || a.State != api.AlertStateSnoozed {
		t.Fatalf("SnoozeAlert() = %+v, %v", a, err)
	}
	if a, err = admin.WakeAlert(ctx, id); err != nil || a.State == api.AlertStateSnoozed {
		t.Fatalf("WakeAlert() = %+v, %v", a, err)
	}
	if n, err := admin.NoteAlert(ctx, id, "On it"); err != nil || n.Text != "On it" || n.By != apitest.Alice {
		t.Fatalf("NoteAlert() = %+v, %v", n, err)
	}
	if a, err = admin.UnackAlert(ctx, id); err != nil || a.State != api.AlertStateOpen {
		t.Fatalf("UnackAlert() = %+v, %v", a, err)
	}
	got, err := viewer.Alert(ctx, id)
	if err != nil || got.Title != "Disk 90% full on bield" || len(got.Notes) != 1 || got.Notes[0].By != "" {
		t.Errorf("a viewer's Alert() = %+v, %v, want the alert and its note, without who wrote it", got, err)
	}

	events, err := admin.Events(ctx, client.EventsQuery{Kind: "alert", Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	var byCLI int
	for _, e := range events.Events {
		if e.Actor == apitest.Alice {
			if e.Via != api.ViaCLI {
				t.Errorf("event %q by alice has via %q, want %q", e.Message, e.Via, api.ViaCLI)
			}
			byCLI++
		}
	}
	if byCLI != 5 {
		t.Errorf("%d events by alice from the CLI, want 5: %+v", byCLI, events.Events)
	}
}

func TestClient_watch(t *testing.T) {
	t.Parallel()
	s := apitest.New(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	var firstDevices int
	stop := errors.New("enough")
	err := newClient(t, s, apitest.PhoneIP).Watch(ctx, func(snap api.Snapshot) error {
		firstDevices = len(snap.Devices)
		return stop
	})
	if !errors.Is(err, stop) || firstDevices != 5 {
		t.Errorf("Watch() = %v with %d devices, want the first snapshot, and fn's error", err, firstDevices)
	}
	// A caller who can't view Bield is told so, not retried.
	err = newClient(t, s, apitest.ServerIP).Watch(ctx, func(api.Snapshot) error { return nil })
	var e *client.Error
	if !errors.As(err, &e) || e.Status != http.StatusForbidden {
		t.Errorf("a tagged server's Watch() = %v, want a 403", err)
	}
}

// Inference has the runners once an admin turns finding them on, with where
// they listen only for an admin.
func TestClient_inference(t *testing.T) {
	t.Parallel()
	runners := inference.NewStore()
	s := apitest.New(t, func(o *api.Options) { o.Inference = runners })
	admin, viewer := newClient(t, s, apitest.LaptopIP), newClient(t, s, apitest.PhoneIP)
	ctx := t.Context()
	if l, err := viewer.Inference(ctx, ""); err != nil || l.Find || len(l.Runners) != 0 {
		t.Fatalf("Inference() with finding off = %+v, %v, want none", l, err)
	}
	on := true
	if v, err := admin.ChangeSettings(ctx, api.ChangeSettings{Inference: &api.ChangeInference{Find: &on}}); err != nil || !v.Settings.Inference.Find {
		t.Fatalf("ChangeSettings() = %+v, %v, want finding on", v.Settings.Inference, err)
	}
	if err := runners.Report("laptop", []byte(`{"v":1,"runners":[{"port":11434,"bind":"loopback","kind":"ollama","status":"up","models":[]}]}`), time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		c        *client.Client
		device   string
		wantPort int
		want     int
	}{
		{admin, "", 11434, 1},
		{viewer, "laptop", 0, 1},
		{admin, "phone", 0, 0},
	} {
		l, err := tt.c.Inference(ctx, tt.device)
		if err != nil || !l.Find || len(l.Runners) != tt.want || tt.want > 0 && (l.Runners[0].Port != tt.wantPort || l.Runners[0].Name != "Ollama") {
			t.Errorf("Inference(%q) = %+v, %v, want %d runners on port %d", tt.device, l, err, tt.want, tt.wantPort)
		}
	}
	if _, err := admin.InferenceAction(ctx, "laptop", 11434, "restart", api.InferenceAction{}); err == nil {
		t.Error("InferenceAction(restart) = nil, want an error")
	}
	// The laptop's Ollama is neither a service nor a container.
	if _, err := admin.InferenceAction(ctx, "laptop", 11434, "stop", api.InferenceAction{}); err == nil || !strings.Contains(err.Error(), "isn't a systemd service") {
		t.Errorf("InferenceAction(stop) = %v, want why Bield can't", err)
	}
	if _, err := admin.InferenceAction(ctx, "laptop", 11434, "stop", api.InferenceAction{Unit: "ollama.service"}); err == nil || !strings.Contains(err.Error(), "Another runner") {
		t.Errorf("InferenceAction(stop) of another service = %v, want it refused", err)
	}
}

func TestClient_webPage(t *testing.T) {
	t.Parallel()
	const page = "<html><head><title>413 Request Entity Too Large</title></head></html>"
	for _, tt := range []struct {
		name        string
		status      int
		disposition string
		wantMessage string
		wantHint    string
	}{
		{"too large", http.StatusRequestEntityTooLarge, "", "too large", "something smaller"},
		{"a sign-in page", http.StatusOK, "", "sign-in page", "check the address"},
		{"Bield is down", http.StatusBadGateway, "", "error page: 502 Bad Gateway", "Bield is running"},
		{"a status without a name", 530, "", "error page: 530", "Bield is running"},
		{"an HTML file", http.StatusOK, `attachment; filename="a.html"`, "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/html; charset=UTF-8")
				if tt.disposition != "" {
					w.Header().Set("Content-Disposition", tt.disposition)
				}
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, page)
			}))
			c, err := client.New(client.Options{URL: srv.URL, HTTP: srv.Client()})
			if err != nil {
				t.Fatal(err)
			}
			check := func(call string, err error) {
				t.Helper()
				var ce *client.Error
				if !errors.As(err, &ce) || ce.Status != tt.status || !strings.Contains(ce.Message, tt.wantMessage) ||
					!strings.Contains(ce.Hint, tt.wantHint) || strings.Contains(ce.Error(), "<") {
					t.Errorf("%s error = %#v, want status %d with %q and the hint %q", call, err, tt.status, tt.wantMessage, tt.wantHint)
				}
			}
			body, err := c.ReadFile(t.Context(), "nas", "/srv/a.html")
			if tt.wantMessage == "" {
				if err != nil {
					t.Fatalf("ReadFile() error = %v", err)
				}
				got, _ := io.ReadAll(body)
				_ = body.Close()
				if string(got) != page {
					t.Errorf("ReadFile() = %q, want the file", got)
				}
				return
			}
			check("ReadFile()", err)
			_, err = c.Snapshot(t.Context())
			check("Snapshot()", err)
			_, err = c.UploadFile(t.Context(), "nas", "/srv", "a.bin", "", strings.NewReader("x"))
			check("UploadFile()", err)
			check("Watch()", c.Watch(t.Context(), func(api.Snapshot) error { return nil }))
		})
	}
}

func TestClient_UploadFile_size(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.bin"), []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	open := func(t *testing.T, skip int64) *os.File {
		t.Helper()
		f, err := os.OpenInRoot(dir, "a.bin")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		if _, err := f.Seek(skip, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		return f
	}
	for _, tt := range []struct {
		name     string
		src      func(t *testing.T) io.Reader
		want     string
		wantSize int64
	}{
		{"a file", func(t *testing.T) io.Reader { return open(t, 0) }, "0123456789", 10},
		{"the rest of a file", func(t *testing.T) io.Reader { return open(t, 4) }, "456789", 6},
		{"a stream", func(t *testing.T) io.Reader { return io.MultiReader(open(t, 0)) }, "0123456789", -1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var got string
			var size int64
			srv := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				got, size = string(raw), r.ContentLength
				_, _ = io.WriteString(w, "{}")
			}))
			c, err := client.New(client.Options{URL: srv.URL, HTTP: srv.Client()})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.UploadFile(t.Context(), "nas", "/srv", "a.bin", "", tt.src(t)); err != nil {
				t.Fatal(err)
			}
			if got != tt.want || size != tt.wantSize {
				t.Errorf("UploadFile() sent %q with the size %d, want %q with %d", got, size, tt.want, tt.wantSize)
			}
		})
	}
}
