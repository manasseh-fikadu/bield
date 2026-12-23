package api_test

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/manasseh-fikadu/bield/internal/api"
)

func TestUI(t *testing.T) {
	t.Parallel()
	const app = "<!doctype html><title>app</title>"
	h := api.New(withTailnet(t, testTailnet(), api.Options{UI: fstest.MapFS{
		"200.html":                             {Data: []byte(app)},
		"robots.txt":                           {Data: []byte("User-agent: *")},
		"_app/version.json":                    {Data: []byte(`{"version":"1"}`)},
		"_app/immutable/entry/start.abc123.js": {Data: []byte("start()")},
	}}))

	const (
		noCache  = "no-cache"
		forever  = "public, max-age=31536000, immutable"
		notFound = "404 page not found\n"
	)
	tests := []struct {
		name      string
		method    string
		target    string
		wantCode  int
		wantBody  string
		wantCache string
	}{
		{"root serves the app", http.MethodGet, "/", http.StatusOK, app, noCache},
		{"client route serves the app", http.MethodGet, "/devices/box.tail1234.ts.net", http.StatusOK, app, noCache},
		{"static file", http.MethodGet, "/robots.txt", http.StatusOK, "User-agent: *", noCache},
		{"version file isn't cached", http.MethodGet, "/_app/version.json", http.StatusOK, `{"version":"1"}`, noCache},
		{"hashed build file is cached", http.MethodGet, "/_app/immutable/entry/start.abc123.js", http.StatusOK, "start()", forever},
		{"missing build file is a 404", http.MethodGet, "/_app/immutable/entry/gone.js", http.StatusNotFound, notFound, ""},
		{"build directory is a 404", http.MethodGet, "/_app/immutable/", http.StatusNotFound, notFound, ""},
		{"HEAD gets headers only", http.MethodHead, "/devices", http.StatusOK, "", noCache},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// The app's files are no secret, so anyone on the tailnet gets them.
			rec := serve(h, newRequest(t, tt.method, tt.target, strangerIP))

			if rec.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantCode)
			}
			if got := rec.Body.String(); got != tt.wantBody {
				t.Errorf("body = %q, want %q", got, tt.wantBody)
			}
			if got := rec.Header().Get("Cache-Control"); got != tt.wantCache {
				t.Errorf("Cache-Control = %q, want %q", got, tt.wantCache)
			}
		})
	}

	t.Run("the app is HTML", func(t *testing.T) {
		t.Parallel()
		rec := serve(h, newRequest(t, http.MethodGet, "/devices", laptopIP))
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Errorf("Content-Type = %q, want text/html", ct)
		}
	})

	t.Run("other methods aren't allowed", func(t *testing.T) {
		t.Parallel()
		req := newRequest(t, http.MethodPost, "/devices", laptopIP)
		req.Header.Set(api.CSRFHeader, "1")
		rec := serve(h, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
		}
		if allow := rec.Header().Get("Allow"); allow != "GET, HEAD" {
			t.Errorf("Allow = %q, want %q", allow, "GET, HEAD")
		}
	})
}

// TestUI_traversal checks that no request reaches a file outside the UI's
// directory. The production UI is an embed.FS, which can't hold such a file. So
// this serves a real directory, a weaker setup, with a secret next to it.
func TestUI_traversal(t *testing.T) {
	t.Parallel()
	const (
		app    = "<!doctype html><title>app</title>"
		secret = "outside the UI root"
	)
	dir := t.TempDir()
	root := filepath.Join(dir, "ui")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		filepath.Join(dir, "secret.txt"): secret,
		filepath.Join(root, "200.html"):  app,
	} {
		if err := os.WriteFile(name, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	h := api.New(withTailnet(t, testTailnet(), api.Options{UI: os.DirFS(root)}))

	tests := []struct {
		name     string
		target   string
		wantCode int
		// wantLocation is where a redirect goes, which is inside the UI root.
		wantLocation string
	}{
		{"parent of the root", "/../secret.txt", http.StatusTemporaryRedirect, "/secret.txt"},
		{"parent through a build directory", "/_app/../../secret.txt", http.StatusTemporaryRedirect, "/secret.txt"},
		{"doubled slash", "//../secret.txt", http.StatusTemporaryRedirect, "/secret.txt"},
		{"encoded dots", "/%2e%2e/secret.txt", http.StatusBadRequest, ""},
		{"encoded slash", "/..%2fsecret.txt", http.StatusBadRequest, ""},
		{"encoded dots through a build directory", "/_app/%2e%2e/%2e%2e/secret.txt", http.StatusBadRequest, ""},
		{"backslash", `/..\secret.txt`, http.StatusBadRequest, ""},
		{"encoded dots and backslash", "/%2e%2e%5csecret.txt", http.StatusBadRequest, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rec := serve(h, newRequest(t, http.MethodGet, tt.target, strangerIP))

			if rec.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantCode)
			}
			if got := rec.Header().Get("Location"); got != tt.wantLocation {
				t.Errorf("Location = %q, want %q", got, tt.wantLocation)
			}
			if strings.Contains(rec.Body.String(), secret) {
				t.Errorf("body = %q, which has the file from outside the UI root", rec.Body)
			}
			if tt.wantLocation == "" {
				return
			}
			// A client that follows the redirect gets the app, since the UI root has
			// no such file.
			rec = serve(h, newRequest(t, http.MethodGet, tt.wantLocation, strangerIP))
			if rec.Code != http.StatusOK || rec.Body.String() != app {
				t.Errorf("GET %s = %d %q, want the app", tt.wantLocation, rec.Code, rec.Body)
			}
		})
	}
}

