package desktop

import (
	"net/netip"
	"testing"
)

func TestWindowsAddr(t *testing.T) {
	v4, v6 := netip.MustParseAddr("100.64.0.7"), netip.MustParseAddr("fd7a:115c:a1e0::7")
	tests := []struct {
		name string
		os   string
		ips  []netip.Addr
		want string
		ok   bool
	}{
		{"IPv4 first", "windows", []netip.Addr{v6, v4}, "100.64.0.7:3389", true},
		{"IPv6 only", "windows", []netip.Addr{v6}, "[fd7a:115c:a1e0::7]:3389", true},
		{"no address", "windows", nil, "", false},
		{"not Windows", "linux", []netip.Addr{v4}, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := WindowsAddr(tt.os, tt.ips)
			if got != tt.want || ok != tt.ok {
				t.Errorf("WindowsAddr = %q, %v; want %q, %v", got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestRDPParamsAccount(t *testing.T) {
	tests := []struct {
		username, user, domain string
	}{
		{"alice", "alice", ""},
		{`CORP\alice`, "alice", "CORP"},
		{`.\alice`, "alice", "."},
		{"alice@outlook.com", "alice@outlook.com", ""},
	}
	for _, tt := range tests {
		p := rdpParams(4000, WindowsLogin{Username: tt.username, Password: "pw"})
		if p["username"] != tt.user || p["domain"] != tt.domain || p["port"] != "4000" || p["password"] != "pw" {
			t.Errorf("rdpParams(%q) = %v", tt.username, p)
		}
	}
}
