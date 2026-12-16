package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/manasseh-fikadu/bield/internal/desktop"
	"github.com/manasseh-fikadu/bield/internal/guac"
	"github.com/manasseh-fikadu/bield/internal/store"
	"github.com/manasseh-fikadu/bield/internal/tailnet"
)

// windowsProbeTimeout is how long GET /api/devices/{id}/desktop waits for
// Remote Desktop and guacd to answer.
const windowsProbeTimeout = 5 * time.Second

// guacBatch is the most the hub puts in one WebSocket message to the
// browser, of the instructions guacd has sent.
const guacBatch = 16 << 10

// windowsDesktop answers GET /api/devices/{id}/desktop for a Windows machine
// at addr, whose desktop opens over RDP through guacd: it says whether guacd
// and Remote Desktop answer. With a VNC password, it opens through VNC
// instead (see vncDesktop).
func (h *handler) windowsDesktop(w http.ResponseWriter, r *http.Request, d tailnet.Device, addr string, out DeviceDesktop) {
	out.Session, out.Protocol, out.Server = "windows", DesktopProtocolGuacamole, "Remote Desktop"
	out.OpenBy = h.desktopSessions.openBy(d.ID)
	on, enabled, err := h.opts.Store.Desktop(r.Context(), d.ID)
	if err != nil {
		h.fail(w, r, "read whether a desktop is on", err)
		return
	}
	if enabled {
		out.Enabled, out.EnabledBy, out.EnabledAt = true, on.EnabledBy, &on.EnabledAt
	}
	v, vnc, err := h.opts.Store.VNCPassword(r.Context(), d.ID)
	if err != nil {
		h.fail(w, r, "read a VNC password", err)
		return
	}
	if vnc {
		h.vncDesktop(w, r, d, v, out)
		return
	}
	g := h.opts.Guacd
	switch {
	case g == nil:
		out.Reason = desktop.ReasonNoGuacd
	case !d.Online:
		out.Reason = "This machine is offline"
	default:
		ctx, cancel := context.WithTimeout(r.Context(), windowsProbeTimeout)
		defer cancel()
		if out.Reason = h.probeWindows(ctx, g, addr); out.Reason == "" {
			out.State = DesktopStateReady
		}
	}
	h.writeJSON(w, r, http.StatusOK, out)
}

// probeWindows says why the desktop of the Windows machine at addr can't
// open, or "" if guacd and Remote Desktop both answer.
func (h *handler) probeWindows(ctx context.Context, g *desktop.Guacd, addr string) string {
	gc, err := g.DialGuacd(ctx)
	if err != nil {
		return desktopMessage(err)
	}
	_ = gc.Close()
	rc, err := g.DialRDP(ctx, addr)
	if err != nil {
		return desktopMessage(err)
	}
	_ = rc.Close()
	return ""
}

// windowsTarget returns the Windows machine a request is about and where
// its Remote Desktop is, or answers the request and returns false.
func (h *handler) windowsTarget(w http.ResponseWriter, r *http.Request) (tailnet.Device, string, bool) {
	d, _, ok := h.device(r)
	if !ok {
		h.notFound(w, r)
		return d, "", false
	}
	addr, ok := desktop.WindowsAddr(d.OS, d.IPs)
	if !ok || h.opts.Snapshot().Status.Self.ID == d.ID {
		h.writeJSON(w, r, http.StatusConflict, ErrorBody{Error: "This device isn't a Windows machine. Reload the page to open its desktop"})
		return d, "", false
	}
	if h.opts.Guacd == nil {
		h.writeJSON(w, r, http.StatusConflict, ErrorBody{Error: desktop.ReasonNoGuacd})
		return d, "", false
	}
	return d, addr, true
}

