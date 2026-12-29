package store_test

import (
	"path/filepath"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/manasseh-fikadu/bield/internal/store"
)

func TestStore_DeviceSettings(t *testing.T) {
	t.Parallel()
	s := openStore(t, filepath.Join(t.TempDir(), "bield.db"), nil)
	no := false
	set := func(id string, ds store.DeviceSettings) {
		t.Helper()
		if err := s.SetDeviceSettings(t.Context(), id, ds); err != nil {
			t.Fatalf("SetDeviceSettings(%s) error = %v", id, err)
		}
	}
	get := func() map[string]store.DeviceSettings {
		t.Helper()
		got, err := s.DeviceSettings(t.Context())
		if err != nil {
			t.Fatalf("DeviceSettings() error = %v", err)
		}
		return got
	}

	if got := get(); len(got) != 0 {
		t.Errorf("settings of a new database = %v, want none", got)
	}
	yes := true
	phone := store.DeviceSettings{DisplayName: "Pixel", Kind: "phone", AlertOffline: &no, AlertRelayed: &yes, AlertPings: &no, Notes: "In the drawer", RunnerPorts: []int{9000, 9001}, ExporterPort: 9100}
	set("phone", phone)
	set("laptop", store.DeviceSettings{DisplayName: "Work laptop"})
	set("laptop", store.DeviceSettings{Notes: "Replaced"})
	// A device can have some thresholds of its own and not others.
	nas := store.DeviceSettings{Thresholds: store.ThresholdOverrides{DiskWarn: new(97.0), DiskCritical: new(99.0), OfflineMinutes: new(60)}}
	set("nas", nas)
	want := map[string]store.DeviceSettings{"phone": phone, "laptop": {Notes: "Replaced"}, "nas": nas}
	if got := get(); !reflect.DeepEqual(got, want) {
		t.Errorf("settings = %+v, want %+v", got, want)
	}
	nas.Thresholds = store.ThresholdOverrides{CPUWarn: new(100.0), MemoryWarn: new(99.5)}
	set("nas", nas)
	if got := get()["nas"]; !reflect.DeepEqual(got, nas) {
		t.Errorf("thresholds after changing them = %+v, want %+v", got, nas)
	}

	for id, want := range map[string][]int{"phone": {9000, 9001}, "nas": nil, "unknown": nil} {
		if got, err := s.RunnerPorts(t.Context(), id); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("RunnerPorts(%q) = %v, %v, want %v", id, got, err, want)
		}
	}

	if got, err := s.ExporterPorts(t.Context()); err != nil || !reflect.DeepEqual(got, map[string]int{"phone": 9100}) {
		t.Errorf("ExporterPorts() = %v, %v, want only the phone's", got, err)
	}

	// The defaults need no row.
	set("laptop", store.DeviceSettings{})
	set("nas", store.DeviceSettings{})
	if got := firstColumn(t, s.DB(), "SELECT device_id FROM device_settings"); !reflect.DeepEqual(got, []string{"phone"}) {
		t.Errorf("rows after resetting the laptop and the NAS = %q, want only the phone's", got)
	}
}

func TestThresholdOverrides_Or(t *testing.T) {
	t.Parallel()
	own := store.ThresholdOverrides{DiskWarn: new(97.0), OfflineMinutes: new(60)}
	other := store.ThresholdOverrides{DiskWarn: new(50.0), DiskCritical: new(99.0), CPUWarn: new(100.0), OfflineMinutes: new(5)}
	want := store.ThresholdOverrides{DiskWarn: new(97.0), DiskCritical: new(99.0), CPUWarn: new(100.0), OfflineMinutes: new(60)}
	if got := own.Or(other); !reflect.DeepEqual(got, want) {
		t.Errorf("Or() = %+v, want %+v", got, want)
	}
	if got := (store.ThresholdOverrides{}).Or(store.ThresholdOverrides{}); got != (store.ThresholdOverrides{}) {
		t.Errorf("Or() of nothing = %+v", got)
	}
}

