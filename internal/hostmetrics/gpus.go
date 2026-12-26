package hostmetrics

import (
	"context"
	"io/fs"
	"math"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// MaxGPUs is the most GPUs a Sample has.
const MaxGPUs = 16

const (
	// gpuRest is how long an idle GPU that can go to sleep is left alone after
	// its numbers were read, since reading them keeps it awake.
	gpuRest = time.Minute
	// nvidiaEvery is how often nvidia-smi runs, every third sample. It can take
	// seconds.
	nvidiaEvery = 3*Interval - Interval/2
	// nvidiaKeep is how long what nvidia-smi said counts, if it hangs.
	nvidiaKeep = 2 * time.Minute
	// nvidiaTimeout is how long nvidia-smi gets.
	nvidiaTimeout = 30 * time.Second
	// sharedMaxMem is less memory than a GPU has of its own, if its driver
	// doesn't say whether it shares the machine's. One that does has 512 MiB or
	// 1 GiB set aside for it.
	sharedMaxMem = 2 << 30
)

// A GPU is what one of a machine's GPUs is doing. A field is nil if the GPU
// or its driver doesn't say.
type GPU struct {
	// Name is its maker and model, such as "AMD Radeon RX 7800 XT".
	Name string
	// Usage is the percentage of time it was busy lately.
	Usage *float64
	// Mem is its own memory, and what an AMD GPU in a CPU may use of the
	// machine's. Other GPUs that share the machine's have none.
	Mem *Usage
	// Power is what it draws, in watts.
	Power *float64
	// Temp is in degrees Celsius.
	Temp *float64
	// Asleep is whether the system turned it off to save power. Reading more
	// than that would wake it.
	Asleep bool
}

// idle reports whether g did nothing, as far as it says.
func (g GPU) idle() bool { return g.Usage == nil || *g.Usage < 1 }

// gpuDrivers are the drivers of the GPUs that count. It leaves out the
// display chips of servers and virtual machines, and GPUs that a virtual
// machine has.
var gpuDrivers = []string{"nvidia", "nouveau", "amdgpu", "radeon", "i915", "xe"}

// displayClass is the PCI class of display controllers, 03, as uevent has it.
var displayClass = regexp.MustCompile(`^3[0-9A-F]{4}$`)

// gpuState is what the reader remembers of a GPU between samples.
type gpuState struct {
	name string
	// last is what it did when its numbers were last read, at read.
	last GPU
	read time.Time
	// idle is how long it had been idle at idleAt, in milliseconds.
	idle   float64
	idleAt time.Time
	// energy is what it had used at energyAt, in microjoules.
	energy   uint64
	energyAt time.Time
	// metrics is the kind of an AMD GPU, as gpuShares reads it, or 0.
	metrics byte
}

type gpuCard struct {
	dir, addr, driver, id string
	asleep, canSleep      bool
}

// gpus reads the machine's GPUs, by PCI address. agent.sh reads them the same
// way, in linux_gpus.
func (r *reader) gpus(ctx context.Context, now time.Time) []GPU {
	cards := r.gpuCards()
	if r.gpuStates == nil {
		r.gpuStates = map[string]*gpuState{}
	}
	// WSL has no PCI devices, and /dev/dxg for the GPUs of Windows.
	_, err := fs.Stat(r.sys.FS, "dev/dxg")
	nvidia, rest, intel := err == nil, false, false
	for _, c := range cards {
		if r.gpuStates[c.addr] == nil {
			r.gpuStates[c.addr] = &gpuState{name: r.gpuName(c.id, c.dir)}
		}
		switch c.driver {
		case "nvidia":
			nvidia = true
			rest = rest || c.canSleep && !r.gpuStates[c.addr].read.IsZero() && r.gpuStates[c.addr].last.idle()
		case "i915", "xe":
			intel = true
		}
	}
	var smi []nvidiaCard
	// nvidia-smi wakes every Nvidia GPU, also if it's asked about one, so they
	// all wait for one that rests.
	if slices.ContainsFunc(cards, func(c gpuCard) bool { return c.driver == "nvidia" && c.asleep }) {
		r.smi.forget()
	} else if nvidia && r.sys.NvidiaSMI != nil {
		every := nvidiaEvery
		if rest {
			every = gpuRest
		}
		smi = r.smi.read(ctx, r.sys.NvidiaSMI, now, every)
	}
	var busy map[string]float64
	if intel {
		busy = r.gpuBusy(now)
	}

	var out []GPU
	seen := map[string]int{}
	add := func(g GPU) {
		seen[g.Name]++
		if n := seen[g.Name]; n > 1 {
			g.Name += " " + strconv.Itoa(n)
		}
		out = append(out, g)
	}
	for _, c := range cards {
		st := r.gpuStates[c.addr]
		var g GPU
		used, known := busy[c.addr]
		switch {
		case c.asleep:
			g = GPU{Usage: new(0.0), Asleep: true}
			st.read, st.idleAt, st.energyAt = time.Time{}, time.Time{}, time.Time{}
		case c.driver == "nvidia":
			if i := slices.IndexFunc(smi, func(n nvidiaCard) bool { return n.addr == c.addr }); i >= 0 {
				g, st.read = smi[i].GPU, now
				if st.name == "" {
					st.name = g.Name
				}
				smi = slices.Delete(slices.Clone(smi), i, i+1)
			}
		case c.canSleep && !st.read.IsZero() && now.Sub(st.read) < gpuRest && st.last.idle() && used < 1:
			g = st.last
		default:
			g, st.read = r.readGPU(c.dir, st, now), now
		}
		if known && !c.asleep {
			g.Usage = &used
		}
		g.Name = st.name
		if g.Name == "" {
			g.Name = gpuMakers[strings.ToLower(c.id[:min(4, len(c.id))])] + " GPU"
		}
		st.last = g
		add(g)
	}
	for _, n := range smi {
		add(n.GPU)
	}
	return out[:min(len(out), MaxGPUs)]
}

// gpuCards returns the machine's GPUs. What it reads doesn't wake them.
func (r *reader) gpuCards() []gpuCard {
	var out []gpuCard
	files, _ := fs.Glob(r.sys.FS, "sys/bus/pci/devices/*/uevent")
	for _, file := range files {
		about, ok := r.gpuAbout(file)
		if !ok || !slices.Contains(gpuDrivers, about["DRIVER"]) {
			continue
		}
		dir := path.Dir(file)
		status, _ := r.line(dir + "/power/runtime_status")
		out = append(out, gpuCard{
			dir: dir, addr: path.Base(dir), driver: about["DRIVER"], id: about["PCI_ID"],
			asleep: status == "suspended" || status == "suspending", canSleep: r.gpuCanSleep(dir),
		})
	}
	return out
}

// gpuAbout returns the fields of the uevent file of a PCI device, and whether
// it's a display controller.
func (r *reader) gpuAbout(file string) (map[string]string, bool) {
	text, err := r.read(file)
	if err != nil {
		return nil, false
	}
	about := map[string]string{}
	for line := range strings.Lines(text) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		about[key] = value
	}
	return about, displayClass.MatchString(about["PCI_CLASS"])
}

