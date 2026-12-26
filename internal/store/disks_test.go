package store_test

import (
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/manasseh-fikadu/bield/internal/store"
)

// A disk's history reaches back past the raw samples into the buckets they
// were folded into, disk by disk, as MetricsHistory does.
func TestStore_DiskHistory(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := openStore(t, filepath.Join(t.TempDir(), "bield.db"), nil)
		synctest.Wait()
		now := time.Now()
		first := now.Add(-5 * 24 * time.Hour).Truncate(time.Minute)
		// /data's percentage is the hour of the day. D: was plugged in for the
		// first 2 days only.
		var rows []store.MetricsRow
		for at := first; at.Before(now); at = at.Add(time.Minute) {
			disks := []store.DiskUse{{Mount: "/data", Used: float64(at.UTC().Hour())}}
			if at.Before(first.Add(2 * 24 * time.Hour)) {
				disks = append(disks, store.DiskUse{Mount: "D:", Used: 80})
			}
			rows = append(rows,
				store.MetricsRow{DeviceID: "laptop", At: at, Disk: new(50.0), Disks: disks},
				store.MetricsRow{DeviceID: "phone", At: at, Disks: []store.DiskUse{{Mount: "/data", Used: 99}}})
		}
		if err := s.AddMetrics(t.Context(), rows); err != nil {
			t.Fatal(err)
		}
		time.Sleep(store.PruneInterval)
		synctest.Wait()
		if got := count(t, s, "SELECT COUNT(DISTINCT mount) FROM disk_metrics WHERE device = (SELECT id FROM history_devices WHERE device_id = 'laptop')"); got != 1 {
			t.Fatalf("raw samples of %d disks are left, want /data's only", got)
		}

		since := now.Add(-4 * 24 * time.Hour).Truncate(2 * time.Hour)
		for _, size := range []time.Duration{5 * time.Minute, time.Hour, 2 * time.Hour} {
			got, err := s.DiskHistory(t.Context(), "laptop", since, size)
			if err != nil {
				t.Fatal(err)
			}
			n := map[string]int{}
			var last store.DiskBucket
			for _, b := range got {
				if b.Mount < last.Mount || b.Mount == last.Mount && !b.Start.After(last.Start) {
					t.Fatalf("size %v: %s at %v comes after %s at %v", size, b.Mount, b.Start, last.Mount, last.Start)
				}
				last = b
				n[b.Mount]++
				want := 80.0
				if b.Mount == "/data" {
					want = float64(b.Start.UTC().Hour())
					if size == 2*time.Hour {
						want += 0.5
					}
				}
				if !near(&b.Used, &want) {
					t.Fatalf("size %v: %s at %v = %v, want %v", size, b.Mount, b.Start, b.Used, want)
				}
			}
			for mount, span := range map[string]time.Duration{"/data": now.Sub(since), "D:": first.Add(2 * 24 * time.Hour).Sub(since)} {
				if want := int(span / size); n[mount] < want-1 || n[mount] > want+1 {
					t.Errorf("size %v: %d buckets of %s, want about %d", size, n[mount], mount, want)
				}
			}
		}

		if _, err := s.DiskHistory(t.Context(), "laptop", since, 0); err == nil {
			t.Error("DiskHistory() with no bucket size, want an error")
		}
	})
}

func TestStore_diskRollups(t *testing.T) {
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
					Disks: []store.DiskUse{{Mount: "/data", Used: 30}},
				})
			}
		}
		if err := s.AddMetricsRollups(t.Context(), rows); err != nil {
			t.Fatal(err)
		}
		time.Sleep(store.PruneInterval)
		synctest.Wait()

		// The buckets of 5 minutes go after 14 days, and the hours after 90.
		if got, want := firstColumn(t, s.DB(), "SELECT step || ':' || COUNT(*) FROM disk_metrics_rollup GROUP BY step ORDER BY step"),
			[]string{"300:1", "3600:2"}; !slices.Equal(got, want) {
			t.Errorf("disk buckets after an hour = %q, want %q", got, want)
		}
		got, err := s.DiskHistory(t.Context(), "laptop", now.Add(-30*day), 2*time.Hour)
		if err != nil || len(got) != 2 || got[0].Mount != "/data" || got[0].Used != 30 {
			t.Errorf("DiskHistory() = %+v, %v, want the 2 hours of /data in 30 days", got, err)
		}
	})
}
