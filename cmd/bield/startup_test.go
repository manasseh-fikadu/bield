package main

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/config"
	"github.com/manasseh-fikadu/bield/internal/tailnet"
	"github.com/manasseh-fikadu/bield/internal/tailnet/tailnettest"
)

// olderDatabase makes the database of a Bield that's missing the last
// migration, and returns a connection to it, the latest version, and what Bield
// says while it updates it.
func olderDatabase(t *testing.T, dataDir string) (db *sql.DB, latest int, steps []string) {
	t.Helper()
	files, err := filepath.Glob("../../internal/store/migrations/*.sql")
	if err != nil || len(files) < 2 {
		t.Fatalf("migrations = %v, %v", files, err)
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err = sql.Open("sqlite", filepath.Join(dataDir, dbName))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	latest = len(files)
	exec := func(query string) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), query); err != nil {
			t.Fatal(err)
		}
	}
	exec("PRAGMA journal_mode = WAL")
	for _, name := range files[:latest-1] {
		body, err := os.ReadFile(name) //nolint:gosec // G304: a migration of this repo.
		if err != nil {
			t.Fatal(err)
		}
		exec(string(body))
	}
	exec("PRAGMA user_version = " + strconv.Itoa(latest-1))
	steps = []string{"Saving a copy of the database"}
	body, err := os.ReadFile(files[latest-1])
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(body)) {
		if label, ok := strings.CutPrefix(line, "-- step: "); ok {
			steps = append(steps, strings.TrimSpace(label))
		}
	}
	if len(steps) == 1 {
		steps = append(steps, "Updating the database")
	}
	return db, latest, steps
}

// While Bield updates the database, everyone who asks hears how far it is, on
// the same address where the app is right after.
func TestServe_updatesDatabase(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t, config.Embedded)
	cfg.HTTPListen = "127.0.0.1:0"
	db, latest, steps := olderDatabase(t, cfg.DataDir)
	total := fmt.Sprintf(`"total":%d`, len(steps))
	// The update waits for this lock, for up to 5 seconds.
	if _, err := db.ExecContext(t.Context(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	tn := fakeTailnet(tailnet.StateRunning)
	log := startServe(t, cfg, tn)
	log.waitFor(t, "updating the database, and showing how far that is")

	client := tn.Client(laptopIP)
	code, body := getUntil(t, client, tailnettest.URL+"/api/startup", func(_ int, body string) bool {
		return strings.Contains(body, total)
	})
	if code != http.StatusOK || !strings.Contains(body, `"label":"Saving a copy of the database","done":0,`+total) {
		t.Errorf("GET /api/startup = %d %s, want the first of %d parts", code, body, len(steps))
	}
	if code, body := get(t, client, tailnettest.URL+"/api/health"); code != http.StatusServiceUnavailable {
		t.Errorf("GET /api/health = %d %s, want 503", code, body)
	}
	if strings.Contains(log.String(), "bield is running") {
		t.Errorf("Bield says it's running before the database is ready:\n%s", log)
	}

	if _, err := db.ExecContext(t.Context(), "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	log.waitFor(t, "bield is running")
	if code, body := get(t, client, tailnettest.URL+"/api/health"); code != http.StatusOK {
		t.Errorf("after the update, GET /api/health = %d %s, want 200", code, body)
	}
	if code, _ := get(t, client, tailnettest.URL+"/api/startup"); code == http.StatusOK {
		t.Error("after the update, /api/startup still answers")
	}
	var out bytes.Buffer
	if err := schema(t.Context(), []string{"--data-dir", cfg.DataDir}, &out, &out); err != nil {
		t.Fatal(err)
	}
	if want := strconv.Itoa(latest) + " " + strconv.Itoa(latest) + "\n"; out.String() != want {
		t.Errorf("bield schema = %q, want %q", out.String(), want)
	}
}

// An update that can't finish ends Bield, so systemd and install.sh know, and
// so does a stop signal.
func TestServe_updateFails(t *testing.T) {
	t.Parallel()
	for _, stop := range []bool{false, true} {
		t.Run("stopped="+strconv.FormatBool(stop), func(t *testing.T) {
			t.Parallel()
			cfg := testConfig(t, config.Embedded)
			db, latest, _ := olderDatabase(t, cfg.DataDir)
			if _, err := db.ExecContext(t.Context(), "BEGIN IMMEDIATE"); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			log := newLogWriter()
			done := make(chan error, 1)
			go func() { done <- runServe(ctx, cfg, log, openFake(fakeTailnet(tailnet.StateRunning))) }()
			log.waitFor(t, "updating the database, and showing how far that is")
			if stop {
				cancel()
			}
			select {
			case err := <-done:
				if (err == nil) != stop {
					t.Errorf("runServe() = %v, want an error unless it was stopped (%v)", err, stop)
				}
				if err != nil && !strings.Contains(err.Error(), dbName) {
					t.Errorf("runServe() = %v, want the database named", err)
				}
			case <-time.After(20 * time.Second):
				t.Fatalf("runServe() didn't end; log:\n%s", log)
			}
			var version int
			if err := db.QueryRowContext(t.Context(), "PRAGMA user_version").Scan(&version); err != nil || version != latest-1 {
				t.Errorf("the database is at %d, %v, want %d still", version, err, latest-1)
			}
		})
	}
}
