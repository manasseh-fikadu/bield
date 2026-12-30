//go:build linux

package x11

import (
	"bufio"
	"fmt"
	"image"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
)

const wait = 5 * time.Second

// These tests don't run in parallel: two servers that start at once can pick
// the same display, and xgb keeps what every connection's extensions are in one
// map without a lock.

// startServer starts an X server without a monitor, and returns its display.
// The test is skipped if the machine doesn't have it, except in `make
// test-desktop`.
func startServer(t *testing.T, name string, args ...string) string {
	t.Helper()
	bin, err := exec.LookPath(name)
	if err != nil {
		if os.Getenv("BIELD_TEST_DESKTOP") != "" {
			t.Fatal(err)
		}
		t.Skipf("this machine has no %s", name)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	cmd := exec.CommandContext(t.Context(), bin, append([]string{"-displayfd", "3", "-nolisten", "tcp", "-noreset"}, args...)...) //nolint:gosec // G204: a server the test names.
	cmd.ExtraFiles = []*os.File{w}
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Wait() })
	_ = w.Close()
	_ = r.SetReadDeadline(time.Now().Add(20 * time.Second))
	n, err := bufio.NewReader(r).ReadString('\n')
	if err != nil {
		t.Fatalf("%s didn't start: %v", name, err)
	}
	return ":" + strings.TrimSpace(n)
}

func xvfb(t *testing.T) string {
	t.Helper()
	return startServer(t, "Xvfb", "-screen", "0", "800x600x24")
}

