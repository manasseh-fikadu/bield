//go:build linux

package x11

import (
	"errors"
	"fmt"
	"image"

	"github.com/jezek/xgb/randr"
)

// The smallest and largest a virtual desktop gets, as package desktop has
// them.
var (
	minScreen = image.Pt(320, 240)
	maxScreen = image.Pt(7680, 4320)
)

// Resize gives a virtual desktop another size.
func (s *Screen) Resize(to image.Point) error {
	if !s.virtual {
		return errors.New("only a virtual desktop changes its size")
	}
	to.X, to.Y = min(max(to.X, minScreen.X), maxScreen.X), min(max(to.Y, minScreen.Y), maxScreen.Y)
	now := s.Size()
	if to == now {
		return nil
	}
	res, err := randr.GetScreenResources(s.conn, s.root).Reply()
	if err != nil {
		return err
	}
	if len(res.Outputs) == 0 || len(res.Crtcs) == 0 {
		return errors.New("the virtual desktop has no monitor")
	}
	output, crtc := res.Outputs[0], res.Crtcs[0]
	mode, err := s.mode(res, output, to)
	if err != nil {
		return err
	}
	// The screen can't be smaller than its monitor at any time, so it's as
	// big as both while the monitor changes.
	if err := s.setScreen(image.Pt(max(now.X, to.X), max(now.Y, to.Y))); err != nil {
		return err
	}
	set, err := randr.SetCrtcConfig(s.conn, crtc, 0, 0, 0, 0, mode, randr.RotationRotate0, []randr.Output{output}).Reply()
	if err != nil {
		return errors.Join(err, s.setScreen(now))
	}
	if set.Status != randr.SetConfigSuccess {
		return errors.Join(fmt.Errorf("the X server turned down the size, with status %d", set.Status), s.setScreen(now))
	}
	return s.setScreen(to)
}

// mode returns the monitor's mode of a size, and makes one if there's none.
func (s *Screen) mode(res *randr.GetScreenResourcesReply, output randr.Output, size image.Point) (randr.Mode, error) {
	info, err := randr.GetOutputInfo(s.conn, output, 0).Reply()
	if err != nil {
		return 0, err
	}
	w, h := uint16(size.X), uint16(size.Y) //nolint:gosec // G115: at most maxScreen.
	var mode randr.Mode
	for _, m := range res.Modes {
		if m.Width == w && m.Height == h {
			mode = randr.Mode(m.Id)
		}
	}
	for _, m := range info.Modes {
		if m == mode && mode != 0 {
			return mode, nil
		}
	}
	if mode == 0 {
		name := fmt.Sprintf("bield-%dx%d", w, h)
		made, err := randr.CreateMode(s.conn, s.root, randr.ModeInfo{
			Width: w, Height: h, DotClock: uint32(w) * uint32(h) * 60,
			HsyncStart: w, HsyncEnd: w, Htotal: w, VsyncStart: h, VsyncEnd: h, Vtotal: h,
			NameLen: uint16(len(name)), //nolint:gosec // G115: a short name.
		}, name).Reply()
		if err != nil {
			return 0, err
		}
		mode = made.Mode
	}
	return mode, randr.AddOutputModeChecked(s.conn, output, mode).Check()
}

func (s *Screen) setScreen(size image.Point) error {
	// 96 dots an inch.
	mm := func(n int) uint32 { return uint32(n * 254 / 960) } //nolint:gosec // G115: at most maxScreen.
	//nolint:gosec // G115: at most maxScreen.
	return randr.SetScreenSizeChecked(s.conn, s.root, uint16(size.X), uint16(size.Y), mm(size.X), mm(size.Y)).Check()
}
