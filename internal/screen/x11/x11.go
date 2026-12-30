//go:build linux

// Package x11 reads an X11 screen, and types and clicks on it. It speaks to
// the X server itself, so it needs no libraries on the machine.
package x11

import (
	"errors"
	"fmt"
	"image"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/damage"
	"github.com/jezek/xgb/randr"
	"github.com/jezek/xgb/shm"
	"github.com/jezek/xgb/xfixes"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
	"golang.org/x/sys/unix"

	"github.com/manasseh-fikadu/bield/internal/screen"
)

// Screen is an X11 screen. It's a screen.Source.
type Screen struct {
	// conn is for the screen, and hands for input and the clipboard, so a
	// big read doesn't hold up a key.
	conn, hands *xgb.Conn
	root        xproto.Window
	virtual     bool

	size    atomic.Uint64
	changed chan struct{}

	damage  damage.Damage
	region  xfixes.Region
	damaged atomic.Bool
	pointer atomic.Bool

	// The segment the X server writes the screen to, if it can.
	seg   shm.Seg
	mem   []byte
	noShm bool
	// serverUID is who the segment is given to, or -1 for no one.
	serverUID int

	keys *keyboard
	clip *clipboard

	done sync.WaitGroup
	gone atomic.Bool
}

var _ screen.Source = (*Screen)(nil)

// Open opens the screen of an X display, such as ":0", with the
// authorization in $XAUTHORITY or ~/.Xauthority. virtual says it's a virtual
// desktop, which Resize can resize.
func Open(display string, virtual bool) (*Screen, error) {
	xgb.Logger.SetOutput(discard{})
	conn, err := xgb.NewConnDisplay(display)
	if err != nil {
		return nil, fmt.Errorf("connect to the X display %s: %w", display, err)
	}
	hands, err := xgb.NewConnDisplay(display)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("connect to the X display %s: %w", display, err)
	}
	s := &Screen{conn: conn, hands: hands, virtual: virtual, changed: make(chan struct{}, 1)}
	if err := s.start(display); err != nil {
		conn.Close()
		hands.Close()
		return nil, err
	}
	return s, nil
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

func (s *Screen) start(display string) error {
	setup := xproto.Setup(s.conn)
	scr := setup.DefaultScreen(s.conn)
	s.root = scr.Root
	bits := 0
	for _, f := range setup.PixmapFormats {
		if f.Depth == scr.RootDepth {
			bits = int(f.BitsPerPixel)
		}
	}
	if bits != 32 || scr.RootDepth > 24 && scr.RootDepth != 32 || setup.ImageByteOrder != xproto.ImageOrderLSBFirst {
		return fmt.Errorf("this screen has %d bits of color in %d a pixel, which bield-desktop can't read", scr.RootDepth, bits)
	}
	s.setSize(int(scr.WidthInPixels), int(scr.HeightInPixels))
	for name, init := range map[string]func(*xgb.Conn) error{
		"DAMAGE": damage.Init, "XFIXES": xfixes.Init, "RANDR": randr.Init,
	} {
		if err := init(s.conn); err != nil {
			return fmt.Errorf("the X server has no %s: %w", name, err)
		}
	}
	if err := xtest.Init(s.hands); err != nil {
		return fmt.Errorf("the X server has no XTEST: %w", err)
	}
	if _, err := xfixes.QueryVersion(s.conn, 5, 0).Reply(); err != nil {
		return err
	}
	if _, err := damage.QueryVersion(s.conn, 1, 1).Reply(); err != nil {
		return err
	}
	if _, err := randr.QueryVersion(s.conn, 1, 3).Reply(); err != nil {
		return err
	}
	s.noShm = shm.Init(s.conn) != nil

	if err := xproto.ChangeWindowAttributesChecked(s.conn, s.root, xproto.CwEventMask,
		[]uint32{xproto.EventMaskStructureNotify}).Check(); err != nil {
		return err
	}
	xfixes.SelectCursorInput(s.conn, s.root, xfixes.CursorNotifyMaskDisplayCursor)
	s.pointer.Store(true)

	id, err := s.conn.NewId()
	if err != nil {
		return err
	}
	s.damage = damage.Damage(id)
	if id, err = s.conn.NewId(); err != nil {
		return err
	}
	s.region = xfixes.Region(id)
	if err := xfixes.CreateRegionChecked(s.conn, s.region, nil).Check(); err != nil {
		return err
	}
	// One event when something changes, and none until Damage takes it.
	if err := damage.CreateChecked(s.conn, s.damage, xproto.Drawable(s.root), damage.ReportLevelNonEmpty).Check(); err != nil {
		return err
	}
	if s.keys, err = newKeyboard(s.hands, s.root); err != nil {
		return err
	}
	if s.clip, err = newClipboard(s.hands, s.root); err != nil {
		return err
	}
	if !s.noShm {
		s.shareWith(display)
	}
	s.done.Go(s.watch)
	s.done.Go(s.watchHands)
	return nil
}

