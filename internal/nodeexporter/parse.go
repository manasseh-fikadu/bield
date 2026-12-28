package nodeexporter

import (
	"bufio"
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/common/expfmt"
	"github.com/prometheus/common/model"

	"github.com/manasseh-fikadu/bield/internal/hostmetrics"
)

// Limits on what Bield takes from a machine.
const (
	// maxBody is the most Bield reads of an answer. One with every collector on
	// is a few hundred kilobytes.
	maxBody = 8 << 20
	// maxKept is the most Bield keeps of an answer, of the metrics it uses.
	maxKept = 1 << 20
	maxText = 120
	// maxValue is the biggest value that counts: an exabyte, in bytes.
	maxValue  = 1 << 60
	maxLoad   = 1e6
	maxUptime = 100 * 365 * 24 * time.Hour
)

// errNotExporter means the answer has none of node_exporter's metrics.
var errNotExporter = errors.New("what answers there isn't node_exporter")

// wanted are the metrics Bield reads. An answer has many more, which it skips
// unparsed.
var wanted = map[string]bool{
	"node_cpu_seconds_total": true,
	"node_load1":             true, "node_load5": true, "node_load15": true,
	"node_boot_time_seconds": true, "node_time_seconds": true,
	"node_uname_info": true, "node_os_info": true, "node_dmi_info": true,
	"node_network_receive_bytes_total": true, "node_network_transmit_bytes_total": true,
	"node_filesystem_size_bytes": true, "node_filesystem_free_bytes": true,
	"node_filesystem_avail_bytes": true, "node_filesystem_readonly": true,
	// Linux's memory.
	"node_memory_MemTotal_bytes": true, "node_memory_MemAvailable_bytes": true,
	"node_memory_SwapTotal_bytes": true, "node_memory_SwapFree_bytes": true,
	"node_zfs_arc_size": true, "node_zfs_arc_c_min": true,
	// macOS's memory.
	"node_memory_total_bytes": true, "node_memory_active_bytes": true,
	"node_memory_wired_bytes": true, "node_memory_compressed_bytes": true,
	"node_memory_swap_total_bytes": true, "node_memory_swap_used_bytes": true,
}

// A scrape is one answer of a node_exporter. Its counters only say something
// next to those of the scrape before.
type scrape struct {
	at time.Time
	// sample is what the answer says by itself. It has no CPU or network rates.
	sample hostmetrics.Sample
	info   hostmetrics.Info
	// busy and total are the seconds the CPUs were busy and in all.
	busy, total float64
	// net is the bytes each physical interface received and sent, by name.
	net map[string]traffic
}

type traffic struct{ rx, tx float64 }

// A metric is a value of node_exporter's, with its labels.
type metric struct {
	labels map[string]string
	value  float64
}

// metrics are the wanted metrics of an answer, by name.
type metrics map[string][]metric

// one returns the value of a metric without labels.
func (m metrics) one(name string) (float64, bool) {
	if len(m[name]) != 1 {
		return 0, false
	}
	return m[name][0].value, true
}

// label returns a label of a metric that says it in its labels, such as
// node_uname_info.
func (m metrics) label(name, label string) string {
	if len(m[name]) == 0 {
		return ""
	}
	return clean(m[name][0].labels[label])
}

// parse reads an answer that came at now.
func parse(r io.Reader, now time.Time) (scrape, error) {
	m, err := read(r)
	if err != nil {
		return scrape{}, err
	}
	if len(m) == 0 {
		return scrape{}, errNotExporter
	}
	out := scrape{at: now, sample: hostmetrics.Sample{At: now}, net: m.network()}
	s := &out.sample

	cores := map[string]bool{}
	for _, c := range m["node_cpu_seconds_total"] {
		cores[c.labels["cpu"]] = true
		out.total += c.value
		if mode := c.labels["mode"]; mode != "idle" && mode != "iowait" {
			out.busy += c.value
		}
	}
	s.Mem, s.Swap = m.memory()
	s.Disk, s.Disks = m.disks()

	l1, ok1 := m.one("node_load1")
	l5, ok5 := m.one("node_load5")
	l15, ok15 := m.one("node_load15")
	if ok1 && ok5 && ok15 {
		s.Load = &[3]float64{min(l1, maxLoad), min(l5, maxLoad), min(l15, maxLoad)}
	}
	if boot, ok := m.one("node_boot_time_seconds"); ok {
		// By the machine's own clock, if it says, which can be off from Bield's.
		at, ok := m.one("node_time_seconds")
		if !ok {
			at = float64(now.Unix())
		}
		s.Uptime = time.Duration(min(max(0, at-boot), maxUptime.Seconds())) * time.Second
	}

	out.info = hostmetrics.Info{
		Hostname: m.label("node_uname_info", "nodename"),
		OSVersion: cmp.Or(m.label("node_os_info", "pretty_name"),
			strings.TrimSpace(m.label("node_os_info", "name")+" "+m.label("node_os_info", "version_id"))),
		Kernel: m.label("node_uname_info", "release"),
		Model:  strings.TrimSpace(m.label("node_dmi_info", "system_vendor") + " " + m.label("node_dmi_info", "product_name")),
		Arch:   m.label("node_uname_info", "machine"),
		Cores:  len(cores),
	}
	return out, nil
}

