package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/manasseh-fikadu/bield/internal/store"
)

// maxThreadsReport is the largest full report of threads Bield reads: 100
// threads of a few hundred bytes each, with room to spare.
const maxThreadsReport = 256 << 10

const notWatched = "an admin hasn't turned on watching AI tools for this device, so Bield ignores the report"

// threadsAnswer is what a heartbeat's reply tells an agent that sent a
// "threads" field (see threads.Beat): whether to post a full report to POST
// /api/agent/threads, because Bield has none or its hash differs.
type threadsAnswer struct {
	Report bool `json:"report"`
}

// takeThreads takes the "threads" field of a heartbeat from a device whose
// coding tools are watched, and returns what to answer about it: nothing if
// the heartbeat had none, as from an agent older than threads.
func (h *handler) takeThreads(historyID string, raw json.RawMessage) *threadsAnswer {
	if len(raw) == 0 {
		return nil
	}
	report, changed := h.opts.Threads.Beat(historyID, raw, time.Now())
	if changed {
		h.opts.Feed.Poke()
	}
	return &threadsAnswer{Report: report}
}

// agentThreads answers POST /api/agent/threads, the full report of a device's
// live threads (see threads.Report), which an agent sends when a heartbeat's
// reply asks for it. It's for the machine Bield runs on too, which its
// heartbeats are refused for.
func (h *handler) agentThreads(w http.ResponseWriter, r *http.Request) {
	_, historyID, ok := h.deviceByID(callerOf(r).node)
	if !ok {
		h.writeJSON(w, r, http.StatusNotFound, ErrorBody{Error: notOnTailnet + "; it tries again later"})
		return
	}
	if !h.codingEnabled(r, historyID) {
		h.writeJSON(w, r, http.StatusConflict, ErrorBody{Error: notWatched})
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxThreadsReport))
	if err != nil {
		h.writeJSON(w, r, http.StatusBadRequest, ErrorBody{Error: "can't read the report: " + err.Error()})
		return
	}
	// As with a heartbeat, a revoke that lands while the report is read must
	// not leave threads from an agent that has no enrollment.
	h.agentsMu.RLock()
	defer h.agentsMu.RUnlock()
	if !h.stillEnrolled(w, r) {
		return
	}
	// Watching may have been turned off while the report was read.
	if !h.codingEnabled(r, historyID) {
		h.writeJSON(w, r, http.StatusConflict, ErrorBody{Error: notWatched})
		return
	}
	changed, err := h.opts.Threads.Report(historyID, body, time.Now())
	if err != nil {
		h.writeJSON(w, r, http.StatusBadRequest, ErrorBody{Error: err.Error()})
		return
	}
	if changed {
		h.opts.Feed.Poke()
	}
	h.log.Debug("took a report of threads", "device", historyID)
	w.WriteHeader(http.StatusNoContent)
}

// stillEnrolled checks the agent's secret again, which h.agentsMu must be
// held for, and answers 401 if an admin revoked it.
func (h *handler) stillEnrolled(w http.ResponseWriter, r *http.Request) bool {
	switch _, err := h.opts.Store.EnrolledNode(r.Context(), bearer(r)); {
	case errors.Is(err, store.ErrUnknownSecret):
		w.Header().Set("WWW-Authenticate", "Bearer")
		h.writeJSON(w, r, http.StatusUnauthorized, ErrorBody{Error: unknownSecret})
		return false
	case err != nil:
		h.fail(w, r, "look up an agent's secret", err)
		return false
	}
	return true
}

// hubBeat answers the heartbeat of an agent on the machine Bield runs on,
// which is there to read the coding tools: Bield measures the machine itself,
// so only the heartbeat's threads count.
func (h *handler) hubBeat(w http.ResponseWriter, r *http.Request) {
	reply := heartbeatReply{Coding: codingFlag{Enabled: true}}
	var hb struct {
		Threads json.RawMessage `json:"threads"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, maxHeartbeat)).Decode(&hb) == nil && len(hb.Threads) > 0 {
		h.agentsMu.RLock()
		defer h.agentsMu.RUnlock()
		if !h.stillEnrolled(w, r) {
			return
		}
		if h.codingEnabled(r, store.HubID) {
			reply.Threads = h.takeThreads(store.HubID, hb.Threads)
		}
	}
	h.writeJSON(w, r, http.StatusOK, reply)
}
