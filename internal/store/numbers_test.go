package store_test

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"testing/synctest"
	"time"

	"github.com/manasseh-fikadu/bield/internal/store"
)

// Migration 32 moves the history of disks, drives, sensors and GPUs to tables
// that have numbers for the devices and names.
func TestOpen_keepsHistoryWithNames(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "bield.db")
	s, err := store.OpenWith(t.Context(), path, store.Options{NoPrune: true}, migrationsUpTo(t, 31))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Hour)
	raw, hour := now.UnixMilli(), now.Add(-time.Hour).UnixMilli()
	for _, q := range []string{
		"INSERT INTO disk_metrics VALUES (?1, 'nas', '/data', 61), (?1, 'nas', '/data', 61), (?1, 'pc', '/data', 5)",
		"INSERT INTO disk_metrics_rollup VALUES ('nas', 3600, ?2, '/data', 120, 60)",
		"INSERT INTO drive_metrics VALUES (?1, 'nas', 'sda', 10, 20)",
		"INSERT INTO drive_metrics_rollup VALUES ('nas', 3600, ?2, 'sda', 120, 30, 40)",
		"INSERT INTO sensor_metrics VALUES (?1, 'nas', 'temp', 'gpu', 45), (?1, 'nas', 'fan', 'gpu', 900)",
		"INSERT INTO sensor_metrics_rollup VALUES ('nas', 3600, ?2, 'temp', 'gpu', 120, 44)",
		"INSERT INTO gpu_metrics VALUES (?1, 'nas', 'Arc A380', 7, NULL, 12.5, 40)",
		"INSERT INTO gpu_metrics_rollup VALUES ('nas', 3600, ?2, 'Arc A380', 9, 120, NULL, 0, 13, 120, 41, 60)",
	} {
		if _, err := s.DB().ExecContext(t.Context(), q, raw, hour); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = store.OpenWith(t.Context(), path, store.Options{NoPrune: true}, store.Migrations())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	since := now.Add(-3 * time.Hour)
	disks, err := s.DiskHistory(t.Context(), "nas", since, time.Hour)
	if err != nil || len(disks) != 2 || disks[0].DiskUse != (store.DiskUse{Mount: "/data", Used: 60}) || disks[1].Used != 61 {
		t.Errorf("DiskHistory() = %+v, %v", disks, err)
	}
	drives, err := s.DriveHistory(t.Context(), "nas", since, time.Hour)
	if err != nil || len(drives) != 2 || drives[0].DriveIO != (store.DriveIO{Drive: "sda", Read: 30, Write: 40}) || drives[1].Read != 10 {
		t.Errorf("DriveHistory() = %+v, %v", drives, err)
	}
	sensors, err := s.SensorHistory(t.Context(), "nas", since, time.Hour)
	if err != nil || len(sensors) != 3 || sensors[0].Value != 900 || sensors[1].Value != 44 || sensors[2].Value != 45 {
		t.Errorf("SensorHistory() = %+v, %v", sensors, err)
	}
	gpus, err := s.GPUHistory(t.Context(), "nas", since, time.Hour)
	if err != nil || len(gpus) != 2 || gpus[0].GPU != "Arc A380" || *gpus[0].Usage != 9 || gpus[0].Mem != nil || *gpus[1].Power != 12.5 {
		t.Errorf("GPUHistory() = %+v, %v", gpus, err)
	}
	if got := firstColumn(t, s.DB(), "SELECT name FROM sqlite_master WHERE name LIKE '%old_%' OR name LIKE '%_metrics_device_ts' AND name NOT IN ('metrics_device_ts', 'container_metrics_device_ts')"); len(got) != 0 {
		t.Errorf("the migration left %q", got)
	}
}