// gpuCanSleep reports whether the system may turn off the GPU at dir when
// nothing uses it: it's allowed to, and no display that's on is connected to it.
func (r *reader) gpuCanSleep(dir string) bool {
	if control, _ := r.line(dir + "/power/control"); control != "auto" {
		return false
	}
	displays, _ := fs.Glob(r.sys.FS, dir+"/drm/card*/card*-*/dpms")
	return !slices.ContainsFunc(displays, func(dpms string) bool {
		on, _ := r.line(dpms)
		status, _ := r.line(path.Dir(dpms) + "/status")
		return on == "On" && status == "connected"
	})
}

// readGPU reads what the driver of the GPU at dir says in /sys.
func (r *reader) readGPU(dir string, st *gpuState, now time.Time) GPU {
	var g GPU
	if v, ok := r.count(dir + "/gpu_busy_percent"); ok {
		g.Usage = new(min(100, float64(v)))
	} else if r.gpuIdled(dir, st, now) {
		g.Usage = new(0.0)
	}
	used, ok1 := r.count(dir + "/mem_info_vram_used")
	total, ok2 := r.count(dir + "/mem_info_vram_total")
	if ok1 && ok2 && total > 0 {
		if r.gpuShares(dir, st, total) {
			sharedUsed, ok1 := r.count(dir + "/mem_info_gtt_used")
			sharedTotal, ok2 := r.count(dir + "/mem_info_gtt_total")
			if ok1 && ok2 {
				used, total = used+sharedUsed, total+sharedTotal
			}
		}
		g.Mem = &Usage{Used: min(used, total), Total: total}
	}
	for _, name := range []string{"power1_average", "power1_input"} {
		if files, _ := fs.Glob(r.sys.FS, dir+"/hwmon/hwmon*/"+name); len(files) > 0 {
			if v, ok := r.count(files[0]); ok {
				g.Power = new(math.Trunc(float64(v)/1e5) / 10)
				break
			}
		}
	}
	if g.Power == nil {
		g.Power = r.gpuPower(dir, st, now)
	}
	inputs, _ := fs.Glob(r.sys.FS, dir+"/hwmon/hwmon*/temp*_input")
	for _, input := range inputs {
		if t, ok := r.temp(input); ok {
			g.Temp = &t
			break
		}
	}
	return g
}

