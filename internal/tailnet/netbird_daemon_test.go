package tailnet

import (
	"net/netip"
	"os"
	"testing"
	"time"
)

// TestParseNetBirdStatus_real reads what a NetBird 0.86.0 daemon answered on a
// self-hosted network, with its keys replaced.
func TestParseNetBirdStatus_real(t *testing.T) {
	b, err := os.ReadFile("testdata/netbird-0.86.0-status.bin")
	if err != nil {
		t.Fatal(err)
	}
	st, err := parseNetBirdStatus(b)
	if err != nil {
		t.Fatal(err)
	}
	if st.state != netbirdConnected || st.management != "http://nb-server:80" {
		t.Errorf("state, management = %q, %q", st.state, st.management)
	}
	if st.self.fqdn != "nb-hub.netbird.selfhosted" || len(st.self.ips) != 2 ||
		st.self.ips[0] != netip.MustParseAddr("100.97.192.14") || !st.self.ips[1].Is6() {
		t.Errorf("self = %+v", st.self)
	}
	if len(st.relays) != 2 || st.relays[0] != (netbirdRelay{"stun:nb-server:3478", true}) ||
		st.relays[1] != (netbirdRelay{"rel://nb-server:80", true}) {
		t.Errorf("relays = %+v", st.relays)
	}
	if len(st.peers) != 4 {
		t.Fatalf("got %d peers, want 4", len(st.peers))
	}
	for _, tc := range []struct{ ip, fqdn, key, endpoint, relay string }{
		{"100.97.177.212", "nb-web.netbird.selfhosted", "nb-web-public-key", "172.20.0.4:51820", ""},
		{"100.97.38.57", "nb-relayed.netbird.selfhosted", "nb-relayed-public-key", "", "nb-server"},
	} {
		p, ok := st.peer(netip.MustParseAddr(tc.ip))
		if !ok {
			t.Errorf("no peer has %s", tc.ip)
			continue
		}
		if p.fqdn != tc.fqdn || !p.connected || len(p.ips) != 2 || p.publicKey[:len(tc.key)] != tc.key {
			t.Errorf("peer = %+v", p)
		}
		if endpoint, relay := p.path(); endpoint != tc.endpoint || relay != tc.relay {
			t.Errorf("path of %s = %q, %q, want %q, %q", tc.fqdn, endpoint, relay, tc.endpoint, tc.relay)
		}
		if p.rx == 0 || p.tx == 0 || p.handshake.Before(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) {
			t.Errorf("counters of %s = %d, %d, %v", tc.fqdn, p.rx, p.tx, p.handshake)
		}
	}
}

func FuzzParseNetBirdStatus(f *testing.F) {
	b, err := os.ReadFile("testdata/netbird-0.86.0-status.bin")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(b)
	f.Add(b[:100])
	f.Fuzz(func(_ *testing.T, b []byte) { _, _ = parseNetBirdStatus(b) })
}
