package api

import (
	"errors"
	"net/http"

	"github.com/manasseh-fikadu/bield/internal/cloud"
)

// cloudLink answers GET /api/cloud.
func (h *handler) cloudLink(w http.ResponseWriter, r *http.Request) {
	h.writeJSON(w, r, http.StatusOK, newCloudLink(h.opts.Cloud.Status()))
}

func newCloudLink(s cloud.Status) CloudLink {
	out := CloudLink{URL: s.URL, Linked: s.Linked, Name: s.Name, Organization: s.Organization, LinkedBy: s.LinkedBy}
	if !s.LinkedAt.IsZero() {
		out.LinkedAt = &s.LinkedAt
	}
	if !s.SentAt.IsZero() {
		out.SentAt = &s.SentAt
	}
	if !s.EndedAt.IsZero() {
		out.EndedAt = &s.EndedAt
	}
	if s.Err != nil {
		out.Error = s.Err.Error()
	}
	return out
}

// linkCloud answers POST /api/cloud/link.
func (h *handler) linkCloud(w http.ResponseWriter, r *http.Request) {
	var in CloudCode
	if !h.readJSON(w, r, &in) {
		return
	}
	s, err := h.opts.Cloud.Link(r.Context(), in.Code, callerOf(r).login())
	if h.cloudFailed(w, r, "link to Bield Cloud", err) {
		return
	}
	h.log.Info("linked to Bield Cloud", "name", s.Name, "by", callerOf(r).login())
	h.logAction(r, EventKindSettings, "", "Linked this Bield to Bield Cloud as "+s.Name)
	h.writeJSON(w, r, http.StatusOK, newCloudLink(s))
}

// unlinkCloud answers DELETE /api/cloud/link.
func (h *handler) unlinkCloud(w http.ResponseWriter, r *http.Request) {
	err := h.opts.Cloud.Unlink(r.Context())
	var out CloudUnlinked
	if e, ok := errors.AsType[*cloud.UnavailableError](err); ok {
		out.Warning = "This Bield is unlinked, but Bield Cloud couldn't be told, so unlink it there too, or it will say this Bield went quiet: " + e.Err.Error()
	} else if h.cloudFailed(w, r, "unlink from Bield Cloud", err) {
		return
	}
	h.log.Info("unlinked from Bield Cloud", "by", callerOf(r).login())
	h.logAction(r, EventKindSettings, "", "Unlinked this Bield from Bield Cloud")
	h.writeJSON(w, r, http.StatusOK, out)
}

// cloudFailed answers a request that err ended, and reports whether it did.
func (h *handler) cloudFailed(w http.ResponseWriter, r *http.Request, what string, err error) bool {
	_, unavailable := errors.AsType[*cloud.UnavailableError](err)
	var status int
	switch {
	case err == nil:
		return false
	case errors.Is(err, cloud.ErrLinked), errors.Is(err, cloud.ErrNotLinked):
		status = http.StatusConflict
	case errors.Is(err, cloud.ErrCode), errors.Is(err, cloud.ErrTooMany):
		status = http.StatusBadRequest
	case unavailable:
		status = http.StatusBadGateway
	default:
		h.fail(w, r, what, err)
		return true
	}
	h.writeJSON(w, r, status, ErrorBody{Error: err.Error()})
	return true
}
