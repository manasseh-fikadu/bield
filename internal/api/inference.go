package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/mod/semver"

	"github.com/manasseh-fikadu/bield/internal/control"
	"github.com/manasseh-fikadu/bield/internal/docker"
	"github.com/manasseh-fikadu/bield/internal/inference"
	"github.com/manasseh-fikadu/bield/internal/ssh"
	"github.com/manasseh-fikadu/bield/internal/store"
)

const notFinding = "an admin hasn't turned on finding local model runners, so Bield ignores the report"

// inferenceAnswer is what Bield tells an agent about model runners, in the
// answer to every heartbeat and inference report: whether to look for them,
// and whether to post a full report to POST /api/agent/inference, because
// Bield has none or the hash in the heartbeat (see inference.Beat) differs.
type inferenceAnswer struct {
	Enabled bool `json:"enabled"`
	Report  bool `json:"report,omitempty"`
	// Ports are where to look besides the usual ports, which agents before
	// 1.8.0 ignore. Only a heartbeat's answer has them.
	Ports []int `json:"ports,omitempty"`
}

// inferenceReply is the answer to POST /api/agent/inference. Error is there
// when Bield refused the report.
type inferenceReply struct {
	Error     string          `json:"error,omitempty"`
	Inference inferenceAnswer `json:"inference"`
}

// findRunners reports whether an admin turned on finding model runners. While
// it's off, Bield keeps none, so the first heartbeat or report after it's
// turned off drops them all.
func (h *handler) findRunners(r *http.Request) bool {
	if h.opts.Settings.Get(r.Context()).Inference.Find {
		return true
	}
	h.opts.Inference.Clear()
	return false
}

// takeInference takes the "inference" field of a heartbeat, which h.agentsMu
// is held for, and returns what to answer about it.
func (h *handler) takeInference(r *http.Request, historyID string, raw json.RawMessage) inferenceAnswer {
	if !h.findRunners(r) {
		return inferenceAnswer{}
	}
	return inferenceAnswer{Enabled: true, Report: h.opts.Inference.Beat(historyID, raw, time.Now()), Ports: h.runnerPorts(r, historyID)}
}

