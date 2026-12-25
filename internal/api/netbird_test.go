package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/tailnet"
	"github.com/manasseh-fikadu/bield/internal/tailnet/netbirdtest"
)

// newNetBirdEnv returns Bield on a fake NetBird, on which the laptop is
// alice's, the phone bob's and the tablet carol's, and the server joined with
// a setup key.
func newNetBirdEnv(t *testing.T) (http.Handler, *api.Feed, *netbirdtest.NetBird) {
	t.Helper()
	opts, fake := netBirdOptions(t)
	return api.New(opts), opts.Feed, fake
}

func netBirdOptions(t *testing.T) (api.Options, *netbirdtest.NetBird) {
	t.Helper()
	fake := netbirdtest.New(t, netbirdtest.State{
		Self:    "bield",
		Servers: map[string]bool{"stun:nb.example:3478": true, "rels://nb.example:443": true},
		Peers: []netbirdtest.Peer{
			{ID: "bield", Name: "bield", Label: bieldHost, IP: bieldIP.String(), OS: "Debian 13"},
			{ID: "laptop", Name: "laptop", Label: "laptop.nb.example", IP: laptopIP.String(), OS: "Darwin 26", UserID: "a", Groups: []string{"servers"}, Endpoint: "192.0.2.1:51820"},
			{ID: "phone", Name: "phone", Label: "phone.nb.example", IP: phoneIP.String(), OS: "android 16", UserID: "b", Relay: "rels://nb.example:443"},
			{ID: "server", Name: "server", Label: "server.nb.example", IP: serverIP.String(), OS: "Ubuntu 26.04", Groups: []string{"servers"}, Hidden: true},
			{ID: "server2", Name: "server2", Label: "server2.nb.example", IP: "100.64.0.6", OS: "Ubuntu 26.04", Groups: []string{"servers"}, Endpoint: "192.0.2.6:51820"},
			{ID: "tablet", Name: "tablet", Label: "tablet.nb.example", IP: tabletIP.String(), OS: "iPadOS 26", UserID: "c", Endpoint: "192.0.2.5:51820"},
		},
		Users: []netbirdtest.User{{ID: "a", Email: alice}, {ID: "b", Email: bob}, {ID: "c", Email: carol, Blocked: true}},
	})
	n := tailnet.NewNetBird(fake.Options())
	t.Cleanup(func() { _ = n.Close() })
	st, err := n.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	conn, err := n.Connectivity(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	snapshot := func() tailnet.Snapshot {
		return tailnet.Snapshot{Status: st, StatusAt: now, Connectivity: conn, ConnectivityAt: now}
	}
	db := testStore(t)
	opts := withStore(t, testTailnet(), db, api.Options{
		Feed: api.NewFeed(api.FeedOptions{Tailnet: snapshot, Store: db}),
	})
	opts.WhoIs, opts.Snapshot = n.WhoIs, snapshot
	return opts, fake
}

func TestNew_netBirdMe(t *testing.T) {
	h, _, _ := newNetBirdEnv(t)
	for _, tt := range []struct {
		name  string
		from  netip.Addr
		login string
		role  api.Role
		why   string
	}{
		{"an admin, whose peer is in a group", laptopIP, alice, api.RoleAdmin, ""},
		{"a viewer", phoneIP, bob, api.RoleViewer, ""},
		{"a blocked user", tabletIP, "", "", api.ReasonNoUser},
		{"joined with a setup key", netip.MustParseAddr("100.64.0.6"), "", "", api.ReasonTaggedDevice},
		{"no policy connects it", serverIP, "", "", api.ReasonUnknownDevice},
		{"a stranger", strangerIP, "", "", api.ReasonUnknownDevice},
		{"Bield's machine", bieldIP, "", "", api.ReasonBieldMachine},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := getMe(t, h, newRequest(t, http.MethodGet, "/api/me", tt.from))
			if got.Login != tt.login || got.Role != tt.role || got.Reason != tt.why || got.Network != api.NetworkNetBird {
				t.Errorf("me = %+v, want login %q, role %q, reason %q on NetBird", got, tt.login, tt.role, tt.why)
			}
		})
	}

	rec := serve(h, newRequest(t, http.MethodGet, "/api/settings", netip.MustParseAddr("100.64.0.6")))
	if rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "Tailscale") {
		t.Errorf("a peer with no user gets %d %s, want a refusal that doesn't name Tailscale", rec.Code, rec.Body)
	}
}

