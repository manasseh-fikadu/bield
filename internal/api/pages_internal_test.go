package api

import (
	"strings"
	"testing"
)

// The pages outside the web app are put together by hand, so nothing else
// escapes what goes into them.
func TestPages_escape(t *testing.T) {
	t.Parallel()
	const evil = `"><script>alert('1')</script>`
	for _, tt := range []struct {
		name, page string
	}{
		{"setup, an error", setupPage{Error: evil}.html()},
		{"setup, a state", setupPage{State: evil}.html()},
		{"setup, a login link", setupPage{LoginURL: "https://x/" + evil, ControlURL: evil}.html()},
		{"setup, a login link that runs", setupPage{LoginURL: "javascript:alert(1)"}.html()},
		{"setup, the app's address", setupPage{State: "Running", AppURL: "https://x/" + evil}.html()},
		{"editor", editorPageData{Title: evil, Message: evil, Device: evil, DeviceURL: "https://x/" + evil, Start: true}.html()},
		{"editor, a link that runs", editorPageData{DeviceURL: "javascript:alert(1)"}.html()},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			for _, bad := range []string{"<script>alert", `href="javascript`} {
				if strings.Contains(tt.page, bad) {
					t.Errorf("the page has %s:\n%s", bad, tt.page)
				}
			}
		})
	}
	// The editor's own script is the only one, since the page's policy allows it by its hash.
	if page := (editorPageData{}).html(); !strings.Contains(page, "<script>"+editorScript+"</script>") {
		t.Errorf("the editor's page doesn't have its script as it is:\n%s", page)
	}
}

func TestHref(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"https://x.example/a?b=1&c=2": "https://x.example/a?b=1&amp;c=2",
		"http://127.0.0.1:4700":       "http://127.0.0.1:4700",
		"javascript:alert(1)":         "#",
		"JavaScript:alert(1)":         "#",
		"/relative":                   "#",
		"":                            "#",
		"https://x/\"onclick=\"a":     "https://x/&#34;onclick=&#34;a",
	} {
		if got := href(in); got != want {
			t.Errorf("href(%q) = %q, want %q", in, got, want)
		}
	}
}