// migrationsUpTo returns the migrations that a version of Bield that knew n of
// them had.
func migrationsUpTo(t *testing.T, n int) fs.FS {
	t.Helper()
	all := store.Migrations()
	names, err := fs.Glob(all, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	out := fstest.MapFS{}
	for _, name := range names[:n] {
		data, err := fs.ReadFile(all, name)
		if err != nil {
			t.Fatal(err)
		}
		out[name] = &fstest.MapFile{Data: data}
	}
	return out
}

// Migration 33 moves the metrics and round-trip times that releases have
// stored, so every row has to come out as it went in, whichever version it
// comes from: 27 is that of 0.13.0, and 32 that of 0.14.0-rc.2.
func TestOpen_keepsMetricsAndPings(t *testing.T) {
	t.Parallel()
	const values = "cpu, mem, disk, load1, net_rx, net_tx, temp, battery"
	tables := []struct{ name, columns string }{
		{"metrics", "ts, " + values},
		{"metrics_rollup", "step, ts, n, " + values},
		{"pings", "ts, rtt_ms"},
		{"pings_rollup", "step, ts, pings, replies, rtt_ms"},
	}
	for _, from := range []int{27, 32} {
		t.Run(fmt.Sprintf("from version %d", from), func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "bield.db")
			s, err := store.OpenWith(t.Context(), path, store.Options{NoPrune: true}, migrationsUpTo(t, from))
			if err != nil {
				t.Fatal(err)
			}
			exec := func(query string, args ...any) {
				t.Helper()
				if _, err := s.DB().ExecContext(t.Context(), query, args...); err != nil {
					t.Fatalf("%s: %v", query, err)
				}
			}
			now := time.Now().UnixMilli()
			for _, id := range []string{"nCNTRL", "ncntrl", "hub", "", "nas 'é'"} {
				// A number with a fraction, a whole one, none, and none of them.
				exec(`WITH RECURSIVE i (i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM i WHERE i < 999)
					INSERT INTO metrics (ts, device_id, `+values+`)
					SELECT ?1 - i * 30000 - length(?2), ?2, i / 7.0, i % 100, iif(i % 3, i, NULL), i * 0.01, i * 1e9 / 3, 0, NULL, iif(i % 50, 1.5, NULL) FROM i`, now, id)
				exec("INSERT INTO metrics (ts, device_id) VALUES (?, ?)", now+1, id)
				exec(`WITH RECURSIVE i (i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM i WHERE i < 999)
					INSERT INTO pings (ts, device_id, rtt_ms) SELECT ?1 - i * 60000, ?2, iif(i % 4, i / 9.0, NULL) FROM i`, now, id)
				for _, step := range []int{300, 3600} {
					exec(`WITH RECURSIVE i (i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM i WHERE i < 499)
						INSERT INTO metrics_rollup (device_id, step, ts, n, `+values+`)
						SELECT ?2, ?3, (?1 / 3600000 - i) * 3600000, i % 11, i / 7.0, i % 100, iif(i % 3, i, NULL), i * 0.01, i * 1e9 / 3, 0, NULL, 0.1 FROM i`, now, id, step)
					exec(`WITH RECURSIVE i (i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM i WHERE i < 499)
						INSERT INTO pings_rollup (device_id, step, ts, pings, replies, rtt_ms)
						SELECT ?2, ?3, (?1 / 3600000 - i) * 3600000, 5, i % 5, iif(i % 5, i / 9.0, NULL) FROM i`, now, id, step)
				}
			}
			// Each device is only in one of the tables.
			exec("INSERT INTO metrics (ts, device_id, cpu) VALUES (?, 'only metrics', 1)", now)
			exec("INSERT INTO metrics_rollup (ts, device_id, step, n, cpu) VALUES (?, 'only buckets', 3600, 120, 1)", now)
			exec("INSERT INTO pings (ts, device_id, rtt_ms) VALUES (?, 'only pings', 1)", now)
			exec("INSERT INTO pings_rollup (ts, device_id, step, pings, replies) VALUES (?, 'only ping buckets', 3600, 60, 0)", now)
			if from == 32 {
				// These have numbers already, for their disks.
				exec("INSERT INTO history_devices (id, device_id, used_at) VALUES (7, 'hub', ?1 + 5), (9, 'nCNTRL', 1), (12, 'only disks', 3)", now)
			}
			want := map[string][]string{}
			for _, tt := range tables {
				want[tt.name] = rows(t, s, "SELECT device_id, "+tt.columns+" FROM "+tt.name+" ORDER BY device_id, "+tt.columns)
			}
			// The same sample twice, as after a quick restart, which comes
			// without the network speeds.
			exec("INSERT INTO metrics (ts, device_id, cpu, mem, disk, load1, temp, battery) SELECT ts, device_id, cpu, mem, disk, load1, temp, battery FROM metrics WHERE device_id = 'hub' LIMIT 3")
			exec("INSERT INTO pings (ts, device_id, rtt_ms) SELECT ts, device_id, rtt_ms FROM pings WHERE device_id = 'hub' LIMIT 3")
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}

			s, err = store.OpenWith(t.Context(), path, store.Options{NoPrune: true}, store.Migrations())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })
			for _, tt := range tables {
				got := rows(t, s, "SELECT d.device_id, "+tt.columns+" FROM "+tt.name+" JOIN history_devices d ON d.id = device ORDER BY d.device_id, "+tt.columns)
				if !slices.Equal(got, want[tt.name]) {
					t.Errorf("%s has %d rows after the migration that aren't the %d from before", tt.name, len(got), len(want[tt.name]))
				}
				if n := count(t, s, "SELECT COUNT(*) FROM "+tt.name); n != len(got) {
					t.Errorf("%d rows of %s have no device", n-len(got), tt.name)
				}
			}
			if from == 32 {
				numbers := firstColumn(t, s.DB(), "SELECT id || ' ' || device_id || ' ' || (used_at - "+strconv.FormatInt(now, 10)+") FROM history_devices WHERE id < 12 ORDER BY id")
				if wantNumbers := []string{"7 hub 5", "9 nCNTRL 1"}; !slices.Equal(numbers, wantNumbers) {
					t.Errorf("numbers = %q, want %q", numbers, wantNumbers)
				}
			}
			if left := firstColumn(t, s.DB(), "SELECT name FROM sqlite_master WHERE name LIKE 'old%' OR name IN ('metrics_ts', 'pings_ts', 'metrics_device_ts', 'pings_device_ts', 'metrics_rollup_step_ts', 'pings_rollup_step_ts')"); len(left) != 0 {
				t.Errorf("the migration left %q", left)
			}
			if got := firstColumn(t, s.DB(), "PRAGMA integrity_check"); !slices.Equal(got, []string{"ok"}) {
				t.Errorf("integrity check = %q", got)
			}
		})
	}
}

