// Command gen writes internal/desktop/release.json, the release of
// bield-desktop that Bield installs on machines, from GitHub's list of
// Bield's releases. Run it with `make desktop-pin`, which pins the latest one,
// or pass -version.
//
// GitHub keeps the SHA-256 of every file it serves for a release, so Bield
// pins each tarball's hash from there.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/manasseh-fikadu/bield/internal/desktop"
)

const (
	releases = "https://api.github.com/repos/manasseh-fikadu/bield/releases?per_page=100"
	// tagPrefix is what the tags of bield-desktop's releases start with.
	// Bield's own start with v.
	tagPrefix = "desktop-v"
)

func main() {
	version := flag.String("version", "", "pin this version, such as 1.0.0, instead of the latest")
	in := flag.String("in", "", "read GitHub's answer from this file instead of the web")
	out := flag.String("out", "internal/desktop/release.json", "write the release here")
	flag.Parse()
	if err := run(*version, *in, *out); err != nil {
		fmt.Fprintln(os.Stderr, "gen:", err)
		os.Exit(1)
	}
}

type githubRelease struct {
	TagName string `json:"tag_name"`
	Draft   bool   `json:"draft"`
	Assets  []struct {
		Name   string `json:"name"`
		URL    string `json:"browser_download_url"`
		Size   int64  `json:"size"`
		Digest string `json:"digest"`
	} `json:"assets"`
}

func run(version, in, out string) error {
	raw, err := read(in)
	if err != nil {
		return err
	}
	rel, err := pin(raw, version)
	if err != nil {
		return err
	}
	body, err := json.MarshalIndent(rel, "", " ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(out, append(body, '\n'), 0o644); err != nil { //nolint:gosec // G306: a file in the repository.
		return err
	}
	fmt.Printf("pinned bield-desktop %s\n", rel.Version)
	return nil
}

// pin returns the release of version in GitHub's list, or the newest if
// version is "". GitHub lists the newest first.
func pin(raw []byte, version string) (desktop.VideoRelease, error) {
	var list []githubRelease
	if err := json.Unmarshal(raw, &list); err != nil {
		return desktop.VideoRelease{}, fmt.Errorf("read GitHub's answer: %w", err)
	}
	for _, gh := range list {
		v, ours := strings.CutPrefix(gh.TagName, tagPrefix)
		if !ours || gh.Draft || (version != "" && v != strings.TrimPrefix(version, "v")) {
			continue
		}
		return pinRelease(gh, v)
	}
	return desktop.VideoRelease{}, errors.New("GitHub lists no such release of bield-desktop")
}

func pinRelease(gh githubRelease, version string) (desktop.VideoRelease, error) {
	rel := desktop.VideoRelease{Version: version}
	for _, arch := range []string{"amd64", "arm64"} {
		name := fmt.Sprintf("bield-desktop-%s-linux-%s.tar.gz", version, arch)
		found := false
		for _, a := range gh.Assets {
			if a.Name != name {
				continue
			}
			sum, ok := strings.CutPrefix(a.Digest, "sha256:")
			if !ok || len(sum) != 64 {
				return desktop.VideoRelease{}, fmt.Errorf("GitHub has no SHA-256 for %s", name)
			}
			rel.Assets = append(rel.Assets, desktop.VideoAsset{Arch: arch, URL: a.URL, SHA256: sum, Size: a.Size})
			found = true
		}
		if !found {
			return desktop.VideoRelease{}, fmt.Errorf("%s has no %s", gh.TagName, name)
		}
	}
	return rel, nil
}

func read(path string) ([]byte, error) {
	if path != "" {
		return os.ReadFile(path) //nolint:gosec // G304: a path someone gave to a command they run.
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releases, http.NoBody)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch the releases from GitHub: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch the releases from GitHub: %s", resp.Status)
	}
	return io.ReadAll(resp.Body)
}
