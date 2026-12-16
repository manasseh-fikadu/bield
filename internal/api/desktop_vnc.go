package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/manasseh-fikadu/bield/internal/desktop"
	"github.com/manasseh-fikadu/bield/internal/store"
	"github.com/manasseh-fikadu/bield/internal/tailnet"
)

// A Windows machine that can't host Remote Desktop, such as one with Windows
// Home, can run a VNC server, such as TightVNC, that listens only on the
// machine itself. Once an admin gives Bield its password, the machine's
// desktop opens through it, over SSH, like a Mac's, with noVNC, and Bield
// signs in to it in the browser's place (see desktop.OpenVNC).

// vncNotWindows is the answer to the VNC routes for a device that isn't a
// Windows machine.
const vncNotWindows = "Bield signs in to a VNC server with a saved password only on a Windows machine"

// vncDevice returns the Windows machine a VNC password request is about, or
// answers the request and returns false.
func (h *handler) vncDevice(w http.ResponseWriter, r *http.Request) (tailnet.Device, bool) {
	d, _, ok := h.device(r)
	if !ok {
		h.notFound(w, r)
		return d, false
	}
	if _, windows := desktop.WindowsAddr(d.OS, d.IPs); !windows || h.opts.Snapshot().Status.Self.ID == d.ID {
		h.writeJSON(w, r, http.StatusConflict, ErrorBody{Error: vncNotWindows})
		return d, false
	}
	return d, true
}

// setDesktopVNC answers PUT /api/devices/{id}/desktop/vnc, which saves the
// password of a Windows machine's VNC server, so its desktop opens through
// it. The activity log says who saved it, never what it is.
func (h *handler) setDesktopVNC(w http.ResponseWriter, r *http.Request) {
	d, ok := h.vncDevice(w, r)
	if !ok {
		return
	}
	var body SetDesktopVNC
	if !h.readJSON(w, r, &body) {
		return
	}
	if !plainASCII(body.Password) {
		h.writeJSON(w, r, http.StatusBadRequest, ErrorBody{Error: "A VNC password takes only plain ASCII letters, digits, spaces and symbols: VNC Authentication reads it as bytes, and an accented letter takes more than one"})
		return
	}
	if body.Password == "" || len(body.Password) > desktop.MaxVNCPassword {
		h.writeJSON(w, r, http.StatusBadRequest, ErrorBody{Error: "A VNC password is 1 to 8 characters: VNC Authentication uses only the first 8"})
		return
	}
	_, had, err := h.opts.Store.VNCPassword(r.Context(), d.ID)
	if err != nil {
		h.fail(w, r, "read a VNC password", err)
		return
	}
	v := store.VNCPassword{DeviceID: d.ID, Password: body.Password, SetAt: time.Now(), SetBy: callerOf(r).login()}
	if err := h.opts.Store.SetVNCPassword(r.Context(), v); err != nil {
		h.fail(w, r, "save a VNC password", err)
		return
	}
	msg := "Saved the VNC password of " + h.deviceName(r, d.ID) + ", so its desktop opens through its VNC server"
	if had {
		msg = "Changed the VNC password of " + h.deviceName(r, d.ID)
	}
	h.logAction(r, EventKindDesktop, d.ID, msg)
	h.writeJSON(w, r, http.StatusOK, DesktopVNC{SetBy: v.SetBy, SetAt: v.SetAt})
}

// plainASCII reports whether s has only printable ASCII, so its length in
// bytes, which VNC Authentication counts, is its length in characters.
func plainASCII(s string) bool {
	for i := range len(s) {
		if s[i] < ' ' || s[i] > '~' {
			return false
		}
	}
	return true
}

// removeDesktopVNC answers DELETE /api/devices/{id}/desktop/vnc, which
// forgets a Windows machine's VNC password, so its desktop opens through
// Remote Desktop again. Desktops open through VNC stay open.
func (h *handler) removeDesktopVNC(w http.ResponseWriter, r *http.Request) {
	d, ok := h.vncDevice(w, r)
	if !ok {
		return
	}
	removed, err := h.opts.Store.DeleteVNCPassword(r.Context(), d.ID)
	if err != nil {
		h.fail(w, r, "forget a VNC password", err)
		return
	}
	if removed {
		h.logAction(r, EventKindDesktop, d.ID, "Forgot the VNC password of "+h.deviceName(r, d.ID)+", so its desktop opens through Remote Desktop")
	}
	h.writeJSON(w, r, http.StatusOK, DesktopVNCRemove{Removed: removed})
}

// vncDesktop answers GET /api/devices/{id}/desktop for a Windows machine
// with a VNC password: out says whether its VNC server listens only on the
// machine, which Bield asks it over SSH.
func (h *handler) vncDesktop(w http.ResponseWriter, r *http.Request, d tailnet.Device, v store.VNCPassword, out DeviceDesktop) {
	out.Protocol, out.Server = DesktopProtocolVNC, "VNC server"
	out.VNC = &DesktopVNC{SetBy: v.SetBy, SetAt: v.SetAt}
	switch {
	case h.opts.Desktops == nil:
		out.Reason = errNoDesktops.Error()
	case !d.Online:
		out.Reason = "This machine is offline"
	case h.sshOf(d.ID).State == SSHStateNotSetUp:
		out.Reason = "Set up SSH access to this machine first: Bield reaches its VNC server over SSH"
	default:
		ctx, cancel := context.WithTimeout(r.Context(), desktopStatusTimeout)
		defer cancel()
		err := h.opts.Desktops.CheckVNCExposed(ctx, d.ID)
		var unavailable *desktop.UnavailableError
		switch {
		case r.Context().Err() != nil:
			return
		case errors.As(err, &unavailable):
			out.Reason = unavailable.Reason
		case err != nil:
			out.Reason = "Bield couldn't ask the machine what listens on its VNC port: " + desktopMessage(err)
		default:
			out.State = DesktopStateReady
		}
	}
	h.writeJSON(w, r, http.StatusOK, out)
}

// openVNC opens the desktop of a Windows machine through its VNC server,
// signed in with password, once the machine says the server listens only on
// itself.
func (h *handler) openVNC(ctx context.Context, deviceID, password string) (*desktop.Session, error) {
	if err := h.opts.Desktops.CheckVNCExposed(ctx, deviceID); err != nil {
		return nil, err
	}
	return h.opts.Desktops.OpenVNC(ctx, deviceID, password)
}