// runnerPorts returns the extra ports admins set for the machine whose history
// is kept under historyID. The machine Bield runs on can be two devices on the
// tailnet, Bield's and its own, and either's count.
func (h *handler) runnerPorts(r *http.Request, historyID string) []int {
	var out []int
	for _, id := range h.nodesOf(historyID) {
		ports, err := h.opts.Store.RunnerPorts(r.Context(), id)
		if err != nil {
			h.log.Error("read the ports of model runners", "device", id, "error", err)
			continue
		}
		out = append(out, ports...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// agentInference answers POST /api/agent/inference, the full report of a
// device's model runners (see inference.Report), which an agent sends when a
// heartbeat's answer asks for it. The answer says whether finding runners
// is on, as a heartbeat's does.
func (h *handler) agentInference(w http.ResponseWriter, r *http.Request) {
	_, historyID, ok := h.deviceByID(callerOf(r).node)
	if !ok {
		h.writeJSON(w, r, http.StatusNotFound, ErrorBody{Error: notOnTailnet + "; it tries again later"})
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, inference.MaxReport))
	if err != nil {
		h.writeJSON(w, r, http.StatusBadRequest, inferenceReply{Error: "can't read the report: " + err.Error(), Inference: inferenceAnswer{Enabled: h.findRunners(r)}})
		return
	}
	// As with a heartbeat, a revoke that lands while the report is read must
	// not leave runners from an agent that has no enrollment.
	h.agentsMu.RLock()
	defer h.agentsMu.RUnlock()
	if !h.stillEnrolled(w, r) {
		return
	}
	if !h.findRunners(r) {
		h.writeJSON(w, r, http.StatusConflict, inferenceReply{Error: notFinding})
		return
	}
	if err := h.opts.Inference.Report(historyID, body, time.Now()); err != nil {
		h.writeJSON(w, r, http.StatusBadRequest, inferenceReply{Error: err.Error(), Inference: inferenceAnswer{Enabled: true}})
		return
	}
	// A report comes only when the runners changed, so the page reads them
	// again at once.
	h.opts.Feed.Poke()
	h.log.Debug("took a report of model runners", "device", historyID)
	h.writeJSON(w, r, http.StatusOK, inferenceReply{Inference: inferenceAnswer{Enabled: true}})
}

// eventTexts say what happened to a runner last.
var eventTexts = map[string]string{
	inference.EventFound: "found", inference.EventNeedsKey: "needs its own key", inference.EventWentAway: "went away",
	inference.EventStarted: "started", inference.EventStopped: "stopped",
}

// listInference answers GET /api/inference with the runners of every machine.
// writeJSON leaves their ports, processes, units and containers out for
// viewers.
func (h *handler) listInference(w http.ResponseWriter, r *http.Request) {
	h.writeJSON(w, r, http.StatusOK, h.inferenceList(r, r.URL.Query().Get("device")))
}

// inferenceList returns the runners of every machine, or of the device with
// the ID device if it isn't "".
func (h *handler) inferenceList(r *http.Request, device string) InferenceList {
	out := InferenceList{Find: h.findRunners(r), BaseURL: h.appURL(r) + "/v1", LeftOut: []InferenceLeftOut{}, Runners: []InferenceRunner{}}
	p := h.opts.Feed.fresh(r.Context())
	if !out.Find {
		return out
	}
	access, now := h.opts.SSH.Access(), time.Now()
	// The snapshot's order picks which device names a machine with two, such
	// as the hub's; the list is by name.
	type machine struct {
		d   Device
		key string
	}
	var machines []machine
	seen := map[string]bool{}
	for _, d := range p.snap.Devices {
		_, key, ok := h.deviceByID(d.ID)
		if !ok || seen[key] || device != "" && d.ID != device {
			continue
		}
		seen[key] = true
		machines = append(machines, machine{d, key})
	}
	slices.SortStableFunc(machines, func(a, b machine) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.d.Name), strings.ToLower(b.d.Name)), cmp.Compare(a.d.DNSName, b.d.DNSName))
	})
	for _, m := range machines {
		d, key := m.d, m.key
		v, ok := h.opts.Inference.Device(key, now)
		if !ok {
			continue
		}
		if v.LeftOut > 0 {
			out.LeftOut = append(out.LeftOut, InferenceLeftOut{Device: d.ID, Count: v.LeftOut})
		}
		runners := make([]InferenceRunner, 0, len(v.Runners)+len(v.Gone))
		for _, run := range v.Runners {
			ir := InferenceRunner{
				Kind: run.Kind, Version: run.Version, Status: run.Status, Error: run.Error, Models: []InferenceModel{},
				Port: run.Port, Bind: run.Bind, PID: run.PID, Process: run.Process, Unit: run.Unit, UnitUser: run.UnitUser, Container: run.Container,
				LastEvent: InferenceEvent{Text: eventTexts[run.Last.What], At: run.Last.At}, unknownKind: run.UnknownKind,
			}
			ir.Served, ir.ServedReason = served(run, key, access)
			ir.Control, ir.ControlReason = h.runnerControl(run, d.OS, key, access)
			if run.Unit == "" && run.Container == "" && missesOwners(d) {
				ir.ControlReason = "the agent can't see which service or container it is, so update the agent to 1.8.0 or newer"
			}
			for _, m := range run.Models {
				im := InferenceModel{ID: m.ID, State: m.State, Type: m.Type, Ctx: m.Ctx, Size: m.Size, Quant: m.Quant}
				im.Requests1h, im.Errors1h = h.opts.Inference.Requests(key, run.Port, m.ID, now)
				ir.Models = append(ir.Models, im)
			}
			runners = append(runners, ir)
		}
		for _, g := range v.Gone {
			runners = append(runners, InferenceRunner{
				Kind: g.Kind, Status: InferenceGone, Served: InferenceServedNo, ServedReason: notRunning,
				Models: []InferenceModel{}, Port: g.Port, LastEvent: InferenceEvent{Text: eventTexts[g.Last.What], At: g.Last.At},
			})
		}
		slices.SortFunc(runners, func(a, b InferenceRunner) int {
			return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Port, b.Port))
		})
		for i := range runners {
			ir := &runners[i]
			ir.Device, ir.DeviceName, ir.Stale, ir.LastSeenAt = d.ID, d.Name, v.Stale, v.SeenAt
			ir.Name = inference.Labels[ir.Kind]
			if n := 1 + slices.IndexFunc(runners, func(o InferenceRunner) bool { return o.Kind == ir.Kind }); i+1 > n {
				ir.Name += " " + strconv.Itoa(i+2-n)
			}
		}
		out.Runners = append(out.Runners, runners...)
	}
	return out
}

