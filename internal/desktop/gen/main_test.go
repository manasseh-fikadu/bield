package main

import (
	"strings"
	"testing"
)

func TestPin(t *testing.T) {
	t.Parallel()
	sum := strings.Repeat("a", 64)
	asset := func(version, arch, digest string) string {
		name := "bield-desktop-" + version + "-linux-" + arch + ".tar.gz"
		return `{"name":"` + name + `","browser_download_url":"https://example.com/` + name + `","size":5,"digest":"` + digest + `"}`
	}
	release := func(tag, assets string) string { return `{"tag_name":"` + tag + `","assets":[` + assets + `]}` }
	both := func(version string) string {
		return asset(version, "amd64", "sha256:"+sum) + "," + asset(version, "arm64", "sha256:"+sum)
	}
	list := "[" + release("v0.15.0", "") + "," + release("desktop-v1.1.0", both("1.1.0")) + "," + release("desktop-v1.0.0", both("1.0.0")) + "]"
	tests := []struct {
		name, list, version, want, err string
	}{
		{"the latest", list, "", "1.1.0", ""},
		{"an older one", list, "1.0.0", "1.0.0", ""},
		{"one there isn't", list, "3.0.0", "", "no such release"},
		{"a build missing", "[" + release("desktop-v1.0.0", asset("1.0.0", "amd64", "sha256:"+sum)) + "]", "", "", "linux-arm64"},
		{"no hash", "[" + release("desktop-v1.0.0", asset("1.0.0", "amd64", "")) + "]", "", "", "no SHA-256"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r, err := pin([]byte(tt.list), tt.version)
			if tt.err != "" {
				if err == nil || !strings.Contains(err.Error(), tt.err) {
					t.Errorf("error = %v, want %q", err, tt.err)
				}
				return
			}
			if err != nil || r.Version != tt.want || len(r.Assets) != 2 || r.Assets[1].Arch != "arm64" || r.Assets[0].SHA256 != sum {
				t.Errorf("pinned %+v, %v", r, err)
			}
		})
	}
}
