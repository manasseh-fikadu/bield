package api

import (
	"compress/gzip"
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"strconv"
	"strings"
)

// fallbackPage is the SvelteKit SPA entry point, set as adapter-static's fallback
// in web/vite.config.ts.
const fallbackPage = "200.html"

// embedPath is the one page of the app that other sites can show in a frame,
// if an admin allows them to. A browser checks that only when a page loads,
// and the app changes pages without loading one, so nothing on this page may
// link to the rest of the app inside the frame.
const embedPath = "/embed/map"

const noUIMessage = "This Bield binary was built without its web UI. Build one with `make build`, " +
	"or run `make dev` and open the Vite dev server.\n"

// packed is what follows the name of a file that the build compressed with gzip
// (web/scripts/compress.ts). Only the compressed file is there, so the binary is
// smaller, and nearly every browser gets it as it is.
const packed = ".gz"

// readUI reads a file of the built web app, whether or not it's compressed.
func readUI(fsys fs.FS, name string) ([]byte, error) {
	b, err := fs.ReadFile(fsys, name)
	if !errors.Is(err, fs.ErrNotExist) {
		return b, err
	}
	f, err := fsys.Open(name + packed)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(zr)
}

// serveUI answers with a file of the built web app.
func serveUI(w http.ResponseWriter, r *http.Request, fsys fs.FS, name string) {
	if !isFile(fsys, name+packed) {
		//nolint:gosec // G703: an fs.FS only opens valid paths inside its root, so name can't escape it.
		http.ServeFileFS(w, r, fsys, name)
		return
	}
	var (
		body []byte
		err  error
	)
	w.Header().Add("Vary", "Accept-Encoding")
	if acceptsGzip(r) {
		if body, err = fs.ReadFile(fsys, name+packed); err == nil {
			w.Header().Set("Content-Encoding", "gzip")
		}
	} else {
		body, err = readUI(fsys, name)
	}
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// Without a type, ServeContent would guess it from the compressed bytes.
	kind := mime.TypeByExtension(path.Ext(name))
	if kind == "" {
		kind = "application/octet-stream"
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	if r.Method != http.MethodHead {
		_, _ = w.Write(body) //nolint:gosec // G705: a file of the app, not what the request says.
	}
}

// uiHandler serves the built web app from fsys. Paths that name a file get that
// file; any other path gets the SPA fallback page, so client-side routes survive
// a reload. frameOrigins returns the sites that may frame embedPath.
func uiHandler(fsys fs.FS, frameOrigins func(context.Context) []string) http.Handler {
	if fsys == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, noUIMessage, http.StatusNotFound)
		})
	}
	csp := uiPolicy(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if isFile(fsys, name) || isFile(fsys, name+packed) {
			if strings.HasPrefix(name, "_app/immutable/") {
				// File names under _app/immutable/ contain a content hash.
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			if strings.HasSuffix(name, ".html") {
				csp.apply(w, r)
			}
			serveUI(w, r, fsys, name)
			return
		}

		// A missing build file is a 404, not the app. After an upgrade, a tab that's
		// still open may ask for a chunk that no longer exists, and HTML in place of
		// JavaScript fails in confusing ways.
		if strings.HasPrefix(name, "_app/") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		// The app decides which page to show from the address as the browser
		// has it, so only that exact spelling counts, not one that decodes to it.
		if r.URL.EscapedPath() == embedPath {
			csp.applyEmbed(w, r, frameOrigins(r.Context()))
		} else {
			csp.apply(w, r)
		}
		serveUI(w, r, fsys, fallbackPage)
	})
}

func isFile(fsys fs.FS, name string) bool {
	info, err := fs.Stat(fsys, name)
	return err == nil && info.Mode().IsRegular()
}

// devUIProxy proxies the web UI to the Vite dev server at target, for `make
// dev`. The browser stays on Bield's tailnet address, so requests reach the API
// the same way they do in production, and Vite's hot reloading works through
// the proxy.
func devUIProxy(target *url.URL, log *slog.Logger) http.Handler {
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			// SetURL also sets the Host header to Vite's, which Vite checks.
			pr.SetURL(target)
			pr.Out.Header.Del("Cookie")
			pr.Out.Header.Del("Authorization")
		},
		ErrorLog: slog.NewLogLogger(log.Handler(), slog.LevelDebug),
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			log.Warn("proxy to the Vite dev server", "url", target.String(), "error", err)
			http.Error(w, "Can't reach the Vite dev server at "+target.String()+". Is `make dev` running it?",
				http.StatusBadGateway)
		},
	}
}