// missesOwners reports whether a device's agent is a Linux one before 1.8.0,
// which can't name the service or container of a runner that another user runs,
// or Docker, unless it runs as root.
func missesOwners(d Device) bool {
	return strings.EqualFold(d.OS, "linux") && d.Agent != nil && d.Agent.Version != "" && semver.Compare("v"+d.Agent.Version, "v1.8.0") < 0
}

// notRunning is why Bield doesn't serve a runner that stopped or went away.
const notRunning = "it isn't running"

// runnerControl says how Bield can start and stop a runner of the device with
// os whose history is kept under key, or why it can't.
func (h *handler) runnerControl(run inference.Runner, os, key string, access map[string]ssh.Access) (InferenceControl, string) {
	a, hasSSH := access[key]
	switch {
	case strings.EqualFold(os, "windows"):
		return "", "Bield can't start or stop runners on Windows yet"
	case run.Unit == "" && run.Container == "":
		return "", "it isn't a systemd service or Docker container that the agent can see"
	case run.Kind == inference.OpenAI && !control.IsRunner(run.Unit, run.Container, run.Process):
		return "", "Bield doesn't know this kind of runner"
	case run.Container != "":
		if key == store.HubID {
			if _, err := h.opts.Docker.Host(key); err != nil {
				return "", "Bield finds no Docker on this machine"
			}
		} else if !hasSSH || a.DockerSocket == "" {
			return "", "Bield can't reach Docker on this machine"
		}
		return InferenceControlContainer, ""
	case !hasSSH:
		return "", "set up SSH for this machine"
	case a.State == ssh.StateFailing || a.State == ssh.StateHostKeyChanged:
		return "", "Bield's SSH login to this machine is failing"
	}
	return InferenceControlService, ""
}

