package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/manasseh-fikadu/bield/internal/desktop"
	"github.com/manasseh-fikadu/bield/internal/relay"
	"github.com/manasseh-fikadu/bield/internal/screen/wire"
	"github.com/manasseh-fikadu/bield/internal/ssh"
	"github.com/manasseh-fikadu/bield/internal/store"
)

const (
	// desktopVideoTimeout is how long a machine has to download and unpack
	// bield-desktop, a few MB.
	desktopVideoTimeout = 3 * time.Minute
	// desktopRelayTimeout is how long the relay has to start listening, which
	// is on the hub itself.
	desktopRelayTimeout = 5 * time.Second
	// maxVideoMessage is the longest message a browser may send, which is an
	// offer of a few KB.
	maxVideoMessage = 64 << 10
)

// desktopVideo says whether a desktop with status st can come as video, or
// returns nil if it can't.
func (h *handler) desktopVideo(st desktop.Status) *DesktopVideo {
	state := h.opts.Desktops.Video(st)
	if state == desktop.VideoUnavailable {
		return nil
	}
	return &DesktopVideo{State: DesktopVideoState(state), Installed: st.Video, Version: h.opts.Desktops.VideoRelease().Version}
}

// installDesktopVideo answers POST /api/devices/{id}/desktop/video, which has
// the device download bield-desktop, or the version of it this Bield speaks
// to, into the home of the user Bield logs in as.
func (h *handler) installDesktopVideo(w http.ResponseWriter, r *http.Request) {
	d, _, ok := h.desktopDevice(w, r, false)
	if !ok {
		return
	}
	if h.sshOf(d).State == SSHStateNotSetUp {
		h.sshError(w, r, ssh.ErrNotSetUp)
		return
	}
	// As with x11vnc, the install goes on if the browser goes away.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), desktopVideoTimeout)
	defer cancel()
	st, err := h.opts.Desktops.Status(ctx, d)
	if err != nil {
		h.desktopError(w, r, err)
		return
	}
	version := h.opts.Desktops.VideoRelease().Version
	output, err := h.opts.Desktops.InstallVideo(ctx, d, st)
	if errors.Is(err, desktop.ErrInstalled) {
		h.writeJSON(w, r, http.StatusConflict, ErrorBody{Error: "bield-desktop " + version + " is installed there already"})
		return
	}
	out := DesktopVideoInstall{Version: version, Output: output}
	name := h.deviceName(r, d)
	e := store.Event{Kind: string(EventKindDesktop), DeviceID: d, Actor: callerOf(r).login()}
	if script, failed := errors.AsType[*desktop.ScriptError](err); failed {
		out.Output = script.Output
		e.Level, e.Message = string(EventLevelError), "Installing bield-desktop on "+name+" failed"
	} else if err != nil {
		h.desktopError(w, r, err)
		return
	} else {
		out.OK = true
		e.Message = "Installed bield-desktop " + version + " on " + name + ", so its desktop comes as video"
	}
	h.logEvent(r, e)
	h.writeJSON(w, r, http.StatusOK, out)
}

// removeDesktopVideo answers DELETE /api/devices/{id}/desktop/video, which
// deletes bield-desktop from the device, so its desktop comes through VNC
// again. One that's open stays open.
func (h *handler) removeDesktopVideo(w http.ResponseWriter, r *http.Request) {
	d, _, ok := h.desktopDevice(w, r, false)
	if !ok {
		return
	}
	if h.sshOf(d).State == SSHStateNotSetUp {
		h.sshError(w, r, ssh.ErrNotSetUp)
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*desktopStatusTimeout)
	defer cancel()
	st, err := h.opts.Desktops.Status(ctx, d)
	if err != nil {
		h.desktopError(w, r, err)
		return
	}
	if err := h.opts.Desktops.RemoveVideo(ctx, d); err != nil {
		h.desktopError(w, r, err)
		return
	}
	if st.Video != "" {
		h.logAction(r, EventKindDesktop, d, "Removed bield-desktop from "+h.deviceName(r, d))
	}
	h.writeJSON(w, r, http.StatusOK, DesktopVideoRemove{Removed: st.Video != ""})
}

