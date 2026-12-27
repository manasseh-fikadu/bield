// Package agents keeps what Bield's agents report. The agent is a shell
// script in agent/ that sends a heartbeat with its machine's metrics every 15
// seconds. A Registry checks each heartbeat, keeps each device's latest
// report, and stores it, so Bield still knows the device after a restart.
package agents

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/manasseh-fikadu/bield/internal/hostmetrics"
	"github.com/manasseh-fikadu/bield/internal/store"
)

const (
	// StaleAfter is how long an agent can go without a heartbeat before it
	// counts as stopped, six times the interval it sends them at.
	StaleAfter = 90 * time.Second
	// saveEvery is how often a device's latest report is stored, besides
	// when its agent's version changes.
	saveEvery = time.Minute
	// maxRateGap is the longest time between two heartbeats that network
	// rates are worked out over.
	maxRateGap = 10 * time.Minute
)

// Limits on what an agent can report.
const (
	maxText    = 120
	maxShort   = 32
	maxBytes   = 1 << 60 // an exabyte
	maxCores   = 4096
	maxLoad    = 1e6
	maxProcs   = 1e7
	maxUptime  = 100 * 365 * 24 * time.Hour
	maxTempAbs = 1000
	maxRPM     = 1_000_000
	maxWatts   = 100_000
	// An array of Linux's has at most 1920 drives.
	maxArrayDrives = 4096
	maxFailed      = 16
)

// ErrVersion means a heartbeat isn't in a format Bield knows.
var ErrVersion = errors.New("this heartbeat's format isn't one Bield knows; reinstall the agent")

// A Heartbeat is what the agent sends to POST /api/agent/heartbeat. Anyone
// with the agents' token can send one, so Record checks every value, and a
// value of the wrong type counts as missing.
type Heartbeat struct {
	// V is the heartbeat's format, which must be 1.
	V            int  `json:"v"`
	AgentVersion text `json:"agentVersion"`
	// PreviousVersion is the version from before the agent's last update, if
	// the machine still has it. Agents older than 1.9.1 leave it out.
	PreviousVersion text    `json:"previousVersion"`
	Hostname        text    `json:"hostname"`
	OSVersion       text    `json:"osVersion"`
	Kernel          text    `json:"kernel"`
	Model           text    `json:"model"`
	Arch            text    `json:"arch"`
	Metrics         metrics `json:"metrics"`
	// Usage is the machine's processes, which package usage reads.
	Usage json.RawMessage `json:"usage"`
	// Threads is the states of the coding tools' live threads, which package
	// threads reads. Agents older than threads leave it out.
	Threads json.RawMessage `json:"threads"`
	// Inference is the hash of the last report of model runners, which
	// package inference reads. It's there only while finding them is on.
	Inference json.RawMessage `json:"inference"`
}

type metrics struct {
	CPU       number   `json:"cpu"`
	Cores     number   `json:"cores"`
	Load      []number `json:"load"`
	MemUsed   number   `json:"memUsed"`
	MemTotal  number   `json:"memTotal"`
	SwapUsed  number   `json:"swapUsed"`
	SwapTotal number   `json:"swapTotal"`
	DiskUsed  number   `json:"diskUsed"`
	DiskTotal number   `json:"diskTotal"`
	// Disks are the machine's other disks. Agents older than 1.9.0 leave them
	// out.
	Disks disks `json:"disks"`
	// Drives are what the machine read from and wrote to its physical drives
	// since it booted. They came with Disks.
	Drives     drives `json:"drives"`
	NetRxTotal number `json:"netRxTotal"`
	NetTxTotal number `json:"netTxTotal"`
	Temp       number `json:"temp"`
	// Sensors and Fans are a Linux machine's temperature sensors and fans.
	// They came with Disks.
	Sensors sensors `json:"sensors"`
	Fans    fans    `json:"fans"`
	// GPUs are a Linux machine's GPUs. They came with Disks.
	GPUs gpus `json:"gpus"`
	// MDStat is the lines of a Linux machine's /proc/mdstat, which say how its
	// RAID arrays are, and ZFS the states of its ZFS pools. They came with
	// Disks.
	MDStat lines `json:"mdstat"`
	ZFS    pools `json:"zfs"`
	// SMART is the report about a Linux machine's drives that root writes once
	// an hour, if someone set that up. It came with Disks.
	SMART   json.RawMessage `json:"smart"`
	Battery *battery        `json:"battery"`
	Uptime  number          `json:"uptime"`
	Procs   number          `json:"procs"`
}