func (s *Screen) watch() {
	for {
		ev, err := s.conn.WaitForEvent()
		if ev == nil && err == nil {
			s.gone.Store(true)
			s.signal()
			return
		}
		switch ev := ev.(type) {
		case damage.NotifyEvent:
			s.damaged.Store(true)
		case xfixes.CursorNotifyEvent:
			s.pointer.Store(true)
		case xproto.ConfigureNotifyEvent:
			if ev.Window != s.root {
				continue
			}
			s.setSize(int(ev.Width), int(ev.Height))
		default:
			continue
		}
		s.signal()
	}
}

func (s *Screen) watchHands() {
	for {
		ev, err := s.hands.WaitForEvent()
		if ev == nil && err == nil {
			return
		}
		switch ev := ev.(type) {
		case xproto.MappingNotifyEvent:
			if ev.Request == xproto.MappingKeyboard {
				s.keys.stale.Store(true)
			}
		case xproto.SelectionRequestEvent:
			s.clip.answer(ev)
		case xproto.SelectionClearEvent:
			s.clip.lost()
		}
	}
}

func (s *Screen) signal() {
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

func (s *Screen) setSize(w, h int) {
	s.size.Store(uint64(w)<<32 | uint64(h)) //nolint:gosec // G115: X11's sizes have 16 bits.
}

// Size is the screen's size.
func (s *Screen) Size() image.Point {
	n := s.size.Load()
	return image.Pt(int(n>>32), int(n&0xffffffff))
}

// Changed has a signal once the screen, its size or its pointer changed.
func (s *Screen) Changed() <-chan struct{} { return s.changed }

var errGone = errors.New("the desktop on this machine ended")

// Damage returns what changed since the last call.
func (s *Screen) Damage() ([]image.Rectangle, error) {
	if s.gone.Load() {
		return nil, errGone
	}
	if !s.damaged.Swap(false) {
		return nil, nil
	}
	damage.Subtract(s.conn, s.damage, 0, s.region)
	r, err := xfixes.FetchRegion(s.conn, s.region).Reply()
	if err != nil {
		return nil, s.explain(err)
	}
	out := make([]image.Rectangle, 0, len(r.Rectangles))
	for _, r := range r.Rectangles {
		out = append(out, image.Rect(int(r.X), int(r.Y), int(r.X)+int(r.Width), int(r.Y)+int(r.Height)))
	}
	return out, nil
}

func (s *Screen) explain(err error) error {
	if s.gone.Load() {
		return errGone
	}
	return err
}

const allPlanes = 0xffffffff

// Grab reads part of the screen.
func (s *Screen) Grab(r image.Rectangle) (screen.Pixels, error) {
	size := s.Size()
	if r.Empty() || !r.In(image.Rectangle{Max: size}) {
		return screen.Pixels{}, fmt.Errorf("%v isn't on the screen", r)
	}
	px := screen.Pixels{Stride: r.Dx() * 4, Rect: r}
	n := px.Stride * r.Dy()
	x, y := int16(r.Min.X), int16(r.Min.Y)           //nolint:gosec // G115: on the screen.
	w, h := uint16(r.Dx()), uint16(r.Dy())           //nolint:gosec // G115: on the screen.
	if !s.noShm && s.share(size.X*size.Y*4) == nil { // It falls back to sending the pixels.
		_, err := shm.GetImage(s.conn, xproto.Drawable(s.root), x, y, w, h, allPlanes, xproto.ImageFormatZPixmap, s.seg, 0).Reply()
		if err != nil {
			return px, s.explain(err)
		}
		px.Pix = s.mem[:n]
		return px, nil
	}
	img, err := xproto.GetImage(s.conn, xproto.ImageFormatZPixmap, xproto.Drawable(s.root), x, y, w, h, allPlanes).Reply()
	if err != nil {
		return px, s.explain(err)
	}
	if len(img.Data) < n {
		return px, errors.New("the X server sent part of the screen")
	}
	px.Pix = img.Data[:n]
	return px, nil
}

// share makes sure there's shared memory for n bytes.
func (s *Screen) share(n int) error {
	if len(s.mem) >= n {
		return nil
	}
	s.unshare()
	err := func() error {
		id, err := unix.SysvShmGet(unix.IPC_PRIVATE, n, unix.IPC_CREAT|0o600)
		if err != nil {
			return err
		}
		// It goes once both sides let go of it, however they end.
		defer func() { _, _ = unix.SysvShmCtl(id, unix.IPC_RMID, nil) }()
		if s.serverUID >= 0 {
			var d unix.SysvShmDesc
			if _, err := unix.SysvShmCtl(id, unix.IPC_STAT, &d); err != nil {
				return err
			}
			d.Perm.Uid = uint32(s.serverUID) //nolint:gosec // G115: not negative.
			if _, err := unix.SysvShmCtl(id, unix.IPC_SET, &d); err != nil {
				return err
			}
		}
		mem, err := unix.SysvShmAttach(id, 0, 0)
		if err != nil {
			return err
		}
		seg, err := shm.NewSegId(s.conn)
		if err == nil {
			err = shm.AttachChecked(s.conn, seg, uint32(id), false).Check() //nolint:gosec // G115: the kernel's IDs aren't negative.
		}
		if err != nil {
			return errors.Join(err, unix.SysvShmDetach(mem))
		}
		s.seg, s.mem = seg, mem
		return nil
	}()
	if err != nil {
		s.noShm = true
	}
	return err
}

func (s *Screen) unshare() {
	if s.mem != nil {
		shm.Detach(s.conn, s.seg)
		_ = unix.SysvShmDetach(s.mem)
		s.mem = nil
	}
}

// Cursor returns the pointer if it changed.
func (s *Screen) Cursor() *screen.Cursor {
	if !s.pointer.Swap(false) {
		return nil
	}
	c, err := xfixes.GetCursorImage(s.conn).Reply()
	if err != nil || c.Width == 0 || c.Height == 0 {
		return nil
	}
	img := image.NewNRGBA(image.Rect(0, 0, int(c.Width), int(c.Height)))
	for i := range int(c.Width) * int(c.Height) {
		p := c.CursorImage[i]
		a := p >> 24
		if a == 0 {
			continue
		}
		// X multiplies the colors by the opacity.
		plain := func(v uint32) byte { return byte(min(255, (v&0xff)*255/a)) }
		img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2], img.Pix[i*4+3] = plain(p>>16), plain(p>>8), plain(p), byte(a)
	}
	return &screen.Cursor{Image: img, Hot: image.Pt(int(c.Xhot), int(c.Yhot))}
}

