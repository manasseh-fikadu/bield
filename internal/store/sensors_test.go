package store_test

import (
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/manasseh-fikadu/bield/internal/store"
)

// A sensor's history reaches back past the raw samples into the buckets they
// were folded into, as MetricsHistory does. A fan and a temperature sensor of
// the same name are apart.
func TestStore_SensorHistory(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := openStore(t, filepath.Join(t.TempDir(), "bield.db"), nil)
		synctest.Wait()
		now := time.Now()
		first := now.Add(-5 * 24 * time.Hour).Truncate(time.Minute)
		var rows []store.MetricsRow
		for at := first; at.Before(now); at = at.Add(time.Minute) {
			rows = append(rows,
				store.MetricsRow{DeviceID: "nas", At: at, Sensors: []store.SensorValue{
					{Kind: store.SensorTemp, Sensor: "gpu", Value: float64(at.UTC().Hour())},
					{Kind: store.SensorFan, Sensor: "gpu", Value: 900},
				}},
				store.MetricsRow{DeviceID: "phone", At: at, Sensors: []store.SensorValue{{Kind: store.SensorTemp, Sensor: "gpu", Value: 99}}})
		}
		if err := s.AddMetrics(t.Context(), rows); err != nil {
			t.Fatal(err)
		}
		time.Sleep(store.PruneInterval)
		synctest.Wait()
		if got, want := count(t, s, "SELECT COUNT(*) FROM sensor_metrics WHERE device = (SELECT id FROM history_devices WHERE device_id = 'nas')"), 2*49*60; got > want {
			t.Fatalf("%d raw samples are left, want those of 2 days, at most %d", got, want)
		}

		since := now.Add(-4 * 24 * time.Hour).Truncate(2 * time.Hour)
		for _, size := range []time.Duration{5 * time.Minute, time.Hour, 2 * time.Hour} {
			got, err := s.SensorHistory(t.Context(), "nas", since, size)
			if err != nil {
				t.Fatal(err)
			}
			n := map[store.SensorKind]int{}
			var last store.SensorBucket
			for _, b := range got {
				if b.Kind < last.Kind || b.Kind == last.Kind && !b.Start.After(last.Start) {
					t.Fatalf("size %v: %s at %v comes after %s at %v", size, b.Kind, b.Start, last.Kind, last.Start)
				}
				last = b
				n[b.Kind]++
				want := 900.0
				if b.Kind == store.SensorTemp {
					want = float64(b.Start.UTC().Hour())
					if size == 2*time.Hour {
						want += 0.5
					}
				}
				if !near(&b.Value, &want) {
					t.Fatalf("size %v: %s at %v = %+v, want %v", size, b.Kind, b.Start, b.SensorValue, want)
				}
			}
			for _, kind := range []store.SensorKind{store.SensorTemp, store.SensorFan} {
				if want := int(now.Sub(since) / size); n[kind] < want-1 || n[kind] > want+1 {
					t.Errorf("size %v: %d buckets of the %s, want about %d", size, n[kind], kind, want)
				}
			}
		}

		if _, err := s.SensorHistory(t.Context(), "nas", since, 0); err == nil {
			t.Error("SensorHistory() with no bucket size, want an error")
		}
	})
}

func TestStore_sensorRollups(t *testing.T) {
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
		cpu := store.SensorValue{Kind: store.SensorTemp, Sensor: "CPU Tctl", Value: 48}
		var rows []store.MetricsRollup
		for _, age := range []time.Duration{10 * day, 20 * day, 100 * day} {
			for _, step := range []time.Duration{store.FineStep, store.CoarseStep} {
				rows = append(rows, store.MetricsRollup{
					DeviceID: "nas", Step: step, At: now.Add(-age).Truncate(step), N: 1, Sensors: []store.SensorValue{cpu},
				})
			}
		}
		if err := s.AddMetricsRollups(t.Context(), rows); err != nil {
			t.Fatal(err)
		}
		time.Sleep(store.PruneInterval)
		synctest.Wait()

		// The buckets of 5 minutes go after 14 days, and the hours after 90.
		if got, want := firstColumn(t, s.DB(), "SELECT step || ':' || COUNT(*) FROM sensor_metrics_rollup GROUP BY step ORDER BY step"),
			[]string{"300:1", "3600:2"}; !slices.Equal(got, want) {
			t.Errorf("sensor buckets after an hour = %q, want %q", got, want)
		}
		got, err := s.SensorHistory(t.Context(), "nas", now.Add(-30*day), 2*time.Hour)
		if err != nil || len(got) != 2 || got[0].SensorValue != cpu {
			t.Errorf("SensorHistory() = %+v, %v, want the 2 hours in 30 days", got, err)
		}
	})
}