type battery struct {
	Pct      number `json:"pct"`
	Charging flag   `json:"charging"`
	OnAC     flag   `json:"onAc"`
}

type disk struct {
	Mount text   `json:"mount"`
	Used  number `json:"used"`
	Total number `json:"total"`
}

// disks is a JSON value that counts only if it's a list of disks.
type disks []disk

func (d *disks) UnmarshalJSON(b []byte) error {
	var list []disk
	if json.Unmarshal(b, &list) == nil {
		*d = list
	}
	return nil
}

type drive struct {
	Name  text   `json:"name"`
	Read  number `json:"read"`
	Write number `json:"write"`
}

// drives is a JSON value that counts only if it's a list of drives.
type drives []drive

func (d *drives) UnmarshalJSON(b []byte) error {
	var list []drive
	if json.Unmarshal(b, &list) == nil {
		*d = list
	}
	return nil
}

type sensor struct {
	Name text   `json:"name"`
	Temp number `json:"temp"`
}

// sensors is a JSON value that counts only if it's a list of sensors.
type sensors []sensor

func (d *sensors) UnmarshalJSON(b []byte) error {
	var list []sensor
	if json.Unmarshal(b, &list) == nil {
		*d = list
	}
	return nil
}

type fan struct {
	Name text   `json:"name"`
	RPM  number `json:"rpm"`
}

// fans is a JSON value that counts only if it's a list of fans.
type fans []fan

func (d *fans) UnmarshalJSON(b []byte) error {
	var list []fan
	if json.Unmarshal(b, &list) == nil {
		*d = list
	}
	return nil
}

type gpu struct {
	Name     text   `json:"name"`
	Usage    number `json:"usage"`
	MemUsed  number `json:"memUsed"`
	MemTotal number `json:"memTotal"`
	Power    number `json:"power"`
	Temp     number `json:"temp"`
	Asleep   flag   `json:"asleep"`
}

// gpus is a JSON value that counts only if it's a list of GPUs.
type gpus []gpu

func (d *gpus) UnmarshalJSON(b []byte) error {
	var list []gpu
	if json.Unmarshal(b, &list) == nil {
		*d = list
	}
	return nil
}

// lines is a JSON value that counts only if it's a list of strings.
type lines []string

func (l *lines) UnmarshalJSON(b []byte) error {
	var list []string
	if json.Unmarshal(b, &list) == nil {
		*l = list
	}
	return nil
}

type pool struct {
	Name  text `json:"name"`
	State text `json:"state"`
}

// pools is a JSON value that counts only if it's a list of pools.
type pools []pool

func (p *pools) UnmarshalJSON(b []byte) error {
	var list []pool
	if json.Unmarshal(b, &list) == nil {
		*p = list
	}
	return nil
}

// number is a JSON value that counts only if it's a number.
type number struct{ v *float64 }

func (n *number) UnmarshalJSON(b []byte) error {
	// Unmarshal takes null as a float64 without an error, and leaves it 0.
	var f *float64
	if json.Unmarshal(b, &f) == nil {
		n.v = f
	}
	return nil
}

// text is a JSON value that counts only if it's a string.
type text string

func (t *text) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*t = text(s)
	}
	return nil
}

// flag is a JSON value that's true only if it's true.
type flag bool

func (f *flag) UnmarshalJSON(b []byte) error {
	*f = string(b) == "true"
	return nil
}

// A Report is what Bield knows of a device from its agent.
type Report struct {
	// ReceivedAt is when the latest heartbeat arrived, by Bield's clock.
	ReceivedAt time.Time
	// Version is the agent's version, such as 1.2.0.
	Version string
	// Previous is the version it can go back to, or "".
	Previous string
	// Sample is the machine's metrics. Its At is ReceivedAt.
	Sample hostmetrics.Sample
	Info   hostmetrics.Info
	// Battery is nil if the machine has none.
	Battery *Battery
}

