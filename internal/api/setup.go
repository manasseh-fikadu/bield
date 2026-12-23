package api

import (
	"fmt"
	"html"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	"github.com/skip2/go-qrcode"

	"github.com/manasseh-fikadu/bield/internal/tailnet"
)

// SetupOptions configures Setup.
type SetupOptions struct {
	// Tailnet is the embedded node to log in.
	Tailnet tailnet.Tailnet
	// AppURL returns the app's URL on the tailnet once Bield serves it there,
	// or "" until then.
	AppURL func() string
	// Logger receives errors that can't be shown on the page. Nil discards
	// them.
	Logger *slog.Logger
}

// Setup returns the handler for the first-run page, which embedded mode
// serves on a local address. Until Bield is on the tailnet, the page shows the
// Tailscale login link and a QR code of it; after that, a link to Bield on the
// tailnet. It serves nothing else, so the local address can't reach the app.
//
// Whoever opens the login link decides which tailnet Bield joins, so the page
// only answers requests addressed to localhost or an IP address. A web page
// can't read it by pointing its own domain at 127.0.0.1 (DNS rebinding).
func Setup(opts SetupOptions) http.Handler {
	log := opts.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; "+
			"base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set(CSRFHeader, bieldServer)

		if !localHost(r.Host) {
			http.Error(w, "Open this page at http://localhost or by IP address.", http.StatusForbidden)
			return
		}
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		page := setupPage{AppURL: opts.AppURL()}
		st, err := opts.Tailnet.Status(r.Context())
		if err != nil {
			page.Error = err.Error()
		} else {
			page.State, page.LoginURL, page.ControlURL = st.State, st.LoginURL, st.ControlURL
		}
		if page.LoginURL != "" {
			if page.QR, err = qrSVG(page.LoginURL); err != nil {
				log.Error("make the login QR code", "error", err)
			}
		}

		h.Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, page.html())
	})
}

// localHost reports whether a request's Host header names this machine in a
// way that a web page can't take over: localhost, a name under .localhost,
// which browsers always resolve to loopback, or an IP address.
func localHost(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = hostport
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	_, err = netip.ParseAddr(strings.Trim(host, "[]"))
	return err == nil
}

type setupPage struct {
	State    string
	LoginURL string
	// ControlURL is the control server if it isn't Tailscale's, such as a
	// Headscale server's.
	ControlURL string
	// QR is markup, from qrSVG.
	QR     string
	AppURL string
	Error  string
}

// ControlHost is the control server's address without its scheme.
func (p setupPage) ControlHost() string {
	if u, err := url.Parse(p.ControlURL); err == nil && u.Host != "" {
		return u.Host
	}
	return p.ControlURL
}

// Running reports whether Bield is on the tailnet and serving.
func (p setupPage) Running() bool { return p.State == tailnet.StateRunning && p.AppURL != "" }

// qrSVG draws text as a QR code in SVG.
func qrSVG(text string) (string, error) {
	q, err := qrcode.New(text, qrcode.Medium)
	if err != nil {
		return "", err
	}
	bits := q.Bitmap() // includes the quiet zone around the code
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" shape-rendering="crispEdges" `+
		`role="img" aria-label="QR code of the login link"><rect width="100%%" height="100%%" fill="#fff"/><path d="`,
		len(bits), len(bits))
	for y, row := range bits {
		for x, on := range row {
			if on {
				fmt.Fprintf(&b, "M%d %dh1v1h-1z", x, y)
			}
		}
	}
	b.WriteString(`"/></svg>`)
	return b.String(), nil
}

const setupStyle = `
:root { color-scheme: light dark; font-family: system-ui, sans-serif; line-height: 1.5; }
body { margin: 0; min-height: 100dvh; display: grid; place-items: center; background: Canvas; color: CanvasText; }
main { max-width: 26rem; padding: 2rem 1.5rem; }
h1 { font-size: 1.25rem; font-weight: 600; margin: 0 0 .5rem; }
p { margin: 0 0 1rem; }
.muted { opacity: .7; font-size: .875rem; }
.button { display: inline-block; padding: .6rem 1rem; border-radius: .5rem; background: #1c1917; color: #fff; text-decoration: none; font-weight: 600; }
@media (prefers-color-scheme: dark) { .button { background: #fafaf9; color: #1c1917; } }
.qr { width: 12rem; margin: 1.5rem 0; }
.qr svg { display: block; width: 100%; height: auto; border-radius: .5rem; }
code { font-size: .875em; }
`

// html returns the page. It's put together by hand, because html/template
// makes the binary 7 MB bigger: it can call any method by its name, so the
// linker has to keep them all.
func (p setupPage) html() string {
	esc := html.EscapeString
	var b strings.Builder
	b.WriteString(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
`)
	if !p.Running() {
		b.WriteString(`<meta http-equiv="refresh" content="3">` + "\n")
	}
	b.WriteString("<title>Set up Bield</title>\n<style>" + setupStyle + "</style>\n</head>\n<body>\n<main>\n")
	switch {
	case p.Error != "":
		b.WriteString("<h1>Bield can't reach Tailscale</h1>\n<p>" + esc(p.Error) + "</p>\n" +
			`<p class="muted">This page tries again every few seconds.</p>`)
	case p.Running():
		b.WriteString("<h1>Bield is on your tailnet</h1>\n<p>Open it from any device on your tailnet.</p>\n" +
			`<p><a class="button" href="` + href(p.AppURL) + `">Open Bield</a></p>` + "\n" +
			`<p class="muted">` + esc(p.AppURL) + "</p>")
	case p.LoginURL != "":
		intro, button, keys := "Log in to Tailscale to add Bield to your tailnet as a new machine.", "Log in to Tailscale", ""
		if p.ControlURL != "" {
			intro = "Log in to your control server, <code>" + esc(p.ControlHost()) + "</code>, to add Bield to your tailnet as a new machine. " +
				"A Headscale server shows the <code>headscale</code> command that approves it."
			button, keys = "Log in", ", which <code>headscale preauthkeys create</code> makes"
		}
		b.WriteString("<h1>Add Bield to your tailnet</h1>\n<p>" + intro + "</p>\n" +
			`<p><a class="button" href="` + href(p.LoginURL) + `" target="_blank" rel="noopener noreferrer">` + button + "</a></p>\n")
		if p.QR != "" {
			b.WriteString(`<div class="qr">` + p.QR + "</div>\n" +
				`<p class="muted">Or scan the code to log in on your phone.</p>` + "\n")
		}
		b.WriteString(`<p class="muted">To skip this step, restart Bield with <code>TS_AUTHKEY</code> set to an auth key` + keys + ".</p>")
	default:
		b.WriteString("<h1>Connecting to Tailscale…</h1>\n" + `<p class="muted">`)
		if p.State != "" {
			b.WriteString("Tailscale is " + esc(p.State) + ". ")
		}
		b.WriteString("This page updates by itself.</p>")
	}
	b.WriteString("\n</main>\n</body>\n</html>\n")
	return b.String()
}

// href returns address as the value of an href attribute, or "#" if it isn't a
// web address, such as javascript:, which would run on Bield's page.
func href(address string) string {
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return "#"
	}
	return html.EscapeString(address)
}
