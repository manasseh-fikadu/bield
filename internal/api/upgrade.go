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
	if at := f.opts.Upgrades.RequestedAt(); !at.IsZero() {
		out.RequestedAt = &at
		out.Failed = now.Sub(at) > release.InstallTimeout
	}
	return out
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
	err := f.opts.Upgrades.Request(now)
	switch {
	case errors.Is(err, release.ErrNotInstalled):
		h.writeJSON(w, r, http.StatusConflict, ErrorBody{Error: "Bield wasn't installed with install.sh, so it can't upgrade itself; see docs/upgrading.md"})
		return
	case err != nil:
		h.fail(w, r, "ask for an upgrade", err)
		return
	}
	h.log.Info("asked for an upgrade", "by", callerOf(r).login(), "from", f.opts.Version, "to", u.Version)
	h.logAction(r, EventKindUpgrade, "", "Asked to upgrade Bield from "+f.opts.Version+" to "+u.Version)
	f.Poke()
	h.writeJSON(w, r, http.StatusAccepted, f.update(now))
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
