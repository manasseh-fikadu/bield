package agents_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/agents"
	"github.com/manasseh-fikadu/bield/internal/hostmetrics"
	"github.com/manasseh-fikadu/bield/internal/store"
)

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "bield.db"), store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func heartbeat(t *testing.T, body string) agents.Heartbeat {
	t.Helper()
	var hb agents.Heartbeat
	if err := json.Unmarshal([]byte(body), &hb); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return hb
}

func TestRegistry_Record(t *testing.T) {
	t.Parallel()
	now := time.Unix(1_800_000_000, 0)
	for _, tt := range []struct {
		name, body string
		want       agents.Report
	}{
		{
			name: "from a Linux laptop",
			body: `{"v":1,"agentVersion":"1.2.0","hostname":"laptop","os":"linux",
				"osVersion":"Debian GNU/Linux 13 (trixie)","kernel":"6.12.48+deb13-amd64","model":"ThinkPad X1","arch":"x86_64",
				"metrics":{"cpu":12.5,"cores":8,"load":[0.5,0.25,0.1],"memUsed":4000,"memTotal":16000,"swapUsed":0,"swapTotal":2000,
				"diskUsed":100,"diskTotal":500,"disks":[{"mount":"/mnt/b","used":30,"total":40},{"mount":"/data","used":10,"total":20}],
				"netRxTotal":1000,"netTxTotal":2000,"temp":45.5,
				"sensors":[{"name":"nvme0","temp":38.5},{"name":"CPU Tctl","temp":45.5}],"fans":[{"name":"thinkpad fan1","rpm":2400}],
				"gpus":[{"name":"NVIDIA A2","usage":35.5,"memUsed":4,"memTotal":16,"power":41.2,"temp":60,"asleep":false},{"name":"AMD GPU","usage":0,"memUsed":null,"memTotal":null,"power":null,"temp":null,"asleep":true}],
				"mdstat":["md0 : active raid1 sdc1[2] sdb1[1](F) sda1[0]","      100 blocks super 1.2 [2/1] [U_]","      [==>..]  recovery = 12.5% (1/8) finish=1min"],
				"zfs":[{"name":"tank","state":"SUSPENDED"}],
				"smart":{"v":1,"at":1000,"drives":[{"name":"sda","at":400,"asleep":true,"model":"WD\u0007Red","passed":true,"temp":34,"hours":65830,"reallocated":3,"pending":8,"uncorrectable":0},
					{"name":"nvme0n1","at":1000,"model":"Samsung SSD 980","passed":false,"temp":39,"used":103,"spare":4,"spareMin":10,"warning":1,"mediaErrors":2}]},
				"battery":{"pct":80,"charging":true,"onAc":true},"uptime":3600,"procs":250}}`,
			want: agents.Report{
				Version: "1.2.0",
				Sample: hostmetrics.Sample{
					CPU: new(12.5), Load: &[3]float64{0.5, 0.25, 0.1}, Procs: 250,
					Mem: hostmetrics.Usage{Used: 4000, Total: 16000}, Swap: &hostmetrics.Usage{Total: 2000},
					Disk: &hostmetrics.Usage{Used: 100, Total: 500}, Temp: new(45.5), Uptime: time.Hour,
					Sensors: []hostmetrics.Sensor{{Name: "CPU Tctl", Temp: 45.5}, {Name: "nvme0", Temp: 38.5}},
					Fans:    []hostmetrics.Fan{{Name: "thinkpad fan1", RPM: 2400}},
					GPUs: []hostmetrics.GPU{
						{Name: "NVIDIA A2", Usage: new(35.5), Mem: &hostmetrics.Usage{Used: 4, Total: 16}, Power: new(41.2), Temp: new(60.0)},
						{Name: "AMD GPU", Usage: new(0.0), Asleep: true},
					},
					Arrays: []hostmetrics.Array{
						{Name: "md0", Level: "raid1", State: hostmetrics.ArrayDegraded, Drives: 2, Missing: 1, Failed: []string{"sdb1"}, Action: hostmetrics.ArrayRebuilding, Progress: new(12.5)},
						{Name: "tank", Level: hostmetrics.LevelZFS, State: hostmetrics.ArrayFailed, ZFS: "SUSPENDED"},
					},
					Health: []hostmetrics.DriveHealth{
						{Name: "nvme0n1", Model: "Samsung SSD 980", At: now, Passed: new(false), Temp: new(39.0), Used: new(103.0), Spare: new(4.0), SpareMin: new(10.0), Warning: new(1.0), MediaErrors: new(2.0)},
						{Name: "sda", Model: "WD Red", At: now.Add(-10 * time.Minute), Asleep: true, Passed: new(true), Temp: new(34.0), Hours: new(65830.0), Reallocated: new(3.0), Pending: new(8.0), Uncorrectable: new(0.0)},
					},
					Disks: []hostmetrics.Disk{
						{Mount: "/data", Used: 10, Total: 20},
						{Mount: "/mnt/b", Used: 30, Total: 40},
					},
				},
				Info: hostmetrics.Info{
					Hostname: "laptop", OSVersion: "Debian GNU/Linux 13 (trixie)", Kernel: "6.12.48+deb13-amd64",
					Model: "ThinkPad X1", Arch: "x86_64", Cores: 8,
				},
				Battery: &agents.Battery{Percent: 80, Charging: true, OnAC: true},
			},
		},
		{
			name: "nothing but the format",
			body: `{"v":1}`,
		},
		{
			name: "disks of the wrong type",
			body: `{"v":1,"metrics":{"disks":{"mount":"/data"}}}`,
		},
		{
			// The agent sends null for what the machine doesn't say.
			name: "nulls",
			body: `{"v":1,"hostname":null,"metrics":{"cpu":null,"cores":null,"load":[null,null,null],"memUsed":null,"memTotal":null,
				"diskUsed":null,"diskTotal":null,"temp":null,"battery":null,"uptime":null,"procs":null}}`,
		},
		{
			name: "values out of range or of the wrong type",
			body: `{"v":1,"agentVersion":"1.2.0-a-very-long-version-string-indeed","hostname":"two\nlines","model":7,
				"metrics":{"cpu":250,"cores":-2,"load":[1,2],"memUsed":9000,"memTotal":1000,"swapTotal":0,
				"diskUsed":"lots","diskTotal":1e30,
				"disks":[{"mount":"/a","used":9,"total":5},{"mount":"/a","used":1,"total":5},{"mount":"","used":1,"total":5},
				{"mount":7,"used":1,"total":5},{"mount":"/none","used":1,"total":null},{"mount":"/z\n","used":"x","total":5}],"temp":5000,"battery":{"pct":"full"},"uptime":-5,"procs":"many"}}`,
			want: agents.Report{
				Version: "1.2.0-a-very-long-version-string",
				Sample: hostmetrics.Sample{
					CPU:  new(100.0),
					Mem:  hostmetrics.Usage{Used: 1000, Total: 1000},
					Disk: &hostmetrics.Usage{Total: 1 << 60},
					Disks: []hostmetrics.Disk{
						{Mount: "/a", Used: 5, Total: 5}, {Mount: "/z", Total: 5},
					},
				},
				Info: hostmetrics.Info{Hostname: "two lines"},
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			reg := agents.NewRegistry(openStore(t), nil)
			got, err := reg.Record(t.Context(), "laptop", heartbeat(t, tt.body), now)
			if err != nil {
				t.Fatalf("Record() error = %v", err)
			}
			want := tt.want
			want.ReceivedAt, want.Sample.At = now, now
			if !reflect.DeepEqual(got, want) {
				t.Errorf("Record() =\n%+v\nwant\n%+v", got, want)
			}
			if r := reg.Reports()["laptop"]; !reflect.DeepEqual(r, got) {
				t.Errorf("Reports()[laptop] = %+v, want what Record returned", r)
			}
		})
	}
}

