// SPDX-License-Identifier: MIT

//go:build !windows

package agent_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type sensorReport struct {
	Sensors []struct {
		Name string
		Temp float64
	}
	Fans []struct {
		Name string
		RPM  float64
	}
	CPU *float64
}

// lines returns the sensors and fans as in the hub's testdata/sensors.
func (r sensorReport) lines() string {
	var temps, fans []string
	for _, v := range r.Sensors {
		temps = append(temps, fmt.Sprintf("%s: %v°C\n", v.Name, v.Temp))
	}
	for _, v := range r.Fans {
		fans = append(fans, fmt.Sprintf("%s: %v rpm\n", v.Name, v.RPM))
	}
	slices.Sort(temps)
	slices.Sort(fans)
	out := strings.Join(slices.Concat(temps, fans), "")
	if r.CPU != nil {
		out += fmt.Sprintf("CPU: %v°C\n", *r.CPU)
	}
	return out
}

const printSensors = `linux_sensors "$1"; printf '{"sensors":%s,"fans":%s,"cpu":%s}' "$sensors" "$fans" "$(num "$cpu_temp")"`

// agent.sh reads the same sensors and fans as the hub does on the machine it runs on: it's the same
// made-up machine, and the same answer.
func TestLinuxSensors(t *testing.T) {
	t.Parallel()
	testdata := filepath.Join("..", "internal", "hostmetrics", "testdata")
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(testdata, name)) //nolint:gosec // G304: a file of the test's.
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	sys := t.TempDir()
	for line := range strings.Lines(read("hwmon")) {
		name, value, _ := strings.Cut(line, " ")
		writeFile(t, filepath.Join(sys, "class", "hwmon", filepath.FromSlash(name)), value)
	}
	var got sensorReport
	runAgentFunc(t, nil, &got, printSensors, sys)
	if want := read("sensors"); got.lines() != want {
		t.Errorf("sensors =\n%swant\n%s", got.lines(), want)
	}

	// One fan stops, and another turns for the first time.
	got = sensorReport{}
	chip := filepath.Join(sys, "class", "hwmon", "hwmon5")
	runAgentFunc(t, nil, &got, `linux_sensors "$1"; echo 0 > "$2/fan2_input"; echo 300 > "$2/fan1_input"; rm "$1/class/hwmon/hwmon3/name"; `+printSensors, sys, chip)
	fans := got.lines()[strings.Index(got.lines(), "sda: 33°C\n")+len("sda: 33°C\n"):]
	if want := "nct6798 Rear \"case\" fan: 640 rpm\nnct6798 fan1: 300 rpm\nnct6798 fan2: 0 rpm\n"; fans != want {
		t.Errorf("fans, and no CPU =\n%swant\n%s", fans, want)
	}

	got = sensorReport{}
	runAgentFunc(t, nil, &got, printSensors, t.TempDir())
	if got.Sensors == nil || got.Fans == nil || got.lines() != "" {
		t.Errorf("without hwmon, sensors = %+v, want empty lists and no CPU", got)
	}
}

// A sensor and a fan keep their names when the ones before them can't be read.
func TestLinuxSensors_names(t *testing.T) {
	t.Parallel()
	sys := t.TempDir()
	for _, chip := range []string{"0", "1"} {
		dir := filepath.Join(sys, "class", "hwmon", "hwmon"+chip)
		for name, v := range map[string]string{"name": "jc42", "temp1_input": "3" + chip + "000", "fan1_input": "50" + chip} {
			writeFile(t, filepath.Join(dir, name), v+"\n")
		}
	}
	var got sensorReport
	runAgentFunc(t, nil, &got, `linux_sensors "$1"; echo 1 > "$1/class/hwmon/hwmon0/temp1_fault"; echo 1 > "$1/class/hwmon/hwmon0/fan1_fault"; `+printSensors, sys)
	if want := "jc42 2: 31°C\njc42 fan1 2: 501 rpm\n"; got.lines() != want {
		t.Errorf("sensors =\n%swant\n%s", got.lines(), want)
	}
}

func TestLinuxSensors_tdie(t *testing.T) {
	t.Parallel()
	sys := t.TempDir()
	for name, v := range map[string]string{
		"name": "k10temp", "temp1_input": "82000", "temp1_label": "Tctl", "temp2_input": "55000", "temp2_label": "Tdie",
	} {
		writeFile(t, filepath.Join(sys, "class", "hwmon", "hwmon0", name), v+"\n")
	}
	var got sensorReport
	runAgentFunc(t, nil, &got, printSensors, sys)
	if got.CPU == nil || *got.CPU != 55 || len(got.Sensors) != 2 {
		t.Errorf("sensors =\n%swant both, and Tdie for the CPU", got.lines())
	}
}
