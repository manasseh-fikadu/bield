package hostmetrics_test

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/manasseh-fikadu/bield/internal/hostmetrics"
)

// The drives in testdata/diskstats that have a device in /sys. agent.sh is
// tested with the same files.
var withDevice = []string{"nvme0n1", "sda", "sdb", "sr0", "mmcblk0", "mmcblk0boot0", "cciss!c0d0", "sdc"}

func TestCollector_drives(t *testing.T) {
	t.Parallel()
	stats := read(t, "diskstats")
	// twice is stats after every drive has done as much again.
	var twice strings.Builder
	for line := range strings.Lines(stats) {
		f := strings.Fields(line)
		for _, i := range []int{5, 9} {
			if i < len(f) {
				n, err := strconv.Atoi(f[i])
				if err != nil {
					t.Fatal(err)
				}
				f[i] = strconv.Itoa(2 * n)
			}
		}
		twice.WriteString(strings.Join(f, " ") + "\n")
	}
	sys := newFake()
	sys.change(map[string]string{"proc/diskstats": stats})
	for _, name := range withDevice {
		sys.change(map[string]string{"sys/block/" + name + "/device/type": "0\n"})
	}

	readings := collect(t, sys, 4, func(i int) {
		sys.change(map[string]string{"proc/diskstats": []string{
			twice.String(),
			// sda was swapped for a drive that has read less, and the others did nothing.
			strings.Replace(twice.String(), " sda 10 0 200 ", " sda 10 0 3 ", 1),
			"",
			"",
		}[i]})
	})
	if got := readings[0].Sample.Drives; len(got) != 0 {
		t.Errorf("the first sample's drives = %+v, want none", got)
	}
	var got strings.Builder
	for _, d := range readings[1].Sample.Drives {
		sectors := func(rate float64) float64 { return math.Round(rate * hostmetrics.Interval.Seconds() / 512) }
		fmt.Fprintln(&got, d.Name, sectors(d.Read), sectors(d.Write))
	}
	if want := read(t, "drives"); got.String() != want {
		t.Errorf("drives (name, sectors read and written) =\n%swant\n%s", got.String(), want)
	}
	drives := readings[2].Sample.Drives
	if slices.ContainsFunc(drives, func(d hostmetrics.Drive) bool { return d.Name == "sda" }) {
		t.Errorf("drives = %+v, want no rates for the new sda", drives)
	}
	if !slices.Contains(drives, hostmetrics.Drive{Name: "nvme0n1"}) {
		t.Errorf("drives = %+v, want nvme0n1 doing nothing", drives)
	}
	if r := readings[3]; r.Err != nil || len(r.Sample.Drives) != 0 {
		t.Errorf("without /proc/diskstats, drives = %+v, %v, want none and no error", r.Sample.Drives, r.Err)
	}
}