// gpuShares reports whether the AMD GPU at dir, with total bytes of its own
// memory, uses the machine's as well since it's in the CPU. The third byte of
// gpu_metrics is the version of its layout, which is 1 for cards, and 2 or 3 for
// GPUs in a CPU. Older GPUs don't have it. The idea is Beszel's: see
// LICENSE-Beszel.
func (r *reader) gpuShares(dir string, st *gpuState, total uint64) bool {
	if st.metrics == 0 {
		if text, ok := r.device(dir + "/gpu_metrics"); ok && len(text) > 2 {
			st.metrics = text[2]
		}
	}
	switch st.metrics {
	case 1:
		return false
	case 2, 3:
		return true
	}
	return total < sharedMaxMem
}

// gpuPower returns the watts that the GPU at dir drew since the last time it was
// asked, from the energy that it counts, as Intel's cards do. The first counter
// is the whole card's.
func (r *reader) gpuPower(dir string, st *gpuState, now time.Time) *float64 {
	files, _ := fs.Glob(r.sys.FS, dir+"/hwmon/hwmon*/energy*_input")
	for _, file := range files {
		energy, ok := r.count(file)
		if !ok {
			continue
		}
		last, ms := st.energy, now.Sub(st.energyAt).Milliseconds()
		first := st.energyAt.IsZero()
		st.energy, st.energyAt = energy, now
		if first || ms <= 0 || energy < last {
			return nil
		}
		return new(math.Trunc(float64(energy-last)/float64(ms)/100) / 10)
	}
	return nil
}

// gpuIdled reports whether an Intel GPU was idle since the last time it was
// asked, as the driver counts it. That it wasn't doesn't say how busy it was,
// since the counter stops whenever the GPU is awake.
func (r *reader) gpuIdled(dir string, st *gpuState, now time.Time) bool {
	var sum float64
	var n int
	for _, pattern := range []string{"/drm/card*/gt/gt*/rc6_residency_ms", "/tile*/gt*/gtidle/idle_residency_ms", "/drm/card*/power/rc6_residency_ms"} {
		files, _ := fs.Glob(r.sys.FS, dir+pattern)
		for _, file := range files {
			if v, ok := r.count(file); ok {
				sum, n = sum+float64(v), n+1
			}
		}
		if n > 0 {
			break
		}
	}
	if n == 0 {
		return false
	}
	idle, at := sum/float64(n), st.idleAt
	since := idle - st.idle
	st.idle, st.idleAt = idle, now
	return !at.IsZero() && now.After(at) && since >= 0.95*float64(now.Sub(at).Milliseconds())
}

// gpuWork is what a program's work on one kind of a GPU's engines took. total
// is what the engine counted meanwhile, or 0 if busy is in nanoseconds.
type gpuWork struct{ busy, total uint64 }

type gpuEngine struct{ addr, client, engine string }

