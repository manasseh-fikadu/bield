package hostmetrics_test

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/manasseh-fikadu/bield/internal/hostmetrics"
)

// mdstat is /proc/mdstat of a machine with many arrays, which agent.sh is tested
// with too. md0 to md8 are what the kernel printed for arrays on loop devices, with
// other names for the drives.
func TestMDArrays(t *testing.T) {
	t.Parallel()
	const ok, degraded, failed = hostmetrics.ArrayOK, hostmetrics.ArrayDegraded, hostmetrics.ArrayFailed
	want := []hostmetrics.Array{
		{Name: "md0", Level: "raid1", State: ok, Drives: 2},
		{Name: "md1", Level: "raid1", State: degraded, Drives: 2, Missing: 1, Failed: []string{"sdb2"}},
		{Name: "md2", Level: "raid1", State: degraded, Drives: 2, Missing: 1, Action: hostmetrics.ArrayRebuilding, Progress: new(30.0)},
		{Name: "md3", Level: "raid1", State: ok, Drives: 2, Action: hostmetrics.ArrayChecking, Progress: new(1.2)},
		{Name: "md4", Level: "raid5", State: ok, Drives: 3},
		{Name: "md5", Level: "raid5", State: ok, Drives: 3, Failed: []string{"sdd"}},
		{Name: "md6", Level: "raid5", State: degraded, Drives: 3, Missing: 1, Failed: []string{"sdd", "sde"}},
		{Name: "md7", Level: "raid0", State: ok, Drives: 2},
		{Name: "md8", Level: "raid10", State: degraded, Drives: 4, Missing: 1, Failed: []string{"sdj"}},
		{Name: "md9", Level: "raid5", State: failed, Drives: 3, Missing: 2, Failed: []string{"sdn", "sdo"}},
		// Older kernels call it active.
		{Name: "md10", Level: "raid5", State: failed, Drives: 3, Missing: 2, Failed: []string{"sdq", "sdr"}},
		{Name: "md11", Level: "raid0", State: failed, Drives: 2},
		{Name: "md12", State: hostmetrics.ArrayInactive, Drives: 1},
		{Name: "md13", Level: "raid6", State: ok, Drives: 4, Action: hostmetrics.ArrayWaiting},
		// md127 is the container of md126.
		{Name: "md126", Level: "raid1", State: ok, Drives: 2, Action: hostmetrics.ArraySyncing, Progress: new(14.8)},
	}
	got := hostmetrics.MDArrays(strings.Split(read(t, "mdstat"), "\n"))
	if len(got) != len(want) {
		t.Fatalf("got %d arrays, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if !reflect.DeepEqual(got[i], want[i]) {
			t.Errorf("array %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	for _, text := range []string{"", "Personalities : [raid1] \nunused devices: <none>\n", "md0", "md0 : ", "md0 : active", "md0 : active raid1 sda[0]\n      [2/99999999999999999999]"} {
		for _, a := range hostmetrics.MDArrays(strings.Split(text, "\n")) {
			if a.Name != "md0" || a.State == ok && a.Missing != 0 {
				t.Errorf("arrays of %q = %+v", text, a)
			}
		}
	}
}

// How many drives a raid10 can lose depends on how many copies it has.
func TestMDArrays_raid10Copies(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		status string
		want   hostmetrics.ArrayState
	}{
		{"2 near-copies [4/2] [U_U_]", hostmetrics.ArrayDegraded},
		{"2 near-copies [4/1] [U___]", hostmetrics.ArrayFailed},
		{"3 near-copies [3/1] [U__]", hostmetrics.ArrayDegraded},
		{"3 near-copies [3/0] [___]", hostmetrics.ArrayFailed},
		{"2 far-copies [2/1] [U_]", hostmetrics.ArrayDegraded},
		{"2 offset-copies [3/1] [U__]", hostmetrics.ArrayFailed},
		{"2 near-copies 2 far-copies [4/1] [U___]", hostmetrics.ArrayDegraded},
		{"0 near-copies [2/2] [UU]", hostmetrics.ArrayOK},
	} {
		got := hostmetrics.MDArrays([]string{"md0 : active raid10 sda[0]", "      405504 blocks super 1.2 512K chunks " + tt.status})
		if len(got) != 1 || got[0].State != tt.want {
			t.Errorf("array with %q = %+v, want it %s", tt.status, got, tt.want)
		}
	}
}

func TestCollector_arrays(t *testing.T) {
	t.Parallel()
	sys := newFake()
	sys.change(map[string]string{
		"proc/mdstat":                      "Personalities : [raid1] \nmd0 : active raid1 sdb1[1] sda1[0]\n      976630464 blocks super 1.2 [2/2] [UU]\n      \nunused devices: <none>\n",
		"proc/spl/kstat/zfs/arcstats":      "",
		"proc/spl/kstat/zfs/tank/state":    "ONLINE\n",
		"proc/spl/kstat/zfs/my pool/state": "DEGRADED\n",
		"proc/spl/kstat/zfs/old/state":     "SUSPENDED\n",
		"proc/spl/kstat/zfs/new/state":     "TRANSITIONING\n",
	})
	var got []string
	for _, a := range collect(t, sys, 1, nil)[0].Sample.Arrays {
		got = append(got, fmt.Sprintf("%s %s %s %s", a.Name, a.Level, a.State, a.ZFS))
	}
	if want := []string{"md0 raid1 ok ", "my pool zfs degraded DEGRADED", "old zfs failed SUSPENDED", "tank zfs ok ONLINE"}; !slices.Equal(got, want) {
		t.Errorf("arrays = %q, want %q", got, want)
	}
	if a := collect(t, newFake(), 1, nil)[0].Sample.Arrays; len(a) != 0 {
		t.Errorf("arrays of a machine without any = %+v", a)
	}
}
