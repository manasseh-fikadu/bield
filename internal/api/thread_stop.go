package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/manasseh-fikadu/bield/internal/control"
	"github.com/manasseh-fikadu/bield/internal/threads"
)

const (
	// threadWait is how long Bield waits for a thread's process to end
	// after it sent the signal.
	threadWait = 5 * time.Second
	// termKept is how long Bield remembers a SIGTERM that didn't stop a
	// thread, so that the next Stop sends SIGKILL.
	termKept = 10 * time.Minute
)

// threadEnded is why Bield refuses to signal a thread's process.
const threadEnded = "The thread already ended, so Bield didn't signal its process"

// sentTerms are the threads whose process got a SIGTERM and was still
// running, by device, tool, ID, PID and start, with when.
type sentTerms struct {
	mu sync.Mutex
	at map[string]time.Time
}

// sent reports whether key got a SIGTERM in the last termKept.
func (s *sentTerms) sent(key string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	at, ok := s.at[key]
	return ok && now.Sub(at) < termKept
}

// set remembers that key got a SIGTERM now, or with sent false, forgets it.
func (s *sentTerms) set(key string, now time.Time, sent bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, at := range s.at {
		if now.Sub(at) >= termKept {
			delete(s.at, k)
		}
	}
	switch {
	case !sent:
		delete(s.at, key)
	case s.at == nil:
		s.at = map[string]time.Time{key: now}
	default:
		s.at[key] = now
	}
}

// stopThread answers POST /api/threads/{device}/{id}/stop, which sends the
// process of a thread SIGTERM over SSH, once it has checked that the PID is
// still that thread's: it started when the agent said, and runs the tool.
// One still running threadWait later is answered as such, and the next Stop
// sends it SIGKILL.
func (h *handler) stopThread(w http.ResponseWriter, r *http.Request) {
	d, historyID, ok := h.deviceByID(r.PathValue("device"))
	if !ok {
		h.notFound(w, r)
		return
	}
	device := h.deviceName(r, d.ID)
	v, _ := h.opts.Threads.Device(historyID, time.Now())
	var t *threads.Thread
	for i := range v.Threads {
		if v.Threads[i].ID == r.PathValue("id") {
			t = &v.Threads[i]
			break
		}
	}
	if t == nil {
		h.writeJSON(w, r, http.StatusNotFound, ErrorBody{Error: "There's no such thread on " + device})
		return
	}
	key := historyID + "\x00" + t.Tool + "\x00" + t.ID + "\x00" + strconv.Itoa(t.PID) + "\x00" + t.PIDStart
	sig := control.Term
	if h.terms.sent(key, time.Now()) {
		sig = control.Kill
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), controlTimeout)
	defer cancel()
	p := control.ThreadProcess{PID: t.PID, Start: t.PIDStart, Tool: t.Tool}
	err := control.StopThread(ctx, h.opts.SSH, d.ID, p, sig, threadWait)
	running := errors.Is(err, control.ErrStillRunning)
	switch {
	case errors.Is(err, control.ErrGone), errors.Is(err, control.ErrChanged):
		h.terms.set(key, time.Now(), false)
		h.writeJSON(w, r, http.StatusConflict, ErrorBody{Error: threadEnded})
		return
	case !running && h.controlError(w, r, device, err):
		return
	}
	h.terms.set(key, time.Now(), running)
	title := printable(threadTitle(*t, true))
	msg := "Stopped the thread " + title + " on " + device
	switch {
	case running:
		msg = "Sent the thread " + title + " on " + device + " SIG" + string(sig) + ", and it's still running"
	case sig == control.Kill:
		msg = "Force stopped the thread " + title + " on " + device
	}
	h.logAction(r, EventKindProcess, d.ID, msg)
	h.writeJSON(w, r, http.StatusOK, ThreadStopResult{Signal: string(sig), Running: running})
}