// gpuBusy returns the percentage of time each Intel GPU was busy since the
// previous sample, by PCI address, as the busiest of its kinds of engines. It
// adds up the programs whose files in /proc Bield can read, which are its own
// user's unless it's root. A GPU that none of them uses is left out.
func (r *reader) gpuBusy(now time.Time) map[string]float64 {
	work, engines := r.gpuWork()
	prev, elapsed := r.prevGPUWork, float64(now.Sub(r.gpuWorkAt).Nanoseconds())
	r.prevGPUWork, r.gpuWorkAt = work, now
	if elapsed <= 0 {
		return nil
	}
	shares := map[gpuEngine]float64{}
	for k, cur := range work {
		p, ok := prev[k]
		if !ok || cur.busy < p.busy || cur.total < p.total {
			continue
		}
		over := elapsed
		if cur.total > 0 {
			over = float64(cur.total - p.total)
		}
		share := 0.0
		if over > 0 {
			// More than 1 if it kept several engines busy.
			share = float64(cur.busy-p.busy) / over
		}
		shares[gpuEngine{addr: k.addr, engine: k.engine}] += share
	}
	out := map[string]float64{}
	for k, share := range shares {
		pct := math.Round(min(1, share/float64(max(1, engines[k])))*1000) / 10
		out[k.addr] = max(out[k.addr], pct)
	}
	return out
}

// gpuWork reads what each program did on the Intel GPUs from the files in
// /proc of the GPUs that it has open, and how many engines of a kind there are,
// if it's more than one.
func (r *reader) gpuWork() (work map[gpuEngine]gpuWork, engines map[gpuEngine]uint64) {
	work, engines = map[gpuEngine]gpuWork{}, map[gpuEngine]uint64{}
	procs, _ := fs.ReadDir(r.sys.FS, "proc")
	for _, p := range procs {
		if _, err := strconv.Atoi(p.Name()); err != nil {
			continue
		}
		fds, _ := fs.ReadDir(r.sys.FS, "proc/"+p.Name()+"/fd")
		for _, fd := range fds {
			if target, err := fs.ReadLink(r.sys.FS, "proc/"+p.Name()+"/fd/"+fd.Name()); err != nil || !strings.HasPrefix(target, "/dev/dri/") {
				continue
			}
			text, err := r.read("proc/" + p.Name() + "/fdinfo/" + fd.Name())
			if err != nil {
				continue
			}
			about := map[string]string{}
			for line := range strings.Lines(text) {
				if key, value, ok := strings.Cut(line, ":"); ok && strings.HasPrefix(key, "drm-") {
					value, _, _ = strings.Cut(strings.TrimSpace(value), " ")
					about[strings.TrimPrefix(key, "drm-")] = value
				}
			}
			if d := about["driver"]; d != "i915" && d != "xe" {
				continue
			}
			for key, value := range about {
				v, err := strconv.ParseUint(value, 10, 64)
				if err != nil {
					continue
				}
				k := gpuEngine{addr: about["pdev"], client: about["client-id"]}
				if name, ok := strings.CutPrefix(key, "engine-capacity-"); ok {
					engines[gpuEngine{addr: k.addr, engine: name}] = v
				} else if name, ok := strings.CutPrefix(key, "engine-"); ok {
					k.engine = name
					work[k] = gpuWork{busy: v}
				} else if name, ok := strings.CutPrefix(key, "cycles-"); ok {
					if total, err := strconv.ParseUint(about["total-cycles-"+name], 10, 64); err == nil && total > 0 {
						k.engine = name
						work[k] = gpuWork{busy: v, total: total}
					}
				}
			}
		}
	}
	return work, engines
}

// count reads a file that holds a number that isn't negative.
func (r *reader) count(name string) (uint64, bool) {
	text, ok := r.line(name)
	if !ok {
		return 0, false
	}
	v, err := strconv.ParseUint(text, 10, 63)
	return v, err == nil
}

// gpuMakers are the makers of GPUs, by PCI vendor.
var gpuMakers = map[string]string{"10de": "NVIDIA", "1002": "AMD", "8086": "Intel"}

// gpuName returns the maker and model of the GPU at dir with a PCI ID such as
// 1002:747E, from the list of PCI IDs that most systems have, or empty if the
// list isn't there or doesn't have it. AMD's own list goes first, since it tells
// models with the same chip apart by their revision.
func (r *reader) gpuName(id, dir string) string {
	vendor, device, _ := strings.Cut(strings.ToLower(id), ":")
	if vendor == "1002" {
		if name := r.amdName(device, dir); name != "" {
			return name
		}
	}
	for _, file := range []string{"usr/share/misc/pci.ids", "usr/share/hwdata/pci.ids"} {
		text, err := r.read(file)
		if err != nil {
			continue
		}
		in := false
		for line := range strings.Lines(text) {
			// Comments are among a maker's devices too.
			if strings.HasPrefix(line, "#") {
				continue
			}
			if !strings.HasPrefix(line, "\t") {
				if in {
					break
				}
				in = strings.HasPrefix(line, vendor+" ")
				continue
			}
			if name, ok := strings.CutPrefix(line, "\t"+device+" "); in && ok {
				// The name on the box is in brackets, after the chip's.
				if _, box, ok := strings.Cut(name, "["); ok {
					name, _, _ = strings.Cut(box, "]")
				}
				return strings.TrimSpace(gpuMakers[vendor] + " " + strings.TrimSpace(name))
			}
		}
	}
	return ""
}

