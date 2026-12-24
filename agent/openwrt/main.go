// SPDX-License-Identifier: MIT

// Command openwrt builds the two script-only opkg packages from the repository root.
// The release job passes the version without the v prefix. The heartbeat uses the hub's agent version.
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path"
	"regexp"
	"strings"

	"github.com/manasseh-fikadu/bield/agent"
)

const dir = "agent/openwrt"

func main() {
	if len(os.Args) != 2 || !regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`).MatchString(os.Args[1]) {
		log.Fatal("usage: go run ./agent/openwrt VERSION")
	}
	// opkg sorts a tilde before the final version, including for release candidates.
	version := strings.Replace(os.Args[1], "-", "~", 1) + "-1"
	if err := build(os.DirFS("agent"), version, dir); err != nil {
		log.Fatal(err)
	}
}

type file struct {
	name string
	mode int64
	data string
}

func script(name, body string) file {
	return file{name, 0o755, "#!/bin/sh\n[ -z \"$IPKG_INSTROOT\" ] || exit 0\n" + body + "\n"}
}

type pkg struct {
	name, deps, description string
	control, files          []file
}

func packages() []pkg {
	const reload = "rm -f /tmp/luci-indexcache /tmp/luci-indexcache.*\n/etc/init.d/rpcd reload"
	return []pkg{{
		name:        "bield-agent",
		deps:        "curl, ca-bundle, jsonfilter, jshn, uci, ubus",
		description: "Report OpenWrt system metrics to Bield",
		control: []file{
			{"conffiles", 0o644, "/etc/config/bield\n"},
			script("postinst", "/etc/init.d/bield-agent enable && /etc/init.d/bield-agent start"),
			script("prerm", "/etc/init.d/bield-agent stop || :\n/etc/init.d/bield-agent disable || :"),
			script("postrm", `if [ "$1" = remove ] && [ "$PKG_UPGRADE" != 1 ]; then
  rm -f /etc/bield-agent/credentials /etc/bield-agent/credentials.new
  rmdir /etc/bield-agent 2>/dev/null || :
fi`),
		},
		files: []file{
			{"etc/config/bield", 0o600, "openwrt/files/bield"},
			{"etc/init.d/bield-agent", 0o755, "openwrt/files/init"},
			{"usr/sbin/bield-agent", 0o755, "openwrt/files/agent"},
			{"usr/share/bield-agent/metrics.awk", 0o644, "openwrt/files/metrics.awk"},
		},
	}, {
		name:        "luci-app-bield",
		deps:        "bield-agent, luci-base, rpcd",
		description: "Configure Bield and view heartbeat status in LuCI",
		control:     []file{script("postinst", reload), script("postrm", reload)},
		files: []file{
			{"usr/libexec/rpcd/bield", 0o755, "openwrt/luci/rpc"},
			{"usr/share/luci/menu.d/luci-app-bield.json", 0o644, "openwrt/luci/menu.json"},
			{"usr/share/rpcd/acl.d/luci-app-bield.json", 0o644, "openwrt/luci/acl.json"},
			{"www/luci-static/resources/view/bield.js", 0o644, "openwrt/luci/bield.js"},
		},
	}}
}

func build(src fs.FS, version, out string) error {
	for _, p := range packages() {
		p.files = append(p.files, file{"usr/share/" + p.name + "/LICENSE", 0o644, "LICENSE"})
		size := 0
		for i, f := range p.files {
			b, err := fs.ReadFile(src, f.data)
			if err != nil {
				return err
			}
			p.files[i].data = strings.ReplaceAll(string(b), "@VERSION@", agent.Version)
			size += len(p.files[i].data)
		}
		meta := fmt.Sprintf(`Package: %s
Version: %s
Architecture: all
Depends: %s
Section: admin
Priority: optional
Maintainer: Bield
License: MIT
Installed-Size: %d
Description: %s
`, p.name, version, p.deps, size, p.description)
		control, err := archive(append(p.control, file{"control", 0o644, meta}))
		if err != nil {
			return err
		}
		data, err := archive(p.files)
		if err != nil {
			return err
		}
		ipk, err := archive([]file{
			{"debian-binary", 0o644, "2.0\n"},
			{"control.tar.gz", 0o644, control},
			{"data.tar.gz", 0o644, data},
		})
		if err != nil {
			return err
		}
		if err := os.WriteFile(path.Join(out, p.name+".ipk"), []byte(ipk), 0o600); err != nil {
			return err
		}
	}
	return nil
}

// opkg needs a directory entry before the first file in it. Fixed order and
// zero timestamps make packages independent of the build host and clock.
func archive(files []file) (string, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	dirs := make(map[string]bool)
	for _, f := range files {
		for i := range f.name {
			if f.name[i] != '/' || dirs[f.name[:i]] {
				continue
			}
			dirs[f.name[:i]] = true
			if err := tw.WriteHeader(&tar.Header{Name: "./" + f.name[:i+1], Typeflag: tar.TypeDir, Mode: 0o755}); err != nil {
				return "", err
			}
		}
		if err := tw.WriteHeader(&tar.Header{Name: "./" + f.name, Mode: f.mode, Size: int64(len(f.data))}); err != nil {
			return "", err
		}
		if _, err := tw.Write([]byte(f.data)); err != nil {
			return "", err
		}
	}
	if err := tw.Close(); err != nil {
		return "", err
	}
	if err := gz.Close(); err != nil {
		return "", err
	}
	return buf.String(), nil
}
