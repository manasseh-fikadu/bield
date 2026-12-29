package demo

import (
	"math"
	"strings"
	"time"

	"github.com/manasseh-fikadu/bield/internal/store"
)

// A reading is what a machine was doing at one moment. All of its values
// come from the machine and the time, so the history Bield starts with and
// the readings that follow it are one line.
type reading struct {
	// cpu, mem and disk are percentages.
	cpu, mem, disk float64
	load           [3]float64
	// rx and tx are bytes per second.
	rx, tx float64
	// temp is in degrees, or 0 if the machine has no sensor.
	temp float64
	// battery is a percentage, and charging says whether it's filling.
	battery  float64
	charging bool
}

// seed returns a number that tells the machine's noise from the others'.
func (m *machine) seed(salt uint64) uint64 {
	return mix(uint64(m.index)*7919 + salt) //nolint:gosec // G115: a machine number is small.
}

// disksAt returns how full the machine's other disks are at t. They fill and
// empty by a few percent, over days.
func (m *machine) disksAt(t time.Time) []store.DiskUse {
	var out []store.DiskUse
	for i, d := range m.disks {
		used := d.used + 2*wave(m.seed(20+uint64(i)), t, 30*time.Hour)
		out = append(out, store.DiskUse{Mount: d.mount, Used: clamp(used, 1, 99.5)})
	}
	return out
}

// drivesAt returns what the machine reads from and writes to its drives at t,
// when it is doing r. Most of it follows the network and the CPU, and the first
// drive does the most.
func (m *machine) drivesAt(t time.Time, r reading) []store.DriveIO {
	if m.exporter {
		return nil // Bield doesn't read disk I/O from a node_exporter
	}
	names := m.drives
	if names == nil {
		names = []string{"sda"}
		if m.os == "macOS" {
			names = []string{"disk0"}
		}
	}
	var out []store.DriveIO
	for i, name := range names {
		share := 1 / float64(1+i)
		read := (0.5*r.tx + 12e3*r.cpu) * math.Max(0.05, 1+0.8*wave(m.seed(30+uint64(i)), t, 15*time.Minute))
		write := (0.7*r.rx + 20e3*r.cpu) * math.Max(0.05, 1+0.5*wave(m.seed(40+uint64(i)), t, 9*time.Minute))
		out = append(out, store.DriveIO{Drive: name, Read: share * read, Write: share * write})
	}
	return out
}

// sensorsAt returns what the temperature sensors and fans of a Linux machine
// say at t, when it is doing r. The fans follow the CPU, and the drives barely.
func (m *machine) sensorsAt(t time.Time, r reading) []store.SensorValue {
	if r.temp <= 0 || m.os != "linux" {
		return nil
	}
	temp := func(name string, v float64) store.SensorValue {
		return store.SensorValue{Kind: store.SensorTemp, Sensor: name, Value: math.Round(v*10) / 10}
	}
	cpu := "CPU Package id 0"
	if m.arch == "aarch64" {
		cpu = "CPU"
	}
	out := []store.SensorValue{temp(cpu, r.temp)}
	for i, name := range m.drives {
		if nvme, _, ok := strings.Cut(name, "n1"); ok {
			name = nvme
		}
		out = append(out, temp(name, 34+2*float64(i)+0.03*r.cpu+1.5*wave(m.seed(50+uint64(i)), t, 50*time.Minute)))
	}
	for i, name := range m.fans {
		rpm := (700 + 250*float64(i) + 9*r.cpu) * (1 + 0.02*wave(m.seed(60+uint64(i)), t, 6*time.Minute))
		out = append(out, store.SensorValue{Kind: store.SensorFan, Sensor: name, Value: math.Round(rpm)})
	}
	if len(m.fans) > 0 {
		out = append(out, temp("nct6798 SYSTIN", 31+0.05*r.cpu+wave(m.seed(70), t, 2*time.Hour)))
	}
	return out
}

