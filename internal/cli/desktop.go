package cli

import (
	"bufio"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/manasseh-fikadu/bield/internal/api"
)

func desktopCommands() []*Command {
	const how = "On Linux, Bield runs x11vnc over SSH on the X11 desktop someone is logged in to, for each admin who opens it in a browser. " +
		"With no one logged in, as on a server, it runs a virtual desktop there instead, with a terminal and a browser. " +
		"On a Mac, it connects to Screen Sharing over SSH, and the browser signs in with an account on the Mac. " +
		"On Windows, it connects to Remote Desktop over the tailnet through guacd, which needs no SSH, and the browser signs in with an account on the machine. " +
		"A Windows machine that can't host Remote Desktop, such as one with Windows Home, can run a VNC server, such as TightVNC, that listens only on the machine, which Bield reaches over SSH once it has its password (bield desktop vnc). " +
		"An admin turns it on for each device first."
	return []*Command{
		{
			Name: "desktop", Args: "<device>", Min: 1, Max: 1, Admin: true, ReadOnly: true, Run: runDesktop,
			Summary: "show whether a device's desktop can open",
			What:    how + " This says whether it's on, whether what it needs is installed, whether a virtual desktop runs, and who has it open. Open it from the device's page.",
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
			Name: "desktop vnc", Args: "<device>", Min: 1, Max: 1, Admin: true, Run: runDesktopVNC,
			NoTool:  "the tool call would hand the VNC password to the AI client and its logs; a person types it in",
			Summary: "open a Windows machine's desktop through its VNC server, with the password on standard input",
			What: "For a Windows machine that can't host Remote Desktop, such as one with Windows Home. " +
				"Bield reads the VNC server's password from the first line of standard input, so it stays out of your shell's history, " +
				"and keeps it in its database to sign in with. Nothing shows it again. VNC Authentication uses at most 8 characters. " +
				"The server must listen only on 127.0.0.1, which Bield checks over SSH before each connection.",
		},
		{
			Name: "desktop vnc forget", Args: "<device>", Min: 1, Max: 1, Admin: true, Destructive: true, Run: runDesktopVNCForget,
			Summary: "forget a Windows machine's VNC password, so its desktop opens through Remote Desktop again",
			What:    "Desktops open through VNC now stay open until they close.",
		},
		{
			Name: "desktop install", Args: "<device>", Min: 1, Max: 1, Admin: true, Run: runDesktopInstall, Wait: 6 * time.Minute,
			Summary: "install what a device's desktop needs: x11vnc, wayvnc, KRdp or a virtual desktop",
			What: "On a machine no one is logged in to a desktop on, it installs TigerVNC's Xvnc, IceWM, xterm and a browser for a virtual desktop. " +
				"It runs the device's package manager as root, with sudo -n, so sudo must need no password there. " +
				"If it does, this prints the command to run on the device yourself.",
		},
		{
			Name: "desktop video install", Args: "<device>", Min: 1, Max: 1, Admin: true, Run: runDesktopVideoInstall, Wait: 4 * time.Minute,
			Summary: "install bield-desktop on a Linux device, so its desktop comes as video",
			What: "Video is faster than VNC, most of all when much of the screen moves or the device is far away. " +
				"The device downloads bield-desktop from Bield's releases on GitHub into the home of the user Bield logs in as, checks its SHA-256, and needs no root. " +
				"It only runs while a desktop is open. Run this again after an upgrade of Bield that brings a newer one.",
		},
		{
			Name: "desktop video remove", Args: "<device>", Min: 1, Max: 1, Admin: true, Destructive: true, Run: runDesktopVideoRemove,
			Summary: "delete bield-desktop from a device, so its desktop comes through VNC again",
			What:    "A desktop that's open stays open until it closes.",
		},
		{
			Name: "desktop stop", Args: "<device>", Min: 1, Max: 1, Admin: true, Destructive: true, Run: runDesktopStop,
			Summary: "stop a device's virtual desktop",
			What: "It closes every program open on it, and the browsers that have it open. " +
				"It starts again the next time an admin opens the desktop.",
		},
		{
			Name: "desktop remove", Args: "<device>", Min: 1, Max: 1, Admin: true, Destructive: true, Run: runDesktopRemove, Wait: 6 * time.Minute,
			Summary: "remove a device's virtual desktop",
			What: "It stops the virtual desktop, uninstalls the packages Bield installed for it, with sudo -n, and deletes its files, with the browser's profile. " +
				"If sudo wants a password, it prints the command that uninstalls the packages, to run on the device yourself.",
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
			switch {
			case ds.Session == "virtual":
				state = v.Paint(warn, "the virtual desktop isn't installed")
			case ds.Server != "":
				state = v.Paint(warn, ds.Server+" isn't installed")
			}
		case api.DesktopStateUnavailable:
			state = v.Paint(dim, "unavailable")
		}
		v.Field("State", state)
		if ds.Reason != "" {
			v.Field("Why", ds.Reason)
		}
		if ds.Session != "" {
			session := ds.Session
			switch session {
			case "macos":
				session = "macOS Screen Sharing"
			case "virtual":
				session = "virtual desktop"
			case "wayland":
				session = "Wayland"
				if ds.Desktop != "" {
					session += " (" + ds.Desktop + ")"
				}
			}
			if ds.Display != "" {
				session += " on " + ds.Display
			}
			if ds.Owner != "" {
				session += ", " + ds.Owner + "'s"
			}
			v.Field("Session", session)
		}
		if ds.Server != "" {
			v.Field("Through", ds.Server+" over "+strings.ToUpper(string(ds.Protocol)))
		}
		if vid := ds.Video; vid != nil {
			switch vid.State {
			case api.DesktopVideoStateReady:
				v.Field("Video", v.Paint(good, "ready")+", with bield-desktop "+vid.Installed)
			case api.DesktopVideoStateOutdated:
				v.Field("Video", v.Paint(warn, "bield-desktop "+vid.Installed+" is another version than this Bield needs")+v.Paint(dim, " (bield desktop video install "+d.Name+" installs "+vid.Version+")"))
			case api.DesktopVideoStateNotInstalled:
				v.Field("Video", v.Paint(dim, "not installed (bield desktop video install "+d.Name+" makes the desktop faster)"))
			}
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
		if ds.VNC != nil {
			saved := "saved"
			if ds.VNC.SetBy != "" {
				saved += " by " + ds.VNC.SetBy
			}
			v.Field("VNC password", saved+" "+v.ago(ds.VNC.SetAt)+v.Paint(dim, " (bield desktop vnc forget "+d.Name+" goes back to Remote Desktop)"))
		}
		if vd := ds.Virtual; vd != nil {
			running := v.Paint(dim, "no") + " (it starts when an admin opens it)"
			if vd.Running {
				running = v.Paint(good, "yes")
				if vd.Since != nil {
					running += ", since " + v.ago(*vd.Since)
				}
				if vd.MemoryBytes > 0 {
					running += ", using " + bytesLabel(uint64(vd.MemoryBytes)) + " of memory"
				}
			}
			v.Field("Running", running)
			if vd.Browser != "" {
				v.Field("Browser", vd.Browser)
			}
			if len(vd.Packages) > 0 {
				v.Field("Installed by Bield", strings.Join(vd.Packages, ", "))
			}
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
	c.Notef("Installing what the desktop of %s needs…", d.Name)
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
			v.Printf("%s\n", v.Paint(good, "Installed what the desktop of "+d.Name+" needs: "+i.Command))
		default:
			if i.Output != "" {
				v.Line(i.Output)
			}
		}
	})
	switch {
	case err != nil:
	case i.Manual:
		err = errors.New("it isn't installed: run the command on the device")
	case !i.OK:
		err = errors.New("the install failed")
	}
	return err
}

