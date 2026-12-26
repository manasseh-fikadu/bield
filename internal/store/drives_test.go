package store_test

import (
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/manasseh-fikadu/bield/internal/store"
)

// A drive's history reaches back past the raw samples into the buckets they
// were folded into, drive by drive, as MetricsHistory does.
func TestStore_DriveHistory(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := openStore(t, filepath.Join(t.TempDir(), "bield.db"), nil)
		synctest.Wait()
		now := time.Now()
		first := now.Add(-5 * 24 * time.Hour).Truncate(time.Minute)
		// sda reads the hour of the day, and writes 1. sdb was plugged in for the
		// first 2 days only.
		var rows []store.MetricsRow
		for at := first; at.Before(now); at = at.Add(time.Minute) {
			drives := []store.DriveIO{{Drive: "sda", Read: float64(at.UTC().Hour()), Write: 1}}
			if at.Before(first.Add(2 * 24 * time.Hour)) {
				drives = append(drives, store.DriveIO{Drive: "sdb", Read: 80, Write: 1})
			}
			rows = append(rows,
				store.MetricsRow{DeviceID: "laptop", At: at, Drives: drives},
				store.MetricsRow{DeviceID: "phone", At: at, Drives: []store.DriveIO{{Drive: "sda", Read: 99, Write: 99}}})
		}
		if err := s.AddMetrics(t.Context(), rows); err != nil {
			t.Fatal(err)
		}
		time.Sleep(store.PruneInterval)
		synctest.Wait()
		if got := count(t, s, "SELECT COUNT(DISTINCT drive) FROM drive_metrics WHERE device = (SELECT id FROM history_devices WHERE device_id = 'laptop')"); got != 1 {
			t.Fatalf("raw samples of %d drives are left, want sda's only", got)
		}

		since := now.Add(-4 * 24 * time.Hour).Truncate(2 * time.Hour)
		for _, size := range []time.Duration{5 * time.Minute, time.Hour, 2 * time.Hour} {
			got, err := s.DriveHistory(t.Context(), "laptop", since, size)
			if err != nil {
				t.Fatal(err)
			}
			n := map[string]int{}
			var last store.DriveBucket
			for _, b := range got {
				if b.Drive < last.Drive || b.Drive == last.Drive && !b.Start.After(last.Start) {
					t.Fatalf("size %v: %s at %v comes after %s at %v", size, b.Drive, b.Start, last.Drive, last.Start)
				}
				last = b
				n[b.Drive]++
				want := 80.0
				if b.Drive == "sda" {
					want = float64(b.Start.UTC().Hour())
					if size == 2*time.Hour {
						want += 0.5
					}
				}
				if !near(&b.Read, &want) || b.Write != 1 {
					t.Fatalf("size %v: %s at %v = %+v, want %v read and 1 written", size, b.Drive, b.Start, b.DriveIO, want)
				}
			}
			for drive, span := range map[string]time.Duration{"sda": now.Sub(since), "sdb": first.Add(2 * 24 * time.Hour).Sub(since)} {
				if want := int(span / size); n[drive] < want-1 || n[drive] > want+1 {
					t.Errorf("size %v: %d buckets of %s, want about %d", size, n[drive], drive, want)
				}
			}
		}

		if _, err := s.DriveHistory(t.Context(), "laptop", since, 0); err == nil {
			t.Error("DriveHistory() with no bucket size, want an error")
		}
	})
}

func TestStore_driveRollups(t *testing.T) {
	t.Parallel()
	const day = 24 * time.Hour
	synctest.Test(t, func(t *testing.T) {
		s, err := store.OpenWith(t.Context(), filepath.Join(t.TempDir(), "bield.db"),
			store.Options{Retention: fixedRetention(store.Retention{Activity: day, History: 90 * day, Checks: day, Coding: day})}, store.Migrations())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		synctest.Wait()
		now := time.Now()
		var rows []store.MetricsRollup
		for _, age := range []time.Duration{10 * day, 20 * day, 100 * day} {
			for _, step := range []time.Duration{store.FineStep, store.CoarseStep} {
				rows = append(rows, store.MetricsRollup{
					DeviceID: "laptop", Step: step, At: now.Add(-age).Truncate(step), N: 1,
					Drives: []store.DriveIO{{Drive: "sda", Read: 30, Write: 40}},
				})
			}
		}
		if err := s.AddMetricsRollups(t.Context(), rows); err != nil {
			t.Fatal(err)
		}
		time.Sleep(store.PruneInterval)
		synctest.Wait()

		// The buckets of 5 minutes go after 14 days, and the hours after 90.
		if got, want := firstColumn(t, s.DB(), "SELECT step || ':' || COUNT(*) FROM drive_metrics_rollup GROUP BY step ORDER BY step"),
			[]string{"300:1", "3600:2"}; !slices.Equal(got, want) {
			t.Errorf("drive buckets after an hour = %q, want %q", got, want)
		}
		got, err := s.DriveHistory(t.Context(), "laptop", now.Add(-30*day), 2*time.Hour)
		if err != nil || len(got) != 2 || got[0].Drive != "sda" || got[0].Read != 30 || got[0].Write != 40 {
			t.Errorf("DriveHistory() = %+v, %v, want the 2 hours of sda in 30 days", got, err)
		}
	})
}
