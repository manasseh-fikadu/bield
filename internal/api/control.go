package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/manasseh-fikadu/bield/internal/control"
	"github.com/manasseh-fikadu/bield/internal/docker"
	"github.com/manasseh-fikadu/bield/internal/usage"
)

const (
	// controlTimeout is how long Bield waits for systemctl or kill. A
	// service gets 90 seconds to stop before systemd kills it.
	controlTimeout = 2 * time.Minute
	// sampleMaxAge is how old the sample can be that a process to stop is
	// in. The UI loads one every few seconds while it's open.
	sampleMaxAge = 10 * time.Minute
)

// protectedWhy says why Bield wants a second yes.
const protectedWhy = " keeps Bield running or lets it reach the machine, so Bield only stops it once you confirm that too"

// readOptionalJSON is readJSON for a body that can be left out.
func (h *handler) readOptionalJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if r.ContentLength == 0 {
		return true
	}
	return h.readJSON(w, r, v)
}

// controlError answers with the status and message for an error from
// stopping something, and reports whether there was one.
func (h *handler) controlError(w http.ResponseWriter, r *http.Request, device string, err error) bool {
	var f *control.CommandError
	var prot *control.ProtectedError
	var msg string
	status := http.StatusConflict
	switch {
	case err == nil:
		return false
	case errors.Is(err, control.ErrBadUnit), errors.Is(err, control.ErrBadUser):
		status, msg = http.StatusBadRequest, err.Error()
	case errors.Is(err, control.ErrSudoPassword):
		msg = "Bield's SSH user on " + device + " isn't root, and sudo asks it for a password. Log in as root, or let the user run systemctl and kill with sudo without one (NOPASSWD)"
	case errors.Is(err, control.ErrSudoRefused):
		msg = "Bield's SSH user on " + device + " isn't root, and sudo doesn't let it do this. Log in as root, or let the user run systemctl and kill with sudo"
	case errors.Is(err, control.ErrNoSudo):
		msg = "Bield's SSH user on " + device + " isn't root, and " + device + " has no sudo. Log in as root to stop what other users run"
	case errors.Is(err, control.ErrNoSystemd):
		msg = device + " has no systemctl"
	case errors.Is(err, control.ErrGone):
		status, msg = http.StatusNotFound, "The process isn't running anymore"
	case errors.Is(err, control.ErrChanged):
		msg = "The PID belongs to another process now, so Bield didn't signal it"
	case errors.Is(err, control.ErrNotThread):
		msg = "Bield only stops threads of Claude Code, Codex, OpenCode and Pi"
	case errors.As(err, &prot):
		msg = prot.Name + protectedWhy
	case errors.As(err, &f):
		status, msg = http.StatusBadGateway, f.Error()
	default:
		return h.sshError(w, r, err)
	}
	h.writeJSON(w, r, status, ErrorBody{Error: msg})
	return true
}

// serviceAction answers POST /api/devices/{id}/services/stop and restart,
// which run systemctl over SSH, as the activity log keeps.
func (h *handler) serviceAction(a control.UnitAction, done string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		d, _, ok := h.device(r)
		if !ok {
			h.notFound(w, r)
			return
		}
		var body ServiceAction
		if !h.readJSON(w, r, &body) {
			return
		}
		unit, err := control.UnitName(body.Unit)
		if err != nil {
			h.writeJSON(w, r, http.StatusBadRequest, ErrorBody{Error: err.Error()})
			return
		}
		if control.Protected(unit) && !body.AllowProtected {
			h.writeJSON(w, r, http.StatusConflict, ErrorBody{Error: unit + protectedWhy})
			return
		}
		device := h.deviceName(r, d.ID)
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), controlTimeout)
		defer cancel()
		err = control.Unit(ctx, h.opts.SSH, d.ID, unit, body.User, a)
		if h.controlError(w, r, device, err) {
			return
		}
		what := unit
		if body.User != "" {
			what += " (" + body.User + "'s)"
		}
		h.logAction(r, EventKindProcess, d.ID, done+" "+printable(what)+" on "+device)
		h.writeJSON(w, r, http.StatusOK, ServiceActionResult{Unit: unit, User: body.User})
	}
}