func runDesktopVideoInstall(c *Call) error {
	d, err := c.device(c.Args[0])
	if err != nil {
		return err
	}
	cl, err := c.Client()
	if err != nil {
		return err
	}
	c.Notef("Installing bield-desktop on %s…", d.Name)
	i, err := cl.InstallDesktopVideo(c.Ctx, d.ID)
	if err != nil {
		return err
	}
	err = c.Print(i, func(v *View) {
		if i.OK {
			v.Printf("%s\n", v.Paint(good, "Installed bield-desktop "+i.Version+" on "+d.Name+": its desktop comes as video"))
		} else if i.Output != "" {
			v.Line(i.Output)
		}
	})
	if err == nil && !i.OK {
		err = errors.New("the install failed")
	}
	return err
}

func runDesktopVideoRemove(c *Call) error {
	d, err := c.device(c.Args[0])
	if err != nil {
		return err
	}
	cl, err := c.Client()
	if err != nil {
		return err
	}
	r, err := cl.RemoveDesktopVideo(c.Ctx, d.ID)
	if err != nil {
		return err
	}
	return c.Print(r, func(v *View) {
		if r.Removed {
			v.Line("Removed bield-desktop from " + d.Name + ": its desktop comes through VNC")
		} else {
			v.Line("bield-desktop wasn't installed on " + d.Name)
		}
	})
}

