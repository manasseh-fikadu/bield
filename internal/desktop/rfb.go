package desktop

import (
	"encoding/binary"
	"io"
)

// Version is the RFB version Bield says when it answers a browser itself.
const Version = "RFB 003.008\n"

// maxReason is the longest reason Refuse sends.
const maxReason = 4 << 10

// Refuse turns a VNC client away with a reason, in RFB itself, so a viewer
// shows why: it says Version, reads the client's version, and offers no
// security types, which RFB follows with the reason. noVNC raises a
// securityfailure with it.
func Refuse(rw io.ReadWriter, reason string) error {
	if _, err := io.WriteString(rw, Version); err != nil {
		return err
	}
	var client [12]byte
	if _, err := io.ReadFull(rw, client[:]); err != nil {
		return err
	}
	if len(reason) > maxReason {
		reason = reason[:maxReason]
	}
	var msg []byte
	if string(client[:]) == "RFB 003.003\n" {
		// 3.3 has the server pick the type, and 0 means the connection failed.
		msg = binary.BigEndian.AppendUint32(msg, 0)
	} else {
		msg = append(msg, 0)
	}
	msg = binary.BigEndian.AppendUint32(msg, uint32(len(reason))) //nolint:gosec // G115: at most maxReason.
	msg = append(msg, reason...)
	_, err := rw.Write(msg)
	return err
}

// The client-to-server messages InputWatcher knows, by type.
const (
	msgSetPixelFormat           = 0
	msgSetEncodings             = 2
	msgFramebufferUpdateRequest = 3
	msgKeyEvent                 = 4
	msgPointerEvent             = 5
	msgClientCutText            = 6
	msgEnableContinuousUpdates  = 150
	msgFence                    = 248
	msgXvp                      = 250
	msgSetDesktopSize           = 251
	msgQEMU                     = 255
)

// InputWatcher reads what a VNC client sends to the server, as a Writer it's
// copied to, and calls onInput for each key, pointer and clipboard message, so
// a session can end when no one has used it for a while. It doesn't change or
// hold up the stream. Past a message it doesn't know, it can't tell where the
// next one starts, so it stops: Lost says so, and onInput isn't called again.
type InputWatcher struct {
	onInput func()
	// hdr holds the start of the message being read, until its length is
	// known, and skip counts the bytes of it left after that.
	hdr  []byte
	skip int
	// handshake is how many bytes of the handshake are left, or -1 until
	// the client's version says.
	handshake int
	lost      bool
}

// NewInputWatcher returns a watcher of a client's stream from its first
// byte, the ProtocolVersion, for a server that asks for no password.
func NewInputWatcher(onInput func()) *InputWatcher {
	return &InputWatcher{onInput: onInput, handshake: -1, hdr: make([]byte, 0, 16)}
}

// Lost reports whether the watcher met a message it doesn't know, and
// stopped.
func (w *InputWatcher) Lost() bool { return w.lost }

// Write reads p, the next bytes the client sent. It never fails.
func (w *InputWatcher) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 && !w.lost {
		if w.skip > 0 {
			k := min(w.skip, len(p))
			w.skip -= k
			p = p[k:]
			continue
		}
		w.hdr = append(w.hdr, p[0])
		p = p[1:]
		if w.handshake != 0 {
			w.readHandshake()
			continue
		}
		size, input, known := messageSize(w.hdr)
		switch {
		case !known:
			w.lost = true
		case size > 0:
			w.skip = size - len(w.hdr)
			w.hdr = w.hdr[:0]
			if input {
				w.onInput()
			}
		}
	}
	return n, nil
}

// readHandshake reads the handshake from the client: its 12-byte version,
// then, from 3.7 on, the security type it picks, and the ClientInit's shared
// flag.
func (w *InputWatcher) readHandshake() {
	if w.handshake < 0 {
		if len(w.hdr) < 12 {
			return
		}
		w.handshake = 2
		if string(w.hdr) == "RFB 003.003\n" {
			w.handshake = 1
		}
		w.hdr = w.hdr[:0]
		return
	}
	w.handshake--
	w.hdr = w.hdr[:0]
}

// messageSize returns the size of the client message that hdr starts, and
// whether it's input, once hdr has enough of it to say, or 0 until then.
// known is false for a type it doesn't know.
func messageSize(hdr []byte) (size int, input, known bool) {
	need := func(n int) bool { return len(hdr) >= n }
	switch hdr[0] {
	case msgSetPixelFormat:
		return 20, false, true
	case msgSetEncodings:
		if !need(4) {
			return 0, false, true
		}
		return 4 + 4*int(binary.BigEndian.Uint16(hdr[2:4])), false, true
	case msgFramebufferUpdateRequest, msgEnableContinuousUpdates:
		return 10, false, true
	case msgKeyEvent:
		return 8, true, true
	case msgPointerEvent:
		return 6, true, true
	case msgClientCutText:
		if !need(8) {
			return 0, true, true
		}
		// A negative length is the extended clipboard's.
		n := int64(int32(binary.BigEndian.Uint32(hdr[4:8]))) //nolint:gosec // G115: RFB sends it as an s32.
		if n < 0 {
			n = -n
		}
		return 8 + int(n), true, true
	case msgFence:
		if !need(9) {
			return 0, false, true
		}
		return 9 + int(hdr[8]), false, true
	case msgXvp:
		return 4, false, true
	case msgSetDesktopSize:
		if !need(8) {
			return 0, false, true
		}
		return 8 + 16*int(hdr[6]), false, true
	case msgQEMU:
		if !need(2) {
			return 0, false, true
		}
		if hdr[1] == 0 {
			// QEMU's extended key event.
			return 12, true, true
		}
	}
	return 0, false, false
}
