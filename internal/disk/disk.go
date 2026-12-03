// Package disk finds out what's using a machine's disks: its file systems,
// with df, and the folders in one by size, with du. Bield runs with no
// capabilities, so it does both over SSH, even on the machine it runs on.
package disk

import (
	"cmp"
	"context"
	"errors"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/manasseh-fikadu/bield/internal/ssh"
)

// Remote runs scripts on devices. *ssh.Manager is one.
type Remote interface {
	Exec(ctx context.Context, deviceID, script string, args ...string) (ssh.Result, error)
}

// Why a scan fails.
var (
	ErrNotFolder = errors.New("there's no folder there, or the SSH user can't open it")
	ErrNoDF      = errors.New("the machine's df printed nothing Bield can read")
)

// A FileSystem is a mounted file system, in bytes.
type FileSystem struct {
	Mount  string
	Device string
	// Type is "" where the machine doesn't say, as on macOS without mount.
	Type             string
	Size, Used, Free uint64
	// Inodes and InodesUsed are 0 where the file system has no fixed
	// number of them, as btrfs and APFS haven't.
	Inodes, InodesUsed uint64
}

// fsScript prints df's sizes in KiB, its inodes, and the mounts with their
// types, each after a line of its own that names it.
const fsScript = `echo '@df'
df -kP 2>/dev/null
echo '@inodes'
df -iP 2>/dev/null || df -i 2>/dev/null
echo '@mounts'
cat /proc/self/mounts 2>/dev/null || mount 2>/dev/null
exit 0
`

// pseudo are the types of file system that hold no files of a disk.
var pseudo = []string{
	"autofs", "binfmt_misc", "bpf", "cgroup", "cgroup2", "configfs", "debugfs", "devfs", "devpts", "devtmpfs",
	"efivarfs", "fusectl", "fuse.lxcfs", "fuse.portal", "fuse.gvfsd-fuse", "hugetlbfs", "mqueue", "nsfs", "nullfs",
	"overlay", "proc", "pstore", "ramfs", "rpc_pipefs", "securityfs", "squashfs", "sysfs", "tmpfs", "tracefs",
}

// FileSystems lists the file systems on a device that hold files of a disk:
// not tmpfs, overlay, squashfs and the like, and each disk once, at the
// shortest of the places it's mounted.
func FileSystems(ctx context.Context, r Remote, deviceID string) ([]FileSystem, error) {
	res, err := r.Exec(ctx, deviceID, fsScript)
	if err != nil {
		return nil, err
	}
	return parseFileSystems(string(res.Stdout))
}

func parseFileSystems(out string) ([]FileSystem, error) {
	sections := map[string][]string{}
	var at string
	for line := range strings.Lines(out) {
		line = strings.TrimRight(line, "\n")
		if strings.HasPrefix(line, "@") {
			at = line[1:]
			continue
		}
		sections[at] = append(sections[at], line)
	}
	types := mountTypes(sections["mounts"])
	inodes := map[string][2]uint64{}
	for _, line := range sections["inodes"] {
		if mount, used, free, ok := dfLine(line, 2); ok {
			inodes[mount] = [2]uint64{used, free}
		}
	}
	var all []FileSystem
	for _, line := range sections["df"] {
		mount, used, free, ok := dfLine(line, 3)
		if !ok {
			continue
		}
		f := strings.Fields(line)
		fs := FileSystem{Mount: mount, Device: f[0], Type: types[mount], Used: used * 1024, Free: free * 1024}
		fs.Size = fs.Used + fs.Free
		if in, ok := inodes[mount]; ok {
			fs.InodesUsed, fs.Inodes = in[0], in[0]+in[1]
		}
		all = append(all, fs)
	}
	if len(all) == 0 {
		return nil, ErrNoDF
	}
	return keep(all), nil
}

// keep returns the file systems worth showing, by mount point.
func keep(all []FileSystem) []FileSystem {
	slices.SortStableFunc(all, func(a, b FileSystem) int { return cmp.Compare(len(a.Mount), len(b.Mount)) })
	seen := map[string]bool{}
	var out []FileSystem
	for _, fs := range all {
		switch {
		case fs.Size == 0, slices.Contains(pseudo, fs.Type),
			// macOS's system volumes share the disk of / and /System/Volumes/Data.
			strings.HasPrefix(fs.Mount, "/System/Volumes/") && fs.Mount != "/System/Volumes/Data",
			fs.Type == "" && !strings.HasPrefix(fs.Device, "/"):
			continue
		}
		// A disk mounted in several places, or a folder of it bound
		// somewhere else, is the same space.
		key := fs.Device + "\x00" + strconv.FormatUint(fs.Size, 10)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, fs)
	}
	slices.SortFunc(out, func(a, b FileSystem) int { return strings.Compare(a.Mount, b.Mount) })
	return out
}

var percent = regexp.MustCompile(`^(\d+%|-)$`)

