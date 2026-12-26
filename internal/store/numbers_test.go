package store_test

import (
	"io/fs"
	"path/filepath"
	"slices"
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
	all := store.Migrations()
	names, err := fs.Glob(all, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	before := fstest.MapFS{}
	for _, name := range names[:31] {
		data, err := fs.ReadFile(all, name)
		if err != nil {
			t.Fatal(err)
		}
		before[name] = &fstest.MapFile{Data: data}
	}
	path := filepath.Join(t.TempDir(), "bield.db")
	s, err := store.OpenWith(t.Context(), path, store.Options{NoPrune: true}, before)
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

	s, err = store.OpenWith(t.Context(), path, store.Options{NoPrune: true}, all)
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
		add("laptop", "/media/stick")
		for d := range 12 {
			add("nas", "/data")
			time.Sleep(6 * time.Hour)
			add("nas", "/data")
			time.Sleep(18 * time.Hour)
			synctest.Wait()
			rows := count(t, s, "SELECT COUNT(*) FROM disk_metrics_rollup")
			named := count(t, s, "SELECT COUNT(*) FROM disk_metrics_rollup r JOIN history_devices d ON d.id = r.device JOIN history_names n ON n.id = r.mount")
			if rows != named {
				t.Fatalf("after %d days, %d of %d buckets have no name", d+1, rows-named, rows)
			}
		}
		if got := firstColumn(t, s.DB(), "SELECT name FROM history_names"); !slices.Equal(got, []string{"/data"}) {
			t.Errorf("names = %q, want only the one in use", got)
		}
		if got := firstColumn(t, s.DB(), "SELECT device_id FROM history_devices"); !slices.Equal(got, []string{"nas"}) {
			t.Errorf("devices = %q, want only the one that reports", got)
		}
	})
}

// Summing up runs every few minutes, so it mustn't read the whole of a table
// that has weeks of history.
func TestRollUp_usesIndexes(t *testing.T) {
	t.Parallel()
	s := openStore(t, filepath.Join(t.TempDir(), "bield.db"), nil)
	for name, query := range store.FoldQueries() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rows, err := s.DB().QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+query, 0, 1)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var id, parent, unused int
				var plan string
				if err := rows.Scan(&id, &parent, &unused, &plan); err != nil {
					t.Fatal(err)
				}
				if strings.HasPrefix(plan, "SCAN") && !strings.HasPrefix(plan, "SCAN history_devices") {
					t.Errorf("plan has %q", plan)
				}
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
