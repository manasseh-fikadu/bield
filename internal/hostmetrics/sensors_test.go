package hostmetrics_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/manasseh-fikadu/bield/internal/hostmetrics"
)

// hwmon returns the made-up /sys/class/hwmon in testdata, which agent.sh is
// tested with too.
func hwmon(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for line := range strings.Lines(read(t, "hwmon")) {
		name, value, _ := strings.Cut(line, " ")
		out["sys/class/hwmon/"+name] = value
	}
	return out
}

// sensorLines returns a sample's sensors and fans as lines, and Temp last. The
// lines of each are sorted, as agent.sh doesn't sort them.
func sensorLines(s *hostmetrics.Sample) string {
	var temps, fans []string
	for _, v := range s.Sensors {
		temps = append(temps, fmt.Sprintf("%s: %v°C\n", v.Name, v.Temp))
	}
	for _, v := range s.Fans {
		fans = append(fans, fmt.Sprintf("%s: %v rpm\n", v.Name, v.RPM))
	}
	slices.Sort(temps)
	slices.Sort(fans)
	return strings.Join(slices.Concat(temps, fans), "") + fmt.Sprintf("CPU: %v°C\n", *s.Temp)
}

func TestCollector_sensors(t *testing.T) {
	t.Parallel()
	sys := newFake()
	sys.change(hwmon(t))
	readings := collect(t, sys, 3, func(i int) {
		sys.change([]map[string]string{
			// A fan stops, and another turns for the first time.
			{"sys/class/hwmon/hwmon5/fan2_input": "0\n", "sys/class/hwmon/hwmon5/fan1_input": "300\n"},
			// No sensor of the CPU's, so its temperature is the hottest thermal zone's.
			{"sys/class/hwmon/hwmon3/name": "", "sys/class/hwmon/hwmon5/name": ""},
			nil,
		}[i])
	})
	if got, want := sensorLines(readings[0].Sample), read(t, "sensors"); got != want {
		t.Errorf("sensors =\n%swant\n%s", got, want)
	}
	if got, want := readings[1].Sample.Fans, []hostmetrics.Fan{
		{Name: `nct6798 Rear "case" fan`, RPM: 640}, {Name: "nct6798 fan1", RPM: 300}, {Name: "nct6798 fan2"},
	}; !slices.Equal(got, want) {
		t.Errorf("fans = %+v, want %+v", got, want)
	}
	if s := readings[2].Sample; len(s.Fans) != 0 || len(s.Sensors) != 8 || s.Temp == nil || *s.Temp != 52.5 {
		t.Errorf("without the CPU's sensor, sensors = %+v, fans = %+v, temperature = %v, want 8, none and 52.5", s.Sensors, s.Fans, s.Temp)
	}
}

// A sensor and a fan keep their names when the ones before them can't be read.
func TestCollector_sensorNames(t *testing.T) {
	t.Parallel()
	sys := newFake()
	for _, chip := range []string{"0", "1"} {
		dir := "sys/class/hwmon/hwmon" + chip
		sys.change(map[string]string{dir + "/name": "jc42\n", dir + "/temp1_input": "3" + chip + "000\n", dir + "/fan1_input": "50" + chip + "\n"})
	}
	readings := collect(t, sys, 3, func(i int) {
		sys.change([]map[string]string{
			{"sys/class/hwmon/hwmon0/temp1_fault": "1\n", "sys/class/hwmon/hwmon0/fan1_fault": "1\n"},
			{"sys/class/hwmon/hwmon0/temp1_fault": "0\n", "sys/class/hwmon/hwmon0/fan1_fault": "0\n"},
			nil,
		}[i])
	})
	for i, r := range readings {
		sensors, fans := []hostmetrics.Sensor{{Name: "jc42", Temp: 30}, {Name: "jc42 2", Temp: 31}}, []hostmetrics.Fan{{Name: "jc42 fan1", RPM: 500}, {Name: "jc42 fan1 2", RPM: 501}}
		if i == 1 {
			sensors, fans = sensors[1:], fans[1:]
		}
		if !slices.Equal(r.Sample.Sensors, sensors) || !slices.Equal(r.Sample.Fans, fans) {
			t.Errorf("sample %d: sensors = %+v, fans = %+v, want %+v and %+v", i, r.Sample.Sensors, r.Sample.Fans, sensors, fans)
		}
	}
}

func TestCollector_cpuTemperature(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name  string
		files map[string]string
		want  float64
	}{
		{
			"Tctl alone", map[string]string{"0/name": "k10temp", "0/temp1_input": "61250", "0/temp1_label": "Tctl", "0/temp3_input": "58000", "0/temp3_label": "Tccd1"}, 61.2,
		},
		{
			"Tctl with an offset", map[string]string{"0/name": "k10temp", "0/temp1_input": "82000", "0/temp1_label": "Tctl", "0/temp2_input": "55000", "0/temp2_label": "Tdie"}, 55,
		},
		{
			"two CPUs", map[string]string{
				"0/name": "coretemp", "0/temp1_input": "40000", "0/temp1_label": "Package id 0",
				"1/name": "coretemp", "1/temp1_input": "47000", "1/temp1_label": "Package id 1",
			}, 47,
		},
		{
			"cores without a package", map[string]string{
				"0/name": "coretemp", "0/temp2_input": "40000", "0/temp2_label": "Core 0", "0/temp3_input": "43000", "0/temp3_label": "Core 1",
			}, 43,
		},
		{"a Raspberry Pi", map[string]string{"0/name": "cpu_thermal", "0/temp1_input": "48199"}, 48.1},
		{"no sensor of a CPU's", map[string]string{"0/name": "acpitz", "0/temp1_input": "90000"}, 52.5},
		{"a number it can't read", map[string]string{"0/name": "k10temp", "0/temp1_input": "hot"}, 52.5},
	} {
		sys := newFake()
		for name, v := range tt.files {
			sys.change(map[string]string{"sys/class/hwmon/hwmon" + name: v + "\n"})
		}
		if got := collect(t, sys, 1, nil)[0].Sample.Temp; got == nil || *got != tt.want {
			t.Errorf("%s: temperature = %v, want %v", tt.name, got, tt.want)
		}
	}
}