// stopProcess answers POST /api/devices/{id}/processes/{pid}/stop, which
// sends a process SIGTERM, or SIGKILL with force, over SSH. Bield only
// signals a process in the device's latest sample, and only once it has
// checked that the PID is still that process.
func (h *handler) stopProcess(w http.ResponseWriter, r *http.Request) {
	d, historyID, ok := h.device(r)
	if !ok {
		h.notFound(w, r)
		return
	}
	pid, err := strconv.Atoi(r.PathValue("pid"))
	if err != nil || pid <= 0 {
		h.writeJSON(w, r, http.StatusBadRequest, ErrorBody{Error: "a PID is a number above 0"})
		return
	}
	var body ProcessStop
	if !h.readOptionalJSON(w, r, &body) {
		return
	}
	device := h.deviceName(r, d.ID)
	s, _, ok := h.opts.Usage.Latest(historyID)
	var p *usage.Proc
	for i := range s.Procs {
		if s.Procs[i].PID == pid {
			p = &s.Procs[i]
		}
	}
	seen := time.Since(s.At)
	switch {
	case !ok || p == nil:
		h.writeJSON(w, r, http.StatusNotFound, ErrorBody{Error: fmt.Sprintf(
			"Process %d isn't in the latest sample of what runs on %s, and Bield only stops what it has seen there", pid, device)})
		return
	case seen > sampleMaxAge:
		h.writeJSON(w, r, http.StatusConflict, ErrorBody{Error: "The latest sample of what runs on " + device +
			" is too old to be sure which process " + strconv.Itoa(pid) + " is. Wait for a new one"})
		return
	case pid == 1:
		h.writeJSON(w, r, http.StatusConflict, ErrorBody{Error: "PID 1 is " + device + "'s init, and stopping it stops the machine"})
		return
	case procProtected(*p) && !body.AllowProtected:
		h.writeJSON(w, r, http.StatusConflict, ErrorBody{Error: p.Name + protectedWhy})
		return
	}
	sig, done := control.Term, "Stopped"
	if body.Force {
		sig, done = control.Kill, "Force stopped"
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), controlTimeout)
	defer cancel()
	err = control.Send(ctx, h.opts.SSH, d.ID, control.Process{
		PID: pid, Name: p.Name, Seen: seen, AllowProtected: body.AllowProtected,
	}, sig)
	if h.controlError(w, r, device, err) {
		return
	}
	h.logAction(r, EventKindProcess, d.ID, fmt.Sprintf("%s %s (PID %d) on %s", done, printable(p.Name), pid, device))
	h.writeJSON(w, r, http.StatusOK, ProcessStopResult{PID: pid, Name: p.Name, Signal: string(sig)})
}

// groupProtected reports whether a group of processes is Bield, or what
// lets Bield reach the machine.
func groupProtected(kind usage.Kind, name string) bool {
	if kind == usage.KindService || kind == usage.KindUserService || kind == usage.KindOther {
		return control.Protected(name)
	}
	return false
}

// procProtected reports whether a process is PID 1, or one of Bield's or
// what lets Bield reach the machine.
func procProtected(p usage.Proc) bool {
	kind, name := usage.SplitKey(p.Group)
	return p.PID == 1 || control.Protected(p.Name) || groupProtected(kind, name)
}

// containerProtected reports whether a container runs Bield or Tailscale,
// by its name or its image's.
func containerProtected(name, image string) bool {
	repo, _, _ := strings.Cut(path.Base(image), "@")
	repo, _, _ = strings.Cut(repo, ":")
	return control.Protected(name) || (repo != "" && control.Protected(repo))
}

// containerImage returns the image of a container, given its ID, a prefix
// of it, or its name, or "" if Bield can't tell.
func containerImage(ctx context.Context, host *docker.Host, id string) string {
	list, err := host.Containers(ctx)
	if err != nil {
		return ""
	}
	for _, c := range list {
		if c.ID == id || (len(id) >= 4 && strings.HasPrefix(c.ID, id)) || c.Name() == id {
			return c.Image
		}
	}
	return ""
}