// connectDesktopVideo answers GET /api/devices/{id}/desktop/video, a WebSocket
// that carries what the browser and bield-desktop on the device say to each
// other to set up WebRTC (see package wire), a JSON message at a time. The
// video and the input don't come through it. Why the desktop can't open is a
// message too, since a browser can't read an HTTP status here.
func (h *handler) connectDesktopVideo(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		// Accept answered the request.
		return
	}
	defer func() { _ = conn.CloseNow() }()
	conn.SetReadLimit(maxVideoMessage)
	ctx := r.Context()
	refuse := func(reason string) {
		sayCtx, cancel := context.WithTimeout(ctx, desktopRefuseTimeout)
		defer cancel()
		_ = sayVideo(sayCtx, conn, wire.Message{Type: wire.MessageError, Message: reason})
		_ = conn.Close(websocket.StatusNormalClosure, "")
	}

	d, _, ok := h.device(r)
	if !ok {
		refuse("No device with this ID is on the tailnet")
		return
	}
	if h.opts.Desktops == nil {
		refuse(errNoDesktops.Error())
		return
	}
	self := h.opts.Snapshot().Status.Self.ID == d.ID
	if !ssh.Unix(d, self) {
		refuse("Bield can't log in to this device over SSH, which the desktop needs")
		return
	}
	accessID := ssh.AccessID(d, self)
	_, on, err := h.opts.Store.Desktop(ctx, accessID)
	switch {
	case err != nil:
		h.log.Error("read whether a desktop is on", "error", err)
		refuse("Bield couldn't read whether the desktop is turned on for this device. Try again in a moment")
		return
	case !on:
		refuse("The desktop is turned off for this device. An admin turns it on from the device's page")
		return
	}
	if h.sshOf(d.ID).State == SSHStateNotSetUp {
		refuse("Set up SSH access to this device first: Bield opens its desktop over SSH")
		return
	}
	c := callerOf(r)
	sess := &desktopSession{accessID: accessID, login: c.login(), stop: make(chan struct{})}
	if err := h.desktopSessions.add(sess); err != nil {
		refuse(err.Error())
		return
	}
	defer h.desktopSessions.remove(sess)

	name := h.deviceName(r, d.ID)
	openCtx, cancel := context.WithTimeout(ctx, desktopOpenTimeout)
	vs, err := h.opts.Desktops.OpenVideo(openCtx, d.ID, desktopFit(r.URL.Query()))
	cancel()
	if err != nil {
		if ctx.Err() == nil {
			h.log.Info("couldn't open a desktop as video", "device", d.ID, "error", err)
			refuse("Bield couldn't open the desktop: " + desktopMessage(err))
		}
		return
	}
	defer func() { _ = vs.Close() }()

	opened := "Opened the desktop of " + name
	if display, started := vs.Virtual(); display != "" {
		h.desktopSessions.setVirtual(sess)
		opened = "Opened the virtual desktop of " + name
		if started {
			h.logAction(r, EventKindDesktop, d.ID, "Started a virtual desktop on "+name+", on display "+display)
		}
	}
	ready := vs.Ready
	if grant := h.relayTo(ctx, accessID, d.IPs); grant != nil {
		defer grant.Close()
		ready.Relay = &wire.Relay{URL: grant.URL, Username: grant.Username, Password: grant.Password}
	}
	if err := sayVideo(ctx, conn, ready); err != nil {
		return
	}

	// The browser falls back to VNC if the video never gets through, so it's
	// only open, for the activity log, once it does.
	var since atomic.Pointer[time.Time]
	input := make(chan struct{}, 1)
	done := make(chan struct{})
	why := h.runDesktop(ctx, conn, sess, c, desktopStreams{
		input: input,
		lost:  func() bool { return false },
		fromBrowser: func(ctx context.Context) {
			for {
				_, b, err := conn.Read(ctx)
				if err != nil {
					return
				}
				var m wire.Message
				if json.Unmarshal(b, &m) == nil && m.Type.FromBrowser() && vs.Send(m) != nil {
					return
				}
			}
		},
		toBrowser: func(ctx context.Context) {
			defer close(done)
			for {
				m, err := vs.Receive()
				if err != nil {
					return
				}
				switch m.Type {
				case wire.MessageInput:
					signal(input)
					continue
				case wire.MessageConnected:
					if now := time.Now(); since.CompareAndSwap(nil, &now) {
						h.logAction(r, EventKindDesktop, d.ID, opened)
					}
				default:
				}
				if sayVideo(ctx, conn, m) != nil {
					return
				}
			}
		},
		close: func(status websocket.StatusCode, reason string) { _ = conn.Close(status, reason) },
	})
	if why == closedByDevice {
		_ = conn.Close(websocket.StatusNormalClosure, "The machine stopped sending its desktop")
	}
	// The browser may open the desktop through VNC now, which counts too.
	h.desktopSessions.remove(sess)
	_ = vs.Close()
	<-done
	if at := since.Load(); at != nil {
		h.addEvent(ctx, store.Event{
			Kind: string(EventKindDesktop), DeviceID: d.ID, Actor: c.login(),
			Message: "Closed the desktop of " + name + " after " + roughly(time.Since(*at)) + ": " + why,
		})
	}
}

// relayTo lets one session through the hub's relay to the device with an
// access ID and addresses, or returns nil if the relay can't, and the
// browser and the device have to reach each other.
func (h *handler) relayTo(ctx context.Context, accessID string, ips []netip.Addr) *relay.Grant {
	if h.opts.DesktopRelay == nil {
		return nil
	}
	peers := slices.Clone(ips)
	if accessID == store.HubID {
		// The hub's machine can be on the tailnet twice, as itself and as
		// Bield, and answers at the addresses of either.
		status := h.opts.Snapshot().Status
		peers = append(peers, status.Self.IPs...)
		for _, p := range status.Peers {
			if p.SameMachine {
				peers = append(peers, p.IPs...)
			}
		}
	}
	ctx, cancel := context.WithTimeout(ctx, desktopRelayTimeout)
	defer cancel()
	g, err := h.opts.DesktopRelay.Grant(ctx, peers)
	if err != nil {
		h.log.Warn("start the relay for desktops, so this one has to reach the browser itself", "error", err)
		return nil
	}
	return g
}

func sayVideo(ctx context.Context, conn *websocket.Conn, m wire.Message) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return conn.Write(ctx, websocket.MessageText, b)
}