// Battery is how charged a machine's battery is.
type Battery struct {
	Percent float64
	// Charging reports whether the battery is charging, and OnAC whether
	// the machine runs on mains power.
	Charging, OnAC bool
}

// Stale reports whether the agent stopped sending heartbeats by now.
func (r Report) Stale(now time.Time) bool { return now.Sub(r.ReceivedAt) > StaleAfter }

// A Registry keeps the latest Report of each device's agent. It's safe for
// concurrent use.
type Registry struct {
	st      *store.Store
	log     *slog.Logger
	changes chan struct{}
	// window is how far back an agent's sustained CPU averages.
	window func() time.Duration

	mu     sync.Mutex
	agents map[string]*agent
	hub    Hub
}

// Hub is what Bield keeps of the agent on a machine it measures itself, whose
// metrics it doesn't take. It's zero until a heartbeat arrives, and isn't
// stored.
type Hub struct {
	ReceivedAt time.Time
	Version    string
	// Previous is the version it can go back to, or "".
	Previous string
}

type agent struct {
	report Report
	// net is the network counters of the previous heartbeat, if it had them.
	net *counters
	// drives is the counters of each drive in the previous heartbeat, by name.
	drives map[string]counters
	cpu    hostmetrics.CPUWindow
	// savedAt is when the report was last stored.
	savedAt time.Time
}

// counters are how many bytes a machine had received and sent, or read and
// written, at a time.
type counters struct {
	at      time.Time
	in, out float64
}

// since returns the bytes per second between prev and c. Counters start again
// when a machine boots or changes interfaces, so there are no rates if they
// went back, or if prev is long ago. Nor are there if they went up by more than
// a machine can move, as their rates could be infinite, which JSON can't hold.
func (c counters) since(prev counters) (in, out float64, ok bool) {
	gap := c.at.Sub(prev.at)
	if gap <= 0 || gap >= maxRateGap || c.in < prev.in || c.out < prev.out {
		return 0, 0, false
	}
	in, out = (c.in-prev.in)/gap.Seconds(), (c.out-prev.out)/gap.Seconds()
	if max(in, out) > maxBytes {
		return 0, 0, false
	}
	return in, out, true
}

// NewRegistry returns a Registry that stores reports in st.
func NewRegistry(st *store.Store, log *slog.Logger) *Registry {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Registry{
		st: st, log: log, changes: make(chan struct{}, 1), agents: map[string]*agent{},
		window: func() time.Duration { return hostmetrics.DefaultWindow },
	}
}

// SetWindow makes the registry average each agent's CPU over the span that
// window returns, up to hostmetrics.MaxWindow, as heartbeats come in. Call it
// before the first heartbeat.
func (r *Registry) SetWindow(window func() time.Duration) { r.window = window }

// Load reads the reports the store kept, so Bield knows the devices before
// their agents report again. A report it can't read is skipped.
func (r *Registry) Load(ctx context.Context) error {
	records, err := r.st.Agents(ctx)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rec := range records {
		var s saved
		if err := json.Unmarshal(rec.Report, &s); err != nil {
			r.log.Warn("read an agent's stored report", "device", rec.DeviceID, "error", err)
			continue
		}
		r.agents[rec.DeviceID] = &agent{report: s.report(rec.ReceivedAt), savedAt: rec.ReceivedAt}
	}
	return nil
}

// Changes receives a value after each heartbeat, and when an agent is
// forgotten. Only one goroutine should receive from it.
func (r *Registry) Changes() <-chan struct{} { return r.changes }

// Reports returns the latest report of each device's agent, by device ID.
func (r *Registry) Reports() map[string]Report {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]Report, len(r.agents))
	for id, a := range r.agents {
		out[id] = a.report
	}
	return out
}

// Hub returns what's known of the agent on the machine Bield runs on.
func (r *Registry) Hub() Hub {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.hub
}

