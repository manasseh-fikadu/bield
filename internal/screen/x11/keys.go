//go:build linux

package x11

import (
	"errors"
	"slices"
	"sync/atomic"
	"unicode"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
)

// Keysyms that the keyboard treats on their own.
const (
	symShiftL    = 0xffe1
	symShiftR    = 0xffe2
	symCapsLock  = 0xffe5
	symShiftLock = 0xffe6
	symNumLock   = 0xff7f
	symMode      = 0xff7e
	symLevel3    = 0xfe03
	symUnicode   = 0x01000000
	symKP0       = 0xffb0
	symKP9       = 0xffb9
	symKPDecimal = 0xffae
)

const (
	lockMask   = xproto.ModMaskLock
	shiftMask  = xproto.ModMaskShift
	level3Mask = xproto.ModMask5
)

// place is where a keysym is on the keyboard: its key, and whether Shift and
// AltGr go with it.
type place struct {
	code          xproto.Keycode
	shift, level3 bool
}

// keyboard types keysyms on whatever keyboard layout the desktop has. The
// browser says which character a key makes on its own layout, so the same
// character can need Shift on one side and not on the other.
type keyboard struct {
	conn *xgb.Conn
	root xproto.Window

	// stale says the layout changed.
	stale atomic.Bool
	// groups are the layouts the desktop switches between.
	groups [2]map[uint32]place
	// spare are keys that make nothing, for characters no key makes, and
	// lent those that this keyboard has make one. order has what's lent, the
	// oldest first. Another view of the desktop is another program that lends
	// keys too, so only the X server knows which are free.
	spare []xproto.Keycode
	lent  map[uint32]xproto.Keycode
	order []uint32
	// down are the keys that are pressed, by the keysym that pressed them.
	down map[uint32]xproto.Keycode
}

// maxSpare is how many keys are lent at a time, which leaves some for another
// view.
const maxSpare = 8

func newKeyboard(conn *xgb.Conn, root xproto.Window) (*keyboard, error) {
	k := &keyboard{conn: conn, root: root, lent: map[uint32]xproto.Keycode{}, down: map[uint32]xproto.Keycode{}}
	return k, k.read()
}

func (k *keyboard) read() error {
	setup := xproto.Setup(k.conn)
	first := setup.MinKeycode
	m, err := xproto.GetKeyboardMapping(k.conn, first, byte(setup.MaxKeycode-first+1)).Reply()
	if err != nil {
		return err
	}
	per := int(m.KeysymsPerKeycode)
	if per == 0 {
		return errors.New("the X server has no keyboard")
	}
	k.groups = [2]map[uint32]place{{}, {}}
	k.spare = k.spare[:0]
	lent := map[xproto.Keycode]uint32{}
	for sym, c := range k.lent {
		lent[c] = sym
	}
	for i := 0; i+per <= len(m.Keysyms); i += per {
		code := first + xproto.Keycode(i/per) //nolint:gosec // G115: at most 255.
		syms := m.Keysyms[i : i+per]
		if sym, ok := lent[code]; ok {
			if uint32(syms[0]) == sym {
				continue
			}
			// Something else changed the key since.
			k.forget(sym)
		}
		empty := true
		// The core protocol's columns: two of the first layout, two of the
		// second, and then the first's with AltGr.
		for col, group := range []int{0, 0, 1, 1, 0, 0} {
			if col >= per || syms[col] == 0 {
				continue
			}
			empty = false
			sym := uint32(syms[col])
			p := place{code: code, shift: col%2 == 1, level3: col >= 4}
			if old, ok := k.groups[group][sym]; !ok || p.effort() < old.effort() {
				k.groups[group][sym] = p
			}
		}
		if empty {
			k.spare = append(k.spare, code)
		}
	}
	return nil
}

func (p place) effort() int {
	n := 0
	if p.shift {
		n++
	}
	if p.level3 {
		n += 2
	}
	return n
}

// isCharacter reports whether a keysym is a character, rather than a key
// such as Tab, F1 or Shift.
func isCharacter(sym uint32) bool { return sym < 0xfe00 || sym >= symUnicode }

// hasCase reports whether Caps Lock changes what a keysym's key makes.
func hasCase(sym uint32) bool {
	r := rune(sym) //nolint:gosec // G115: a keysym has 29 bits.
	if sym >= symUnicode {
		r -= symUnicode
	} else if sym > 0xff {
		return false
	}
	return unicode.ToLower(r) != unicode.ToUpper(r)
}