func TestUI_notBuilt(t *testing.T) {
	t.Parallel()
	h := api.New(withTailnet(t, testTailnet(), api.Options{}))

	rec := serve(h, newRequest(t, http.MethodGet, "/", laptopIP))

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
	if body := rec.Body.String(); !strings.Contains(body, "make build") {
		t.Errorf("body = %q, want it to explain how to build the UI", body)
	}
}

func TestUI_devProxy(t *testing.T) {
	t.Parallel()
	// The proxy dials Vite itself, so this needs a real loopback server.
	vite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		//nolint:gosec // G705: the test reads what it sent back.
		_, _ = io.WriteString(w, r.Host+" "+r.URL.RequestURI())
	}))
	t.Cleanup(vite.Close)
	viteURL, err := url.Parse(vite.URL)
	if err != nil {
		t.Fatal(err)
	}
	h := api.New(withTailnet(t, testTailnet(), api.Options{DevUI: viteURL}))

	t.Run("UI routes go to Vite", func(t *testing.T) {
		t.Parallel()
		rec := serve(h, newRequest(t, http.MethodGet, "/src/routes/+page.svelte?t=1", laptopIP))

		// Vite checks the Host header, so it must be Vite's own.
		if want := viteURL.Host + " /src/routes/+page.svelte?t=1"; rec.Body.String() != want {
			t.Errorf("Vite got %q, want %q", rec.Body, want)
		}
	})

	// Vite serves files from the workspace, not just the app.
	t.Run("only for admins", func(t *testing.T) {
		t.Parallel()
		for _, from := range []netip.Addr{phoneIP, serverIP, strangerIP} {
			rec := serve(h, newRequest(t, http.MethodGet, "/src/lib/index.ts", from))
			if rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), viteURL.Host) {
				t.Errorf("GET from %v = %d %q, want 403 without reaching Vite", from, rec.Code, rec.Body)
			}
		}
	})

	t.Run("API routes don't", func(t *testing.T) {
		t.Parallel()
		rec := serve(h, newRequest(t, http.MethodGet, "/api/health", laptopIP))
		if !strings.Contains(rec.Body.String(), `"status":"ok"`) {
			t.Errorf("GET /api/health = %q, want the hub's health", rec.Body)
		}
	})
}

func TestUI_devProxyDown(t *testing.T) {
	t.Parallel()
	vite := httptest.NewServer(http.NotFoundHandler())
	viteURL, err := url.Parse(vite.URL)
	if err != nil {
		t.Fatal(err)
	}
	vite.Close()
	h := api.New(withTailnet(t, testTailnet(), api.Options{DevUI: viteURL}))

	rec := serve(h, newRequest(t, http.MethodGet, "/", laptopIP))

	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "make dev") {
		t.Errorf("status %d, body %q; want 502 and a hint to run make dev", rec.Code, rec.Body)
	}
}