// read returns the wanted metrics of an answer. It leaves out a value that no
// machine has, such as NaN, which JSON can't hold either.
func read(r io.Reader) (metrics, error) {
	limited := &io.LimitedReader{R: r, N: maxBody + 1}
	sc := bufio.NewScanner(limited)
	sc.Buffer(nil, 64<<10)
	var kept bytes.Buffer
	for sc.Scan() {
		line := sc.Bytes()
		end := bytes.IndexAny(line, "{ \t")
		// Without its comments, every metric is of an unknown type, which Bield
		// knows by name.
		if end <= 0 || !wanted[string(line[:end])] {
			continue
		}
		if kept.Len()+len(line) > maxKept {
			return nil, errors.New("it reports too many CPUs, disks or network interfaces")
		}
		kept.Write(line)
		kept.WriteByte('\n')
	}
	if limited.N <= 0 {
		return nil, fmt.Errorf("its answer is over %d MB", maxBody>>20)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read its answer: %w", err)
	}
	parser := expfmt.NewTextParser(model.LegacyValidation)
	families, err := parser.TextToMetricFamilies(&kept)
	if err != nil {
		return nil, fmt.Errorf("read its metrics: %w", err)
	}
	out := metrics{}
	for name, f := range families {
		for _, v := range f.GetMetric() {
			value := v.GetUntyped().GetValue()
			if math.IsNaN(value) || value < 0 || value > maxValue {
				continue
			}
			out[name] = append(out[name], metric{labels: labelsOf(v), value: value})
		}
	}
	return out, nil
}

func labelsOf(m *dto.Metric) map[string]string {
	out := make(map[string]string, len(m.GetLabel()))
	for _, l := range m.GetLabel() {
		out[l.GetName()] = l.GetValue()
	}
	return out
}

// memory returns the machine's memory and swap, counted as the agent does.
func (m metrics) memory() (mem hostmetrics.Usage, swap *hostmetrics.Usage) {
	if total, ok := m.one("node_memory_MemTotal_bytes"); ok {
		if avail, ok := m.one("node_memory_MemAvailable_bytes"); ok {
			used := max(0, total-avail)
			// ZFS gives its cache back, down to a minimum, but the kernel counts
			// it as used. A container can see its host's cache, which is then
			// bigger than what the container uses.
			size, _ := m.one("node_zfs_arc_size")
			least, _ := m.one("node_zfs_arc_c_min")
			if cache := size - least; cache > 0 && size <= used {
				used -= cache
			}
			mem = usage(used, total)
		}
		if total, ok := m.one("node_memory_SwapTotal_bytes"); ok && total > 0 {
			if free, ok := m.one("node_memory_SwapFree_bytes"); ok {
				swap = new(usage(total-free, total))
			}
		}
		return mem, swap
	}
	if total, ok := m.one("node_memory_total_bytes"); ok {
		active, okA := m.one("node_memory_active_bytes")
		wired, okW := m.one("node_memory_wired_bytes")
		compressed, okC := m.one("node_memory_compressed_bytes")
		if okA && okW && okC {
			mem = usage(active+wired+compressed, total)
		}
	}
	if total, ok := m.one("node_memory_swap_total_bytes"); ok && total > 0 {
		if used, ok := m.one("node_memory_swap_used_bytes"); ok {
			swap = new(usage(used, total))
		}
	}
	return mem, swap
}

// usage returns that used of total bytes are used.
func usage(used, total float64) hostmetrics.Usage {
	return hostmetrics.Usage{Used: uint64(min(max(0, used), total)), Total: uint64(total)}
}

// A filesystem is something mounted on the machine.
type filesystem struct {
	point, kind, device string
	size, free, avail   float64
	readOnly            bool
}

// usage counts the space as df does, without what's reserved for root.
func (f filesystem) usage() hostmetrics.Usage {
	used := max(0, f.size-f.free)
	return usage(used, used+f.avail)
}

// macData is where a Mac keeps everything but the system, which has a
// read-only volume at /.
const macData = "/System/Volumes/Data"