// RecordHub takes a heartbeat from the agent on the machine Bield runs on,
// which arrived at now.
func (r *Registry) RecordHub(hb Heartbeat, now time.Time) {
	r.mu.Lock()
	r.hub = Hub{ReceivedAt: now, Version: clean(hb.AgentVersion, maxShort), Previous: hb.previous()}
	r.mu.Unlock()
	r.changed()
}

// previous returns the version the agent can go back to, or "". While it goes
// back, that's the one it has already.
func (hb Heartbeat) previous() string {
	if hb.PreviousVersion == hb.AgentVersion {
		return ""
	}
	return clean(hb.PreviousVersion, maxShort)
}

// Record takes a heartbeat that a device's agent sent at now, and returns
// the device's report. It fails only with ErrVersion. If it can't store the
// report, it logs why and keeps it anyway.
func (r *Registry) Record(ctx context.Context, deviceID string, hb Heartbeat, now time.Time) (Report, error) {
	if hb.V != 1 {
		return Report{}, ErrVersion
	}
	// The window can come from the store, so it isn't asked for under the lock.
	window := r.window()
	r.mu.Lock()
	a := r.agents[deviceID]
	switch {
	case a == nil:
		a = &agent{}
		r.agents[deviceID] = a
		r.log.Info("an agent started reporting", "device", deviceID, "version", hb.AgentVersion)
	case a.report.Stale(now):
		r.log.Info("an agent is reporting again", "device", deviceID, "after", now.Sub(a.report.ReceivedAt).Round(time.Second))
	}
	was := a.report
	a.report = a.parse(hb, now, window)
	var (
		save    []byte
		saveErr error
	)
	if now.Sub(a.savedAt) >= saveEvery || a.report.Version != was.Version || a.report.Previous != was.Previous {
		a.savedAt = now
		save, saveErr = json.Marshal(newSaved(a.report))
	}
	report := a.report
	r.mu.Unlock()

	if saveErr != nil {
		r.log.Warn("encode an agent's report", "device", deviceID, "error", saveErr)
	}
	if save != nil {
		rec := store.AgentRecord{DeviceID: deviceID, ReceivedAt: now, Report: save}
		if err := r.st.SaveAgent(context.WithoutCancel(ctx), rec); err != nil {
			r.log.Warn("store an agent's report", "device", deviceID, "error", err)
		}
	}
	r.changed()
	return report, nil
}

// Forget drops a device's agent, which shows up again if it sends another
// heartbeat. It returns store.ErrNoAgent if the device has none.
func (r *Registry) Forget(ctx context.Context, deviceID string) error {
	r.mu.Lock()
	_, known := r.agents[deviceID]
	delete(r.agents, deviceID)
	if deviceID == store.HubID {
		r.hub = Hub{}
	}
	r.mu.Unlock()
	err := r.st.ForgetAgent(ctx, deviceID)
	if known && errors.Is(err, store.ErrNoAgent) {
		// It hadn't been stored yet.
		err = nil
	}
	if err == nil {
		r.changed()
	}
	return err
}

func (r *Registry) changed() {
	select {
	case r.changes <- struct{}{}:
	default:
	}
}