// packed compresses s the way the web build does.
func packed(t *testing.T, s string) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	if _, err := io.WriteString(zw, s); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// The build holds only the compressed files. A browser gets them as they are,
// under their own names and types, and a client that doesn't take gzip gets
// what's in them.
func TestUI_compressed(t *testing.T) {
	t.Parallel()
	const app, script = "<!doctype html><script>go()</script>", "start()"
	files := map[string][]byte{"200.html.gz": packed(t, app), "_app/immutable/start.abc123.js.gz": packed(t, script)}
	ui := fstest.MapFS{"logo.png": {Data: []byte("png")}}
	for name, data := range files {
		ui[name] = &fstest.MapFile{Data: data}
	}
	h := api.New(withTailnet(t, testTailnet(), api.Options{UI: ui}))
	plainPolicy := serve(api.New(withTailnet(t, testTailnet(), api.Options{UI: fstest.MapFS{"200.html": {Data: []byte(app)}}})),
		newRequest(t, http.MethodGet, "/", laptopIP)).Header().Get("Content-Security-Policy")

	for _, tt := range []struct {
		name, method, target, accept string
		wantCode                     int
		wantBody, wantType           string
		wantEncoding                 string
	}{
		{"a page", http.MethodGet, "/devices", "gzip, br", 200, string(files["200.html.gz"]), "text/html; charset=utf-8", "gzip"},
		{"a page without gzip", http.MethodGet, "/devices", "", 200, app, "text/html; charset=utf-8", ""},
		{"a page that turns gzip down", http.MethodGet, "/devices", "gzip;q=0", 200, app, "text/html; charset=utf-8", ""},
		{"a script", http.MethodGet, "/_app/immutable/start.abc123.js", "gzip", 200, string(files["_app/immutable/start.abc123.js.gz"]), "text/javascript; charset=utf-8", "gzip"},
		{"a script without gzip", http.MethodGet, "/_app/immutable/start.abc123.js", "", 200, script, "text/javascript; charset=utf-8", ""},
		{"HEAD", http.MethodHead, "/_app/immutable/start.abc123.js", "gzip", 200, "", "text/javascript; charset=utf-8", "gzip"},
		{"a file that isn't compressed", http.MethodGet, "/logo.png", "gzip", 200, "png", "image/png", ""},
		{"a build file that's gone", http.MethodGet, "/_app/immutable/gone.js", "gzip", 404, "404 page not found\n", "text/plain; charset=utf-8", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			req := newRequest(t, tt.method, tt.target, laptopIP)
			if tt.accept != "" {
				req.Header.Set("Accept-Encoding", tt.accept)
			}
			rec := serve(h, req)
			if rec.Code != tt.wantCode || rec.Body.String() != tt.wantBody {
				t.Errorf("%d %q, want %d %q", rec.Code, rec.Body, tt.wantCode, tt.wantBody)
			}
			hd := rec.Header()
			if hd.Get("Content-Type") != tt.wantType || hd.Get("Content-Encoding") != tt.wantEncoding {
				t.Errorf("Content-Type %q, Content-Encoding %q, want %q and %q", hd.Get("Content-Type"), hd.Get("Content-Encoding"), tt.wantType, tt.wantEncoding)
			}
			if strings.HasPrefix(tt.wantType, "text/html") {
				// It allows the page's scripts by their hashes, which come from what's in the file.
				if got := hd.Get("Content-Security-Policy"); got != plainPolicy || !strings.Contains(got, "'sha256-") {
					t.Errorf("Content-Security-Policy = %q, want %q", got, plainPolicy)
				}
			}
			if strings.HasSuffix(tt.target, ".js") && tt.wantCode == 200 && !strings.Contains(strings.Join(hd.Values("Vary"), ","), "Accept-Encoding") {
				t.Errorf("Vary = %q, want it to have Accept-Encoding", hd.Values("Vary"))
			}
		})
	}
}

// A long JSON answer is compressed for a client that takes gzip, and says the same.
func TestJSON_compressed(t *testing.T) {
	t.Parallel()
	h := api.New(withTailnet(t, testTailnet(), api.Options{}))
	ask := func(target, accept string) *httptest.ResponseRecorder {
		req := newRequest(t, http.MethodGet, target, laptopIP)
		req.Header.Set("Accept-Encoding", accept)
		return serve(h, req)
	}
	plain, short := ask("/api/snapshot", "identity"), ask("/api/health", "gzip")
	if plain.Code != http.StatusOK || plain.Header().Get("Content-Encoding") != "" || plain.Body.Len() < 2048 {
		t.Fatalf("GET /api/snapshot = %d, %d bytes, encoding %q, want 200, over 2048 and none", plain.Code, plain.Body.Len(), plain.Header().Get("Content-Encoding"))
	}
	if got := short.Header().Get("Content-Encoding"); short.Code != http.StatusOK || got != "" {
		t.Errorf("GET /api/health = %d with encoding %q, want 200 and none for a short answer", short.Code, got)
	}
	// Twice, since the writer is reused.
	for range 2 {
		rec := ask("/api/snapshot", "gzip")
		if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
			t.Fatalf("Content-Encoding = %q, want gzip", got)
		}
		size := rec.Body.Len()
		zr, err := gzip.NewReader(rec.Body)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := io.ReadAll(zr); err != nil || string(got) != plain.Body.String() || size >= len(got) {
			t.Errorf("%d bytes hold %q, %v, want fewer that hold %q", size, got, err, plain.Body)
		}
	}
}