// disks returns the disk that holds /, and the machine's others, as
// hostmetrics picks them: each once, at its shortest mount point, and a ZFS
// pool or a Mac's APFS container as one disk.
func (m metrics) disks() (root *hostmetrics.Usage, others []hostmetrics.Disk) {
	byPoint := map[string]*filesystem{}
	each := func(name string, set func(*filesystem, float64)) {
		for _, v := range m[name] {
			point := v.labels["mountpoint"]
			f := byPoint[point]
			if f == nil {
				f = &filesystem{point: point, kind: v.labels["fstype"], device: v.labels["device"]}
				byPoint[point] = f
			}
			set(f, v.value)
		}
	}
	each("node_filesystem_size_bytes", func(f *filesystem, v float64) { f.size = v })
	each("node_filesystem_free_bytes", func(f *filesystem, v float64) { f.free = v })
	each("node_filesystem_avail_bytes", func(f *filesystem, v float64) { f.avail = v })
	each("node_filesystem_readonly", func(f *filesystem, v float64) { f.readOnly = v != 0 })

	seen := map[string]bool{}
	main := byPoint[macData]
	if main == nil {
		main = byPoint["/"]
	}
	if main != nil {
		if u := main.usage(); u.Total > 0 {
			root = &u
		}
		seen[main.space()] = true
	}
	list := make([]*filesystem, 0, len(byPoint))
	for _, f := range byPoint {
		list = append(list, f)
	}
	slices.SortFunc(list, func(a, b *filesystem) int {
		return cmp.Or(cmp.Compare(len(a.point), len(b.point)), strings.Compare(a.point, b.point))
	})
	pools, datasets := map[string]int{}, map[string]bool{}
	for _, f := range list {
		u := f.usage()
		if u.Total == 0 || f.readOnly || strings.HasPrefix(f.point, "/System/Volumes/") ||
			clean(f.point) != f.point || !hostmetrics.CountsDisk(f.point, f.kind, f.device) {
			continue
		}
		if f.kind == "zfs" {
			// A dataset can have more than one mount point, such as a bind mount.
			if datasets[f.device] {
				continue
			}
			datasets[f.device] = true
		}
		if i, ok := pools[f.space()]; ok {
			// The datasets of a pool each say what they use, and share what's
			// free. One with a quota has less.
			d := &others[i]
			free := max(d.Total-d.Used, u.Total-u.Used)
			d.Used += u.Used
			d.Total = d.Used + free
			continue
		}
		if seen[f.space()] {
			continue
		}
		seen[f.space()] = true
		if f.kind == "zfs" {
			pools[f.space()] = len(others)
		}
		others = append(others, hostmetrics.Disk{Mount: f.point, Usage: u})
	}
	slices.SortFunc(others, func(a, b hostmetrics.Disk) int { return strings.Compare(a.Mount, b.Mount) })
	return root, others[:min(len(others), hostmetrics.MaxDisks)]
}

// apfs matches the device of a Mac's volume, such as /dev/disk3s5, up to its
// container.
var apfs = regexp.MustCompile(`^/dev/disk\d+`)

// space names what f shares its space with: its ZFS pool or APFS container, or
// else the disk.
func (f filesystem) space() string {
	switch f.kind {
	case "zfs":
		pool, _, _ := strings.Cut(f.device, "/")
		return "zfs " + pool
	case "apfs":
		return cmp.Or(apfs.FindString(f.device), f.device)
	}
	return f.device
}

// virtual matches the network interfaces whose traffic isn't the machine's
// own, or is counted already at the physical one it goes through: loopback,
// tunnels, bridges, bonds, VLANs and those of containers and virtual machines.
var virtual = regexp.MustCompile(`^(lo\d*$|tailscale|ts\d|wg|wt\d|zt|nebula|utun|tun|tap|ppp|gif|stf|sit|gre|erspan|ip6|ip_vti|ipip|tunl|` +
	`veth|docker|br-|br\d|bridge|virbr|vmbr|vnet|fwbr|fwpr|fwln|lxc|lxdbr|incusbr|podman|cni|flannel|cali|cilium|kube|nodelocaldns|weave|vxlan|ovs|` +
	`bond|team|dummy|ifb|macvlan|macvtap|ipvlan|awdl|llw|ap\d|anpi)|\.\d+$`)

// network returns the traffic of the machine's physical interfaces, by name.
func (m metrics) network() map[string]traffic {
	out := map[string]traffic{}
	for _, v := range m["node_network_receive_bytes_total"] {
		if name := v.labels["device"]; name != "" && !virtual.MatchString(name) {
			out[name] = traffic{rx: v.value}
		}
	}
	for _, v := range m["node_network_transmit_bytes_total"] {
		if t, ok := out[v.labels["device"]]; ok {
			t.tx = v.value
			out[v.labels["device"]] = t
		}
	}
	return out
}

// clean returns s on one line, trimmed and cut to at most maxText characters.
func clean(s string) string {
	s = strings.TrimSpace(strings.Join(strings.FieldsFunc(s, unicode.IsControl), " "))
	if r := []rune(s); len(r) > maxText {
		s = strings.TrimSpace(string(r[:maxText]))
	}
	return s
}