// rows returns every row of a query as text, with the type of each value.
func rows(t *testing.T, s *store.Store, query string) []string {
	t.Helper()
	rs, err := s.DB().QueryContext(t.Context(), query)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	defer func() { _ = rs.Close() }()
	columns, err := rs.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for rs.Next() {
		row, into := make([]any, len(columns)), make([]any, len(columns))
		for i := range row {
			into[i] = &row[i]
		}
		if err := rs.Scan(into...); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%#v", row))
	}
	if err := rs.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// The number of a name goes some time after the last of its history, and not
// while a device still reports it.
func TestStore_numbersExpire(t *testing.T) {
	t.Parallel()
	const day = 24 * time.Hour
	synctest.Test(t, func(t *testing.T) {
		s, err := store.OpenWith(t.Context(), filepath.Join(t.TempDir(), "bield.db"),
			store.Options{Retention: fixedRetention(store.Retention{Activity: day, History: 7 * day, Checks: day, Coding: day})}, store.Migrations())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		add := func(device, mount string) {
			t.Helper()
			if err := s.AddMetrics(t.Context(), []store.MetricsRow{{DeviceID: device, At: time.Now(), Disks: []store.DiskUse{{Mount: mount, Used: 50}}}}); err != nil {
				t.Fatal(err)
			}
		}
		// These have no disks, so only metrics or pings hold their numbers.
		bare := func(device string) {
			t.Helper()
			if err := s.AddMetrics(t.Context(), []store.MetricsRow{{DeviceID: device + " metrics", At: time.Now(), CPU: new(5.0)}}); err != nil {
				t.Fatal(err)
			}
			if err := s.AddPings(t.Context(), []store.Ping{{DeviceID: device + " pings", At: time.Now()}}); err != nil {
				t.Fatal(err)
			}
		}
		add("laptop", "/media/stick")
		bare("old")
		for d := range 12 {
			add("nas", "/data")
			bare("bare")
			time.Sleep(6 * time.Hour)
			add("nas", "/data")
			time.Sleep(18 * time.Hour)
			synctest.Wait()
			rows := count(t, s, "SELECT COUNT(*) FROM disk_metrics_rollup")
			named := count(t, s, "SELECT COUNT(*) FROM disk_metrics_rollup r JOIN history_devices d ON d.id = r.device JOIN history_names n ON n.id = r.mount")
			if rows != named {
				t.Fatalf("after %d days, %d of %d buckets have no name", d+1, rows-named, rows)
			}
			for _, table := range []string{"metrics", "metrics_rollup", "pings", "pings_rollup"} {
				if lost := count(t, s, "SELECT COUNT(*) FROM "+table+" WHERE device NOT IN (SELECT id FROM history_devices)"); lost != 0 {
					t.Fatalf("after %d days, %d rows of %s have no device", d+1, lost, table)
				}
			}
		}
		if got := firstColumn(t, s.DB(), "SELECT name FROM history_names"); !slices.Equal(got, []string{"/data"}) {
			t.Errorf("names = %q, want only the one in use", got)
		}
		if got := firstColumn(t, s.DB(), "SELECT device_id FROM history_devices ORDER BY device_id"); !slices.Equal(got, []string{"bare metrics", "bare pings", "nas"}) {
			t.Errorf("devices = %q, want only the ones that report", got)
		}
	})
}

// If expired history can't be deleted, its device and names stay until it can.
func TestPrune_keepsNumbersOfHistoryThatStays(t *testing.T) {
	t.Parallel()
	type test struct{ name, insert, fail, repair string }
	var tests []test
	for _, sr := range []struct{ name, raw, rollup, sample, bucket string }{
		{"disks", "disk_metrics", "disk_metrics_rollup", "(device, ts, mount, used) VALUES (1, ?, 1, 60)", "(device, step, ts, mount, n, used) VALUES (1, %d, ?, 1, 10, 60)"},
		{"metrics", "metrics", "metrics_rollup", "(device, ts, cpu) VALUES (1, ?, 60)", "(device, step, ts, n, cpu) VALUES (1, %d, ?, 10, 60)"},
		{"pings", "pings", "pings_rollup", "(device, ts) VALUES (1, ?)", "(device, step, ts, pings, replies) VALUES (1, %d, ?, 10, 0)"},
	} {
		refuse := "CREATE TRIGGER refuse BEFORE DELETE ON " + sr.rollup + " BEGIN SELECT RAISE(ABORT, 'refused'); END"
		tests = append(tests,
			test{sr.name + ": the database refused", "INSERT INTO " + sr.rollup + " " + fmt.Sprintf(sr.bucket, 3600), refuse, "DROP TRIGGER refuse"},
			test{sr.name + ": the database refused the fine buckets", "INSERT INTO " + sr.rollup + " " + fmt.Sprintf(sr.bucket, 300), refuse, "DROP TRIGGER refuse"},
			test{sr.name + ": it was never summed up", "INSERT INTO " + sr.raw + " " + sr.sample, "DELETE FROM kv", "INSERT INTO kv (key, value) VALUES ('rollup:" + sr.name + ":300', '9999999999999')"},
		)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := openQuiet(t)
			now := time.Now()
			exec := func(query string, args ...any) {
				t.Helper()
				if _, err := s.DB().ExecContext(t.Context(), query, args...); err != nil {
					t.Fatalf("%s: %v", query, err)
				}
			}
			left := func() []int {
				var out []int
				for _, table := range []string{"disk_metrics", "disk_metrics_rollup", "metrics", "metrics_rollup", "pings", "pings_rollup", "history_devices", "history_names"} {
					out = append(out, count(t, s, "SELECT COUNT(*) FROM "+table))
				}
				return out
			}
			// The row is from the last day before used_at would have been written again.
			used := now.Add(-store.DefaultRetention().History - 49*time.Hour)
			exec("INSERT INTO history_devices (id, device_id, used_at) VALUES (1, 'gone', ?)", used.UnixMilli())
			exec("INSERT INTO history_names (id, kind, name, used_at) VALUES (1, 'disk', '/data', ?)", used.UnixMilli())
			exec(tt.insert, used.Add(23*time.Hour).UnixMilli())
			before := left()
			exec(tt.fail)
			s.Prune(t.Context(), now)
			if got := left(); !slices.Equal(got, before) {
				t.Errorf("rows after a cleanup that failed = %v, want %v", got, before)
			}
			exec(tt.repair)
			s.Prune(t.Context(), now)
			if got := left(); !slices.Equal(got, make([]int, len(before))) {
				t.Errorf("rows after the next cleanup = %v, want none", got)
			}
		})
	}
}

// Summing up runs every few minutes, so it mustn't read the whole of a table
// that has weeks of history.
func TestRollUp_usesIndexes(t *testing.T) {
	t.Parallel()
	s := openStore(t, filepath.Join(t.TempDir(), "bield.db"), nil)
	for name, query := range store.FoldQueries() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, plan := range plans(t, s, query, 0, 1) {
				if strings.HasPrefix(plan, "SCAN") && !strings.HasPrefix(plan, "SCAN history_devices") {
					t.Errorf("plan has %q", plan)
				}
			}
		})
	}
}
