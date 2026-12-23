package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
)

// measurePages opens pages of a small demo in a browser with an empty cache.
// The numbers come from web/perf/pages.spec.ts.
func measurePages(ctx context.Context, b *bench) error {
	h, err := startHub(ctx, b, 12, 2)
	if err != nil {
		return err
	}
	defer h.stop()

	// A demo speaks HTTP/1.1. On a tailnet, Bield has HTTPS and HTTP/2, which
	// makes many small files cheaper, so this stands in front.
	to, err := url.Parse(h.url)
	if err != nil {
		return err
	}
	front := httptest.NewUnstartedServer(&httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) { r.SetURL(to) },
		// It would log every live stream a browser closes. A page that doesn't
		// load fails in the browser.
		ErrorLog: log.New(io.Discard, "", 0),
	})
	front.EnableHTTP2 = true
	front.StartTLS()
	defer front.Close()
	// Its browsers leave their live streams open.
	defer front.CloseClientConnections()

	var snap struct {
		Devices []struct {
			ID string `json:"id"`
		} `json:"devices"`
	}
	if _, err := h.get(ctx, http.DefaultClient, "/api/snapshot", &snap); err != nil {
		return err
	}
	out := filepath.Join(b.dir, "pages.json")
	cmd := exec.CommandContext(ctx, "bun", "x", "playwright", "test", "-c", "perf.config.ts")
	cmd.Dir = "web"
	cmd.Env = cleanEnv("BIELD_PERF_URL="+front.URL, "BIELD_PERF_DEVICE="+snap.Devices[1].ID, "BIELD_PERF_OUT="+out)
	if o, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("playwright (cd web && bun x playwright install chromium gets its browser): %w\n%s", err, o)
	}
	raw, err := os.ReadFile(out) //nolint:gosec // G304: in this run's directory.
	if err != nil {
		return err
	}
	var results map[string]float64
	if err := json.Unmarshal(raw, &results); err != nil {
		return err
	}
	for k, v := range results {
		b.set(k, v)
	}
	return nil
}
