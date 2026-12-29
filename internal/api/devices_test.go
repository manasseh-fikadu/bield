package api_test

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/manasseh-fikadu/bield/internal/agents"
	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/hostmetrics"
	"github.com/manasseh-fikadu/bield/internal/store"
	"github.com/manasseh-fikadu/bield/internal/tailnet"
	"github.com/manasseh-fikadu/bield/internal/usage"
)

func TestSetDeviceSettings(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("é", 65)
	for _, tt := range []struct {
		name, device, body string
		wantCode           int
		want               api.DeviceSettings
		// stored is what the store keeps, if the request works.
		stored store.DeviceSettings
	}{
		{
			name:     "every setting",
			device:   "laptop",
			body:     `{"displayName":"  Work laptop ","kind":"laptop","alertOffline":false,"notes":"Desk drawer\n\n"}`,
			wantCode: http.StatusOK,
			want:     api.DeviceSettings{DisplayName: "Work laptop", Kind: api.DeviceKindLaptop, AlertOffline: false, AlertPings: true, Notes: "Desk drawer"},
			stored:   store.DeviceSettings{DisplayName: "Work laptop", Kind: "laptop", AlertOffline: new(false), Notes: "Desk drawer"},
		},
		{
			// Alerting is on by default for a laptop, so that isn't stored.
			name:     "defaults",
			device:   "laptop",
			body:     `{"displayName":"","alertOffline":true,"notes":""}`,
			wantCode: http.StatusOK,
			want:     api.DeviceSettings{AlertOffline: true, AlertPings: true},
		},
		{
			// Leaving alerting out means the default, not off.
			name:     "alerting left out",
			device:   "laptop",
			body:     `{"displayName":"Work laptop"}`,
			wantCode: http.StatusOK,
			want:     api.DeviceSettings{DisplayName: "Work laptop", AlertOffline: true, AlertPings: true},
			stored:   store.DeviceSettings{DisplayName: "Work laptop"},
		},
		{
			name:     "Bield's own node",
			device:   "bield",
			body:     `{"displayName":"Hub","alertOffline":true,"notes":""}`,
			wantCode: http.StatusOK,
			want:     api.DeviceSettings{DisplayName: "Hub", AlertOffline: true, AlertRelayed: true, AlertPings: true},
			stored:   store.DeviceSettings{DisplayName: "Hub"},
		},
		{
			// The relay alert is off by default for a laptop, so turning it
			// on is stored.
			name:     "relay alert on a laptop",
			device:   "laptop",
			body:     `{"alertRelayed":true}`,
			wantCode: http.StatusOK,
			want:     api.DeviceSettings{AlertOffline: true, AlertRelayed: true, AlertPings: true},
			stored:   store.DeviceSettings{AlertRelayed: new(true)},
		},
		{
			// It's on by default for a server, which is what the kind the
			// admin picks makes the laptop.
			name:     "relay alert on a server",
			device:   "laptop",
			body:     `{"kind":"server","alertRelayed":true}`,
			wantCode: http.StatusOK,
			want:     api.DeviceSettings{Kind: api.DeviceKindServer, AlertOffline: true, AlertRelayed: true, AlertPings: true},
			stored:   store.DeviceSettings{Kind: "server"},
		},
		{
			name:     "relay alert off for the hub",
			device:   "bield",
			body:     `{"alertRelayed":false}`,
			wantCode: http.StatusOK,
			want:     api.DeviceSettings{AlertOffline: true, AlertPings: true},
			stored:   store.DeviceSettings{AlertRelayed: new(false)},
		},
		{
			name:     "ping alert off for a laptop",
			device:   "laptop",
			body:     `{"alertPings":false}`,
			wantCode: http.StatusOK,
			want:     api.DeviceSettings{AlertOffline: true},
			stored:   store.DeviceSettings{AlertPings: new(false)},
		},
		{
			name:     "ports for model runners",
			device:   "laptop",
			body:     `{"runnerPorts":[9001,9000,9001]}`,
			wantCode: http.StatusOK,
			want:     api.DeviceSettings{AlertOffline: true, AlertPings: true, RunnerPorts: []int{9000, 9001}},
			stored:   store.DeviceSettings{RunnerPorts: []int{9000, 9001}},
		},
		{
			name:     "node_exporter",
			device:   "laptop",
			body:     `{"exporterPort":9100}`,
			wantCode: http.StatusOK,
			want:     api.DeviceSettings{AlertOffline: true, AlertPings: true, ExporterPort: 9100},
			stored:   store.DeviceSettings{ExporterPort: 9100},
		},
		{name: "node_exporter of Bield's own machine", device: "bield", body: `{"exporterPort":9100}`, wantCode: http.StatusBadRequest},
		{name: "node_exporter port too low", device: "laptop", body: `{"exporterPort":-1}`, wantCode: http.StatusBadRequest},
		{name: "node_exporter port too high", device: "laptop", body: `{"exporterPort":65536}`, wantCode: http.StatusBadRequest},
		{name: "port too low", device: "laptop", body: `{"runnerPorts":[0]}`, wantCode: http.StatusBadRequest},
		{name: "port too high", device: "laptop", body: `{"runnerPorts":[80,65536]}`, wantCode: http.StatusBadRequest},
		{name: "too many ports", device: "laptop", body: `{"runnerPorts":[1,2,3,4,5,6,7,8,9,10,11]}`, wantCode: http.StatusBadRequest},
		{name: "unknown device", device: "toaster", body: `{"alertOffline":true}`, wantCode: http.StatusNotFound},
		{name: "unknown kind", device: "laptop", body: `{"kind":"toaster"}`, wantCode: http.StatusBadRequest},
		{name: "name too long", device: "laptop", body: `{"displayName":"` + long + `"}`, wantCode: http.StatusBadRequest},
		{name: "name with a line break", device: "laptop", body: `{"displayName":"a\nb"}`, wantCode: http.StatusBadRequest},
		{name: "notes too long", device: "laptop", body: `{"notes":"` + strings.Repeat("x", 4001) + `"}`, wantCode: http.StatusBadRequest},
		{name: "unknown field", device: "laptop", body: `{"color":"red"}`, wantCode: http.StatusBadRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			st := testStore(t)
			h := api.New(withStore(t, testTailnet(), st, api.Options{}))
			rec := send(t, h, http.MethodPut, "/api/devices/"+tt.device+"/settings", laptopIP, tt.body)
			if rec.Code != tt.wantCode {
				t.Fatalf("PUT = %d %s, want %d", rec.Code, rec.Body, tt.wantCode)
			}
			if tt.wantCode != http.StatusOK {
				return
			}
			var got api.DeviceSettings
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("response = %+v, want %+v", got, tt.want)
			}
			all, err := st.DeviceSettings(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			stored := all[tt.device]
			same := func(a, b *bool) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }
			if stored.DisplayName != tt.stored.DisplayName || stored.Kind != tt.stored.Kind || stored.Notes != tt.stored.Notes ||
				!same(stored.AlertOffline, tt.stored.AlertOffline) || !same(stored.AlertRelayed, tt.stored.AlertRelayed) ||
				!same(stored.AlertPings, tt.stored.AlertPings) || !slices.Equal(stored.RunnerPorts, tt.stored.RunnerPorts) || stored.ExporterPort != tt.stored.ExporterPort {
				t.Errorf("stored %+v, want %+v", stored, tt.stored)
			}
		})
	}
}

