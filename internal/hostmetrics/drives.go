package hostmetrics

import (
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// MaxDrives is the most drives a Sample has.
const MaxDrives = 32

// sectorSize is what /proc/diskstats counts in, whatever the drive's own
// sectors are.
const sectorSize = 512

// A Drive is what a machine read from and wrote to one of its physical drives,
// in bytes per second. It counts everything, whether or not the drive holds a
// mounted disk: swap and the parts of a RAID or a ZFS pool too.
type Drive struct {
	// Name is the system's, such as sda or nvme0n1, disk0 on a Mac and C: on
	// Windows.
	Name        string
	Read, Write float64
}

type driveTotals struct {
	at          time.Time
	read, write uint64
}

// notDrives are what has a device in /sys but isn't a drive that holds the
// machine's files: optical and floppy drives, and the boot areas of an eMMC.
var notDrives = regexp.MustCompile(`^(sr|fd)[0-9]|^mmcblk[0-9]+(boot|rpmb|gp)`)

// drives returns the bytes per second read from and written to each drive
// since the previous sample, by name.
func (r *reader) drives(now time.Time) []Drive {
	prev := r.prevDrives
	r.prevDrives = r.driveTotals(now)
	var out []Drive
	for name, cur := range r.prevDrives {
		p, ok := prev[name]
		// A counter that went back means it's another drive now.
		if !ok || !now.After(p.at) || cur.read < p.read || cur.write < p.write {
			continue
		}
		secs := now.Sub(p.at).Seconds()
		out = append(out, Drive{Name: name, Read: float64(cur.read-p.read) / secs, Write: float64(cur.write-p.write) / secs})
	}
	slices.SortFunc(out, func(a, b Drive) int { return strings.Compare(a.Name, b.Name) })
	return out[:min(len(out), MaxDrives)]
}

// driveTotals reads how much was read from and written to each drive since the
// machine booted, from /proc/diskstats. agent.sh picks the drives the same
// way, in linux_drives. Partitions, and what the kernel makes of other drives
// or of memory, such as LVM, RAID, loop and zram devices, have no device in
// /sys. A drive that was never read has nothing in it, such as an empty card
// reader.
func (r *reader) driveTotals(now time.Time) map[string]driveTotals {
	text, err := r.read("proc/diskstats")
	if err != nil {
		return nil
	}
	out := map[string]driveTotals{}
	for line := range strings.Lines(text) {
		// major minor name reads merged sectors ms writes merged sectors.
		f := strings.Fields(line)
		if len(f) < 10 || notDrives.MatchString(f[2]) {
			continue
		}
		read, err1 := strconv.ParseUint(f[5], 10, 64)
		write, err2 := strconv.ParseUint(f[9], 10, 64)
		if err1 != nil || err2 != nil || read+write == 0 {
			continue
		}
		// The kernel writes a / in a name as !.
		if _, err := fs.Stat(r.sys.FS, "sys/block/"+strings.ReplaceAll(f[2], "/", "!")+"/device"); err != nil {
			continue
		}
		out[f[2]] = driveTotals{at: now, read: read * sectorSize, write: write * sectorSize}
	}
	return out
}