// openWindows answers POST /api/devices/{id}/desktop/guacamole, which opens
// a Windows machine's desktop: it connects to Remote Desktop over the
// tailnet and to guacd, and answers a token for the WebSocket that signs
// in with the Windows account in the body, which it has desktopRDPWait to
// open. Bield keeps the password only until then.
func (h *handler) openWindows(w http.ResponseWriter, r *http.Request) {
	d, addr, ok := h.windowsTarget(w, r)
	if !ok {
		return
	}
	var body DesktopWindowsOpen
	if !h.readJSON(w, r, &body) {
		return
	}
	body.Username = strings.TrimSpace(body.Username)
	if body.Username == "" || body.Password == "" {
		h.writeJSON(w, r, http.StatusBadRequest, ErrorBody{Error: "Sign in with the name and password of an account on the machine"})
		return
	}
	_, on, err := h.opts.Store.Desktop(r.Context(), d.ID)
	switch {
	case err != nil:
		h.fail(w, r, "read whether a desktop is on", err)
		return
	case !on:
		h.writeJSON(w, r, http.StatusConflict, ErrorBody{Error: "The desktop is turned off for this device. An admin turns it on from the device's page"})
		return
	}
	sess := &desktopSession{accessID: d.ID, login: callerOf(r).login(), stop: make(chan struct{})}
	if err := h.desktopSessions.add(sess); err != nil {
		h.writeJSON(w, r, http.StatusConflict, ErrorBody{Error: err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), desktopOpenTimeout)
	defer cancel()
	g := h.opts.Guacd
	gc, err := g.DialGuacd(ctx)
	if err != nil {
		h.desktopSessions.remove(sess)
		h.desktopError(w, r, err)
		return
	}
	rc, err := g.DialRDP(ctx, addr)
	if err != nil {
		_ = gc.Close()
		h.desktopSessions.remove(sess)
		h.desktopError(w, r, err)
		return
	}
	size := desktop.Size{Width: body.Width, Height: body.Height}
	if size.Width < 1 || size.Height < 1 || size.Width > desktop.MaxSide || size.Height > desktop.MaxSide {
		size = desktop.Size{Width: 1280, Height: 800}
	}
	p := &pendingRDP{sess: sess, token: rand.Text(), deviceID: d.ID, win: &desktop.WindowsOpen{
		RDP: rc, Guacd: gc,
		Login: desktop.WindowsLogin{Username: body.Username, Password: body.Password},
		Size:  size, DPI: min(max(body.DPI, 0), 480), Timezone: body.Timezone,
		Name: callerOf(r).login(),
	}}
	h.desktopSessions.wait(p)
	h.writeJSON(w, r, http.StatusOK, DesktopGuacamole{Token: p.token})
}

// connectWindows answers GET /api/devices/{id}/desktop/guacamole, a
// WebSocket that carries the Guacamole protocol between the browser and
// guacd, for the desktop POST /api/devices/{id}/desktop/guacamole opened with
// the token in the query. Why it can't open is an error instruction, which
// the browser shows.
func (h *handler) connectWindows(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		Subprotocols:    []string{"guacamole"},
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()
	ctx := r.Context()
	refuse := func(message string, code int) {
		wctx, cancel := context.WithTimeout(ctx, desktopRefuseTimeout)
		defer cancel()
		_ = conn.Write(wctx, websocket.MessageText, []byte(guac.EncodeError(message, code)))
		_ = conn.Close(websocket.StatusNormalClosure, "")
	}
	d, _, ok := h.device(r)
	if !ok {
		refuse("No device with this ID is on the tailnet", guac.StatusClientBadRequest)
		return
	}
	c := callerOf(r)
	p := h.desktopSessions.claim(r.URL.Query().Get("token"), d.ID, c.login())
	if p == nil {
		refuse("That desktop was already opened, or it waited too long. Reconnect to open it again", guac.StatusClientForbidden)
		return
	}
	sess := p.sess
	defer h.desktopSessions.remove(sess)
	if p.win == nil || h.opts.Guacd == nil {
		p.close()
		refuse("This desktop isn't a Windows one. Reload the page to open it", guac.StatusClientBadRequest)
		return
	}
	select {
	case <-sess.stop:
		p.close()
		refuse(closedSaying[sess.why], guac.StatusSessionClosed)
		return
	default:
	}
	openCtx, cancel := context.WithTimeout(ctx, desktopOpenTimeout)
	ws, err := h.opts.Guacd.Open(openCtx, *p.win)
	cancel()
	p.win.Login = desktop.WindowsLogin{}
	if err != nil {
		h.log.Info("guacd turned down a desktop", "device", d.ID, "error", err)
		message, code := "Bield couldn't open the desktop through guacd: "+err.Error(), guac.StatusUpstreamError
		if ge, ok := errors.AsType[*guac.Error](err); ok {
			code = ge.Code
		}
		refuse(message, code)
		return
	}
	defer func() { _ = ws.Close() }()

	name := h.deviceName(r, d.ID)
	g := &guacBridge{conn: conn, ws: ws, input: make(chan struct{}, 1), onOpen: func() {
		h.logAction(r, EventKindDesktop, d.ID, "Opened the desktop of "+name)
	}}
	why := h.runDesktop(ctx, conn, sess, c, desktopStreams{
		input:       g.input,
		lost:        func() bool { return false },
		fromBrowser: g.fromBrowser,
		toBrowser:   g.toBrowser,
		close:       g.close,
	})
	started, failed := g.result()
	opened := !started.IsZero()
	if failed != nil && !opened {
		e := store.Event{Kind: string(EventKindDesktop), DeviceID: d.ID, Actor: c.login(), Level: string(EventLevelWarning)}
		switch failed.Code {
		case guac.StatusClientUnauthorized:
			e.Message = "Couldn't sign in to the desktop of " + name + ": Windows turned down the name and password"
		case guac.StatusClientForbidden:
			e.Message = "Couldn't sign in to the desktop of " + name + ": " + failed.Message
		default:
			h.log.Info("a Windows desktop failed to open", "device", d.ID, "error", failed.Message, "code", failed.Code)
		}
		if e.Message != "" {
			h.addEvent(ctx, e)
		}
		return
	}
	if !opened {
		return
	}
	h.addEvent(ctx, store.Event{
		Kind: string(EventKindDesktop), DeviceID: d.ID, Actor: c.login(),
		Message: "Closed the desktop of " + name + " after " + roughly(time.Since(started)) + ": " + why,
	})
}

// guacBridge carries the Guacamole protocol between the browser's
// WebSocket, where each message holds whole instructions, and guacd.
type guacBridge struct {
	conn  *websocket.Conn
	ws    *desktop.WindowsSession
	input chan struct{}
	// onOpen is called at the first frame of the desktop, which comes once
	// Windows has signed the account in.
	onOpen func()

	mu sync.Mutex
	// drawn says guacd sent an image. guacd ends a frame as soon as the
	// browser joins, before it signs in, so a frame only counts after one.
	drawn bool
	// opened is when onOpen was called, and failed the error guacd said.
	opened time.Time
	failed *guac.Error
}

// result returns when the desktop opened, if it did, and the error guacd
// said, if it did.
func (g *guacBridge) result() (time.Time, *guac.Error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.opened, g.failed
}

// fromBrowser passes the browser's instructions to guacd, and answers its
// pings, which guacd never sees.
func (g *guacBridge) fromBrowser(ctx context.Context) {
	var out bytes.Buffer
	for {
		typ, msg, err := g.conn.Read(ctx)
		if err != nil || typ != websocket.MessageText {
			return
		}
		out.Reset()
		r := guac.NewReader(bytes.NewReader(msg))
		for {
			in, raw, err := r.Read()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return
			}
			if in.Opcode == guac.Internal {
				if len(in.Args) > 0 && in.Args[0] == "ping" {
					if g.conn.Write(ctx, websocket.MessageText, raw) != nil {
						return
					}
				}
				continue
			}
			switch in.Opcode {
			case "key", "mouse", "touch", "clipboard":
				signal(g.input)
			}
			out.Write(raw)
		}
		if out.Len() > 0 {
			if _, err := g.ws.Conn.Write(out.Bytes()); err != nil {
				return
			}
		}
	}
}

