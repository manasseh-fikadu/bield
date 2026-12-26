package store_test

import (
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/manasseh-fikadu/bield/internal/store"
)

// A GPU's history reaches back past the raw samples into the buckets they were
// folded into, as MetricsHistory does. What a GPU doesn't say stays unknown,
// and doesn't count in the averages.
func TestStore_GPUHistory(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := openStore(t, filepath.Join(t.TempDir(), "bield.db"), nil)
		synctest.Wait()
		now := time.Now()
		var rows []store.MetricsRow
		for at := now.Add(-5 * 24 * time.Hour).Truncate(time.Minute); at.Before(now); at = at.Add(time.Minute) {
			amd := store.GPUValue{GPU: "AMD", Usage: new(float64(at.UTC().Hour())), Mem: new(25.0), Temp: new(60.0)}
			if at.Minute()%2 == 0 {
				amd.Mem = nil // asleep
			}
			rows = append(rows,
				store.MetricsRow{DeviceID: "desktop", At: at, GPUs: []store.GPUValue{amd, {GPU: "Intel", Usage: new(4.0)}}},
				store.MetricsRow{DeviceID: "phone", At: at, GPUs: []store.GPUValue{{GPU: "AMD", Usage: new(99.0)}}})
		}
		if err := s.AddMetrics(t.Context(), rows); err != nil {
			t.Fatal(err)
		}
		time.Sleep(store.PruneInterval)
		synctest.Wait()
		if got, want := count(t, s, "SELECT COUNT(*) FROM gpu_metrics WHERE device = (SELECT id FROM history_devices WHERE device_id = 'desktop')"), 2*49*60; got > want {
			t.Fatalf("%d raw samples are left, want those of 2 days, at most %d", got, want)
		}

		since := now.Add(-4 * 24 * time.Hour).Truncate(2 * time.Hour)
		for _, size := range []time.Duration{5 * time.Minute, time.Hour, 2 * time.Hour} {
			got, err := s.GPUHistory(t.Context(), "desktop", since, size)
			if err != nil {
				t.Fatal(err)
			}
			n := map[string]int{}
			var last store.GPUBucket
			for _, b := range got {
				if b.GPU < last.GPU || b.GPU == last.GPU && !b.Start.After(last.Start) {
					t.Fatalf("size %v: %s at %v comes after %s at %v", size, b.GPU, b.Start, last.GPU, last.Start)
				}
				last = b
				n[b.GPU]++
				usage := 4.0
				if b.GPU == "AMD" {
					usage = float64(b.Start.UTC().Hour())
					if size == 2*time.Hour {
						usage += 0.5
					}
					if !near(b.Mem, new(25.0)) || !near(b.Temp, new(60.0)) {
						t.Fatalf("size %v: AMD at %v = %v%% of memory, %v°C, want 25 and 60", size, b.Start, b.Mem, b.Temp)
					}
				} else if b.Mem != nil || b.Temp != nil {
					t.Fatalf("size %v: Intel at %v = %+v, want its usage alone", size, b.Start, b.GPUValue)
				}
				if !near(b.Usage, &usage) || b.Power != nil {
					t.Fatalf("size %v: %s at %v = %+v, want a usage of %v", size, b.GPU, b.Start, b.GPUValue, usage)
				}
			}
			for _, gpu := range []string{"AMD", "Intel"} {
				if want := int(now.Sub(since) / size); n[gpu] < want-1 || n[gpu] > want+1 {
					t.Errorf("size %v: %d buckets of %s, want about %d", size, n[gpu], gpu, want)
				}
			}
		}

		if _, err := s.GPUHistory(t.Context(), "desktop", since, 0); err == nil {
			t.Error("GPUHistory() with no bucket size, want an error")
		}
	})
}

// Each value is averaged over the samples that had it, however long the buckets.
func TestStore_gpuGaps(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := openStore(t, filepath.Join(t.TempDir(), "bield.db"), nil)
		synctest.Wait()
		start := time.Now().Truncate(2 * time.Hour)
		time.Sleep(time.Until(start.Add(2 * time.Hour)))
		var rows []store.MetricsRow
		for i := range 10 {
			g := store.GPUValue{GPU: "AMD", Usage: new(10.0 * float64(i))}
			switch {
			case i == 0:
				g.Mem = new(100.0)
			case i >= 5:
				g.Mem = new(0.0)
			}
			rows = append(rows, store.MetricsRow{DeviceID: "desktop", At: start.Add(time.Duration(i) * time.Minute), GPUs: []store.GPUValue{g}})
		}
		if err := s.AddMetrics(t.Context(), rows); err != nil {
			t.Fatal(err)
		}
		if err := s.RollUp(t.Context(), time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		// Only the buckets are left to read.
		if _, err := s.DB().ExecContext(t.Context(), "DELETE FROM gpu_metrics"); err != nil {
			t.Fatal(err)
		}
		for _, size := range []time.Duration{10 * time.Minute, time.Hour} {
			got, err := s.GPUHistory(t.Context(), "desktop", start, size)
			if err != nil || len(got) != 1 || !near(got[0].Mem, new(100.0/6)) || !near(got[0].Usage, new(45.0)) || got[0].Temp != nil {
				t.Errorf("size %v: GPUHistory() = %+v, %v, want one bucket with 16.7%% of memory and a usage of 45", size, got, err)
			}
		}
	})
}

func TestStore_gpuRollups(t *testing.T) {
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
					DeviceID: "desktop", Step: step, At: now.Add(-age).Truncate(step), N: 1, GPUs: []store.GPUValue{{GPU: "AMD", Power: new(120.5)}},
				})
			}
		}
		if err := s.AddMetricsRollups(t.Context(), rows); err != nil {
			t.Fatal(err)
		}
		time.Sleep(store.PruneInterval)
		synctest.Wait()

		// The buckets of 5 minutes go after 14 days, and the hours after 90.
		if got, want := firstColumn(t, s.DB(), "SELECT step || ':' || COUNT(*) FROM gpu_metrics_rollup GROUP BY step ORDER BY step"),
			[]string{"300:1", "3600:2"}; !slices.Equal(got, want) {
			t.Errorf("GPU buckets after an hour = %q, want %q", got, want)
		}
		got, err := s.GPUHistory(t.Context(), "desktop", now.Add(-30*day), 2*time.Hour)
		if err != nil || len(got) != 2 || got[0].GPU != "AMD" || !near(got[0].Power, new(120.5)) || got[0].Usage != nil {
			t.Errorf("GPUHistory() = %+v, %v, want the 2 hours in 30 days", got, err)
		}
	})
}