func TestRegistry_Record_rates(t *testing.T) {
	t.Parallel()
	reg := agents.NewRegistry(openStore(t), nil)
	start := time.Unix(1_800_000_000, 0)
	beat := func(after time.Duration, rx, tx int) agents.Report {
		t.Helper()
		body := []byte(`{"v":1,"metrics":{"cpu":95,"netRxTotal":` + strconv.Itoa(rx) + `,"netTxTotal":` + strconv.Itoa(tx) + `}}`)
		if rx < 0 {
			body = []byte(`{"v":1,"metrics":{"cpu":95}}`)
		}
		var hb agents.Heartbeat
		if err := json.Unmarshal(body, &hb); err != nil {
			t.Fatal(err)
		}
		r, err := reg.Record(t.Context(), "laptop", hb, start.Add(after))
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	rates := func(r agents.Report) []float64 {
		if r.Sample.NetRx == nil {
			return nil
		}
		return []float64{*r.Sample.NetRx, *r.Sample.NetTx}
	}

	if r := beat(0, 1000, 500); rates(r) != nil {
		t.Errorf("rates after the first heartbeat = %v, want none", rates(r))
	}
	if r := beat(10*time.Second, 11_000, 2500); !reflect.DeepEqual(rates(r), []float64{1000, 200}) {
		t.Errorf("rates = %v, want [1000 200] bytes a second", rates(r))
	}
	// The machine rebooted, so the counters started again.
	if r := beat(20*time.Second, 50, 50); rates(r) != nil {
		t.Errorf("rates after the counters went back = %v, want none", rates(r))
	}
	// Nothing for a long while.
	if r := beat(time.Hour, 100, 100); rates(r) != nil {
		t.Errorf("rates after an hour's gap = %v, want none", rates(r))
	}
	beat(time.Hour+time.Minute, -1, 0)
	if r := beat(time.Hour+2*time.Minute, 200, 200); rates(r) != nil {
		t.Errorf("rates after a heartbeat without counters = %v, want none", rates(r))
	}

	// Ten minutes of 95% CPU, from a heartbeat a minute.
	var r agents.Report
	for i := range 10 {
		r = beat(2*time.Hour+time.Duration(i)*time.Minute, 0, 0)
	}
	if r.Sample.CPUSustained == nil || *r.Sample.CPUSustained != 95 {
		t.Errorf("CPUSustained = %v, want 95", r.Sample.CPUSustained)
	}
}

func TestRegistry_Record_drives(t *testing.T) {
	t.Parallel()
	reg := agents.NewRegistry(openStore(t), nil)
	start := time.Unix(1_800_000_000, 0)
	many := make([]string, hostmetrics.MaxDrives+5)
	for i := range many {
		many[i] = fmt.Sprintf(`{"name":"sd%02d","read":0,"write":0}`, i)
	}
	for i, tt := range []struct {
		name, drives string
		want         []hostmetrics.Drive
	}{
		{"the first", `[{"name":"sdb","read":1000,"write":0},{"name":"sda","read":500,"write":500}]`, nil},
		{
			"ten seconds later", `[{"name":"sdb","read":2000,"write":50},{"name":"sda","read":500,"write":600},{"name":"sdc","read":1,"write":1}]`,
			[]hostmetrics.Drive{{Name: "sda", Write: 10}, {Name: "sdb", Read: 100, Write: 5}},
		},
		// sdb is another drive now, and sda is gone.
		{"a swap", `[{"name":"sdb","read":10,"write":60},{"name":"sdc","read":11,"write":1}]`, []hostmetrics.Drive{{Name: "sdc", Read: 1}}},
		{"sda is back", `[{"name":"sda","read":900,"write":900},{"name":"sda","read":1,"write":1}]`, nil},
		{"what it can't read", `[{"name":"sda","read":"x","write":1},{"name":"","read":1,"write":1},7]`, nil},
		{"none", `null`, nil},
		{"many", "[" + strings.Join(many, ",") + "]", nil},
	} {
		hb := heartbeat(t, `{"v":1,"metrics":{"cpu":1,"drives":`+tt.drives+`}}`)
		r, err := reg.Record(t.Context(), "nas", hb, start.Add(time.Duration(i)*10*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		if r.Sample.CPU == nil || !reflect.DeepEqual(r.Sample.Drives, tt.want) {
			t.Errorf("%s: drives = %+v, want %+v", tt.name, r.Sample.Drives, tt.want)
		}
	}
	r, err := reg.Record(t.Context(), "nas", heartbeat(t, `{"v":1,"metrics":{"drives":[`+strings.Join(many, ",")+`]}}`), start.Add(80*time.Second))
	if err != nil || len(r.Sample.Drives) != hostmetrics.MaxDrives {
		t.Errorf("%d drives, %v, want %d at most", len(r.Sample.Drives), err, hostmetrics.MaxDrives)
	}
}

func TestRegistry_Record_sensors(t *testing.T) {
	t.Parallel()
	list := func(field, value string, n int) string {
		var out []string
		for i := range n {
			out = append(out, fmt.Sprintf(`{"name":"s%02d","%s":%s}`, i, field, value))
		}
		return "[" + strings.Join(out, ",") + "]"
	}
	for _, tt := range []struct {
		name, sensors, fans string
		temps, speeds       int
	}{
		{"of the wrong type", `"hot"`, `{"name":"fan1"}`, 0, 0},
		{"what it can't read", `[{"name":"","temp":1},{"name":"a","temp":"hot"},{"name":"b","temp":5000},{"name":"c","temp":-5},{"name":"c","temp":9}]`,
			`[{"name":"","rpm":1},{"name":"a","rpm":null},{"name":"b","rpm":-5},{"name":"b","rpm":9}]`, 1, 1},
		{"too many", list("temp", "40", hostmetrics.MaxSensors+3), list("rpm", "900", hostmetrics.MaxFans+3), hostmetrics.MaxSensors, hostmetrics.MaxFans},
	} {
		s := record(t, `{"v":1,"metrics":{"cpu":1,"sensors":`+tt.sensors+`,"fans":`+tt.fans+`}}`)
		if s.CPU == nil || len(s.Sensors) != tt.temps || len(s.Fans) != tt.speeds {
			t.Errorf("%s: sensors = %+v, fans = %+v, want %d and %d", tt.name, s.Sensors, s.Fans, tt.temps, tt.speeds)
		}
	}
}

func TestRegistry_Record_gpus(t *testing.T) {
	t.Parallel()
	many := strings.Repeat(`{"name":"%s"},`, hostmetrics.MaxGPUs+3)
	for i := range hostmetrics.MaxGPUs + 3 {
		many = strings.Replace(many, "%s", fmt.Sprintf("g%d", i), 1)
	}
	for _, tt := range []struct {
		name, gpus string
		want       int
	}{
		{"of the wrong type", `{"name":"a"}`, 0},
		{"without a name, or twice", `[{"usage":5},{"name":"a"},{"name":"a","usage":5}]`, 1},
		{"too many", "[" + strings.TrimSuffix(many, ",") + "]", hostmetrics.MaxGPUs},
	} {
		if s := record(t, `{"v":1,"metrics":{"cpu":1,"gpus":`+tt.gpus+`}}`); s.CPU == nil || len(s.GPUs) != tt.want {
			t.Errorf("%s: GPUs = %+v, want %d", tt.name, s.GPUs, tt.want)
		}
	}
	got := record(t, `{"v":1,"metrics":{"gpus":[{"name":"a","usage":180,"memUsed":9,"memTotal":4,"power":-3,"temp":5000,"asleep":"no"}]}}`).GPUs
	want := []hostmetrics.GPU{{Name: "a", Usage: new(100.0), Mem: &hostmetrics.Usage{Used: 4, Total: 4}, Power: new(0.0)}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("a GPU out of range = %+v, want %+v", got, want)
	}
}

func TestRegistry_Record_arrays(t *testing.T) {
	t.Parallel()
	var many, failed []string
	for i := range hostmetrics.MaxArrays + 3 {
		many = append(many, fmt.Sprintf(`"md%d : active raid1 sda%d[0]"`, i, i))
		failed = append(failed, fmt.Sprintf("sd%d[%d](F)", i, i))
	}
	for _, tt := range []struct {
		name, metrics string
		want          int
	}{
		{"of the wrong type", `"mdstat":"md0 : active raid1 sda1[0]","zfs":{"name":"tank","state":"ONLINE"}`, 0},
		{"with a line that isn't text", `"mdstat":["md0 : active raid1 sda1[0]",7]`, 0},
		{"twice, or a pool with no name or no known state", `"mdstat":["md0 : active raid1 sda1[0]","md0 : active raid1 sda1[0]"],
			"zfs":[{"name":"md0","state":"ONLINE"},{"name":"md0","state":"DEGRADED"},{"state":"ONLINE"},{"name":"a","state":"fine"},{"name":"b"}]`, 2},
		{"too many", `"mdstat":[` + strings.Join(many, ",") + `]`, hostmetrics.MaxArrays},
	} {
		if s := record(t, `{"v":1,"metrics":{"cpu":1,`+tt.metrics+`}}`); s.CPU == nil || len(s.Arrays) != tt.want {
			t.Errorf("%s: arrays = %+v, want %d", tt.name, s.Arrays, tt.want)
		}
	}
	got := record(t, `{"v":1,"metrics":{"mdstat":["md0 : active raid6 `+strings.Join(failed, " ")+`","      [99999/1]  check = 250.0%"]}}`).Arrays
	if len(got) != 1 || got[0].Drives != 4096 || got[0].Missing != 4096 || len(got[0].Failed) != 16 || *got[0].Progress != 100 {
		t.Errorf("an array out of range = %+v, want it within the limits", got)
	}
}

func record(t *testing.T, body string) hostmetrics.Sample {
	t.Helper()
	r, err := agents.NewRegistry(openStore(t), nil).Record(t.Context(), "nas", heartbeat(t, body), time.Unix(1_800_000_000, 0))
	if err != nil {
		t.Fatal(err)
	}
	return r.Sample
}

func TestRegistry_SetWindow(t *testing.T) {
	t.Parallel()
	start := time.Unix(1_800_000_000, 0)
	for _, tt := range []struct {
		window time.Duration
		// beats is how many heartbeats, a minute apart, it takes to cover
		// most of the window.
		beats int
	}{{2 * time.Minute, 2}, {10 * time.Minute, 8}} {
		reg := agents.NewRegistry(openStore(t), nil)
		reg.SetWindow(func() time.Duration { return tt.window })
		var hb agents.Heartbeat
		if err := json.Unmarshal([]byte(`{"v":1,"metrics":{"cpu":95}}`), &hb); err != nil {
			t.Fatal(err)
		}
		for i := range tt.beats + 1 {
			r, err := reg.Record(t.Context(), "laptop", hb, start.Add(time.Duration(i)*time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			if got, want := r.Sample.CPUSustained != nil, i == tt.beats; got != want {
				t.Fatalf("window %v, heartbeat %d: has a sustained CPU = %v, want %v", tt.window, i, got, want)
			}
		}
	}
}

func TestRegistry_storesReports(t *testing.T) {
	t.Parallel()
	st := openStore(t)
	reg := agents.NewRegistry(st, nil)
	start := time.Unix(1_800_000_000, 0)
	for i, body := range []string{
		`{"v":1,"agentVersion":"1.0.0","metrics":{"cpu":10}}`,
		// Too soon after the first to be stored.
		`{"v":1,"agentVersion":"1.0.0","metrics":{"cpu":20}}`,
	} {
		if _, err := reg.Record(t.Context(), "laptop", heartbeat(t, body), start.Add(time.Duration(i)*15*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	body := `{"v":1,"agentVersion":"1.2.0","hostname":"phone-ish","metrics":{"cpu":30,"memUsed":1,"memTotal":2,
		"diskUsed":3,"diskTotal":4,"disks":[{"mount":"/data","used":1,"total":2}],"load":[1,2,3],"netRxTotal":5,"netTxTotal":6,"battery":{"pct":50},"uptime":60,"procs":9}}`
	phone, err := reg.Record(t.Context(), "phone", heartbeat(t, body), start)
	if err != nil {
		t.Fatal(err)
	}

	again := agents.NewRegistry(st, nil)
	if err := again.Load(t.Context()); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	got := again.Reports()
	if v := got["laptop"].Sample.CPU; v == nil || *v != 10 {
		t.Errorf("stored laptop CPU = %v, want the first heartbeat's, 10", v)
	}
	want := phone
	// Rates and sustained CPU aren't stored.
	want.Sample.NetRx, want.Sample.NetTx, want.Sample.CPUSustained = nil, nil, nil
	if g := got["phone"]; !g.ReceivedAt.Equal(want.ReceivedAt) || !reflect.DeepEqual(withoutTimes(g), withoutTimes(want)) {
		t.Errorf("stored phone report =\n%+v\nwant\n%+v", g, want)
	}

	if err := again.Forget(t.Context(), "phone"); err != nil {
		t.Errorf("Forget(phone) error = %v", err)
	}
	if err := again.Forget(t.Context(), "phone"); !errors.Is(err, store.ErrNoAgent) {
		t.Errorf("Forget(phone) again: error = %v, want ErrNoAgent", err)
	}
	select {
	case <-again.Changes():
	default:
		t.Error("Forget() didn't signal a change")
	}
	if _, ok := again.Reports()["phone"]; ok {
		t.Error("Reports() still has the phone after Forget()")
	}
}

// A new version is stored at once, so that a restart of Bield doesn't bring back the one before.
func TestRegistry_storesVersions(t *testing.T) {
	t.Parallel()
	st := openStore(t)
	r := agents.NewRegistry(st, nil)
	now := time.Now()
	for i, tt := range []struct{ version, previous, want string }{
		{"1.9.1", "", ""},
		{"1.9.2", "1.9.1", "1.9.1"},
		// The script that goes back sends a heartbeat before it's done.
		{"1.9.1", "1.9.1", ""},
	} {
		hb := heartbeat(t, `{"v":1,"agentVersion":"`+tt.version+`","previousVersion":"`+tt.previous+`"}`)
		if _, err := r.Record(t.Context(), "nas", hb, now.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
		again := agents.NewRegistry(st, nil)
		if err := again.Load(t.Context()); err != nil {
			t.Fatal(err)
		}
		if got := again.Reports()["nas"]; got.Version != tt.version || got.Previous != tt.want {
			t.Errorf("after %s, a restart knows %q with %q to go back to, want %q", tt.version, got.Version, got.Previous, tt.want)
		}
	}
}

func TestRegistry_Record_version(t *testing.T) {
	t.Parallel()
	reg := agents.NewRegistry(openStore(t), nil)
	if _, err := reg.Record(t.Context(), "laptop", heartbeat(t, `{"v":2}`), time.Now()); !errors.Is(err, agents.ErrVersion) {
		t.Errorf("Record() of format 2: error = %v, want ErrVersion", err)
	}
	if len(reg.Reports()) != 0 {
		t.Error("Record() kept a heartbeat it refused")
	}
}

func withoutTimes(r agents.Report) agents.Report {
	r.ReceivedAt, r.Sample.At = time.Time{}, time.Time{}
	return r
}