// gpusAt returns what the machine's GPUs do at t, when it is doing r. The first
// one runs models now and then, and keeps one loaded.
func (m *machine) gpusAt(t time.Time, r reading) []store.GPUValue {
	var out []store.GPUValue
	for i, g := range m.gpus {
		busy := clamp(0.4*r.cpu+3*wave(m.seed(80+uint64(i)), t, 5*time.Minute), 0, 100)
		if i == 0 {
			busy = clamp(busy+110*(wave(m.seed(90), t, 25*time.Minute)-0.25), 1, 98)
		}
		busy = math.Round(busy)
		v := store.GPUValue{GPU: g.name, Usage: &busy, Temp: new(math.Round(38 + 0.32*busy))}
		if g.gb > 0 {
			v.Mem = new(clamp(58+0.12*busy+2*wave(m.seed(100+uint64(i)), t, 40*time.Minute), 0, 100))
		}
		if g.watts > 0 {
			v.Power = new(math.Round(g.watts*(0.08+0.9*busy/100)*10) / 10)
		}
		out = append(out, v)
	}
	return out
}

// at works out what the machine is doing at t. start is when the demo
// started, which its incidents are measured from.
func (m *machine) at(t, start time.Time) reading {
	r := reading{}
	day := daily(t, m.peak)
	r.cpu = m.cpu + m.cpuSwing*day + m.cpuSwing*0.5*wave(m.seed(1), t, 7*time.Minute)
	if m.bursty {
		// Now and then it works hard for a few minutes.
		r.cpu += m.cpuSwing * 2.5 * math.Max(0, wave(m.seed(2), t, 40*time.Minute)-0.55)
	}
	r.mem = m.mem + m.memSwing*day + m.memSwing*0.6*wave(m.seed(3), t, 25*time.Minute)
	r.disk = m.disk + m.diskPerDay*t.Sub(start).Hours()/24 + 0.05*wave(m.seed(4), t, 3*time.Hour)

	for _, in := range m.incidents {
		from, to := start.Add(in.from), start.Add(in.to)
		if t.Before(from) || t.After(to) {
			continue
		}
		var strength float64
		if in.ramp {
			strength = t.Sub(from).Seconds() / to.Sub(from).Seconds()
		} else {
			// Even a spike has soft edges.
			edge := math.Min(t.Sub(from).Minutes(), to.Sub(t).Minutes())
			strength = clamp(edge/5, 0.3, 1)
		}
		r.cpu += in.cpu * strength * (0.85 + 0.15*wave(m.seed(5), t, 2*time.Minute))
		r.mem += in.mem * strength
		r.disk += in.disk * strength
	}
	r.cpu, r.mem, r.disk = clamp(r.cpu, 0.3, 100), clamp(r.mem, 1, 99), clamp(r.disk, 1, 99.5)

	// The load average follows the CPU, slowly.
	cores := float64(max(m.cores, 1))
	for i, span := range []time.Duration{0, 2 * time.Minute, 7 * time.Minute} {
		c := r.cpu
		if span > 0 {
			c = m.cpu + m.cpuSwing*daily(t.Add(-span), m.peak) + m.cpuSwing*0.5*wave(m.seed(1), t.Add(-span), 7*time.Minute)
		}
		r.load[i] = math.Max(0.01, clamp(c, 0, 100)/100*cores*(0.9+0.2*wave(m.seed(6), t, 9*time.Minute)))
	}

	busy := 0.25 + 1.05*day
	r.rx = m.rx * busy * math.Max(0.05, 1+0.6*wave(m.seed(7), t, 11*time.Minute))
	r.tx = m.tx * busy * math.Max(0.05, 1+0.6*wave(m.seed(8), t, 13*time.Minute))
	if m.temp > 0 {
		r.temp = m.temp + 0.25*r.cpu + 1.5*wave(m.seed(9), t, 17*time.Minute)
	}
	if m.battery {
		// It drains for eight hours and fills for three, over and over.
		const drain, fill = 8 * time.Hour, 3 * time.Hour
		phase := time.Duration(t.UnixNano()+int64(m.seed(10)%uint64(drain+fill))) % (drain + fill)
		if phase < drain {
			r.battery = 100 - 78*phase.Seconds()/drain.Seconds()
		} else {
			r.battery = 22 + 78*(phase-drain).Seconds()/fill.Seconds()
			r.charging = true
		}
	}
	return r
}
