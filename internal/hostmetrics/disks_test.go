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

// In a container, the disk of the host that holds / also holds a volume, and
// other disks of the host hold others.
func TestCollector_disksInContainer(t *testing.T) {
	t.Parallel()
	const (
		root   = "1 0 0:60 / / rw - overlay none rw,lowerdir=/x\n"
		volume = "2 1 8:2 /volumes/bield /var/lib/bield rw - ext4 /dev/sda2 rw\n"
		hosts  = "3 1 8:2 /hosts /etc/hosts rw - ext4 /dev/sda2 rw\n"
		srv    = "4 1 8:17 / /srv rw - ext4 /dev/sdb1 rw\n"
	)
	for _, tt := range []struct {
		name, mounts string
		srv          [2]uint64
		want         []hostmetrics.Disk
	}{
		{"another size", root + volume + hosts + srv, [2]uint64{gib, 2 * gib}, []hostmetrics.Disk{{Mount: "/srv", Used: gib, Total: 3 * gib}}},
		{"the same size", root + volume + hosts + srv, [2]uint64{10 * gib, 90 * gib}, []hostmetrics.Disk{{Mount: "/srv", Used: 10 * gib, Total: 100 * gib}}},
		{"the same size and use", root + volume + hosts + srv, [2]uint64{60 * gib, 40 * gib}, []hostmetrics.Disk{{Mount: "/srv", Used: 60 * gib, Total: 100 * gib}}},
		{"no files of the host, the same size", root + volume + srv, [2]uint64{10 * gib, 90 * gib}, []hostmetrics.Disk{{Mount: "/srv", Used: 10 * gib, Total: 100 * gib}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			sys := newFake()
			sys.change(map[string]string{"proc/self/mountinfo": tt.mounts})
			sys.others = map[string][2]uint64{
				// Written to since / was read.
				"/var/lib/bield": {60*gib + 4096, 40*gib - 4096},
				"/etc/hosts":     {60 * gib, 40 * gib},
				"/srv":           tt.srv,
			}
			if got := collect(t, sys, 1, nil)[0].Sample.Disks; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("disks = %+v, want %+v", got, tt.want)
			}
		})
	}
}
