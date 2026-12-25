package hostmetrics_test

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/manasseh-fikadu/bield/internal/hostmetrics"
)

func read(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name)) //nolint:gosec // G304: a file of the test's.
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The made-up machine in testdata has a mount of each kind, and agent.sh is
// tested with it too. Asking for a disk that isn't in df fails, as a network
// share might never answer.
func TestCollector_disks(t *testing.T) {
	t.Parallel()
	sys := newFake()
	sys.change(map[string]string{"proc/self/mountinfo": read(t, "mountinfo")})
	sys.others = map[string][2]uint64{}
	for i, line := range strings.Split(strings.TrimSpace(read(t, "df")), "\n") {
		var (
			dev, pct          string
			total, used, free uint64
		)
		if i == 0 {
			continue
		}
		if _, err := fmt.Sscan(line, &dev, &total, &used, &free, &pct); err != nil {
			t.Fatal(err)
		}
		_, mount, _ := strings.Cut(line, "% ")
		sys.others[mount] = [2]uint64{used, free}
	}

	var got strings.Builder
	for _, d := range collect(t, sys, 1, nil)[0].Sample.Disks {
		fmt.Fprintln(&got, d.Mount, d.Used, d.Total)
	}
	if want := read(t, "disks"); got.String() != want {
		t.Errorf("disks (mount, used, total) =\n%swant\n%s", got.String(), want)
	}
}

func TestCollector_disksInContainer(t *testing.T) {
	t.Parallel()
	sys := newFake()
	// The disk of the host that holds / also holds a volume, and another
	// disk of the host holds another.
	sys.change(map[string]string{"proc/self/mountinfo": "1 0 0:60 / / rw - overlay none rw,lowerdir=/x\n" +
		"2 1 8:2 /volumes/bield /var/lib/bield rw - ext4 /dev/sda2 rw\n" +
		"3 1 8:2 /hosts /etc/hosts rw - ext4 /dev/sda2 rw\n" +
		"4 1 8:17 / /srv rw - ext4 /dev/sdb1 rw\n"})
	sys.others = map[string][2]uint64{"/var/lib/bield": {60 * gib, 40 * gib}, "/srv": {gib, 2 * gib}}
	got := collect(t, sys, 1, nil)[0].Sample.Disks
	want := []hostmetrics.Disk{{Mount: "/srv", Used: gib, Total: 3 * gib}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("disks = %+v, want %+v", got, want)
	}
}