func open(t *testing.T, display string, virtual bool) *Screen {
	t.Helper()
	s, err := Open(display, virtual)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// app is a program on the desktop, with a window that has the keyboard.
type app struct {
	conn   *xgb.Conn
	root   xproto.Window
	window xproto.Window
	gc     xproto.Gcontext
	events chan xgb.Event
}

func newApp(t *testing.T, display string) *app {
	t.Helper()
	conn, err := xgb.NewConnDisplay(display)
	if err != nil {
		t.Fatal(err)
	}
	scr := xproto.Setup(conn).DefaultScreen(conn)
	a := &app{conn: conn, root: scr.Root, events: make(chan xgb.Event, 1000)}
	a.window, _ = xproto.NewWindowId(conn)
	a.gc, _ = xproto.NewGcontextId(conn)
	err = xproto.CreateWindowChecked(conn, scr.RootDepth, a.window, scr.Root, 100, 50, 400, 300, 0,
		xproto.WindowClassInputOutput, scr.RootVisual, xproto.CwBackPixel|xproto.CwOverrideRedirect|xproto.CwEventMask, []uint32{
			0x102030, 1, xproto.EventMaskExposure | xproto.EventMaskKeyPress | xproto.EventMaskButtonPress |
				xproto.EventMaskButtonRelease | xproto.EventMaskPointerMotion,
		}).Check()
	if err != nil {
		t.Fatal(err)
	}
	xproto.CreateGC(conn, a.gc, xproto.Drawable(a.window), 0, nil)
	xproto.MapWindow(conn, a.window)
	go func() {
		for {
			ev, err := conn.WaitForEvent()
			if ev == nil && err == nil {
				close(a.events)
				return
			}
			if ev != nil {
				a.events <- ev
			}
		}
	}()
	t.Cleanup(func() {
		conn.Close()
		for range a.events { //nolint:revive // It ends once the connection did.
		}
	})
	next[xproto.ExposeEvent](t, a)
	if err := xproto.SetInputFocusChecked(conn, xproto.InputFocusParent, a.window, xproto.TimeCurrentTime).Check(); err != nil {
		t.Fatal(err)
	}
	return a
}

// next returns the app's next event of a kind, and drops the ones before.
func next[E xgb.Event](t *testing.T, a *app) E {
	t.Helper()
	deadline := time.After(wait)
	for {
		select {
		case ev, ok := <-a.events:
			if !ok {
				t.Fatal("the X server is gone")
			}
			if e, ok := ev.(E); ok {
				return e
			}
		case <-deadline:
			var e E
			t.Fatalf("no %T", e)
		}
	}
}

func (a *app) fill(color uint32, r image.Rectangle) {
	xproto.ChangeGC(a.conn, a.gc, xproto.GcForeground, []uint32{color})
	xproto.PolyFillRectangle(a.conn, xproto.Drawable(a.window), a.gc, []xproto.Rectangle{
		//nolint:gosec // G115: inside an 800 by 600 screen.
		{X: int16(r.Min.X), Y: int16(r.Min.Y), Width: uint16(r.Dx()), Height: uint16(r.Dy())},
	})
	a.conn.Sync()
}

// typed returns the keysym of the app's next key press, as a toolkit works
// it out.
func (a *app) typed(t *testing.T) uint32 {
	t.Helper()
	for {
		ev := next[xproto.KeyPressEvent](t, a)
		m, err := xproto.GetKeyboardMapping(a.conn, ev.Detail, 1).Reply()
		if err != nil {
			t.Fatal(err)
		}
		col := 0
		if ev.State&xproto.ModMask5 != 0 {
			col = 4
		} else if ev.State>>13&3 == 1 {
			col = 2
		}
		first := uint32(m.Keysyms[col])
		shift := ev.State&xproto.ModMaskShift != 0
		if ev.State&xproto.ModMaskLock != 0 && hasCase(first) {
			shift = !shift
		}
		if shift {
			col++
		}
		sym := uint32(m.Keysyms[col])
		if sym >= symShiftL && sym <= 0xffee || sym == symLevel3 {
			continue
		}
		return sym
	}
}

func waitChanged(t *testing.T, s *Screen) {
	t.Helper()
	select {
	case <-s.Changed():
	case <-time.After(wait):
		t.Fatal("nothing changed")
	}
}

func pixel(t *testing.T, s *Screen, p image.Point) uint32 {
	t.Helper()
	px, err := s.Grab(image.Rectangle{Min: p, Max: p.Add(image.Pt(3, 2))})
	if err != nil {
		t.Fatal(err)
	}
	return uint32(px.Pix[2])<<16 | uint32(px.Pix[1])<<8 | uint32(px.Pix[0])
}

func TestScreen(t *testing.T) {
	display := xvfb(t)
	for _, noShm := range []bool{false, true} {
		t.Run(fmt.Sprintf("noShm=%v", noShm), func(t *testing.T) {
			s := open(t, display, false)
			if s.noShm {
				t.Error("Xvfb has shared memory, and it isn't used")
			}
			s.noShm = noShm
			if got := s.Size(); got != image.Pt(800, 600) {
				t.Errorf("Size() = %v", got)
			}
			a := newApp(t, display)
			waitChanged(t, s)
			time.Sleep(50 * time.Millisecond)
			if _, err := s.Damage(); err != nil {
				t.Fatal(err)
			}
			if got := pixel(t, s, image.Pt(110, 60)); got != 0x102030 {
				t.Errorf("the window is %06x, want 102030", got)
			}
			select {
			case <-s.Changed():
			default:
			}
			if r, err := s.Damage(); len(r) != 0 || err != nil {
				t.Errorf("Damage() = %v, %v with nothing new", r, err)
			}
			a.fill(0xff8040, image.Rect(10, 20, 30, 25))
			waitChanged(t, s)
			r, err := s.Damage()
			if want := image.Rect(110, 70, 130, 75); err != nil || len(r) != 1 || r[0] != want {
				t.Errorf("Damage() = %v, %v, want %v", r, err, want)
			}
			if got := pixel(t, s, image.Pt(110, 70)); got != 0xff8040 {
				t.Errorf("the rectangle is %06x, want ff8040", got)
			}
			if _, err := s.Grab(image.Rect(700, 0, 900, 10)); err == nil {
				t.Error("Grab read what isn't on the screen")
			}
			if c := s.Cursor(); c == nil || c.Image.Rect.Empty() {
				t.Errorf("Cursor() = %v at first, want a pointer", c)
			}
			if c := s.Cursor(); c != nil {
				t.Error("Cursor() gave the same pointer twice")
			}
			if err := s.Resize(image.Pt(640, 480)); err == nil {
				t.Error("Resize resized a desktop that isn't virtual")
			}
		})
	}
}

func TestScreen_mouse(t *testing.T) {
	display := xvfb(t)
	s, a := open(t, display, false), newApp(t, display)
	if err := s.Move(image.Pt(140, 90)); err != nil {
		t.Fatal(err)
	}
	if ev := next[xproto.MotionNotifyEvent](t, a); ev.EventX != 40 || ev.EventY != 40 {
		t.Errorf("moved to %d,%d in the window, want 40,40", ev.EventX, ev.EventY)
	}
	for _, b := range []byte{1, 3, 5} {
		_ = s.Button(b, true)
		_ = s.Button(b, false)
		if ev := next[xproto.ButtonPressEvent](t, a); byte(ev.Detail) != b {
			t.Errorf("pressed %d, want %d", ev.Detail, b)
		}
		next[xproto.ButtonReleaseEvent](t, a)
	}
}

func TestScreen_keys(t *testing.T) {
	display := xvfb(t)
	s, a := open(t, display, false), newApp(t, display)
	press := func(sym uint32) {
		t.Helper()
		if err := s.Key(sym, true); err != nil {
			t.Fatal(err)
		}
		if got := a.typed(t); got != sym {
			t.Errorf("typed %#x, want %#x", got, sym)
		}
		if err := s.Key(sym, false); err != nil {
			t.Fatal(err)
		}
	}
	const (
		enter = 0xff0d
		euro  = 0x20ac + symUnicode
	)
	for _, sym := range []uint32{'a', 'A', '1', '!', '"', ' ', enter, 'z', euro, 'é', 0x65e5 + symUnicode, 'a'} {
		press(sym)
	}
	// Shift that's held doesn't get in the way of a character without it,
	// and is still held after.
	if err := s.Key(symShiftL, true); err != nil {
		t.Fatal(err)
	}
	press('A')
	press('a')
	press('B')
	_ = s.Key(symShiftL, false)
	press('b')

	// More characters than there are spare keys.
	for i := range uint32(3 * maxSpare) {
		press(symUnicode + 0x3041 + i)
	}

	// Caps Lock on the desktop doesn't turn letters around.
	caps, ok := s.keys.find(symCapsLock, 0)
	if !ok {
		t.Fatal("no Caps Lock")
	}
	for _, kind := range []byte{xproto.KeyPress, xproto.KeyRelease} {
		_ = xtest.FakeInputChecked(s.hands, kind, byte(caps.code), 0, s.root, 0, 0, 0).Check()
	}
	press('a')
	press('A')
	press('1')
	press('!')
}

// Two people who view the same desktop don't get in the way of each other's
// characters that no key makes.
func TestScreen_twoViews(t *testing.T) {
	display := xvfb(t)
	one, two, a := open(t, display, false), open(t, display, false), newApp(t, display)
	press := func(who string, s *Screen, sym uint32) {
		t.Helper()
		if err := s.Key(sym, true); err != nil {
			t.Fatal(err)
		}
		if got := a.typed(t); got != sym {
			t.Errorf("%s typed %#x, want %#x", who, got, sym)
		}
		if err := s.Key(sym, false); err != nil {
			t.Fatal(err)
		}
	}
	const kana = symUnicode + 0x3041
	for i := range uint32(maxSpare) {
		press("one", one, kana+i)
		press("two", two, kana+100+i)
	}
	for i := range uint32(maxSpare) {
		press("one", one, kana+i)
		press("two", two, kana+100+i)
	}
	if err := one.Close(); err != nil {
		t.Fatal(err)
	}
	for i := range uint32(maxSpare) {
		press("two, after one closed,", two, kana+100+i)
	}
}

func TestScreen_layout(t *testing.T) {
	if _, err := exec.LookPath("setxkbmap"); err != nil {
		t.Skip("this machine has no setxkbmap")
	}
	display := xvfb(t)
	s, a := open(t, display, false), newApp(t, display)
	if out, err := exec.CommandContext(t.Context(), "setxkbmap", "-display", display, "de").CombinedOutput(); err != nil { //nolint:gosec // G204: a display the test started.
		t.Fatalf("setxkbmap: %v: %s", err, out)
	}
	for end := time.Now().Add(wait); !s.keys.stale.Load() && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	for _, sym := range []uint32{'z', 'y', '@', '/', '{', 0xfc, 'A', '?'} {
		if err := s.Key(sym, true); err != nil {
			t.Fatal(err)
		}
		_ = s.Key(sym, false)
		if got := a.typed(t); got != sym {
			t.Errorf("typed %#x on a German keyboard, want %#x", got, sym)
		}
	}
	if len(s.keys.lent) != 0 {
		t.Errorf("lent keys for %v, which the keyboard has", s.keys.lent)
	}
}

func TestScreen_clipboard(t *testing.T) {
	display := xvfb(t)
	s, a := open(t, display, false), newApp(t, display)
	atom := func(name string) xproto.Atom {
		r, err := xproto.InternAtom(a.conn, false, uint16(len(name)), name).Reply() //nolint:gosec // G115: a short name.
		if err != nil {
			t.Fatal(err)
		}
		return r.Atom
	}
	paste := func(target string) []byte {
		t.Helper()
		xproto.ConvertSelection(a.conn, a.window, atom("CLIPBOARD"), atom(target), atom("PASTED"), xproto.TimeCurrentTime)
		if ev := next[xproto.SelectionNotifyEvent](t, a); ev.Property == 0 {
			return nil
		}
		r, err := xproto.GetProperty(a.conn, true, a.window, atom("PASTED"), xproto.GetPropertyTypeAny, 0, 1<<20).Reply()
		if err != nil {
			t.Fatal(err)
		}
		return r.Value
	}
	long := strings.Repeat("grüße ", 10_000)
	for _, text := range []string{"hello, 日本", long, ""} {
		if err := s.SetClipboard(text); err != nil {
			t.Fatal(err)
		}
		if got := paste("UTF8_STRING"); string(got) != text {
			t.Errorf("pasted %d bytes, want %d", len(got), len(text))
		}
	}
	if got := paste("TARGETS"); len(got) != 16 {
		t.Errorf("TARGETS is % x", got)
	}
	if got := paste("image/png"); got != nil {
		t.Errorf("pasted a picture: % x", got)
	}
	if err := s.SetClipboard(strings.Repeat("a", maxClipboard+1)); err == nil {
		t.Error("SetClipboard took too much")
	}
}

func TestScreen_resize(t *testing.T) {
	display := startServer(t, "Xvnc", "-SecurityTypes", "None", "-rfbport", "-1",
		"-rfbunixpath", t.TempDir()+"/s", "-geometry", "1024x768", "-depth", "24")
	s := open(t, display, true)
	for _, size := range []image.Point{{1500, 900}, {701, 503}, {1500, 900}, {1024, 768}, {900, 1200}} {
		if err := s.Resize(size); err != nil {
			t.Fatalf("Resize(%v): %v", size, err)
		}
		for end := time.Now().Add(wait); s.Size() != size && time.Now().Before(end); {
			time.Sleep(10 * time.Millisecond)
		}
		if got := s.Size(); got != size {
			t.Fatalf("Size() = %v, want %v", got, size)
		}
		if _, err := s.Grab(image.Rectangle{Max: size}); err != nil {
			t.Errorf("Grab after Resize(%v): %v", size, err)
		}
	}
}

func TestScreen_gone(t *testing.T) {
	display := xvfb(t)
	s, a := open(t, display, false), newApp(t, display)
	waitChanged(t, s)
	// The server can't say goodbye, so take the connection away instead.
	_ = a
	s.conn.Close()
	for end := time.Now().Add(wait); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if _, err := s.Damage(); err != nil {
			return
		}
	}
	t.Error("Damage has no error after the connection ended")
}

func TestOpen_none(t *testing.T) {
	if _, err := Open(":987", false); err == nil {
		t.Error("Open opened a display that isn't there")
	}
}

func TestSocketPath(t *testing.T) {
	for display, want := range map[string]string{
		":0": "/tmp/.X11-unix/X0", ":10.0": "/tmp/.X11-unix/X10", "unix:1": "/tmp/.X11-unix/X1",
		"host:0": "", "": "", ":x": "",
	} {
		if got := socketPath(display); got != want {
			t.Errorf("socketPath(%q) = %q, want %q", display, got, want)
		}
	}
}
