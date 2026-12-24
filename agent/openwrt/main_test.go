// SPDX-License-Identifier: MIT

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/manasseh-fikadu/bield/agent"
)

func unpack(t *testing.T, data []byte) map[string]file {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	files := map[string]file{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files
		}
		if err != nil {
			t.Fatal(err)
		}
		name := path.Clean(h.Name)
		if parent := path.Dir(name); parent != "." && files[parent].mode != 0o755 {
			t.Fatalf("%s appears before its parent directory", name)
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = file{name, h.Mode, string(body)}
	}
}

func TestPackages(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	if err := build(os.DirFS(".."), "0.13.0-1", out); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bield-agent", "luci-app-bield"} {
		body, err := os.ReadFile(filepath.Join(out, name+".ipk")) //nolint:gosec // G304: a package just built in the test directory.
		if err != nil {
			t.Fatal(err)
		}
		ipk := unpack(t, body)
		if ipk["debian-binary"].data != "2.0\n" {
			t.Fatal("wrong package format")
		}
		control := unpack(t, []byte(ipk["control.tar.gz"].data))
		meta := control["control"].data
		if !strings.HasPrefix(meta, "Package: "+name+"\nVersion: 0.13.0-1\nArchitecture: all\n") {
			t.Fatalf("wrong metadata: %s", meta)
		}
		data := unpack(t, []byte(ipk["data.tar.gz"].data))
		if name == "bield-agent" {
			script := data["usr/sbin/bield-agent"]
			if script.mode != 0o755 || !strings.Contains(script.data, "version='"+agent.Version+"'") ||
				data["etc/init.d/bield-agent"].mode != 0o755 || data["usr/share/bield-agent/metrics.awk"].data == "" ||
				control["conffiles"].data != "/etc/config/bield\n" || strings.Contains(meta, "luci") {
				t.Error("incomplete standalone agent")
			}
		} else if data["usr/libexec/rpcd/bield"].mode != 0o755 || !strings.Contains(meta, "Depends: bield-agent") ||
			data["www/luci-static/resources/view/bield.js"].data == "" ||
			!json.Valid([]byte(data["usr/share/rpcd/acl.d/luci-app-bield.json"].data)) ||
			!json.Valid([]byte(data["usr/share/luci/menu.d/luci-app-bield.json"].data)) {
			t.Error("incomplete LuCI package")
		}
	}
}

func TestEnrollment(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("requires sh")
	}
	// Run the agent's functions against a temporary configuration and a fake
	// transport. No service, network access or OpenWrt installation is needed.
	src, err := os.ReadFile("files/agent")
	if err != nil {
		t.Fatal(err)
	}
	defs, _, ok := strings.Cut(string(src), "\nmkdir -p \"$state\"")
	if !ok {
		t.Fatal("cannot find the start of the command dispatcher")
	}
	const hub = "https://hub.example.ts.net"
	const url = hub + "/api/agent/install/ABC234"
	for _, tt := range []struct {
		name, configured, input string
		want                    bool
	}{
		{"Linux command", hub, "curl -fsSL " + url + " | bash", true},
		{"quoted", hub, "curl -fsSL '" + url + "' | bash", true},
		{"code only", hub, "ABC234", true},
		{"unconfirmed", "", "curl -fsSL " + url + " | bash", false},
		{"wrong hub", "https://other.example", "curl -fsSL " + url + " | bash", false},
		{"user info", "https://user@hub.example.ts.net", "ABC234", false},
		{"path", hub + "/other", "ABC234", false},
		{"extra command", hub, "curl -fsSL " + url + " | bash; true", false},
		{"bad code", hub, "ABC234!", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			program := strings.ReplaceAll(defs, "/sys/class/net/tailscale0", ".") + `
dir=.
state=.
cred=./credentials
hub=$1
interval=15
enabled=1
device=''
restart() { :; }
jsonfilter() { echo SECRET234; }
request() {
  touch contacted
  [ "$token" = ABC234 ] && [ "$hub" = https://hub.example.ts.net ] || exit 1
  echo 200
}
enroll
`
			cmd := exec.CommandContext(t.Context(), "sh", "-c", program, "agent", tt.configured) //nolint:gosec // G204: only the test harness runs as shell code.
			cmd.Dir = dir
			cmd.Stdin = strings.NewReader(tt.input + "\n")
			output, err := cmd.CombinedOutput()
			_, contacted := os.Stat(filepath.Join(dir, "contacted"))
			if (err == nil) != tt.want || (contacted == nil) != tt.want ||
				bytes.Contains(output, []byte("ABC234")) || bytes.Contains(output, []byte("SECRET234")) {
				t.Fatalf("enroll: %v, contact: %v, output %s", err, contacted, output)
			}
			credentials := filepath.Join(dir, "credentials")
			info, err := os.Stat(credentials)
			if !tt.want {
				if !errors.Is(err, os.ErrNotExist) {
					t.Error("rejected enrollment left a credential")
				}
				return
			}
			if err != nil || info.Mode().Perm() != 0o600 {
				t.Fatal("credentials must be private")
			}
			body, err := os.ReadFile(credentials) //nolint:gosec // G304: the fake enrollment in the test directory.
			if err != nil || string(body) != hub+"\nSECRET234\n" {
				t.Fatalf("credentials missing or wrong: %v", err)
			}
		})
	}
}
