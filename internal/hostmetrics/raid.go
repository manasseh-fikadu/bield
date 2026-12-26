package hostmetrics

import (
	"cmp"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// MaxArrays is the most RAID arrays and ZFS pools a Sample has.
const MaxArrays = 32

// LevelZFS is the Level of a ZFS pool.
const LevelZFS = "zfs"

// An Array is a software RAID array of Linux's, or a ZFS pool.
type Array struct {
	// Name is the system's, such as md0 or tank.
	Name string
	// Level is the kind of RAID, such as raid1, or LevelZFS. It's empty for an
	// array that isn't running, as the kernel doesn't say.
	Level string
	State ArrayState
	// Drives is how many drives a RAID array should have, and Missing how many
	// of those it does without. A ZFS pool doesn't say.
	Drives, Missing int
	// Failed are the drives that failed and are still in a RAID array, such as
	// sdb1. It can have some though none is missing, if a spare took over.
	Failed []string
	// Action is what a RAID array does to its drives, and Progress how far it
	// is, in percent, unless it waits.
	Action   ArrayAction
	Progress *float64
	// ZFS is the state of a ZFS pool in its own words, such as SUSPENDED.
	ZFS string
}

// ArrayState is how well an Array is.
type ArrayState string

// The states of an Array.
const (
	ArrayOK ArrayState = "ok"
	// ArrayDegraded works, but has lost drives.
	ArrayDegraded ArrayState = "degraded"
	// ArrayFailed has lost more than it can, or stopped working.
	ArrayFailed ArrayState = "failed"
	// ArrayInactive is a RAID array that has drives but didn't start.
	ArrayInactive ArrayState = "inactive"
)

// ArrayAction is what a RAID array does to its drives.
type ArrayAction string

// The actions of an Array.
const (
	// ArrayRebuilding fills a drive that takes the place of another.
	ArrayRebuilding ArrayAction = "rebuilding"
	// ArraySyncing makes the drives match, as after a crash.
	ArraySyncing   ArrayAction = "syncing"
	ArrayChecking  ArrayAction = "checking"
	ArrayReshaping ArrayAction = "reshaping"
	// ArrayWaiting has one of the others to do, such as after another array.
	ArrayWaiting ArrayAction = "waiting"
)

var (
	mdArray  = regexp.MustCompile(`^(md\S*) : (active|inactive|broken)(?: \([a-z-]+\))?(.*)$`)
	mdMember = regexp.MustCompile(`^(\S+)\[[0-9]+\]((?:\([A-Z]\))*)$`)
	mdDrives = regexp.MustCompile(`\[([0-9]+)/([0-9]+)\]`)
	// mdCopies is how a raid10 keeps its data. One with both kinds has as many
	// copies as the two numbers multiplied.
	mdCopies = regexp.MustCompile(`\b([0-9]{1,3}) (?:near|far|offset)-copies`)
	mdAction = regexp.MustCompile(`(resync|recovery|recover|check|reshape|repair)\s*=\s*(?:([0-9.]+)%|[A-Z]+)`)
	// mdContainer is the metadata of what holds the arrays of a motherboard's
	// RAID, which looks like an array that isn't running.
	mdContainer = regexp.MustCompile(`super external:[^/\s]+(\s|$)`)
)

var mdActions = map[string]ArrayAction{
	"recovery": ArrayRebuilding, "resync": ArraySyncing, "repair": ArraySyncing, "check": ArrayChecking, "reshape": ArrayReshaping,
}

// zfsStates are the states of a ZFS pool, as spa_state_to_name in OpenZFS has
// them. It also says TRANSITIONING, while a pool is imported or exported.
var zfsStates = map[string]ArrayState{
	"ONLINE": ArrayOK, "DEGRADED": ArrayDegraded, "FAULTED": ArrayFailed, "UNAVAIL": ArrayFailed,
	"SUSPENDED": ArrayFailed, "OFFLINE": ArrayFailed, "REMOVED": ArrayFailed, "SPLIT": ArrayFailed,
}

// arrays reads the machine's RAID arrays and ZFS pools.
func (r *reader) arrays() []Array {
	mdstat, _ := r.read("proc/mdstat")
	out := MDArrays(strings.Split(mdstat, "\n"))
	// Unlike the zpool command, this file never waits for a pool that hangs.
	pools, _ := fs.Glob(r.sys.FS, "proc/spl/kstat/zfs/*/state")
	for _, name := range pools {
		state, _ := r.line(name)
		if a, ok := ZFSPool(path.Base(path.Dir(name)), state); ok {
			out = append(out, a)
		}
	}
	return SortArrays(out)
}

// SortArrays puts arrays in order, the RAID arrays before the ZFS pools, and
// keeps MaxArrays.
func SortArrays(list []Array) []Array {
	slices.SortStableFunc(list, func(a, b Array) int {
		zfs := func(a Array) int {
			if a.Level == LevelZFS {
				return 1
			}
			return 0
		}
		return cmp.Or(zfs(a)-zfs(b), strings.Compare(a.Name, b.Name))
	})
	return list[:min(len(list), MaxArrays)]
}

// ZFSPool returns the ZFS pool called name, which is in state in ZFS's own
// words, or false if that isn't a state of a pool.
func ZFSPool(name, state string) (Array, bool) {
	s, ok := zfsStates[state]
	return Array{Name: name, Level: LevelZFS, State: s, ZFS: state}, ok && name != ""
}

// MDArrays returns the RAID arrays in the lines of /proc/mdstat.
func MDArrays(lines []string) []Array {
	var out []Array
	for i := 0; i < len(lines); i++ {
		m := mdArray.FindStringSubmatch(lines[i])
		if m == nil {
			continue
		}
		// The lines about an array after its first are indented.
		from := i + 1
		for i+1 < len(lines) && strings.HasPrefix(lines[i+1], " ") {
			i++
		}
		if a, ok := mdArrayOf(m[1], m[2], strings.Fields(m[3]), strings.Join(lines[from:i+1], "\n")); ok {
			out = append(out, a)
		}
	}
	return out
}

func mdArrayOf(name, state string, fields []string, rest string) (Array, bool) {
	a := Array{Name: name, State: ArrayOK}
	if state == "inactive" {
		if mdContainer.MatchString(rest) {
			return a, false
		}
		a.State = ArrayInactive
	}
	for _, f := range fields {
		m := mdMember.FindStringSubmatch(f)
		switch {
		case m == nil:
			a.Level = f
		case strings.Contains(m[2], "(F)"):
			a.Failed = append(a.Failed, m[1])
		case a.State == ArrayInactive || !strings.Contains(m[2], "(S)") && !strings.Contains(m[2], "(J)"):
			a.Drives++
		}
	}
	slices.Sort(a.Failed)
	if m := mdDrives.FindStringSubmatch(rest); m != nil {
		drives, _ := strconv.Atoi(m[1])
		working, _ := strconv.Atoi(m[2])
		a.Drives, a.Missing = drives, max(0, drives-working)
	}
	copies := 1
	for _, m := range mdCopies.FindAllStringSubmatch(rest, 2) {
		n, _ := strconv.Atoi(m[1])
		copies *= max(1, n)
	}
	switch {
	case a.State == ArrayInactive:
	case state == "broken" || a.Missing > canLose(a.Level, a.Drives, copies):
		a.State = ArrayFailed
	case a.Missing > 0:
		a.State = ArrayDegraded
	}
	if m := mdAction.FindStringSubmatch(rest); m != nil {
		a.Action = ArrayWaiting
		if p, err := strconv.ParseFloat(m[2], 64); err == nil {
			a.Action, a.Progress = mdActions[m[1]], &p
		}
	}
	return a, true
}

// canLose returns how many of its drives a RAID array works without. For
// raid10, which has copies of its data, it depends on which, so this is the
// most.
func canLose(level string, drives, copies int) int {
	switch level {
	case "raid4", "raid5":
		return 1
	case "raid6":
		return 2
	case "raid10":
		return drives - (drives+copies-1)/copies
	}
	return drives - 1
}