// parse checks a heartbeat that arrived at now, and works out the network's
// and the drives' rates from the counters in it and the previous one.
func (a *agent) parse(hb Heartbeat, now time.Time, window time.Duration) Report {
	m := hb.Metrics
	s := hostmetrics.Sample{At: now, CPU: percent(m.CPU), Procs: int(upTo(m.Procs, maxProcs))}
	if s.CPU != nil {
		a.cpu.Add(now, *s.CPU)
	}
	s.CPUSustained = a.cpu.Average(now, window)
	if len(m.Load) == 3 && m.Load[0].v != nil && m.Load[1].v != nil && m.Load[2].v != nil {
		s.Load = &[3]float64{upTo(m.Load[0], maxLoad), upTo(m.Load[1], maxLoad), upTo(m.Load[2], maxLoad)}
	}
	if u := usage(m.MemUsed, m.MemTotal); u != nil {
		s.Mem = *u
	}
	s.Swap = usage(m.SwapUsed, m.SwapTotal)
	s.Disk = usage(m.DiskUsed, m.DiskTotal)
	s.Disks = otherDisks(m.Disks)
	if t := m.Temp.v; t != nil && math.Abs(*t) <= maxTempAbs {
		s.Temp = t
	}
	s.Sensors, s.Fans, s.GPUs = temperatures(m.Sensors), fanSpeeds(m.Fans), graphics(m.GPUs)
	s.Arrays = arrays(m.MDStat, m.ZFS)
	s.Health = hostmetrics.ParseHealth(m.SMART, now)
	for i := range s.Health {
		d := &s.Health[i]
		d.Name, d.Model = clean(text(d.Name), maxShort), clean(text(d.Model), maxText)
	}
	s.Uptime = time.Duration(upTo(m.Uptime, maxUptime.Seconds())) * time.Second

	rx, tx := m.NetRxTotal.v, m.NetTxTotal.v
	if rx != nil && tx != nil && *rx >= 0 && *tx >= 0 {
		cur := counters{at: now, in: *rx, out: *tx}
		if a.net != nil {
			if rxRate, txRate, ok := cur.since(*a.net); ok {
				s.NetRx, s.NetTx = &rxRate, &txRate
			}
		}
		a.net = &cur
	} else {
		a.net = nil
	}
	s.Drives = a.driveRates(m.Drives, now)

	report := Report{
		ReceivedAt: now,
		Version:    clean(hb.AgentVersion, maxShort),
		Previous:   hb.previous(),
		Sample:     s,
		Info: hostmetrics.Info{
			Hostname:  clean(hb.Hostname, maxText),
			OSVersion: clean(hb.OSVersion, maxText),
			Kernel:    clean(hb.Kernel, maxText),
			Model:     clean(hb.Model, maxText),
			Arch:      clean(hb.Arch, maxShort),
			Cores:     int(upTo(m.Cores, maxCores)),
		},
	}
	if b := m.Battery; b != nil {
		if pct := percent(b.Pct); pct != nil {
			report.Battery = &Battery{Percent: *pct, Charging: bool(b.Charging), OnAC: bool(b.OnAC)}
		}
	}
	return report
}