// dfLine reads a line of df -P, or of df -i, from the right: the mount
// point is everything after the last percentage, which may have spaces in
// it, and the n numbers before that percentage are sizes. It returns the
// mount point and the last two of them.
func dfLine(line string, n int) (mount string, a, b uint64, ok bool) {
	f := strings.Fields(line)
	for i := len(f) - 2; i >= n+1; i-- {
		if !percent.MatchString(f[i]) {
			continue
		}
		x, err1 := strconv.ParseUint(f[i-2], 10, 64)
		y, err2 := strconv.ParseUint(f[i-1], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		mount = strings.Join(f[i+1:], " ")
		if !strings.HasPrefix(mount, "/") {
			return "", 0, 0, false
		}
		return mount, x, y, true
	}
	return "", 0, 0, false
}

// mountTypes reads the type of each mount point from /proc/self/mounts, or
// from macOS's mount: "/dev/disk3s1 on / (apfs, sealed, local)".
func mountTypes(lines []string) map[string]string {
	out := map[string]string{}
	for _, line := range lines {
		if dev, rest, ok := strings.Cut(line, " on "); ok && strings.HasSuffix(line, ")") && !strings.Contains(dev, " ") {
			mount, opts, ok := strings.Cut(rest, " (")
			if ok {
				typ, _, _ := strings.Cut(opts, ",")
				out[mount] = strings.TrimSuffix(typ, ")")
			}
			continue
		}
		f := strings.Fields(line)
		if len(f) >= 3 {
			out[unescapeMount(f[1])] = f[2]
		}
	}
	return out
}

// unescapeMount undoes the octal escapes /proc/self/mounts writes for a
// space, tab, newline and backslash in a mount point.
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// A Folder is what's in a folder, by size on disk, in bytes.
type Folder struct {
	Path string
	// Size is the whole folder, and Files what's in it that isn't in a
	// folder of its own. Both are 0 if the scan didn't finish.
	Size, Files uint64
	// Folders are the folders in it, biggest first, on its file system.
	Folders []Entry
	// Unreadable is how many folders du couldn't read.
	Unreadable int
	// Partial says the scan ran out of time, so Folders are the ones it
	// finished.
	Partial bool
	// Sudo says du ran with sudo, so it could read every folder.
	Sudo bool
	At   time.Time
	Took time.Duration
}

// An Entry is a folder in a Folder.
type Entry struct {
	Name string
	Size uint64
}

// ScanLimit is how long du can run, in seconds.
const ScanLimit = 55

// duScript sizes each folder in $1, on its file system, for at most $2
// seconds. It uses sudo when the SSH user can without a password, which it
// prints as "@sudo" first.
const duScript = `dir=$1 secs=$2
[ -d "$dir" ] || exit 90
set -- du -x -k -d 1 -- "$dir"
command -v timeout >/dev/null 2>&1 && set -- timeout "$secs" "$@"
if [ "$(id -u)" != 0 ] && command -v sudo >/dev/null 2>&1 && sudo -n true 2>/dev/null; then
	echo @sudo
	set -- sudo -n "$@"
fi
"$@"
code=$?
[ "$code" = 124 ] && echo @partial
exit 0
`

// Scan sizes the folders in dir on a device with du, staying on dir's file
// system, for at most ScanLimit seconds.
func Scan(ctx context.Context, r Remote, deviceID, dir string) (Folder, error) {
	if err := ssh.CheckDir(dir); err != nil {
		return Folder{}, err
	}
	dir = path.Clean(dir)
	start := time.Now()
	res, err := r.Exec(ctx, deviceID, duScript, dir, strconv.Itoa(ScanLimit))
	if err != nil {
		return Folder{}, err
	}
	if res.Code == 90 {
		return Folder{}, ErrNotFolder
	}
	f := parseDu(dir, string(res.Stdout), string(res.Stderr))
	f.At, f.Took = start, time.Since(start)
	return f, nil
}

func parseDu(dir, out, stderr string) Folder {
	f := Folder{Path: dir, Folders: []Entry{}}
	prefix := strings.TrimSuffix(dir, "/") + "/"
	var sum uint64
	total, hasTotal := uint64(0), false
	for line := range strings.Lines(out) {
		line = strings.TrimRight(line, "\n")
		switch line {
		case "@sudo":
			f.Sudo = true
			continue
		case "@partial":
			f.Partial = true
			continue
		}
		size, p, ok := strings.Cut(line, "\t")
		kib, err := strconv.ParseUint(size, 10, 64)
		if !ok || err != nil {
			continue
		}
		switch {
		case p == dir:
			total, hasTotal = kib*1024, true
		case strings.HasPrefix(p, prefix) && !strings.Contains(p[len(prefix):], "/"):
			f.Folders = append(f.Folders, Entry{Name: p[len(prefix):], Size: kib * 1024})
			sum += kib * 1024
		}
	}
	if hasTotal {
		f.Size = total
		f.Files = total - min(sum, total)
	} else {
		f.Partial = true
	}
	slices.SortFunc(f.Folders, func(a, b Entry) int {
		return cmp.Or(cmp.Compare(b.Size, a.Size), strings.Compare(a.Name, b.Name))
	})
	for line := range strings.Lines(stderr) {
		if strings.Contains(line, "Permission denied") || strings.Contains(line, "Operation not permitted") ||
			strings.Contains(line, "cannot read directory") {
			f.Unreadable++
		}
	}
	return f
}