// amdName returns the model of AMD's GPU at dir from the list that comes with
// its driver's library, which has lines such as "747E,	C8,	AMD Radeon RX 7800 XT".
// It's empty without one for just this revision.
func (r *reader) amdName(device, dir string) string {
	revision, _ := r.line(dir + "/revision")
	text, err := r.read("usr/share/libdrm/amdgpu.ids")
	if err != nil || revision == "" {
		return ""
	}
	for line := range strings.Lines(text) {
		f := strings.SplitN(line, ",", 3)
		if len(f) != 3 || !strings.EqualFold(f[0], device) || !strings.EqualFold("0x"+strings.TrimSpace(f[1]), revision) {
			continue
		}
		name := strings.TrimSpace(f[2])
		if name != "" && !strings.HasPrefix(name, "AMD ") && !strings.HasPrefix(name, "ATI ") {
			name = "AMD " + name
		}
		return name
	}
	return ""
}

// NvidiaQuery is what nvidia-smi is asked, which parseNvidia reads.
var NvidiaQuery = []string{
	"--query-gpu=pci.bus_id,name,utilization.gpu,memory.used,memory.total,power.draw,temperature.gpu", "--format=csv,noheader,nounits",
}

type nvidiaCard struct {
	addr string
	GPU
}

// nvidiaSMI runs nvidia-smi in the background, one at a time, since it can take
// seconds, and hang for good when the driver does.
type nvidiaSMI struct {
	mu      sync.Mutex
	running bool
	started time.Time
	cards   []nvidiaCard
	at      time.Time
}

// read returns what nvidia-smi said last, and runs it again if that was
// started longer than every ago.
func (n *nvidiaSMI) read(ctx context.Context, run func(context.Context) (string, error), now time.Time, every time.Duration) []nvidiaCard {
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.running && (n.started.IsZero() || now.Sub(n.started) >= every) {
		n.running, n.started = true, now
		go func() {
			ctx, cancel := context.WithTimeout(ctx, nvidiaTimeout)
			defer cancel()
			text, err := run(ctx)
			n.mu.Lock()
			defer n.mu.Unlock()
			n.running = false
			// Without a start, a GPU fell asleep meanwhile.
			if err == nil && !n.started.IsZero() {
				n.cards, n.at = parseNvidia(text), n.started
			}
		}()
	}
	if now.Sub(n.at) > nvidiaKeep {
		return nil
	}
	return n.cards
}

// forget drops what nvidia-smi said, as a GPU is asleep.
func (n *nvidiaSMI) forget() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.cards, n.started = nil, time.Time{}
}

// parseNvidia reads the answer to NvidiaQuery, a line for each GPU. What a GPU
// doesn't have is in brackets, such as [N/A].
func parseNvidia(text string) []nvidiaCard {
	var out []nvidiaCard
	for line := range strings.Lines(text) {
		f := strings.Split(strings.TrimSpace(line), ", ")
		if len(f) != 7 || len(f[0]) < 12 {
			continue
		}
		num := func(i int) *float64 {
			v, err := strconv.ParseFloat(f[i], 64)
			if err != nil || v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
				return nil
			}
			return &v
		}
		// The address has 8 digits for the domain, and Linux has 4.
		c := nvidiaCard{addr: strings.ToLower(f[0][len(f[0])-12:])}
		c.Name, c.Usage, c.Temp = f[1], num(2), num(6)
		if used, total := num(3), num(4); used != nil && total != nil && *total > 0 {
			const mib = 1 << 20
			c.Mem = &Usage{Used: uint64(min(*used, *total)) * mib, Total: uint64(*total) * mib}
		}
		if p := num(5); p != nil {
			c.Power = new(math.Trunc(*p*10) / 10)
		}
		out = append(out, c)
	}
	return out
}