func (k *keyboard) key(sym uint32, down bool) error {
	switch {
	case sym == 0, sym == symCapsLock, sym == symShiftLock, sym == symNumLock, sym == symMode:
		// The browser's own lock keys, and a Mac's Option, are in the
		// characters it sends.
		return nil
	case sym >= symKP0 && sym <= symKP9:
		sym = sym - symKP0 + '0'
	case sym == symKPDecimal:
		sym = '.'
	}
	if !down {
		if code, ok := k.down[sym]; ok {
			delete(k.down, sym)
			k.fake(code, false)
		}
		return nil
	}
	if code, ok := k.down[sym]; ok {
		k.fake(code, true)
		return nil
	}
	if k.stale.Swap(false) {
		if err := k.read(); err != nil {
			return err
		}
	}
	state, err := xproto.QueryPointer(k.conn, k.root).Reply()
	if err != nil {
		return err
	}
	p, ok := k.find(sym, int(state.Mask>>13&3))
	if !ok {
		if p, err = k.lend(sym, int(state.Mask>>13&3)); err != nil {
			return err
		}
	}
	k.down[sym] = p.code
	if !isCharacter(sym) {
		k.fake(p.code, true)
		return nil
	}
	shift := p.shift
	if state.Mask&lockMask != 0 && hasCase(sym) {
		shift = !shift
	}
	undoShift := k.hold(symShiftL, shift, state.Mask&shiftMask != 0, symShiftL, symShiftR)
	undoLevel3 := k.hold(symLevel3, p.level3, state.Mask&level3Mask != 0, symLevel3)
	k.fake(p.code, true)
	undoLevel3()
	undoShift()
	return nil
}

// hold makes a modifier be pressed or not for one key, whatever it is now,
// and returns what puts it back.
func (k *keyboard) hold(sym uint32, want, have bool, held ...uint32) (undo func()) {
	if want == have {
		return func() {}
	}
	if want {
		p, ok := k.groups[0][sym]
		if !ok {
			return func() {}
		}
		k.fake(p.code, true)
		return func() { k.fake(p.code, false) }
	}
	var codes []xproto.Keycode
	for _, h := range held {
		if code, ok := k.down[h]; ok {
			codes = append(codes, code)
			k.fake(code, false)
		}
	}
	return func() {
		for _, c := range codes {
			k.fake(c, true)
		}
	}
}

func (k *keyboard) find(sym uint32, group int) (place, bool) {
	if group == 1 && len(k.groups[1]) > 0 {
		if p, ok := k.groups[1][sym]; ok {
			return p, true
		}
		// Keys such as Enter are often in the first layout alone.
		if isCharacter(sym) {
			return place{}, false
		}
	}
	p, ok := k.groups[0][sym]
	return p, ok
}

// lend has a spare key make sym.
func (k *keyboard) lend(sym uint32, group int) (place, error) {
	if code, ok := k.lent[sym]; ok {
		return place{code: code}, nil
	}
	// Nothing else can take the key between looking for it and changing it.
	xproto.GrabServer(k.conn)
	defer xproto.UngrabServer(k.conn)
	if err := k.read(); err != nil {
		return place{}, err
	}
	if p, ok := k.find(sym, group); ok {
		return p, nil
	}
	var code xproto.Keycode
	switch {
	case len(k.order) < maxSpare && len(k.spare) > 0:
		code = k.spare[0]
	case len(k.order) > 0:
		code = k.lent[k.order[0]]
		k.forget(k.order[0])
	default:
		return place{}, errors.New("no key on this desktop makes this character")
	}
	s := xproto.Keysym(sym)
	// The same in both layouts, with and without Shift.
	err := xproto.ChangeKeyboardMappingChecked(k.conn, 1, code, 4, []xproto.Keysym{s, s, s, s}).Check()
	if err != nil {
		return place{}, err
	}
	k.lent[sym] = code
	k.order = append(k.order, sym)
	return place{code: code}, nil
}

func (k *keyboard) forget(sym uint32) {
	delete(k.lent, sym)
	k.order = slices.DeleteFunc(k.order, func(s uint32) bool { return s == sym })
}

// restore takes back the keys that were lent, and are still as they were.
func (k *keyboard) restore() {
	if len(k.lent) == 0 {
		return
	}
	xproto.GrabServer(k.conn)
	defer xproto.UngrabServer(k.conn)
	if k.read() != nil {
		return
	}
	for sym, code := range k.lent {
		_ = xproto.ChangeKeyboardMappingChecked(k.conn, 1, code, 1, []xproto.Keysym{0}).Check()
		k.forget(sym)
	}
}

func (k *keyboard) fake(code xproto.Keycode, down bool) {
	kind := byte(xproto.KeyRelease)
	if down {
		kind = xproto.KeyPress
	}
	xtest.FakeInput(k.conn, kind, byte(code), 0, k.root, 0, 0, 0)
}
