package api

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/manasseh-fikadu/bield/internal/settings"
	"github.com/manasseh-fikadu/bield/internal/store"
	"github.com/manasseh-fikadu/bield/internal/tailnet"
)

// The longest a device's display name and notes can be, in characters.
const (
	maxDisplayName = 64
	maxNotes       = 4000
)

// maxRunnerPorts is how many extra ports for model runners a device can have.
// An agent looks at 30 at most, the usual ones included.
const maxRunnerPorts = 10

// historyRanges are the spans GET /api/devices/{id}/history covers, and the
// time each point sums up.
var historyRanges = map[string]struct{ span, step time.Duration }{
	"1h":  {time.Hour, time.Minute},
	"6h":  {6 * time.Hour, 2 * time.Minute},
	"24h": {24 * time.Hour, 5 * time.Minute},
	"7d":  {7 * 24 * time.Hour, time.Hour},
	// Past two days, a device's metrics and pings come from the buckets
	// that package store folds them into, which keep them up to 90 days.
	"30d": {30 * 24 * time.Hour, 2 * time.Hour},
	"90d": {90 * 24 * time.Hour, 6 * time.Hour},
}

// device returns the device on the tailnet with the ID in r's path, and the
// ID its history is kept under.
func (h *handler) device(r *http.Request) (tailnet.Device, string, bool) {
	return h.deviceByID(r.PathValue("id"))
}

// deviceByID returns the device on the tailnet with an ID, and the ID its
// history is kept under.
func (h *handler) deviceByID(id string) (tailnet.Device, string, bool) {
	st := h.opts.Snapshot().Status
	if st == nil {
		return tailnet.Device{}, "", false
	}
	if st.Self.ID == id {
		return st.Self, historyID(st.Self, true), true
	}
	for _, d := range st.Peers {
		if d.ID == id {
			return d, historyID(d, false), true
		}
	}
	return tailnet.Device{}, "", false
}

func (h *handler) notFound(w http.ResponseWriter, r *http.Request) {
	h.writeJSON(w, r, http.StatusNotFound, ErrorBody{Error: "no device with this ID is on the tailnet"})
}

// setDeviceSettings answers PUT /api/devices/{id}/settings, which replaces a
// device's settings, with the settings as they are now.
func (h *handler) setDeviceSettings(w http.ResponseWriter, r *http.Request) {
	d, historyID, ok := h.device(r)
	if !ok {
		h.notFound(w, r)
		return
	}
	var body SetDeviceSettings
	if !h.readJSON(w, r, &body) {
		return
	}
	if body.ExporterPort != 0 && historyID == store.HubID {
		h.writeJSON(w, r, http.StatusBadRequest, ErrorBody{Error: "Bield doesn't read a node_exporter on the machine it runs on"})
		return
	}
	kind := h.kindOf(d, body.Kind)
	ds, err := cleanSettings(body, d, kind, h.opts.Settings.Get(r.Context()).Thresholds)
	if err != nil {
		h.writeJSON(w, r, http.StatusBadRequest, ErrorBody{Error: err.Error()})
		return
	}
	if err := h.opts.Store.SetDeviceSettings(r.Context(), d.ID, ds); err != nil {
		h.fail(w, r, "save device settings", err)
		return
	}
	h.log.Info("changed a device's settings", "device", d.ID, "by", callerOf(r).login())
	h.logAction(r, EventKindDevice, d.ID, "Changed the settings of "+h.deviceName(r, d.ID))
	h.opts.Feed.exportersChanged()
	h.opts.Feed.Poke()
	h.writeJSON(w, r, http.StatusOK, DeviceSettings{
		DisplayName:  ds.DisplayName,
		Kind:         DeviceKind(ds.Kind),
		AlertOffline: alertOffline(d, ds),
		AlertRelayed: alertRelayed(kind, ds),
		AlertPings:   alertPings(d, ds),
		Thresholds:   newDeviceThresholds(ds.Thresholds),
		Notes:        ds.Notes,
		RunnerPorts:  ds.RunnerPorts,
		ExporterPort: ds.ExporterPort,
	})
}

// kindOf returns the kind of device d is: picked, if an admin picked one, or
// else the one Bield guesses, as the snapshot does. It doesn't build a
// snapshot to find the device's model, so the next one has the new settings.
func (h *handler) kindOf(d tailnet.Device, picked DeviceKind) DeviceKind {
	if validKind(picked) {
		return picked
	}
	self, model := d.SameMachine, ""
	if st := h.opts.Snapshot().Status; st != nil && st.Self.ID == d.ID {
		self = true
	}
	if p := h.opts.Feed.current(); p != nil {
		for _, x := range p.snap.Devices {
			if x.ID == d.ID && x.Info != nil {
				model = x.Info.Model
			}
		}
	}
	return inferKind(d, self, model)
}