// Key presses or releases a key.
func (s *Screen) Key(keysym uint32, down bool) error { return s.keys.key(keysym, down) }

// Move moves the pointer.
func (s *Screen) Move(p image.Point) error {
	//nolint:gosec // G115: the caller keeps it on the screen.
	xtest.FakeInput(s.hands, xproto.MotionNotify, 0, 0, s.root, int16(p.X), int16(p.Y), 0)
	return nil
}

// Button presses or releases a mouse button.
func (s *Screen) Button(button byte, down bool) error {
	kind := byte(xproto.ButtonRelease)
	if down {
		kind = xproto.ButtonPress
	}
	xtest.FakeInput(s.hands, kind, button, 0, s.root, 0, 0, 0)
	return nil
}

// SetClipboard puts text on the clipboard, until the Screen closes or
// something else is copied.
func (s *Screen) SetClipboard(text string) error { return s.clip.set(text) }

// Close lets go of the screen.
func (s *Screen) Close() error {
	s.keys.restore()
	s.unshare()
	s.conn.Close()
	s.hands.Close()
	s.done.Wait()
	return nil
}

// socketPath returns the Unix socket of a display such as ":0" or ":10.0", or
// "" for one on another machine.
func socketPath(display string) string {
	host, n, ok := strings.Cut(display, ":")
	n, _, _ = strings.Cut(n, ".")
	if _, err := strconv.Atoi(n); !ok || err != nil || host != "" && host != "unix" {
		return ""
	}
	return "/tmp/.X11-unix/X" + n
}

// shareWith finds out who the X server runs as. If that's not the program's
// own user, as when Bield logs in as root and someone else is at the screen,
// the server couldn't open shared memory that's only for this user.
func (s *Screen) shareWith(display string) {
	s.serverUID = -1
	path := socketPath(display)
	if path == "" || os.Geteuid() != 0 {
		return
	}
	fi, err := os.Stat(path)
	if err != nil {
		return
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && st.Uid != 0 {
		s.serverUID = int(st.Uid)
	}
}