func TestStore_RTTHistory(t *testing.T) {
	t.Parallel()
	s := openStore(t, filepath.Join(t.TempDir(), "bield.db"), nil)
	start := time.UnixMilli(1_800_000_000_000).Truncate(5 * time.Minute)
	reply := func(at time.Duration, rtt time.Duration) store.Ping {
		return store.Ping{DeviceID: "laptop", At: start.Add(at), Replied: true, RTT: rtt}
	}
	pings := []store.Ping{
		reply(-time.Minute, time.Second), // before the history starts
		reply(0, 10*time.Millisecond),
		reply(time.Minute, 20*time.Millisecond),
		{DeviceID: "laptop", At: start.Add(2 * time.Minute)}, // lost
		{DeviceID: "phone", At: start.Add(3 * time.Minute), Replied: true, RTT: time.Second},
		// Nothing from 5 to 10 minutes, then only lost pings.
		{DeviceID: "laptop", At: start.Add(10 * time.Minute)},
		reply(15*time.Minute+time.Second, 1500*time.Microsecond),
	}
	if err := s.AddPings(t.Context(), pings); err != nil {
		t.Fatalf("AddPings() error = %v", err)
	}

	got, err := s.RTTHistory(t.Context(), "laptop", start, 5*time.Minute)
	if err != nil {
		t.Fatalf("RTTHistory() error = %v", err)
	}
	want := []store.RTTBucket{
		{Start: start, Pings: 3, Replies: 2, RTT: 15 * time.Millisecond},
		{Start: start.Add(10 * time.Minute), Pings: 1},
		{Start: start.Add(15 * time.Minute), Pings: 1, Replies: 1, RTT: 1500 * time.Microsecond},
	}
	if len(got) != len(want) {
		t.Fatalf("RTTHistory() = %+v, want %+v", got, want)
	}
	for i := range want {
		if g := got[i]; !g.Start.Equal(want[i].Start) || g.Pings != want[i].Pings || g.Replies != want[i].Replies || g.RTT != want[i].RTT {
			t.Errorf("bucket %d = %+v, want %+v", i, g, want[i])
		}
	}
	if _, err := s.RTTHistory(t.Context(), "laptop", start, time.Microsecond); err == nil {
		t.Error("RTTHistory() with buckets under a millisecond didn't fail")
	}
}

func TestStore_prunesPingsOnceTheyAreSummedUp(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		const week = 7 * 24 * time.Hour
		s := openStore(t, filepath.Join(t.TempDir(), "bield.db"), nil)
		synctest.Wait()
		now := time.Now()
		err := s.AddPings(t.Context(), []store.Ping{
			{DeviceID: "expired", At: now.Add(-week - time.Minute)},
			{DeviceID: "kept", At: now.Add(-week + 2*time.Hour)},
		})
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(store.PruneInterval)
		synctest.Wait()
		// Raw pings go after two days, once they're in buckets, which last a week.
		if got := firstColumn(t, s.DB(), "SELECT d.device_id FROM pings JOIN history_devices d ON d.id = device"); len(got) != 0 {
			t.Errorf("raw pings after an hour = %q, want none", got)
		}
		if got := firstColumn(t, s.DB(), "SELECT DISTINCT d.device_id FROM pings_rollup JOIN history_devices d ON d.id = device"); !reflect.DeepEqual(got, []string{"kept"}) {
			t.Errorf("ping buckets after an hour = %q, want only the one that's under a week old", got)
		}
	})
}

// A device's latest direct reply is kept, whichever order the pings are
// stored in, and relayed replies and missed pings don't count. It's kept
// for 30 days.
func TestStore_DirectPaths(t *testing.T) {
	t.Parallel()
	s := openStore(t, filepath.Join(t.TempDir(), "bield.db"), nil)
	now := time.Now().Truncate(time.Millisecond)
	err := s.AddPings(t.Context(), []store.Ping{
		{DeviceID: "nas", At: now.Add(-time.Hour), Replied: true, Direct: true},
		{DeviceID: "nas", At: now.Add(-2 * time.Hour), Replied: true, Direct: true},
		{DeviceID: "nas", At: now, Replied: true},
		{DeviceID: "laptop", At: now.Add(-time.Minute), Replied: true, Direct: true},
		{DeviceID: "laptop", At: now, Direct: true},
		{DeviceID: "phone", At: now, Replied: true},
		{DeviceID: "old", At: now.Add(-31 * 24 * time.Hour), Replied: true, Direct: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.DirectPaths(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]time.Time{"nas": now.Add(-time.Hour), "laptop": now.Add(-time.Minute), "old": now.Add(-31 * 24 * time.Hour)}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("DirectPaths() = %v, want %v", got, want)
	}

	s.Prune(t.Context(), now)
	if got := firstColumn(t, s.DB(), "SELECT device_id FROM direct_paths ORDER BY device_id"); !reflect.DeepEqual(got, []string{"laptop", "nas"}) {
		t.Errorf("direct paths after pruning = %q, want the laptop's and the NAS's", got)
	}
}