// A change to a device's settings shows up in the next snapshot straight
// away.
func TestSetDeviceSettings_publishes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// The request writes, so the store opens in the bubble, as in
		// TestFeed_recordsPings.
		st := testStore(t)
		synctest.Wait()
		tn := testTailnet()
		opts := withStore(t, tn, st, api.Options{})
		go opts.Feed.Run(t.Context())
		h := api.New(opts)
		events := openStream(t, tn, h, laptopIP, true)
		synctest.Wait()
		nextSnapshot(t, events)

		rec := send(t, h, http.MethodPut, "/api/devices/phone/settings", laptopIP, `{"displayName":"Bob's phone","alertOffline":false}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT = %d %s, want 200", rec.Code, rec.Body)
		}
		time.Sleep(api.FeedGap)
		synctest.Wait()
		if d := findDevice(t, nextSnapshot(t, events), "phone"); d.Name != "Bob's phone" {
			t.Errorf("phone's name = %q, want Bob's phone", d.Name)
		}
	})
}

func TestDeviceHistory(t *testing.T) {
	t.Parallel()
	st := testStore(t)
	h := api.New(withStore(t, testTailnet(), st, api.Options{}))
	now := time.Now()
	minute := now.Truncate(time.Minute)
	err := st.AddPings(t.Context(), []store.Ping{
		{DeviceID: "laptop", At: now.Add(-2 * time.Hour), Replied: true, RTT: time.Second}, // before the last hour
		{DeviceID: "laptop", At: minute.Add(-30 * time.Minute), Replied: true, RTT: 10 * time.Millisecond},
		{DeviceID: "laptop", At: minute.Add(-30*time.Minute + time.Second), Replied: true, RTT: 20 * time.Millisecond},
		{DeviceID: "laptop", At: minute.Add(-10 * time.Minute)},
		{DeviceID: "phone", At: minute.Add(-5 * time.Minute), Replied: true, RTT: time.Second},
	})
	if err != nil {
		t.Fatal(err)
	}
	err = st.AddMetrics(t.Context(), []store.MetricsRow{
		{DeviceID: "laptop", At: minute.Add(-20 * time.Minute), CPU: new(10.0), Mem: new(40.0), NetRx: new(100.0), Disk: new(70.0), Load1: new(1.0), Temp: new(40.0),
			Disks:  []store.DiskUse{{Mount: "/data", Used: 30}, {Mount: "/mnt/old", Used: 5}},
			Drives: []store.DriveIO{{Drive: "sda", Read: 100, Write: 10}},
			Sensors: []store.SensorValue{
				{Kind: store.SensorTemp, Sensor: "CPU Tctl", Value: 50}, {Kind: store.SensorTemp, Sensor: "nvme0", Value: 38}, {Kind: store.SensorFan, Sensor: "nct6798 fan2", Value: 900},
			},
			GPUs: []store.GPUValue{{GPU: "NVIDIA A2", Usage: new(10.0), Mem: new(50.0), Power: new(20.0)}}},
		{DeviceID: "laptop", At: minute.Add(-20*time.Minute + 30*time.Second), CPU: new(20.0), Mem: new(60.0), NetRx: new(300.0), Disk: new(72.0), Load1: new(2.0), Temp: new(50.0),
			Disks:   []store.DiskUse{{Mount: "/data", Used: 40}},
			Drives:  []store.DriveIO{{Drive: "sda", Read: 300, Write: 30}, {Drive: "sdb"}},
			Sensors: []store.SensorValue{{Kind: store.SensorTemp, Sensor: "CPU Tctl", Value: 60}, {Kind: store.SensorFan, Sensor: "nct6798 fan2", Value: 1100}},
			GPUs:    []store.GPUValue{{GPU: "NVIDIA A2", Usage: new(30.0), Power: new(40.0)}}},
		// Bield's own machine.
		{DeviceID: store.HubID, At: minute.Add(-5 * time.Minute), CPU: new(50.0)},
	})
	if err != nil {
		t.Fatal(err)
	}

	rec := serve(h, newRequest(t, http.MethodGet, "/api/devices/laptop/history?range=1h", phoneIP))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d %s, want 200", rec.Code, rec.Body)
	}
	var got api.DeviceHistory
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Step != time.Minute.Milliseconds() || got.From.After(now.Add(-time.Hour)) || got.From.Before(now.Add(-time.Hour-time.Minute)) {
		t.Errorf("history covers %v to %v in steps of %dms, want the last hour in minutes", got.From, got.To, got.Step)
	}
	want := []string{
		pointString(minute.Add(-30*time.Minute), new(15.0)),
		pointString(minute.Add(-10*time.Minute), nil),
	}
	if len(got.RTT) != len(want) {
		t.Fatalf("RTT = %+v, want %q", got.RTT, want)
	}
	for i, p := range got.RTT {
		if s := pointString(time.UnixMilli(p.TS), p.V); s != want[i] {
			t.Errorf("RTT point %d = %s, want %s", i, s, want[i])
		}
	}
	at := minute.Add(-20 * time.Minute)
	for name, tt := range map[string]struct {
		points []api.Point
		want   string
	}{
		"CPU":         {got.CPU, pointString(at, new(15.0))},
		"memory":      {got.Memory, pointString(at, new(50.0))},
		"disk":        {got.Disk, pointString(at, new(71.0))},
		"load":        {got.Load, pointString(at, new(1.5))},
		"temperature": {got.Temp, pointString(at, new(45.0))},
		"battery":     {got.Battery, pointString(at, nil)},
		"received":    {got.NetRx, pointString(at, new(200.0))},
		"sent":        {got.NetTx, pointString(at, nil)},
	} {
		if len(tt.points) != 1 || pointString(time.UnixMilli(tt.points[0].TS), tt.points[0].V) != tt.want {
			t.Errorf("%s = %+v, want one point, %s", name, tt.points, tt.want)
		}
	}

	disks := map[string]string{}
	for _, d := range got.Disks {
		for _, p := range d.Used {
			disks[d.Mount] += pointString(time.UnixMilli(p.TS), p.V)
		}
	}
	if want := map[string]string{"/data": pointString(at, new(35.0)), "/mnt/old": pointString(at, new(5.0))}; len(got.Disks) != 2 || !maps.Equal(disks, want) {
		t.Errorf("the other disks = %+v, want %q", got.Disks, want)
	}

	drives := map[string]string{}
	for _, d := range got.Drives {
		for i, p := range d.Read {
			drives[d.Name] += pointString(time.UnixMilli(p.TS), p.V) + ", " + pointString(time.UnixMilli(d.Write[i].TS), d.Write[i].V)
		}
	}
	if want := map[string]string{
		"sda": pointString(at, new(200.0)) + ", " + pointString(at, new(20.0)),
		"sdb": pointString(at, new(0.0)) + ", " + pointString(at, new(0.0)),
	}; len(got.Drives) != 2 || !maps.Equal(drives, want) {
		t.Errorf("the drives = %+v, want %q", got.Drives, want)
	}

	if !reflect.DeepEqual(got.Sensors, []api.SensorHistory{
		{Name: "CPU Tctl", Temp: []api.Point{{TS: at.UnixMilli(), V: new(55.0)}}}, {Name: "nvme0", Temp: []api.Point{{TS: at.UnixMilli(), V: new(38.0)}}},
	}) || !reflect.DeepEqual(got.Fans, []api.FanHistory{{Name: "nct6798 fan2", RPM: []api.Point{{TS: at.UnixMilli(), V: new(1000.0)}}}}) {
		t.Errorf("sensors = %+v, fans = %+v, want CPU Tctl at 55, nvme0 at 38 and fan2 at 1000", got.Sensors, got.Fans)
	}

	one := func(v *float64) []api.Point { return []api.Point{{TS: at.UnixMilli(), V: v}} }
	if want := []api.GPUHistory{{Name: "NVIDIA A2", Usage: one(new(20.0)), Memory: one(new(50.0)), Power: one(new(30.0)), Temp: one(nil)}}; !reflect.DeepEqual(got.GPUs, want) {
		t.Errorf("GPUs = %+v, want %+v", got.GPUs, want)
	}

	// The hub's metrics are kept apart from its node's ID.
	rec = serve(h, newRequest(t, http.MethodGet, "/api/devices/bield/history?range=1h", phoneIP))
	var hub api.DeviceHistory
	if err := json.Unmarshal(rec.Body.Bytes(), &hub); err != nil {
		t.Fatal(err)
	}
	if len(hub.CPU) != 1 || *hub.CPU[0].V != 50 {
		t.Errorf("hub CPU = %+v, want the hub's one point", hub.CPU)
	}
	if hub.Disks == nil || len(hub.Disks) != 0 || hub.Drives == nil || len(hub.Drives) != 0 {
		t.Errorf("hub disks and drives = %#v, %#v, want empty lists", hub.Disks, hub.Drives)
	}
	if hub.Sensors == nil || len(hub.Sensors) != 0 || hub.Fans == nil || len(hub.Fans) != 0 || hub.GPUs == nil || len(hub.GPUs) != 0 {
		t.Errorf("hub sensors, fans and GPUs = %#v, %#v, %#v, want empty lists", hub.Sensors, hub.Fans, hub.GPUs)
	}

	for target, code := range map[string]int{
		"/api/devices/laptop/history":            http.StatusOK,
		"/api/devices/laptop/history?range=7d":   http.StatusOK,
		"/api/devices/laptop/history?range=30d":  http.StatusOK,
		"/api/devices/laptop/history?range=90d":  http.StatusOK,
		"/api/devices/laptop/history?range=year": http.StatusBadRequest,
		"/api/devices/toaster/history":           http.StatusNotFound,
	} {
		if rec := serve(h, newRequest(t, http.MethodGet, target, phoneIP)); rec.Code != code {
			t.Errorf("GET %s = %d, want %d", target, rec.Code, code)
		}
	}
}

// A history of a month or three months is made of the buckets that older
// metrics and pings are folded into.
func TestDeviceHistory_longRanges(t *testing.T) {
	t.Parallel()
	st := testStore(t)
	h := api.New(withStore(t, testTailnet(), st, api.Options{}))
	// Older than the raw samples, and within the week that history lasts unless an admin says more.
	at := time.Now().Add(-5 * 24 * time.Hour).Truncate(time.Hour)
	err := st.AddMetricsRollups(t.Context(), []store.MetricsRollup{
		{DeviceID: "laptop", Step: store.CoarseStep, At: at, N: 120, CPU: new(30.0), Mem: new(40.0)},
		{DeviceID: "laptop", Step: store.CoarseStep, At: at.Add(time.Hour), N: 120, CPU: new(50.0), Mem: new(60.0)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddPingRollups(t.Context(), []store.PingRollup{
		{DeviceID: "laptop", Step: store.CoarseStep, At: at, Pings: 60, Replies: 60, RTT: 12 * time.Millisecond},
	}); err != nil {
		t.Fatal(err)
	}

	for rg, step := range map[string]time.Duration{"30d": 2 * time.Hour, "90d": 6 * time.Hour} {
		rec := serve(h, newRequest(t, http.MethodGet, "/api/devices/laptop/history?range="+rg, phoneIP))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d %s, want 200", rg, rec.Code, rec.Body)
		}
		var got api.DeviceHistory
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.Step != step.Milliseconds() {
			t.Errorf("%s: steps of %dms, want %v", rg, got.Step, step)
		}
		// Both hours are in one bucket of 2 hours or more, or in two, with the
		// same average either way.
		var sum float64
		for _, p := range got.CPU {
			if p.V != nil {
				sum += *p.V
			}
		}
		if len(got.CPU) == 0 || len(got.CPU) > 2 || sum < 40 {
			t.Errorf("%s: CPU = %+v, want the average of 30 and 50 in one or two points", rg, got.CPU)
		}
		if len(got.RTT) != 1 || got.RTT[0].V == nil || *got.RTT[0].V != 12 {
			t.Errorf("%s: RTT = %+v, want the one point of 12 ms", rg, got.RTT)
		}
	}
}

func pointString(at time.Time, v *float64) string {
	if v == nil {
		return at.Format(time.TimeOnly) + " null"
	}
	return at.Format(time.TimeOnly) + " " + strconv.FormatFloat(*v, 'f', -1, 64)
}

// The feed records each ping once.
func TestFeed_recordsPings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := testStore(t)
		var (
			mu    sync.Mutex
			pings = map[string]tailnet.PingRecord{}
		)
		changed := make(chan struct{}, 1)
		ping := func(rec map[string]tailnet.PingRecord) {
			mu.Lock()
			pings = rec
			mu.Unlock()
			changed <- struct{}{}
		}
		feed := api.NewFeed(api.FeedOptions{
			Tailnet: func() tailnet.Snapshot {
				mu.Lock()
				defer mu.Unlock()
				return tailnet.Snapshot{Pings: pings}
			},
			TailnetChanged: changed,
			Store:          st,
		})
		go feed.Run(t.Context())
		synctest.Wait()

		// The server's ping failed on Bield's side, so it isn't a miss.
		first := time.Now()
		ping(map[string]tailnet.PingRecord{
			"laptop": {At: first, Result: &tailnet.PingResult{Latency: 10 * time.Millisecond}},
			"phone":  {At: first, Err: tailnet.ErrNoReply, Misses: 1},
			"server": {At: first, Err: errors.New("the local API went away")},
		})
		time.Sleep(time.Minute)
		// The phone went offline, so its last ping stays.
		ping(map[string]tailnet.PingRecord{
			"laptop": {At: time.Now(), Result: &tailnet.PingResult{Latency: 30 * time.Millisecond}},
			"phone":  {At: first, Err: tailnet.ErrNoReply},
			"server": {At: time.Now(), Result: &tailnet.PingResult{Latency: 20 * time.Millisecond}},
		})
		time.Sleep(time.Minute)
		synctest.Wait()

		for id, want := range map[string][2]int{"laptop": {2, 2}, "phone": {1, 0}, "server": {1, 1}} {
			buckets, err := st.RTTHistory(t.Context(), id, first.Add(-time.Hour), 24*time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			if len(buckets) != 1 || buckets[0].Pings != want[0] || buckets[0].Replies != want[1] {
				t.Errorf("%s history = %+v, want %d pings and %d replies", id, buckets, want[0], want[1])
			}
		}
	})
}

// The feed stores each device's metrics about every 30 seconds.
func TestFeed_recordsMetrics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := testStore(t)
		synctest.Wait()
		var (
			mu     sync.Mutex
			sample *hostmetrics.Sample
		)
		changed := make(chan struct{}, 1)
		measure := func(cpu float64) {
			mu.Lock()
			sample = &hostmetrics.Sample{At: time.Now(), CPU: &cpu, Mem: hostmetrics.Usage{Used: 1, Total: 4}, Load: &[3]float64{2, 1, 0}}
			mu.Unlock()
			changed <- struct{}{}
		}
		reg := agents.NewRegistry(st, nil)
		feed := api.NewFeed(api.FeedOptions{
			Tailnet: func() tailnet.Snapshot { return tailnet.Snapshot{} },
			Host: func() hostmetrics.Reading {
				mu.Lock()
				defer mu.Unlock()
				return hostmetrics.Reading{Sample: sample}
			},
			HostChanged: changed,
			Agents:      reg,
			Store:       st,
		})
		go feed.Run(t.Context())
		start := time.Now()
		// The hub measures itself every 5 seconds for 2 minutes, and an agent
		// sends a heartbeat every 15 seconds.
		var hb agents.Heartbeat
		if err := json.Unmarshal([]byte(`{"v":1,"metrics":{"cpu":3,"battery":{"pct":70},"disks":[{"mount":"/data","used":1,"total":4}],"drives":[{"name":"sda","read":1,"write":2}],"sensors":[{"name":"nvme0","temp":38.5}],"fans":[{"name":"fan1","rpm":0}],"gpus":[{"name":"a","usage":5,"memUsed":1,"memTotal":4}]}}`), &hb); err != nil {
			t.Fatal(err)
		}
		for i := range 24 {
			measure(float64(i))
			if i%3 == 0 {
				if _, err := reg.Record(t.Context(), "laptop", hb, time.Now()); err != nil {
					t.Fatal(err)
				}
			}
			time.Sleep(5 * time.Second)
			synctest.Wait()
		}

		rows := func(id string) []store.MetricsBucket {
			t.Helper()
			b, err := st.MetricsHistory(t.Context(), id, start, time.Second)
			if err != nil {
				t.Fatal(err)
			}
			return b
		}
		hub := rows(store.HubID)
		if len(hub) != 4 {
			t.Fatalf("hub rows = %d, want 4 in 2 minutes", len(hub))
		}
		for i, b := range hub {
			if at := b.Start.Sub(start); at != time.Duration(i)*30*time.Second || *b.CPU != float64(i*6) || *b.Mem != 25 {
				t.Errorf("hub row %d at %v = CPU %v, memory %v; want one every 30s", i, at, *b.CPU, *b.Mem)
			}
		}
		if laptop := rows("laptop"); len(laptop) != 4 || *laptop[0].CPU != 3 {
			t.Errorf("laptop rows = %d, want 4 with the agent's CPU", len(laptop))
		}
		disks, err := st.DiskHistory(t.Context(), "laptop", start, time.Second)
		if err != nil || len(disks) != 4 || disks[0].DiskUse != (store.DiskUse{Mount: "/data", Used: 25}) {
			t.Errorf("laptop disks = %+v, %v, want 4 rows of /data at 25%%", disks, err)
		}
		// The rates come from the second heartbeat on.
		drives, err := st.DriveHistory(t.Context(), "laptop", start, time.Second)
		if err != nil || len(drives) == 0 || drives[0].DriveIO != (store.DriveIO{Drive: "sda"}) {
			t.Errorf("laptop drives = %+v, %v, want rows of sda", drives, err)
		}
		sensors, err := st.SensorHistory(t.Context(), "laptop", start, time.Second)
		if err != nil || len(sensors) != 8 || sensors[0].SensorValue != (store.SensorValue{Kind: store.SensorFan, Sensor: "fan1"}) ||
			sensors[7].SensorValue != (store.SensorValue{Kind: store.SensorTemp, Sensor: "nvme0", Value: 38.5}) {
			t.Errorf("laptop sensors = %+v, %v, want 4 rows of fan1 stopped and 4 of nvme0 at 38.5", sensors, err)
		}
		gpus, err := st.GPUHistory(t.Context(), "laptop", start, time.Second)
		if err != nil || len(gpus) != 4 || !reflect.DeepEqual(gpus[0].GPUValue, store.GPUValue{GPU: "a", Usage: new(5.0), Mem: new(25.0)}) {
			t.Errorf("laptop GPUs = %+v, %v, want 4 rows of 5%% busy and 25%% of memory", gpus, err)
		}
	})
}

func TestDeviceUsage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := testStore(t)
		synctest.Wait()
		opts := withStore(t, testTailnet(), st, api.Options{})
		h := api.New(opts)
		get := func(target string) (api.DeviceUsage, int) {
			t.Helper()
			rec := serve(h, newRequest(t, http.MethodGet, target, laptopIP))
			var got api.DeviceUsage
			if rec.Code == http.StatusOK {
				if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
					t.Fatal(err)
				}
			}
			return got, rec.Code
		}
		if got, code := get("/api/devices/laptop/usage"); code != http.StatusOK || got.Sample != nil {
			t.Errorf("usage before any sample = %d %+v, want 200 and no sample", code, got)
		}

		// Three minutes of samples, one every 15 seconds.
		start := time.Now()
		for i := range 13 {
			opts.Usage.Record(t.Context(), "laptop", usage.Sample{
				At: time.Now(), Source: usage.SourceAgent,
				Groups: []usage.Group{{Key: "service:db", Kind: usage.KindService, Name: "db", CPU: float64(i), Mem: 100}},
			})
			time.Sleep(15 * time.Second)
		}
		got, code := get("/api/devices/laptop/usage")
		if code != http.StatusOK || got.Sample == nil || got.Sample.Groups[0].CPU != 12 || got.Interval != 15 {
			t.Errorf("latest usage = %d %+v, want the last sample, every 15s", code, got)
		}
		// The first minute's average.
		got, code = get("/api/devices/laptop/usage?at=" + strconv.FormatInt(start.Add(30*time.Second).UnixMilli(), 10))
		if code != http.StatusOK || got.Sample == nil || got.Sample.Groups[0].CPU != 1.5 {
			t.Errorf("usage at 30s = %d %+v, want the first minute", code, got.Sample)
		}
		if got, _ := get("/api/devices/laptop/usage?at=" + strconv.FormatInt(start.Add(-time.Hour).UnixMilli(), 10)); got.Sample != nil {
			t.Errorf("usage an hour before = %+v, want none", got.Sample)
		}
		for _, target := range []string{"/api/devices/laptop/usage?at=soon", "/api/devices/laptop/usage?at=-5"} {
			if _, code := get(target); code != http.StatusBadRequest {
				t.Errorf("GET %s = %d, want 400", target, code)
			}
		}
		if _, code := get("/api/devices/toaster/usage"); code != http.StatusNotFound {
			t.Errorf("GET a toaster's usage = %d, want 404", code)
		}

		rec := serve(h, newRequest(t, http.MethodGet, "/api/devices/laptop/usage/history?range=1h", laptopIP))
		var hist api.UsageHistory
		if err := json.Unmarshal(rec.Body.Bytes(), &hist); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("GET usage history = %d %s", rec.Code, rec.Body)
		}
		if hist.Minutes != 3 || len(hist.Consumers) != 1 || hist.Consumers[0].Name != "db" || len(hist.CPU) != 1 || len(hist.Mem) != 1 {
			t.Errorf("usage history = %+v, want 3 minutes of db", hist)
		}
		if rec := serve(h, newRequest(t, http.MethodGet, "/api/devices/laptop/usage/history?range=year", laptopIP)); rec.Code != http.StatusBadRequest {
			t.Errorf("GET usage history for a year = %d, want 400", rec.Code)
		}
	})
}