func runDesktopStop(c *Call) error {
	d, err := c.device(c.Args[0])
	if err != nil {
		return err
	}
	cl, err := c.Client()
	if err != nil {
		return err
	}
	s, err := cl.StopDesktop(c.Ctx, d.ID)
	if err != nil {
		return err
	}
	return c.Print(s, func(v *View) {
		if s.Stopped {
			v.Line("Stopped the virtual desktop of " + d.Name)
		} else {
			v.Line("The virtual desktop of " + d.Name + " wasn't running")
		}
	})
}

func runDesktopRemove(c *Call) error {
	d, err := c.device(c.Args[0])
	if err != nil {
		return err
	}
	cl, err := c.Client()
	if err != nil {
		return err
	}
	c.Notef("Removing the virtual desktop of %s…", d.Name)
	r, err := cl.RemoveVirtualDesktop(c.Ctx, d.ID)
	if err != nil {
		return err
	}
	err = c.Print(r, func(v *View) {
		if r.Output != "" {
			v.Line(r.Output)
		}
		switch {
		case !r.OK:
		case r.Manual:
			v.Line("Removed the virtual desktop of " + d.Name + ". sudo wants a password there, so uninstall its packages yourself:")
			v.Line("  " + r.Command)
		case len(r.Packages) > 0:
			v.Printf("%s\n", v.Paint(good, "Removed the virtual desktop of "+d.Name+", and uninstalled "+strings.Join(r.Packages, ", ")))
		default:
			v.Printf("%s\n", v.Paint(good, "Removed the virtual desktop of "+d.Name+". Bield didn't install its packages, so they stay"))
		}
	})
	if err == nil && !r.OK {
		err = errors.New("uninstalling the packages failed")
	}
	return err
}

func runDesktopVNC(c *Call) error {
	d, err := c.device(c.Args[0])
	if err != nil {
		return err
	}
	if f, ok := c.Env.Stdin.(*os.File); ok {
		if fi, err := f.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
			c.Notef("Type the password of the VNC server on %s, then press Enter. It shows as you type.", d.Name)
		}
	}
	line, err := bufio.NewReader(io.LimitReader(c.Env.Stdin, 1024)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	password := strings.TrimRight(line, "\r\n")
	if password == "" {
		return errors.New("no password on standard input")
	}
	cl, err := c.Client()
	if err != nil {
		return err
	}
	saved, err := cl.SetDesktopVNC(c.Ctx, d.ID, password)
	if err != nil {
		return err
	}
	return c.Print(saved, func(v *View) {
		v.Line("Saved the VNC password of " + d.Name + ": its desktop opens through its VNC server, over SSH")
	})
}

func runDesktopVNCForget(c *Call) error {
	d, err := c.device(c.Args[0])
	if err != nil {
		return err
	}
	cl, err := c.Client()
	if err != nil {
		return err
	}
	r, err := cl.RemoveDesktopVNC(c.Ctx, d.ID)
	if err != nil {
		return err
	}
	return c.Print(r, func(v *View) {
		if r.Removed {
			v.Line("Forgot the VNC password of " + d.Name + ": its desktop opens through Remote Desktop")
		} else {
			v.Line("Bield had no VNC password for " + d.Name)
		}
	})
}
