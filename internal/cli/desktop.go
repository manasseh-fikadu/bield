package cli

import (
	"errors"
	"strings"
	"time"

	"github.com/manasseh-fikadu/bield/internal/api"
)

func desktopCommands() []*Command {
	const how = "On Linux, Bield runs x11vnc over SSH on the X11 desktop someone is logged in to, for each admin who opens it in a browser. " +
		"On a Mac, it connects to Screen Sharing over SSH, and the browser signs in with an account on the Mac. " +
		"An admin turns it on for each device first."
	return []*Command{
		{
			Name: "desktop", Args: "<device>", Min: 1, Max: 1, Admin: true, ReadOnly: true, Run: runDesktop,
			Summary: "show whether a device's desktop can open",
			What:    how + " This says whether it's on, whether x11vnc is installed, and who has it open. Open it from the device's page.",
		},
		{
			Name: "desktop enable", Args: "<device>", Min: 1, Max: 1, Admin: true, Run: desktopTurn(true),
			Summary: "let admins open a device's desktop",
			What:    "Whoever opens it sees everything on the screen, and every open and close is in the activity log.",
		},
		{
			Name: "desktop disable", Args: "<device>", Min: 1, Max: 1, Admin: true, Destructive: true, Run: desktopTurn(false),
			Summary: "stop admins opening a device's desktop",
			What:    "It closes the desktops open on the device now.",
		},
		{
			Name: "desktop install", Args: "<device>", Min: 1, Max: 1, Admin: true, Run: runDesktopInstall, Wait: 6 * time.Minute,
			Summary: "install x11vnc on a device for its desktop",
			What: "It runs the device's package manager as root, with sudo -n, so sudo must need no password there. " +
				"If it does, this prints the command to run on the device yourself.",
		},
	}
}

func runDesktop(c *Call) error {
	d, err := c.device(c.Args[0])
	if err != nil {
		return err
	}
	cl, err := c.Client()
	if err != nil {
		return err
	}
	ds, err := cl.Desktop(c.Ctx, d.ID)
	if err != nil {
		return err
	}
	return c.Print(ds, func(v *View) {
		v.Printf("%s\n", v.Paint(bold, "Desktop of "+d.Name))
		on := v.Paint(dim, "off") + " (bield desktop enable " + d.Name + ")"
		if ds.Enabled {
			on = v.Paint(good, "on")
			if ds.EnabledBy != "" && ds.EnabledAt != nil {
				on += ", by " + ds.EnabledBy + " " + v.ago(*ds.EnabledAt)
			}
		}
		v.Field("Turned", on)
		state := string(ds.State)
		switch ds.State {
		case api.DesktopStateReady:
			state = v.Paint(good, "ready")
		case api.DesktopStateNotInstalled:
			state = v.Paint(warn, "x11vnc isn't installed")
		case api.DesktopStateUnavailable:
			state = v.Paint(dim, "unavailable")
		}
		v.Field("State", state)
		if ds.Reason != "" {
			v.Field("Why", ds.Reason)
		}
		if ds.Session != "" {
			session := ds.Session
			if session == "macos" {
				session = "macOS Screen Sharing"
			}
			if ds.Display != "" {
				session += " on " + ds.Display
			}
			if ds.Owner != "" {
				session += ", " + ds.Owner + "'s"
			}
			v.Field("Session", session)
		}
		if ds.Install != "" {
			install := ds.Install
			if ds.CanInstall {
				install += v.Paint(dim, " (bield desktop install "+d.Name+" runs it)")
			} else {
				install += v.Paint(dim, " (run it on the device: sudo wants a password there)")
			}
			v.Field("Install", install)
		}
		if len(ds.OpenBy) > 0 {
			v.Field("Open by", strings.Join(ds.OpenBy, ", "))
		}
	})
}

func desktopTurn(on bool) func(*Call) error {
	return func(c *Call) error {
		d, err := c.device(c.Args[0])
		if err != nil {
			return err
		}
		cl, err := c.Client()
		if err != nil {
			return err
		}
		s, err := cl.SetDesktop(c.Ctx, d.ID, on)
		if err != nil {
			return err
		}
		return c.Print(s, func(v *View) {
			if on {
				v.Line("Turned on the desktop of " + d.Name)
			} else {
				v.Line("Turned off the desktop of " + d.Name)
			}
		})
	}
}

func runDesktopInstall(c *Call) error {
	d, err := c.device(c.Args[0])
	if err != nil {
		return err
	}
	cl, err := c.Client()
	if err != nil {
		return err
	}
	c.Notef("Installing x11vnc on %s…", d.Name)
	i, err := cl.InstallDesktop(c.Ctx, d.ID)
	if err != nil {
		return err
	}
	err = c.Print(i, func(v *View) {
		switch {
		case i.Manual:
			v.Line("Bield can't install it, since sudo wants a password on " + d.Name + ". Run this there:")
			v.Line("  " + i.Command)
		case i.OK:
			if i.Output != "" {
				v.Line(i.Output)
			}
			v.Printf("%s\n", v.Paint(good, "Installed x11vnc on "+d.Name))
		default:
			if i.Output != "" {
				v.Line(i.Output)
			}
		}
	})
	switch {
	case err != nil:
	case i.Manual:
		err = errors.New("x11vnc isn't installed: run the command on the device")
	case !i.OK:
		err = errors.New("the install failed")
	}
	return err
}
