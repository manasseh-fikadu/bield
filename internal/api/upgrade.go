package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/manasseh-fikadu/bield/internal/release"
)

// update returns the newer release of Bield that's out, and how far an
// upgrade to it got, or nil if there's none.
func (f *Feed) update(now time.Time) *HubUpdate {
	r := f.opts.Releases.Newer()
	if r == nil {
		return nil
	}
	out := &HubUpdate{Version: r.Version, URL: r.URL, Install: f.installs()}
	if at, rollback := f.opts.Upgrades.Requested(); !at.IsZero() && !rollback {
		out.RequestedAt = &at
		if u := f.upgradeStatus(now); u != nil {
			out.Failed = u.Step == UpgradeStepFailed || u.Step == UpgradeStepReverted
		}
	}
	return out
}

// upgradeShown is how long the last upgrade stays in the snapshot.
const upgradeShown = 7 * 24 * time.Hour

// upgradeStatus returns how the last change of Bield's version went, or how
// far it is, or nil if there's nothing to say.
func (f *Feed) upgradeStatus(now time.Time) *HubUpgrade {
	st := f.opts.Upgrades.Status()
	// What install.sh writes is in whole seconds.
	at, rollback := f.opts.Upgrades.Requested()
	if !at.IsZero() && (st == nil || st.Started.Before(at.Truncate(time.Second))) {
		out := &HubUpgrade{Rollback: rollback, From: f.opts.Version, Step: UpgradeStepRequested, StartedAt: at, UpdatedAt: at}
		if rollback {
			if p := f.opts.Upgrades.Previous(); p != nil {
				out.To = p.Version
			}
		} else if r := f.opts.Releases.Newer(); r != nil {
			out.To = r.Version
		}
		if now.Sub(at) > release.InstallTimeout {
			out.Step, out.Error = UpgradeStepFailed, "the service that changes Bield's version didn't start"
		}
		return out
	}
	if st == nil || now.Sub(st.Updated) > upgradeShown {
		return nil
	}
	out := &HubUpgrade{
		Rollback: st.Rollback, From: st.From, To: st.To, Step: UpgradeStep(st.Step), Error: st.Error,
		StartedAt: st.Started, UpdatedAt: st.Updated,
	}
	// This is about the version that runs, unless someone replaced it since.
	runs := st.To
	if st.Step != release.StepDone && f.opts.Version != st.To {
		runs = st.From
	}
	if f.opts.Version != runs {
		return nil
	}
	if out.Step != UpgradeStepDone && out.Step != UpgradeStepFailed && out.Step != UpgradeStepReverted && !st.Running(now) {
		// install.sh was stopped, such as by a restart of the machine.
		out.Step, out.Error = UpgradeStepFailed, "it stopped before it was done"
		if f.opts.Version == st.To {
			out.Step, out.Error = UpgradeStepDone, ""
		}
	}
	return out
}

// previous returns the version Bield can go back to, or nil.
func (f *Feed) previous() *HubPrevious {
	p := f.opts.Upgrades.Previous()
	if p == nil {
		return nil
	}
	return &HubPrevious{Version: p.Version, UpgradedAt: p.Upgraded, LosesData: p.LosesData}
}

// installs says how a newer release gets installed on this Bield.
func (f *Feed) installs() UpdateInstall {
	switch {
	case f.opts.Upgrades != nil || f.opts.Demo:
		return UpdateInstallService
	case f.opts.InDocker:
		return UpdateInstallDocker
	default:
		return UpdateInstallManual
	}
}

// upgrade answers POST /api/upgrade, which asks install.sh's upgrade service
// to install the latest release. The service restarts Bield when it's done,
// so the answer only says it was asked.
func (h *handler) upgrade(w http.ResponseWriter, r *http.Request) {
	f := h.opts.Feed
	now := time.Now()
	u := f.update(now)
	if u == nil {
		h.writeJSON(w, r, http.StatusConflict, ErrorBody{Error: "Bield doesn't know of a newer release than " + f.opts.Version})
		return
	}
	if err := f.opts.Upgrades.Request(now); err != nil {
		h.refuseUpgrade(w, r, "ask for an upgrade", err)
		return
	}
	h.log.Info("asked for an upgrade", "by", callerOf(r).login(), "from", f.opts.Version, "to", u.Version)
	h.logAction(r, EventKindUpgrade, "", "Asked to upgrade Bield from "+f.opts.Version+" to "+u.Version)
	f.Poke()
	h.writeJSON(w, r, http.StatusAccepted, f.update(now))
}

// rollback answers POST /api/rollback, which asks install.sh's rollback
// service to put back the version from before the last upgrade. Like upgrade,
// it only says it was asked.
func (h *handler) rollback(w http.ResponseWriter, r *http.Request) {
	f := h.opts.Feed
	now := time.Now()
	to := f.previous()
	if err := f.opts.Upgrades.RequestRollback(now); err != nil {
		h.refuseUpgrade(w, r, "ask to go back", err)
		return
	}
	h.log.Info("asked to go back to the version before", "by", callerOf(r).login(), "from", f.opts.Version, "to", to.Version)
	h.logAction(r, EventKindUpgrade, "", "Asked to go back from Bield "+f.opts.Version+" to "+to.Version)
	f.Poke()
	h.writeJSON(w, r, http.StatusAccepted, f.upgradeStatus(now))
}

// refuseUpgrade answers a request to change Bield's version that failed with
// err, doing what.
func (h *handler) refuseUpgrade(w http.ResponseWriter, r *http.Request, what string, err error) {
	var msg string
	switch {
	case errors.Is(err, release.ErrNotInstalled):
		msg = "Bield wasn't installed with install.sh, so it can't upgrade itself; see docs/upgrading.md"
	case errors.Is(err, release.ErrNoPrevious):
		msg = "Bield has no earlier version to go back to; see docs/upgrading.md"
	case errors.Is(err, release.ErrBusy):
		msg = "Bield is already changing its version"
	default:
		h.fail(w, r, what, err)
		return
	}
	h.writeJSON(w, r, http.StatusConflict, ErrorBody{Error: msg})
}

// checkUpdates answers POST /api/update-check, which looks for a newer
// release right away, for the button in Settings. The banner and the feed
// show one it finds.
func (h *handler) checkUpdates(w http.ResponseWriter, r *http.Request) {
	f := h.opts.Feed
	c := f.opts.Releases.CheckNow(r.Context())
	out := UpdateCheck{Current: f.opts.Version, Off: c.Off, NotRelease: c.NotRelease, Update: f.update(time.Now())}
	if c.Latest != nil {
		out.Latest = c.Latest.Version
	}
	if !c.At.IsZero() {
		out.CheckedAt = &c.At
	}
	if c.Err != nil {
		out.Error = c.Err.Error()
	}
	if out.Update != nil {
		f.Poke()
	}
	h.writeJSON(w, r, http.StatusOK, out)
}
