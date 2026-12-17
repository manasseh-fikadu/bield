package api

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/manasseh-fikadu/bield/internal/inference"
)

const notFinding = "an admin hasn't turned on finding local model runners, so Bield ignores the report"

// inferenceAnswer is what Bield tells an agent about model runners, in the
// answer to every heartbeat and inference report: whether to look for them,
// and whether to post a full report to POST /api/agent/inference, because
// Bield has none or the hash in the heartbeat (see inference.Beat) differs.
type inferenceAnswer struct {
	Enabled bool `json:"enabled"`
	Report  bool `json:"report,omitempty"`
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
	return inferenceAnswer{Enabled: true, Report: h.opts.Inference.Beat(historyID, raw, time.Now())}
}

// agentInference answers POST /api/agent/inference, the full report of a
// device's model runners (see inference.Report), which an agent sends when a
// heartbeat's answer asks for it. It's for the machine Bield runs on too,
// which its heartbeats are refused for, so the answer says whether finding
// runners is on, as a heartbeat's does.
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
	h.log.Debug("took a report of model runners", "device", historyID)
	h.writeJSON(w, r, http.StatusOK, inferenceReply{Inference: inferenceAnswer{Enabled: true}})
}