// cleanSettings checks the settings an admin sent for d, which is a device of
// a kind, and returns them as the store keeps them. Alerting when d goes
// offline, relayed or misses pings is only stored if it differs from the default, so the
// default can change later. global are the settings' thresholds, which the
// device's own must fit with.
func cleanSettings(s SetDeviceSettings, d tailnet.Device, kind DeviceKind, global settings.Thresholds) (store.DeviceSettings, error) {
	name := strings.TrimSpace(s.DisplayName)
	switch {
	case utf8.RuneCountInString(name) > maxDisplayName:
		return store.DeviceSettings{}, errors.New("the display name is too long")
	case strings.ContainsFunc(name, unicode.IsControl):
		return store.DeviceSettings{}, errors.New("the display name can only be one line")
	case s.Kind != "" && !validKind(s.Kind):
		return store.DeviceSettings{}, errors.New("unknown kind of device " + string(s.Kind))
	case utf8.RuneCountInString(s.Notes) > maxNotes:
		return store.DeviceSettings{}, errors.New("the notes are too long")
	}
	ports := slices.Compact(slices.Sorted(slices.Values(s.RunnerPorts)))
	if len(ports) > maxRunnerPorts {
		return store.DeviceSettings{}, fmt.Errorf("a device can have at most %d extra ports for model runners", maxRunnerPorts)
	}
	if len(ports) > 0 && (ports[0] < 1 || ports[len(ports)-1] > 65535) {
		return store.DeviceSettings{}, errors.New("a port is 1-65535")
	}
	if s.ExporterPort < 0 || s.ExporterPort > 65535 {
		return store.DeviceSettings{}, errors.New("a port is 1-65535")
	}
	own := store.ThresholdOverrides(s.Thresholds)
	if err := global.CheckOverrides(own); err != nil {
		return store.DeviceSettings{}, err
	}
	out := store.DeviceSettings{
		DisplayName: name, Kind: string(s.Kind), Thresholds: own,
		Notes: strings.TrimRightFunc(s.Notes, unicode.IsSpace), RunnerPorts: ports, ExporterPort: s.ExporterPort,
	}
	if s.AlertOffline != nil && *s.AlertOffline != defaultAlertOffline(d) {
		out.AlertOffline = s.AlertOffline
	}
	if s.AlertRelayed != nil && *s.AlertRelayed != defaultAlertRelayed(kind) {
		out.AlertRelayed = s.AlertRelayed
	}
	if s.AlertPings != nil && *s.AlertPings != defaultAlertOffline(d) {
		out.AlertPings = s.AlertPings
	}
	return out, nil
}

// historyRange reads the range of a request for history, such as
// ?range=6h, which is 24h if it's left out. If the range is unknown, it
// answers with an error and returns false. Points start at multiples of the
// step, so the first starts a little before the span does.
func (h *handler) historyRange(w http.ResponseWriter, r *http.Request) (from, to time.Time, step time.Duration, ok bool) {
	rg, ok := historyRanges[cmp.Or(r.URL.Query().Get("range"), "24h")]
	if !ok {
		h.writeJSON(w, r, http.StatusBadRequest, ErrorBody{Error: "the range must be 1h, 6h, 24h, 7d, 30d or 90d"})
		return time.Time{}, time.Time{}, 0, false
	}
	to = time.Now()
	ms := rg.step.Milliseconds()
	return time.UnixMilli(to.Add(-rg.span).UnixMilli() / ms * ms), to, rg.step, true
}

