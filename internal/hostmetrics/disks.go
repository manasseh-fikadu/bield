package hostmetrics

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

// MaxDisks is the most disks a Sample has besides the one that holds /.
const MaxDisks = 32

// A Disk is a disk other than the one that holds /, by where it's mounted.
type Disk struct {
	// Mount is its mount point, such as /data, or D: on Windows. A disk
	// that's mounted in several places has the shortest.
	Mount string
	Usage
}

// A mount is a line of /proc/self/mountinfo.
type mount struct {
	// dev is the file system's major:minor number, which two mounts of one
	// disk share.
	dev, point, kind, source string
	// options are the file system's own. Those of the mount can say it's
	// read-only when only Bield can't write to it, because of the sandbox
	// systemd runs it in.
	options string
}

// disks returns the machine's disks other than the one that holds /, whose
// usage is root, by mount point. agent.sh picks them the same way, in
// linux_disks.
//
// It leaves out read-only disks, network shares, whose server may not answer,
// and what holds no disk's files, such as tmpfs and overlay.
func (r *reader) disks(root *Usage) []Disk {
	text, err := r.read("proc/self/mountinfo")
	if err != nil {
		return nil
	}
	var points []string
	mounts := map[string]mount{}
	for line := range strings.Lines(text) {
		m, ok := parseMount(line)
		if !ok {
			continue
		}
		// Of two mounts on one folder, the last hides the other.
		if _, ok := mounts[m.point]; !ok {
			points = append(points, m.point)
		}
		mounts[m.point] = m
	}
	slices.SortFunc(points, func(a, b string) int {
		return cmp.Or(cmp.Compare(len(a), len(b)), strings.Compare(a, b))
	})

	// By what the mounts share the space of, each at its first mount.
	seen := map[string]bool{mounts["/"].space(): true}
	pools := map[string]int{}
	var out []Disk
	for _, p := range points {
		m := mounts[p]
		if !m.counts() {
			continue
		}
		space := m.space()
		pool, inPool := pools[space]
		if seen[space] && !inPool || seen[m.dev] {
			continue
		}
		used, avail, err := r.sys.Statfs(p)
		if err != nil || used+avail == 0 {
			continue
		}
		seen[space], seen[m.dev] = true, true
		if inPool {
			// The datasets of a ZFS pool each say what they use, and share
			// what's free. One with a quota has less.
			d := &out[pool]
			free := max(d.Total-d.Used, avail)
			d.Used += used
			d.Total = d.Used + free
			continue
		}
		if mounts["/"].kind == "overlay" && root != nil && holdsRoot(mounts, m, Usage{Used: used, Total: used + avail}, *root) {
			continue
		}
		if m.kind == "zfs" {
			pools[space] = len(out)
		}
		out = append(out, Disk{Mount: p, Used: used, Total: used + avail})
	}
	slices.SortFunc(out, func(a, b Disk) int { return strings.Compare(a.Mount, b.Mount) })
	return out[:min(len(out), MaxDisks)]
}

// holdsRoot reports whether m, whose usage is u, is on the disk that holds the
// / of a container, whose usage is root. That's a disk of the host, which the
// container's volumes can be on too, and an overlay doesn't name it.
func holdsRoot(mounts map[string]mount, m mount, u, root Usage) bool {
	if u.Total != root.Total {
		return false
	}
	// Docker keeps these files on the disk that holds its containers.
	for _, p := range []string{"/etc/hostname", "/etc/hosts", "/etc/resolv.conf"} {
		if f := mounts[p]; strings.HasPrefix(f.source, "/dev/") {
			return m.dev == f.dev
		}
	}
	// Other disks can have the same size, and files can be written between
	// reading the two.
	return max(u.Used, root.Used)-min(u.Used, root.Used) <= root.Total/100
}

// counts reports whether m is a disk of the machine that it can fill up,
// other than the one that holds /.
func (m mount) counts() bool {
	switch {
	case m.point == "/", m.point == "/boot/efi", m.point == "/efi",
		strings.HasPrefix(m.point, "/var/lib/docker/"), strings.HasPrefix(m.point, "/var/lib/containers/"),
		strings.HasPrefix(m.point, "/var/lib/kubelet/"),
		slices.Contains(strings.Split(m.options, ","), "ro"):
		return false
	case m.kind == "zfs":
		return true
	case m.kind == "fuse", strings.HasPrefix(m.kind, "fuse."), m.kind == "overlay", m.kind == "squashfs",
		m.kind == "iso9660", m.kind == "udf":
		return false
	}
	return strings.HasPrefix(m.source, "/dev/")
}

// CountsDisk reports whether what's mounted at point is a disk that a Sample
// lists besides the one that holds /, by its file system and what it's mounted
// from. It doesn't know which are read-only, which don't count either.
func CountsDisk(point, kind, source string) bool {
	return mount{point: point, kind: kind, source: source}.counts()
}

// space names what m shares its space with: its ZFS pool, or else the disk.
func (m mount) space() string {
	if m.kind == "zfs" {
		pool, _, _ := strings.Cut(m.source, "/")
		return "zfs " + pool
	}
	return m.dev
}

// parseMount reads a line of /proc/self/mountinfo, which looks like
// "36 35 98:0 /mnt1 /mnt2 rw,noatime master:1 - ext3 /dev/sda1 rw". It fails
// for a mount point that isn't one line of text.
func parseMount(line string) (mount, bool) {
	left, right, ok := strings.Cut(line, " - ")
	l, f := strings.Fields(left), strings.Fields(right)
	if !ok || len(l) < 6 || len(f) < 3 {
		return mount{}, false
	}
	point, ok := unescape(l[4])
	return mount{dev: l[2], point: point, kind: f[0], source: f[1], options: f[2]}, ok
}

// unescape undoes the octal escapes the kernel writes for a space, tab,
// newline and backslash. It fails if there is a tab or newline.
func unescape(s string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				if v < ' ' {
					return "", false
				}
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String(), true
}