func TestNew_netBirdOIDC(t *testing.T) {
	opts, _ := netBirdOptions(t)
	opts.AuthMode, opts.OIDC, opts.OIDCPublicURL = "both", &testOIDC{}, "https://"+bieldHost
	h := api.New(opts)
	r := newRequest(t, http.MethodGet, "/api/me", laptopIP)
	if me := getMe(t, h, r); me.Login != alice || me.Network != api.NetworkNetBird {
		t.Errorf("a program on alice's laptop is %+v, want alice on NetBird", me)
	}
	r.Header.Set("Sec-Fetch-Mode", "cors")
	rec := serve(h, r)
	var body api.ErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusUnauthorized || body.Code != "choose_login" || body.Network != api.NetworkNetBird {
		t.Errorf("a browser that hasn't chosen gets %d %+v, want a choice that names NetBird", rec.Code, body)
	}
}

func TestSnapshot_netBird(t *testing.T) {
	h, feed, _ := newNetBirdEnv(t)
	snap := feed.Latest()
	if snap.Hub.Network != api.NetworkNetBird || snap.Relay.Supported {
		t.Errorf("hub on %q, peer relays supported %v", snap.Hub.Network, snap.Relay.Supported)
	}
	if u := snap.Uplink; u.DERP != nil || u.Relays == nil || *u.Relays != (api.RelayServers{Total: 1, Up: 1}) || !u.UDP {
		t.Errorf("uplink = %+v", u)
	}
	var collectors []string
	for _, c := range snap.Collectors {
		collectors = append(collectors, c.Name)
	}
	if want := []string{"NetBird status", "NetBird relays"}; !slices.Equal(collectors[:2], want) {
		t.Errorf("collectors = %q, want %q first", collectors, want)
	}

	devices := map[string]api.Device{}
	for _, d := range snap.Devices {
		devices[d.ID] = d
	}
	for id, want := range map[string]struct {
		path   api.Path
		reason string
	}{
		"laptop": {api.Path{Kind: api.PathKindDirect, Endpoint: "192.0.2.1:51820"}, ""},
		"phone":  {api.Path{Kind: api.PathKindRelay, RelayServer: "nb.example"}, "Relayed through a NetBird relay"},
		"server": {api.Path{Kind: api.PathKindNone}, "Online, but NetBird has no connection from Bield to it"},
	} {
		d := devices[id]
		if d.Path != want.path || d.Status != api.StatusOnline || want.reason != "" && d.StatusReason != want.reason {
			t.Errorf("%s is %s (%s) on path %+v, want online (%s) on %+v", id, d.Status, d.StatusReason, d.Path, want.reason, want.path)
		}
	}
	if got := devices["laptop"].Tags; !slices.Equal(got, []string{"servers"}) {
		t.Errorf("the laptop's groups = %q", got)
	}

	rec := serve(h, newRequest(t, http.MethodGet, "/api/debug/tailnet", laptopIP))
	var debug api.DebugTailnet
	if err := json.Unmarshal(rec.Body.Bytes(), &debug); err != nil {
		t.Fatal(err)
	}
	if debug.Network != "netbird" || strings.Contains(rec.Body.String(), netbirdtest.Token) {
		t.Errorf("the debug page is for %q, or has the token: %s", debug.Network, rec.Body)
	}
}

// People can still open Bield while NetBird's management API is down.
func TestNew_netBirdAPIDown(t *testing.T) {
	h, _, fake := newNetBirdEnv(t)
	fake.UpdateAPI(func(s *netbirdtest.State) { s.API = http.StatusBadGateway })
	if got := getMe(t, h, newRequest(t, http.MethodGet, "/api/me", laptopIP).WithContext(context.Background())); got.Role != api.RoleAdmin {
		t.Errorf("me = %+v, want the admin alice", got)
	}
}