// deviceHistory answers GET /api/devices/{id}/history.
func (h *handler) deviceHistory(w http.ResponseWriter, r *http.Request) {
	d, historyID, ok := h.device(r)
	if !ok {
		h.notFound(w, r)
		return
	}
	from, to, step, ok := h.historyRange(w, r)
	if !ok {
		return
	}
	pings, err := h.opts.Store.RTTHistory(r.Context(), d.ID, from, step)
	if err != nil {
		h.fail(w, r, "read a device's history", err)
		return
	}
	metrics, err := h.opts.Store.MetricsHistory(r.Context(), historyID, from, step)
	if err != nil {
		h.fail(w, r, "read a device's history", err)
		return
	}
	disks, err := h.opts.Store.DiskHistory(r.Context(), historyID, from, step)
	if err != nil {
		h.fail(w, r, "read a device's history", err)
		return
	}
	drives, err := h.opts.Store.DriveHistory(r.Context(), historyID, from, step)
	if err != nil {
		h.fail(w, r, "read a device's history", err)
		return
	}
	sensors, err := h.opts.Store.SensorHistory(r.Context(), historyID, from, step)
	if err != nil {
		h.fail(w, r, "read a device's history", err)
		return
	}
	gpus, err := h.opts.Store.GPUHistory(r.Context(), historyID, from, step)
	if err != nil {
		h.fail(w, r, "read a device's history", err)
		return
	}
	out := DeviceHistory{
		From: from, To: to, Step: step.Milliseconds(),
		CPU:     make([]Point, len(metrics)),
		Memory:  make([]Point, len(metrics)),
		Disk:    make([]Point, len(metrics)),
		Load:    make([]Point, len(metrics)),
		Temp:    make([]Point, len(metrics)),
		Battery: make([]Point, len(metrics)),
		Disks:   []DiskHistory{},
		Drives:  []DriveHistory{},
		Sensors: []SensorHistory{},
		Fans:    []FanHistory{},
		GPUs:    []GPUHistory{},
		NetRx:   make([]Point, len(metrics)),
		NetTx:   make([]Point, len(metrics)),
		RTT:     make([]Point, 0, len(pings)),
	}
	for i, b := range metrics {
		ts := b.Start.UnixMilli()
		out.CPU[i], out.Memory[i] = Point{ts, b.CPU}, Point{ts, b.Mem}
		out.Disk[i], out.Load[i] = Point{ts, b.Disk}, Point{ts, b.Load1}
		out.Temp[i], out.Battery[i] = Point{ts, b.Temp}, Point{ts, b.Battery}
		out.NetRx[i], out.NetTx[i] = Point{ts, b.NetRx}, Point{ts, b.NetTx}
	}
	for _, b := range disks {
		if n := len(out.Disks); n == 0 || out.Disks[n-1].Mount != b.Mount {
			out.Disks = append(out.Disks, DiskHistory{Mount: b.Mount})
		}
		d := &out.Disks[len(out.Disks)-1]
		d.Used = append(d.Used, Point{b.Start.UnixMilli(), &b.Used})
	}
	for _, b := range drives {
		if n := len(out.Drives); n == 0 || out.Drives[n-1].Name != b.Drive {
			out.Drives = append(out.Drives, DriveHistory{Name: b.Drive})
		}
		d, ts := &out.Drives[len(out.Drives)-1], b.Start.UnixMilli()
		d.Read, d.Write = append(d.Read, Point{ts, &b.Read}), append(d.Write, Point{ts, &b.Write})
	}
	for _, b := range sensors {
		p := Point{b.Start.UnixMilli(), &b.Value}
		if b.Kind == store.SensorFan {
			if n := len(out.Fans); n == 0 || out.Fans[n-1].Name != b.Sensor {
				out.Fans = append(out.Fans, FanHistory{Name: b.Sensor})
			}
			f := &out.Fans[len(out.Fans)-1]
			f.RPM = append(f.RPM, p)
			continue
		}
		if n := len(out.Sensors); n == 0 || out.Sensors[n-1].Name != b.Sensor {
			out.Sensors = append(out.Sensors, SensorHistory{Name: b.Sensor})
		}
		s := &out.Sensors[len(out.Sensors)-1]
		s.Temp = append(s.Temp, p)
	}
	for _, b := range gpus {
		if n := len(out.GPUs); n == 0 || out.GPUs[n-1].Name != b.GPU {
			out.GPUs = append(out.GPUs, GPUHistory{Name: b.GPU})
		}
		g, ts := &out.GPUs[len(out.GPUs)-1], b.Start.UnixMilli()
		g.Usage, g.Memory = append(g.Usage, Point{ts, b.Usage}), append(g.Memory, Point{ts, b.Mem})
		g.Power, g.Temp = append(g.Power, Point{ts, b.Power}), append(g.Temp, Point{ts, b.Temp})
	}
	for _, b := range pings {
		p := Point{TS: b.Start.UnixMilli()}
		if b.Replies > 0 {
			v := ms(b.RTT)
			p.V = &v
		}
		out.RTT = append(out.RTT, p)
	}
	h.writeJSON(w, r, http.StatusOK, out)
}
