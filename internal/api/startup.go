package api

import (
	"encoding/json"
	"html"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// StartupPath is where Bield says how far it is while it updates its database.
const StartupPath = "/api/startup"

// Starting serves the app's addresses while Bield updates its database after
// an upgrade, and can't answer anything else yet: a page that says how far it
// is, the same as JSON at StartupPath, and 503 for the rest of the API, which
// agents and clients take as a reason to try again. It can't tell who's
// asking, since the roles are in the database.
func Starting(progress func() Startup) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; "+
			"base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set(CSRFHeader, bieldServer)

		p := progress()
		read := r.Method == http.MethodGet || r.Method == http.MethodHead
		if read && r.URL.Path == StartupPath {
			h.Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(p)
			return
		}
		h.Set("Retry-After", "5")
		if read && strings.Contains(r.Header.Get("Accept"), "text/html") {
			h.Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, startingPage(p, time.Now()))
			return
		}
		h.Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(ErrorBody{Error: "Bield is updating its database after an upgrade, so try again in a moment"})
	})
}

// startingPage is put together by hand for the reason setupPage.html is.
func startingPage(p Startup, now time.Time) string {
	var b strings.Builder
	b.WriteString(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="refresh" content="2">
<title>Updating Bield</title>
<style>` + setupStyle + `progress { width: 100%; height: .5rem; accent-color: currentColor; }
</style>
</head>
<body>
<main>
<h1>Bield is updating its database</h1>
<p>This happens once after some upgrades, and can take a few minutes with a lot of history. Leave it running.</p>
`)
	if p.Total > 0 {
		b.WriteString(`<p><progress max="` + strconv.Itoa(p.Total) + `" value="` + strconv.Itoa(p.Done) + `"></progress><br>` +
			html.EscapeString(p.Label) + ` (` + strconv.Itoa(min(p.Done+1, p.Total)) + ` of ` + strconv.Itoa(p.Total) + `)</p>` + "\n")
	}
	if !p.StartedAt.IsZero() {
		b.WriteString(`<p class="muted">` + now.Sub(p.StartedAt).Round(time.Second).String() + ` so far. This page opens Bield when it's done.</p>` + "\n")
	}
	b.WriteString("</main>\n</body>\n</html>\n")
	return b.String()
}
