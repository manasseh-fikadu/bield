//go:build linux

package x11

import (
	"errors"
	"sync"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

// maxClipboard is the most text the clipboard takes, which one X11 request
// can carry.
const maxClipboard = 200 << 10

// clipboard owns the desktop's clipboard while it has text from the browser:
// in X11, an app that pastes asks the owner for the text.
type clipboard struct {
	conn   *xgb.Conn
	window xproto.Window

	selection, targets, utf8, plain xproto.Atom

	mu   sync.Mutex
	text []byte
}

func newClipboard(conn *xgb.Conn, root xproto.Window) (*clipboard, error) {
	c := &clipboard{conn: conn}
	for name, to := range map[string]*xproto.Atom{
		"CLIPBOARD": &c.selection, "TARGETS": &c.targets, "UTF8_STRING": &c.utf8, "text/plain;charset=utf-8": &c.plain,
	} {
		r, err := xproto.InternAtom(conn, false, uint16(len(name)), name).Reply() //nolint:gosec // G115: a short name.
		if err != nil {
			return nil, err
		}
		*to = r.Atom
	}
	w, err := xproto.NewWindowId(conn)
	if err != nil {
		return nil, err
	}
	c.window = w
	return c, xproto.CreateWindowChecked(conn, 0, w, root, 0, 0, 1, 1, 0, xproto.WindowClassInputOnly, 0, 0, nil).Check()
}

func (c *clipboard) set(text string) error {
	if len(text) > maxClipboard {
		return errors.New("that's too much text for the clipboard")
	}
	c.mu.Lock()
	c.text = []byte(text)
	c.mu.Unlock()
	return xproto.SetSelectionOwnerChecked(c.conn, c.window, c.selection, xproto.TimeCurrentTime).Check()
}

func (c *clipboard) lost() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.text = nil
}

// answer gives an app the text it asks for.
func (c *clipboard) answer(e xproto.SelectionRequestEvent) {
	c.mu.Lock()
	text := c.text
	c.mu.Unlock()
	property := e.Property
	if property == 0 {
		property = e.Target
	}
	switch {
	case text == nil:
		property = 0
	case e.Target == c.targets:
		var b []byte
		kinds := [4]xproto.Atom{c.targets, c.utf8, c.plain, xproto.AtomString}
		for _, a := range kinds {
			b = append(b, 0, 0, 0, 0)
			xgb.Put32(b[len(b)-4:], uint32(a))
		}
		xproto.ChangeProperty(c.conn, xproto.PropModeReplace, e.Requestor, property, xproto.AtomAtom, 32, 4, b)
	case e.Target == c.utf8, e.Target == c.plain, e.Target == xproto.AtomString:
		//nolint:gosec // G115: at most maxClipboard.
		xproto.ChangeProperty(c.conn, xproto.PropModeReplace, e.Requestor, property, e.Target, 8, uint32(len(text)), text)
	default:
		property = 0
	}
	reply := xproto.SelectionNotifyEvent{
		Time: e.Time, Requestor: e.Requestor, Selection: e.Selection, Target: e.Target, Property: property,
	}
	xproto.SendEvent(c.conn, false, e.Requestor, 0, string(reply.Bytes()))
}