// toBrowser passes guacd's instructions to the browser, as many to a message
// as are ready, after the connection's ID, which the browser's tunnel waits
// for.
func (g *guacBridge) toBrowser(ctx context.Context) {
	if g.conn.Write(ctx, websocket.MessageText, []byte(guac.Encode(guac.Internal, g.ws.ID))) != nil {
		return
	}
	read := make(chan []byte, 64)
	go func() {
		defer close(read)
		for {
			in, raw, err := g.ws.Reader.Read()
			if err != nil {
				return
			}
			g.saw(in)
			select {
			case read <- bytes.Clone(raw):
			case <-ctx.Done():
				return
			}
		}
	}()
	var batch []byte
	for msg := range read {
		batch = append(batch[:0], msg...)
	more:
		for len(batch) < guacBatch {
			select {
			case m, ok := <-read:
				if !ok {
					break more
				}
				batch = append(batch, m...)
			default:
				break more
			}
		}
		if g.conn.Write(ctx, websocket.MessageText, batch) != nil {
			return
		}
	}
}

// saw notes an instruction from guacd: the desktop's first frame, or an
// error.
func (g *guacBridge) saw(in guac.Instruction) {
	open := false
	g.mu.Lock()
	switch {
	case guac.ErrorOf(in) != nil:
		g.failed = guac.ErrorOf(in)
	case in.Opcode == "img":
		g.drawn = true
	case in.Opcode == "sync" && g.drawn && g.opened.IsZero():
		g.opened, open = time.Now(), true
	}
	g.mu.Unlock()
	if open && g.onOpen != nil {
		g.onOpen()
	}
}

// close tells the browser why the desktop closes, in an error instruction,
// since its tunnel reads the WebSocket's close reason as a status code.
func (g *guacBridge) close(status websocket.StatusCode, reason string) {
	var code int
	switch status {
	case websocket.StatusPolicyViolation:
		code = guac.StatusClientForbidden
	case websocket.StatusGoingAway:
		code = guac.StatusUpstreamUnavailable
	default:
		code = guac.StatusSessionClosed
	}
	ctx, cancel := context.WithTimeout(context.Background(), desktopRefuseTimeout)
	defer cancel()
	_ = g.conn.Write(ctx, websocket.MessageText, []byte(guac.EncodeError(reason, code)))
	_ = g.conn.Close(websocket.StatusNormalClosure, "")
}
