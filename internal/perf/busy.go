package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// busyLimit is how much of the machine's CPU other programs can use, in
// percent, before the run says so.
const busyLimit = 5

// busyTime returns the CPU time every program on the machine has used, and
// whether it can tell. Only Linux says.
func busyTime() (time.Duration, bool) {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, false
	}
	line, _, _ := strings.Cut(string(b), "\n")
	return parseBusy(line)
}

// parseBusy reads the first line of /proc/stat: cpu, then user, nice, system,
// idle, iowait, irq, softirq and steal, in hundredths of a second. What a host
// takes from a virtual machine (steal) slows it down as much as a program does.
func parseBusy(line string) (time.Duration, bool) {
	f := strings.Fields(line)
	if len(f) < 9 || f[0] != "cpu" {
		return 0, false
	}
	var ticks int64
	for _, i := range []int{1, 2, 3, 6, 7, 8} {
		n, err := strconv.ParseInt(f[i], 10, 64)
		if err != nil {
			return 0, false
		}
		ticks += n
	}
	return time.Duration(ticks) * 10 * time.Millisecond, true
}

// noteOthers warns if programs other than the measured ones, which used own,
// were busy during a measurement as long as took, on a machine with that many cores.
func (b *bench) noteOthers(during string, all, own, took time.Duration, cores int) {
	share := (all - own).Seconds() / took.Seconds() / float64(cores) * 100
	if share > busyLimit {
		b.warnings = append(b.warnings, fmt.Sprintf("Other programs used %.0f%% of this machine's CPU during %s, so the times are higher than they should be.", share, during))
	}
}
