package store_test

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/manasseh-fikadu/bield/internal/store"
)

func TestStore_retention(t *testing.T) {
	t.Parallel()
	const day = 24 * time.Hour
	defaults := store.DefaultRetention()
	for _, tt := range []struct {
		name string
		opts store.Options
		// want lists the container metrics that are left after an hour, by name,
		// which says how many days ago they were written.
		want []string
	}{
		{"the defaults", store.Options{}, []string{"6d"}},
		{"a day", store.Options{Retention: fixedRetention(store.Retention{Activity: day, History: day, Checks: day, Coding: day})}, nil},
		// What isn't summed up in buckets goes back a week at most.
		{"a month", store.Options{Retention: fixedRetention(store.Retention{Activity: day, History: 30 * day, Checks: day, Coding: day})}, []string{"6d"}},
		{"a setting it can't read", store.Options{Retention: func(context.Context, *store.Store) (store.Retention, error) {
			return store.Retention{}, errors.New("no")
		}}, []string{"10d", "6d"}},
		{"nothing above zero", store.Options{Retention: fixedRetention(store.Retention{Activity: defaults.Activity})}, []string{"10d", "6d"}},
		{"no pruning", store.Options{NoPrune: true}, []string{"10d", "6d"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				s, err := store.OpenWith(t.Context(), filepath.Join(t.TempDir(), "bield.db"), tt.opts, store.Migrations())
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = s.Close() })
				synctest.Wait()
				now := time.Now()
				// Written a little under 10 and 6 days ago.
				err = s.AddContainerMetrics(t.Context(), []store.ContainerMetricsRow{
					{DeviceID: "hub", Name: "10d", At: now.Add(-10*day + time.Hour)},
					{DeviceID: "hub", Name: "6d", At: now.Add(-6*day + time.Hour)},
				})
				if err != nil {
					t.Fatal(err)
				}
				time.Sleep(store.PruneInterval)
				synctest.Wait()
				got := firstColumn(t, s.DB(), "SELECT name FROM container_metrics ORDER BY name")
				if !slices.Equal(got, tt.want) {
					t.Errorf("container metrics left = %q, want %q", got, tt.want)
				}
			})
		})
	}
}

// Deleting expired history keeps other writes waiting, so it mustn't read the
// whole of a table that grows by the minute.
func TestRetention_usesIndexes(t *testing.T) {
	t.Parallel()
	s := openStore(t, filepath.Join(t.TempDir(), "bield.db"), nil)
	grows := []string{
		"check_results", "container_metrics", "disk_metrics", "disk_metrics_rollup", "drive_metrics", "drive_metrics_rollup", "events", "gpu_metrics", "gpu_metrics_rollup", "health", "metrics", "metrics_rollup", "pings", "pings_rollup", "sensor_metrics", "sensor_metrics_rollup", "usage_samples",
	}
	for name, query := range store.RetentionQueries() {
		table, _, _ := strings.Cut(name, " ")
		if !slices.Contains(grows, table) {
			continue
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var id, parent, unused int
			var plan string
			if err := s.DB().QueryRowContext(t.Context(), "EXPLAIN QUERY PLAN "+query, 0).Scan(&id, &parent, &unused, &plan); err != nil {
				t.Fatal(err)
			}
			want := "SEARCH " + table
			if strings.Contains(query, "detail IS NOT NULL") {
				// The index on every sample would find the ones that lost
				// their detail long ago too, each time.
				want += " USING INDEX usage_samples_detail_ts"
			}
			if !strings.HasPrefix(plan, want) {
				t.Errorf("%s\nplan = %q, want %q", query, plan, want)
			}
		})
	}
}

func fixedRetention(r store.Retention) func(context.Context, *store.Store) (store.Retention, error) {
	return func(context.Context, *store.Store) (store.Retention, error) { return r, nil }
}