// driveRates returns the bytes per second read from and written to the drives
// in a heartbeat that arrived at now, by name, and keeps their counters for the
// next one.
func (a *agent) driveRates(list []drive, now time.Time) []hostmetrics.Drive {
	prev := a.drives
	a.drives = map[string]counters{}
	var out []hostmetrics.Drive
	for _, d := range list {
		name := clean(d.Name, maxShort)
		if _, dup := a.drives[name]; dup || name == "" || d.Read.v == nil || d.Write.v == nil || len(a.drives) == hostmetrics.MaxDrives {
			continue
		}
		cur := counters{at: now, in: max(0, *d.Read.v), out: max(0, *d.Write.v)}
		a.drives[name] = cur
		if p, ok := prev[name]; ok {
			if read, write, ok := cur.since(p); ok {
				out = append(out, hostmetrics.Drive{Name: name, Read: read, Write: write})
			}
		}
	}
	slices.SortFunc(out, func(a, b hostmetrics.Drive) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// percent returns n as a percentage from 0 to 100, or nil if it's missing.
func percent(n number) *float64 {
	if n.v == nil {
		return nil
	}
	p := upTo(n, 100)
	return &p
}

// usage returns how much of something is used, if the total is known.
func usage(used, total number) *hostmetrics.Usage {
	if total.v == nil || *total.v <= 0 {
		return nil
	}
	t := uint64(upTo(total, maxBytes))
	return &hostmetrics.Usage{Used: min(t, uint64(upTo(used, maxBytes))), Total: t}
}

// otherDisks returns the disks of a heartbeat that have a mount point and a
// size, by mount point, each once.
func otherDisks(list []disk) []hostmetrics.Disk {
	var out []hostmetrics.Disk
	for _, d := range list {
		mount, u := clean(d.Mount, maxText), usage(d.Used, d.Total)
		if mount == "" || u == nil || slices.ContainsFunc(out, func(o hostmetrics.Disk) bool { return o.Mount == mount }) {
			continue
		}
		if out = append(out, hostmetrics.Disk{Mount: mount, Usage: *u}); len(out) == hostmetrics.MaxDisks {
			break
		}
	}
	slices.SortFunc(out, func(a, b hostmetrics.Disk) int { return strings.Compare(a.Mount, b.Mount) })
	return out
}

// temperatures returns the temperature sensors of a heartbeat that have a name
// and a value, by name, each once.
func temperatures(list []sensor) []hostmetrics.Sensor {
	var out []hostmetrics.Sensor
	for _, v := range list {
		name, t := clean(v.Name, maxText), v.Temp.v
		if name == "" || t == nil || math.Abs(*t) > maxTempAbs || slices.ContainsFunc(out, func(o hostmetrics.Sensor) bool { return o.Name == name }) {
			continue
		}
		if out = append(out, hostmetrics.Sensor{Name: name, Temp: *t}); len(out) == hostmetrics.MaxSensors {
			break
		}
	}
	slices.SortFunc(out, func(a, b hostmetrics.Sensor) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// fanSpeeds returns the fans of a heartbeat as temperatures does its sensors.
func fanSpeeds(list []fan) []hostmetrics.Fan {
	var out []hostmetrics.Fan
	for _, v := range list {
		name := clean(v.Name, maxText)
		if name == "" || v.RPM.v == nil || slices.ContainsFunc(out, func(o hostmetrics.Fan) bool { return o.Name == name }) {
			continue
		}
		if out = append(out, hostmetrics.Fan{Name: name, RPM: upTo(v.RPM, maxRPM)}); len(out) == hostmetrics.MaxFans {
			break
		}
	}
	slices.SortFunc(out, func(a, b hostmetrics.Fan) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// graphics returns the GPUs of a heartbeat that have a name, in its order, each
// once.
func graphics(list []gpu) []hostmetrics.GPU {
	var out []hostmetrics.GPU
	for _, v := range list {
		name := clean(v.Name, maxText)
		if name == "" || slices.ContainsFunc(out, func(o hostmetrics.GPU) bool { return o.Name == name }) {
			continue
		}
		g := hostmetrics.GPU{Name: name, Usage: percent(v.Usage), Mem: usage(v.MemUsed, v.MemTotal), Asleep: bool(v.Asleep)}
		if v.Power.v != nil {
			g.Power = new(upTo(v.Power, maxWatts))
		}
		if t := v.Temp.v; t != nil && math.Abs(*t) <= maxTempAbs {
			g.Temp = t
		}
		if out = append(out, g); len(out) == hostmetrics.MaxGPUs {
			break
		}
	}
	return out
}

// arrays returns the RAID arrays and ZFS pools of a heartbeat, each once.
func arrays(mdstat []string, zfs []pool) []hostmetrics.Array {
	var out []hostmetrics.Array
	add := func(a hostmetrics.Array) {
		if !slices.ContainsFunc(out, func(o hostmetrics.Array) bool {
			return o.Name == a.Name && (o.Level == hostmetrics.LevelZFS) == (a.Level == hostmetrics.LevelZFS)
		}) {
			out = append(out, a)
		}
	}
	for _, a := range hostmetrics.MDArrays(mdstat) {
		a.Name, a.Level, a.Drives = clean(text(a.Name), maxShort), clean(text(a.Level), maxShort), min(a.Drives, maxArrayDrives)
		a.Missing = min(a.Missing, a.Drives)
		a.Failed = a.Failed[:min(len(a.Failed), maxFailed)]
		for i, name := range a.Failed {
			a.Failed[i] = clean(text(name), maxShort)
		}
		if p := a.Progress; p != nil {
			*p = min(*p, 100)
		}
		add(a)
	}
	for _, p := range zfs {
		if a, ok := hostmetrics.ZFSPool(clean(p.Name, maxText), string(p.State)); ok {
			add(a)
		}
	}
	return hostmetrics.SortArrays(out)
}

// upTo returns n between 0 and most, or 0 if it's missing.
func upTo(n number, most float64) float64 {
	if n.v == nil {
		return 0
	}
	return min(most, max(0, *n.v))
}

// clean returns t on one line, trimmed and cut to at most n characters.
func clean(t text, n int) string {
	s := strings.TrimSpace(strings.Join(strings.FieldsFunc(string(t), unicode.IsControl), " "))
	if r := []rune(s); len(r) > n {
		s = strings.TrimSpace(string(r[:n]))
	}
	return s
}

// saved is a Report as the store keeps it. The network's and the drives' rates
// and sustained CPU aren't kept, since they're out of date by the time anyone reads them.
type saved struct {
	Version  string        `json:"version"`
	Previous string        `json:"previous,omitempty"`
	CPU      *float64      `json:"cpu,omitempty"`
	Load     *[3]float64   `json:"load,omitempty"`
	Procs    int           `json:"procs,omitempty"`
	Mem      *savedUsage   `json:"mem,omitempty"`
	Swap     *savedUsage   `json:"swap,omitempty"`
	Disk     *savedUsage   `json:"disk,omitempty"`
	Disks    []savedDisk   `json:"disks,omitempty"`
	Temp     *float64      `json:"temp,omitempty"`
	Sensors  []savedSensor `json:"sensors,omitempty"`
	Fans     []savedFan    `json:"fans,omitempty"`
	GPUs     []savedGPU    `json:"gpus,omitempty"`
	Arrays   []savedArray  `json:"arrays,omitempty"`
	Health   []savedHealth `json:"health,omitempty"`
	Uptime   int64         `json:"uptime,omitempty"` // seconds
	Battery  *savedBattery `json:"battery,omitempty"`
	Hostname string        `json:"hostname,omitempty"`
	OS       string        `json:"osVersion,omitempty"`
	Kernel   string        `json:"kernel,omitempty"`
	Model    string        `json:"model,omitempty"`
	Arch     string        `json:"arch,omitempty"`
	Cores    int           `json:"cores,omitempty"`
}

type savedUsage struct {
	Used  uint64 `json:"used"`
	Total uint64 `json:"total"`
}

type savedDisk struct {
	Mount string `json:"mount"`
	savedUsage
}

type savedSensor struct {
	Name string  `json:"name"`
	Temp float64 `json:"temp"`
}

type savedFan struct {
	Name string  `json:"name"`
	RPM  float64 `json:"rpm"`
}

type savedGPU struct {
	Name   string      `json:"name"`
	Usage  *float64    `json:"usage,omitempty"`
	Mem    *savedUsage `json:"mem,omitempty"`
	Power  *float64    `json:"power,omitempty"`
	Temp   *float64    `json:"temp,omitempty"`
	Asleep bool        `json:"asleep,omitempty"`
}

type savedArray struct {
	Name     string                  `json:"name"`
	Level    string                  `json:"level,omitempty"`
	State    hostmetrics.ArrayState  `json:"state"`
	Drives   int                     `json:"drives,omitempty"`
	Missing  int                     `json:"missing,omitempty"`
	Failed   []string                `json:"failed,omitempty"`
	Action   hostmetrics.ArrayAction `json:"action,omitempty"`
	Progress *float64                `json:"progress,omitempty"`
	ZFS      string                  `json:"zfs,omitempty"`
}

type savedHealth struct {
	Name          string    `json:"name"`
	Model         string    `json:"model,omitempty"`
	At            time.Time `json:"at"`
	Asleep        bool      `json:"asleep,omitempty"`
	Passed        *bool     `json:"passed,omitempty"`
	Temp          *float64  `json:"temp,omitempty"`
	Hours         *float64  `json:"hours,omitempty"`
	Used          *float64  `json:"used,omitempty"`
	Spare         *float64  `json:"spare,omitempty"`
	SpareMin      *float64  `json:"spareMin,omitempty"`
	Warning       *float64  `json:"warning,omitempty"`
	MediaErrors   *float64  `json:"mediaErrors,omitempty"`
	Reallocated   *float64  `json:"reallocated,omitempty"`
	Pending       *float64  `json:"pending,omitempty"`
	Uncorrectable *float64  `json:"uncorrectable,omitempty"`
}

type savedBattery struct {
	Percent  float64 `json:"percent"`
	Charging bool    `json:"charging,omitempty"`
	OnAC     bool    `json:"onAc,omitempty"`
}

func newSaved(r Report) saved {
	s := r.Sample
	out := saved{
		Version: r.Version, Previous: r.Previous, CPU: s.CPU, Load: s.Load, Procs: s.Procs, Temp: s.Temp,
		Swap: saveUsage(s.Swap), Disk: saveUsage(s.Disk), Uptime: int64(s.Uptime / time.Second),
		Hostname: r.Info.Hostname, OS: r.Info.OSVersion, Kernel: r.Info.Kernel, Model: r.Info.Model,
		Arch: r.Info.Arch, Cores: r.Info.Cores,
	}
	if s.Mem.Total > 0 {
		out.Mem = saveUsage(&s.Mem)
	}
	for _, d := range s.Disks {
		out.Disks = append(out.Disks, savedDisk{d.Mount, savedUsage(d.Usage)})
	}
	for _, v := range s.Sensors {
		out.Sensors = append(out.Sensors, savedSensor(v))
	}
	for _, v := range s.Fans {
		out.Fans = append(out.Fans, savedFan(v))
	}
	for _, v := range s.GPUs {
		out.GPUs = append(out.GPUs, savedGPU{v.Name, v.Usage, (*savedUsage)(v.Mem), v.Power, v.Temp, v.Asleep})
	}
	for _, v := range s.Arrays {
		out.Arrays = append(out.Arrays, savedArray(v))
	}
	for _, v := range s.Health {
		out.Health = append(out.Health, savedHealth(v))
	}
	if b := r.Battery; b != nil {
		out.Battery = &savedBattery{Percent: b.Percent, Charging: b.Charging, OnAC: b.OnAC}
	}
	return out
}

func saveUsage(u *hostmetrics.Usage) *savedUsage {
	if u == nil {
		return nil
	}
	return &savedUsage{Used: u.Used, Total: u.Total}
}

func (s saved) report(at time.Time) Report {
	usage := func(u *savedUsage) *hostmetrics.Usage {
		if u == nil {
			return nil
		}
		return &hostmetrics.Usage{Used: u.Used, Total: u.Total}
	}
	r := Report{
		ReceivedAt: at,
		Version:    s.Version,
		Previous:   s.Previous,
		Sample: hostmetrics.Sample{
			At: at, CPU: s.CPU, Load: s.Load, Procs: s.Procs, Temp: s.Temp,
			Swap: usage(s.Swap), Disk: usage(s.Disk), Uptime: time.Duration(s.Uptime) * time.Second,
		},
		Info: hostmetrics.Info{
			Hostname: s.Hostname, OSVersion: s.OS, Kernel: s.Kernel, Model: s.Model, Arch: s.Arch, Cores: s.Cores,
		},
	}
	if m := usage(s.Mem); m != nil {
		r.Sample.Mem = *m
	}
	for _, d := range s.Disks {
		r.Sample.Disks = append(r.Sample.Disks, hostmetrics.Disk{Mount: d.Mount, Usage: hostmetrics.Usage(d.savedUsage)})
	}
	for _, v := range s.Sensors {
		r.Sample.Sensors = append(r.Sample.Sensors, hostmetrics.Sensor(v))
	}
	for _, v := range s.Fans {
		r.Sample.Fans = append(r.Sample.Fans, hostmetrics.Fan(v))
	}
	for _, v := range s.GPUs {
		r.Sample.GPUs = append(r.Sample.GPUs, hostmetrics.GPU{Name: v.Name, Usage: v.Usage, Mem: (*hostmetrics.Usage)(v.Mem), Power: v.Power, Temp: v.Temp, Asleep: v.Asleep})
	}
	for _, v := range s.Arrays {
		r.Sample.Arrays = append(r.Sample.Arrays, hostmetrics.Array(v))
	}
	for _, v := range s.Health {
		r.Sample.Health = append(r.Sample.Health, hostmetrics.DriveHealth(v))
	}
	if b := s.Battery; b != nil {
		r.Battery = &Battery{Percent: b.Percent, Charging: b.Charging, OnAC: b.OnAC}
	}
	return r
}
