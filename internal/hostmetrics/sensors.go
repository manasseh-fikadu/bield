package hostmetrics

import (
	"io/fs"
	"math"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The most temperature sensors and fans a Sample has.
const (
	MaxSensors = 32
	MaxFans    = 16
)

// A Sensor is one of a machine's temperature sensors.
type Sensor struct {
	// Name says what it measures, such as "CPU Tctl", nvme0 or "nct6798
	// SYSTIN".
	Name string
	// Temp is in degrees Celsius.
	Temp float64
}

// A Fan is how fast one of a machine's fans turns.
type Fan struct {
	// Name is as in Sensor, such as "nct6798 fan2".
	Name string
	RPM  float64
}

// cpuChips are the drivers that say how hot a CPU is.
var cpuChips = []string{"coretemp", "k10temp", "k8temp", "zenpower", "via_cputemp", "cputemp", "cpu_thermal"}

var (
	nvmeName  = regexp.MustCompile(`^nvme[0-9]+`)
	coreLabel = regexp.MustCompile(`^Core [0-9]`)
)

// sensors reads the temperature sensors and fans in /sys/class/hwmon, by name,
// and how hot the CPU is, if a sensor says. agent.sh reads them the same way, in
// linux_sensors.
func (r *reader) sensors() (temps []Sensor, fans []Fan, cpu *float64) {
	var die *float64
	seen := map[string]int{}
	// unique numbers the later ones of the same name, such as the sensors of
	// two memory modules. It also has to count those that can't be read, or the
	// others would get their names, and their history.
	unique := func(kind, name string) string {
		seen[kind+name]++
		if n := seen[kind+name]; n > 1 {
			return name + " " + strconv.Itoa(n)
		}
		return name
	}
	chips, _ := fs.Glob(r.sys.FS, "sys/class/hwmon/hwmon*")
	for _, dir := range chips {
		driver, ok := r.line(dir + "/name")
		if !ok {
			continue
		}
		// Reading the sensors of a GPU that can go to sleep keeps it awake, or
		// wakes it. gpus has its temperature.
		_, gpu := r.gpuAbout(dir + "/device/uevent")
		rests := gpu && r.gpuCanSleep(dir+"/device")
		chip := r.chipName(dir, driver)
		first, _ := r.line(dir + "/temp1_label")
		inputs, _ := fs.Glob(r.sys.FS, dir+"/temp*_input")
		for _, input := range inputs {
			label, _ := r.line(strings.TrimSuffix(input, "_input") + "_label")
			// The package's sensor is as hot as its hottest core.
			if coreLabel.MatchString(label) && strings.HasPrefix(first, "Package id") {
				continue
			}
			switch {
			case label == "Composite":
				label = "" // the drive as a whole
			case label == "" && path.Base(input) != "temp1_input":
				label = strings.TrimSuffix(path.Base(input), "_input")
			}
			name := unique("temp ", strings.TrimSpace(chip+" "+label))
			if rests {
				continue
			}
			t, ok := r.temp(input)
			if !ok {
				continue
			}
			if chip == "CPU" {
				hottest := &cpu
				// Some of AMD's CPUs add an offset to Tctl, for the fans, and
				// have the real temperature in Tdie.
				if label == "Tdie" {
					hottest = &die
				}
				if *hottest == nil || t > **hottest {
					*hottest = &t
				}
			}
			temps = append(temps, Sensor{Name: name, Temp: t})
		}
		inputs, _ = fs.Glob(r.sys.FS, dir+"/fan*_input")
		for _, input := range inputs {
			label, _ := r.line(strings.TrimSuffix(input, "_input") + "_label")
			if label == "" {
				label = strings.TrimSuffix(path.Base(input), "_input")
			}
			name := unique("fan ", chip+" "+label)
			if rests {
				continue
			}
			rpm, ok := r.sensor(input)
			if !ok || rpm < 0 {
				continue
			}
			// A header with no fan on it reads 0 too, so a fan counts once it
			// has turned, and then also when it stops.
			if rpm > 0 {
				if r.turned == nil {
					r.turned = map[string]bool{}
				}
				r.turned[name] = true
			}
			if r.turned[name] {
				fans = append(fans, Fan{Name: name, RPM: float64(rpm)})
			}
		}
	}
	if die != nil {
		cpu = die
	}
	temps, fans = temps[:min(len(temps), MaxSensors)], fans[:min(len(fans), MaxFans)]
	slices.SortFunc(temps, func(a, b Sensor) int { return strings.Compare(a.Name, b.Name) })
	slices.SortFunc(fans, func(a, b Fan) int { return strings.Compare(a.Name, b.Name) })
	return temps, fans, cpu
}

// chipName returns what to call the chip of the hwmon folder dir and its
// driver: CPU, or the drive it's in, such as nvme0 or sda, or else the driver's
// name.
func (r *reader) chipName(dir, driver string) string {
	switch {
	case slices.Contains(cpuChips, driver):
		return "CPU"
	case driver == "nvme":
		// The device is the drive's controller, or its PCI device on kernels
		// before 5.16.
		for _, pattern := range []string{"/device/nvme[0-9]*", "/device/nvme/nvme[0-9]*"} {
			if found, _ := fs.Glob(r.sys.FS, dir+pattern); len(found) > 0 {
				return nvmeName.FindString(path.Base(found[0]))
			}
		}
	case driver == "drivetemp":
		if found, _ := fs.Glob(r.sys.FS, dir+"/device/block/*"); len(found) > 0 {
			return path.Base(found[0])
		}
	}
	return driver
}

// temp reads the degrees Celsius in a temperature sensor's input file.
func (r *reader) temp(input string) (float64, bool) {
	milli, ok := r.sensor(input)
	// A header with nothing on it reads 0, or a number that no part of a
	// machine has.
	if !ok || milli == 0 || milli < -40_000 || milli >= 125_000 {
		return 0, false
	}
	return math.Trunc(float64(milli)/100) / 10, true
}

// sensor reads the number in a sensor's input file, unless the chip says that
// the sensor is broken or missing.
func (r *reader) sensor(input string) (int64, bool) {
	if fault, _ := r.line(strings.TrimSuffix(input, "_input") + "_fault"); fault == "1" {
		return 0, false
	}
	text, ok := r.line(input)
	if !ok {
		return 0, false
	}
	v, err := strconv.ParseInt(text, 10, 32)
	return v, err == nil
}

// line returns the first line of a file, trimmed, and whether there's anything
// on it.
func (r *reader) line(name string) (string, bool) {
	text, ok := r.device(name)
	if !ok {
		return "", false
	}
	text, _, _ = strings.Cut(text, "\n")
	text = strings.TrimSpace(text)
	return text, text != ""
}

const (
	// slowRead is how long a file that can't be read takes to say so, if its
	// driver is stuck. A file that can be read takes less than a millisecond.
	slowRead = time.Second
	// slowWait is how long such a file is left alone. That doubles every time it
	// happens again, up to slowMaxWait.
	slowWait    = 30 * time.Second
	slowMaxWait = 10 * time.Minute
)

// slowFile is a file that took long to fail.
type slowFile struct {
	wait  time.Duration
	until time.Time
}

// device reads a file that a driver answers, and reports whether there was
// anything. It leaves a file alone for a while after it took long to fail: when
// AMD's driver can't reach the GPU, each read keeps a CPU core busy for seconds.
// Beszel does the same: see LICENSE-Beszel.
func (r *reader) device(name string) (string, bool) {
	start, slow := time.Now(), r.slow[name]
	if start.Before(slow.until) {
		return "", false
	}
	text, err := r.read(name)
	if err == nil && text != "" {
		delete(r.slow, name)
		return text, true
	}
	if now := time.Now(); now.Sub(start) >= slowRead {
		if r.slow == nil {
			r.slow = map[string]slowFile{}
		}
		wait := min(max(2*slow.wait, slowWait), slowMaxWait)
		r.slow[name] = slowFile{wait: wait, until: now.Add(wait)}
	}
	return "", false
}