// runnerAction answers POST /api/devices/{id}/inference/{port}/start and stop,
// for the runner that listens on port, or did. The agent says which service or
// container it is, so Bield only acts on one that the machine says is a model
// runner.
func (h *handler) runnerAction(start bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		d, key, ok := h.device(r)
		if !ok {
			h.notFound(w, r)
			return
		}
		device := h.deviceName(r, d.ID)
		refuse := func(status int, msg string) { h.writeJSON(w, r, status, ErrorBody{Error: msg}) }
		port, err := strconv.Atoi(r.PathValue("port"))
		if err != nil || port < 1 || port > 65535 {
			refuse(http.StatusBadRequest, "a port is 1-65535")
			return
		}
		var body InferenceAction
		if !h.readJSON(w, r, &body) {
			return
		}
		var run *inference.Runner
		if h.findRunners(r) {
			if v, ok := h.opts.Inference.Device(key, time.Now()); ok && !v.Stale {
				if i := slices.IndexFunc(v.Runners, func(o inference.Runner) bool { return o.Port == port }); i >= 0 {
					run = &v.Runners[i]
				}
			}
		}
		if run == nil {
			refuse(http.StatusNotFound, "The agent on "+device+" reports no model runner on port "+strconv.Itoa(port))
			return
		}
		label := inference.Labels[run.Kind]
		if body != (InferenceAction{Unit: run.Unit, UnitUser: run.UnitUser, Container: run.Container}) {
			refuse(http.StatusConflict, "Another runner is on port "+strconv.Itoa(port)+" of "+device+" now, so Bield didn't touch it")
			return
		}
		if stopped := run.Status == inference.Stopped; start != stopped {
			refuse(http.StatusConflict, label+" on "+device+map[bool]string{true: " is stopped already", false: " is running already"}[stopped])
			return
		}
		how, why := h.runnerControl(*run, d.OS, key, h.opts.SSH.Access())
		if how == "" {
			refuse(http.StatusConflict, "Bield can't start or stop "+label+" on "+device+": "+why)
			return
		}
		res := InferenceActionResult{Runner: label, Control: how, Name: run.Container}
		kind := EventKindContainer
		if how == InferenceControlService {
			res.Name, kind = run.Unit, EventKindProcess
		}
		// It goes on if the admin leaves, as a service can take its time.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), controlTimeout)
		defer cancel()
		if how == InferenceControlService {
			action := control.Stop
			if start {
				action = control.Start
			}
			err = control.RunnerUnit(ctx, h.opts.SSH, d.ID, run.Unit, run.UnitUser, action)
		} else {
			err = h.runnerContainer(ctx, key, run.Container, start)
		}
		if errors.Is(err, control.ErrNotRunner) {
			refuse(http.StatusConflict, printable(res.Name)+" on "+device+" doesn't look like a model runner, so Bield won't start or stop it from the Inference page")
			return
		}
		if how == InferenceControlContainer {
			if de, ok := errors.AsType[*docker.Error](err); ok && de.Status == http.StatusNotFound {
				h.opts.Inference.Drop(key, port)
			}
			if h.dockerError(w, r, err) {
				return
			}
		} else if h.controlError(w, r, device, err) {
			return
		}
		done := "Stopped "
		if start {
			done = "Started "
			h.opts.Inference.Started(key, *run, time.Now())
		} else {
			h.opts.Inference.Stopped(key, *run, time.Now())
		}
		h.opts.Feed.Poke()
		h.logAction(r, kind, d.ID, done+label+" ("+printable(res.Name)+") on "+device)
		h.writeJSON(w, r, http.StatusOK, res)
	}
}

// runnerContainer starts or stops the container called name on the machine
// whose history is kept under key, if Docker says it's a model runner's.
func (h *handler) runnerContainer(ctx context.Context, key, name string, start bool) error {
	host, err := h.opts.Docker.Host(key)
	if err != nil {
		return err
	}
	in, err := host.Client().Inspect(ctx, name)
	if err != nil {
		return err
	}
	if containerProtected(strings.TrimPrefix(in.Name, "/"), in.Config.Image) ||
		!control.IsRunner(in.Name, in.Config.Image, strings.Join(append(slices.Clone(in.Config.Entrypoint), in.Config.Cmd...), " ")) {
		return control.ErrNotRunner
	}
	action := docker.Stop
	if start {
		action = docker.Start
	}
	_, err = host.Do(ctx, name, action)
	return err
}

// served says how Bield reaches a runner of the device whose history is kept
// under key, by the plan's rule: on the machine it runs on, directly; else
// over SSH to 127.0.0.1, or at the machine's tailnet address if it has no
// working SSH login and the runner listens on all addresses. access is how
// Bield logs in to each machine.
func served(run inference.Runner, key string, access map[string]ssh.Access) (InferenceServed, string) {
	a, hasSSH := access[key]
	switch {
	case run.Status == inference.NeedsKey:
		return InferenceServedNo, "it needs its own key"
	case run.Status == inference.Stopped:
		return InferenceServedNo, notRunning
	case run.Status == inference.Starting:
		return InferenceServedNo, "it's starting"
	case run.Status != inference.Up:
		return InferenceServedNo, "it answers with an error"
	case key == store.HubID:
		return InferenceServedLocal, ""
	case hasSSH && a.State != ssh.StateFailing && a.State != ssh.StateHostKeyChanged:
		return InferenceServedSSH, ""
	case run.Bind == "all":
		return InferenceServedTailnet, ""
	case hasSSH:
		return InferenceServedNo, "Bield's SSH login to this machine is failing"
	}
	return InferenceServedNo, "set up SSH for this machine"
}
