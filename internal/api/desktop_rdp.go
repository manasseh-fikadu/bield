package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"net/http"
	"time"

	"github.com/coder/websocket"

	"github.com/manasseh-fikadu/bield/internal/desktop"
	"github.com/manasseh-fikadu/bield/internal/ssh"
	"github.com/manasseh-fikadu/bield/internal/store"
)

// desktopRDPWait is how long an RDP desktop that POST
// /api/devices/{id}/desktop/rdp opened waits for the browser's WebSocket.
const desktopRDPWait = time.Minute

// pendingRDP is an RDP desktop open on a device, waiting for the browser
// that asked for it to connect: a Wayland one in ds, or a Windows one,
// through guacd, in win.
type pendingRDP struct {
	sess     *desktopSession
	ds       *desktop.Session
	win      *desktop.WindowsOpen
	token    string
	deviceID string
	timer    *time.Timer
}

func (p *pendingRDP) close() {
	if p.ds != nil {
		_ = p.ds.Close()
	}
	if p.win != nil {
		_ = p.win.RDP.Close()
		_ = p.win.Guacd.Close()
	}
}

// openRDP answers POST /api/devices/{id}/desktop/rdp, which opens a
// device's RDP desktop: it reads the user name and password of GNOME's
// Desktop Sharing, or starts KRdp with one-time ones, and connects to it,
// then answers how the browser signs in, and a token for the WebSocket
// that carries the RDP, which it has desktopRDPWait to open.
func (h *handler) openRDP(w http.ResponseWriter, r *http.Request) {
	d, accessID, ok := h.desktopDevice(w, r, false)
	if !ok {
		return
	}
	_, on, err := h.opts.Store.Desktop(r.Context(), accessID)
	switch {
	case err != nil:
		h.fail(w, r, "read whether a desktop is on", err)
		return
	case !on:
		h.writeJSON(w, r, http.StatusConflict, ErrorBody{Error: "The desktop is turned off for this device. An admin turns it on from the device's page"})
		return
	}
	if h.sshOf(d).State == SSHStateNotSetUp {
		h.sshError(w, r, ssh.ErrNotSetUp)
		return
	}
	sess := &desktopSession{accessID: accessID, login: callerOf(r).login(), stop: make(chan struct{})}
	if err := h.desktopSessions.add(sess); err != nil {
		h.writeJSON(w, r, http.StatusConflict, ErrorBody{Error: err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), desktopOpenTimeout)
	defer cancel()
	ds, err := h.opts.Desktops.Open(ctx, d, desktop.Size{})
	if err != nil {
		h.desktopSessions.remove(sess)
		h.log.Info("couldn't open a desktop", "device", d, "error", err)
		h.desktopError(w, r, err)
		return
	}
	creds := ds.RDP()
	if creds == nil {
		_ = ds.Close()
		h.desktopSessions.remove(sess)
		h.writeJSON(w, r, http.StatusConflict, ErrorBody{Error: "This device's desktop speaks VNC, not RDP. Reload the page to open it"})
		return
	}
	p := &pendingRDP{sess: sess, ds: ds, token: rand.Text(), deviceID: d}
	h.desktopSessions.wait(p)
	h.writeJSON(w, r, http.StatusOK, DesktopRDP{Token: p.token, Username: creds.Username, Password: creds.Password})
}

// wait keeps p until the browser connects, for desktopRDPWait, and closes
// it then if it hasn't.
func (s *desktopSessions) wait(p *pendingRDP) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending == nil {
		s.pending = map[string]*pendingRDP{}
	}
	s.pending[p.token] = p
	p.timer = time.AfterFunc(desktopRDPWait, func() {
		s.mu.Lock()
		gone := s.pending[p.token] != p
		delete(s.pending, p.token)
		delete(s.open, p.sess)
		s.mu.Unlock()
		if !gone {
			p.close()
		}
	})
}

// claim returns the RDP desktop open with token on deviceID for login, and
// stops waiting for it, or nil.
func (s *desktopSessions) claim(token, deviceID, login string) *pendingRDP {
	s.mu.Lock()
	defer s.mu.Unlock()
	for t, p := range s.pending {
		if subtle.ConstantTimeCompare([]byte(t), []byte(token)) == 1 {
			if p.deviceID != deviceID || p.sess.login != login || !p.timer.Stop() {
				return nil
			}
			delete(s.pending, t)
			return p
		}
	}
	return nil
}

// connectRDP answers GET /api/devices/{id}/desktop/rdp, a WebSocket that
// carries RDP between IronRDP in the browser and the RDP desktop POST
// /api/devices/{id}/desktop/rdp opened. The browser's first message is an
// RDCleanPath request with that token, and the hub makes the TLS
// connection with the RDP server in its place (see desktop.StartRDP).
// What goes wrong is an RDCleanPath error, whose HTTP status says what it
// is: 403 for a token that's no good, 410 for a desktop an admin closed
// meanwhile.
func (h *handler) connectRDP(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		Subprotocols:    []string{"binary"},
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()
	conn.SetReadLimit(-1)
	ctx := r.Context()
	nc := websocket.NetConn(ctx, conn, websocket.MessageBinary)
	refuse := func(httpStatus int) {
		_ = nc.SetDeadline(time.Now().Add(desktopRefuseTimeout))
		_ = desktop.WriteCleanPathError(nc, desktop.CleanPathGeneralError, httpStatus)
		_ = conn.Close(websocket.StatusNormalClosure, "")
	}
	_ = nc.SetReadDeadline(time.Now().Add(desktopOpenTimeout))
	req, err := desktop.ReadCleanPath(nc)
	if err != nil {
		if ctx.Err() == nil {
			h.log.Info("a desktop's RDP request failed", "error", err)
			refuse(http.StatusBadRequest)
		}
		return
	}
	_ = nc.SetReadDeadline(time.Time{})
	d, _, ok := h.device(r)
	if !ok {
		refuse(http.StatusNotFound)
		return
	}
	c := callerOf(r)
	p := h.desktopSessions.claim(req.Token, d.ID, c.login())
	if p == nil {
		refuse(http.StatusForbidden)
		return
	}
	defer h.desktopSessions.remove(p.sess)
	if p.ds == nil {
		p.close()
		refuse(http.StatusForbidden)
		return
	}
	ds, sess := p.ds, p.sess
	defer func() { _ = ds.Close() }()
	select {
	case <-sess.stop:
		refuse(http.StatusGone)
		return
	default:
	}
	startCtx, cancel := context.WithTimeout(ctx, desktopOpenTimeout)
	err = ds.StartRDP(startCtx, nc, req)
	cancel()
	if err != nil {
		if _, told := errors.AsType[*desktop.CleanPathError](err); told || ctx.Err() == nil {
			h.log.Info("couldn't connect a desktop over RDP", "device", d.ID, "error", err)
		}
		return
	}
	name := h.deviceName(r, d.ID)
	h.logAction(r, EventKindDesktop, d.ID, "Opened the desktop of "+name)
	started := time.Now()
	why := h.bridgeDesktop(ctx, conn, nc, ds, sess, c)
	h.addEvent(ctx, store.Event{
		Kind: string(EventKindDesktop), DeviceID: d.ID, Actor: c.login(),
		Message: "Closed the desktop of " + name + " after " + roughly(time.Since(started)) + ": " + why,
	})
}
