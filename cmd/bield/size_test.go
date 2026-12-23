package main

import (
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// With text/template or html/template in the binary, the linker keeps every
// exported method of every type, in case a template calls it by name. That was
// 7 MB, so nothing in a release may import them.
func TestRelease_hasNoTemplates(t *testing.T) {
	t.Parallel()
	config, err := os.ReadFile("../../.goreleaser.yaml")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^    tags: \[(.+)\]$`).FindSubmatch(config)
	if m == nil {
		t.Fatal(".goreleaser.yaml has no build tags")
	}
	tags := strings.ReplaceAll(string(m[1]), " ", "")
	makefile, err := os.ReadFile("../../Makefile")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(makefile), "\nTAGS    := "+tags+"\n") {
		t.Errorf("the Makefile's TAGS aren't %s, as in .goreleaser.yaml", tags)
	}

	// The ui tag needs a built web app, and adds no package.
	tags = strings.TrimPrefix(tags, "ui,")
	//nolint:gosec // G204: tags are from a file in the repository.
	out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", "-tags", tags, ".").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	deps := strings.Fields(string(out))
	if !slices.Contains(deps, "net/http") {
		t.Fatalf("go list says %d packages, without net/http", len(deps))
	}
	for _, pkg := range []string{"text/template", "html/template"} {
		if slices.Contains(deps, pkg) {
			t.Errorf("cmd/bield imports %s; `go list -deps -json -tags %s ./cmd/bield` shows through what", pkg, tags)
		}
	}
}
