package cli

import "fmt"

func diskCommands() []*Command {
	const sshWhat = "It runs over SSH, so SSH access to the device must be set up."
	return []*Command{
		{
			Name: "disk", Args: "<device>", Min: 1, Max: 1, Run: runDisk,
			Summary: "show a device's file systems and how full they are",
			What:    "Leaves out tmpfs, overlay, squashfs and the other file systems that hold no disk's files. " + sshWhat,
		},
		{
			Name: "disk usage", Args: "<device> [path]", Min: 1, Max: 2, Admin: true, ReadOnly: true, Run: runDiskUsage,
			Summary: "show the folders in a folder by size, on its file system",
			What: "Runs du -x -d 1 on the folder, / unless you name one, with sudo when the SSH user can use it without a password. " +
				"Bield keeps a scan for five minutes. " + sshWhat,
			Flags: []Flag{{Name: "fresh", Kind: Bool, Usage: "scan again instead of showing the scan Bield kept"}},
		},
	}
}

func runDisk(c *Call) error {
	d, err := c.device(c.Args[0])
	if err != nil {
		return err
	}
	cl, err := c.Client()
	if err != nil {
		return err
	}
	o, err := cl.Disk(c.Ctx, d.ID)
	if err != nil {
		return err
	}
	return c.Print(o, func(v *View) {
		t := v.Table("MOUNT", "TYPE", "SIZE", "USED", "FREE", "USE", "INODES")
		for _, f := range o.FileSystems {
			use := percentOf(f.Used, f.Size)
			paint := plain
			switch {
			case use >= 90:
				paint = bad
			case use >= 80:
				paint = warn
			}
			inodes := "-"
			if f.Inodes > 0 {
				inodes = fmt.Sprintf("%.0f%%", percentOf(f.InodesUsed, f.Inodes))
			}
			t.Row(f.Mount, f.Type, bytesLabel(f.Size), bytesLabel(f.Used), bytesLabel(f.Free), v.Paint(paint, fmt.Sprintf("%.0f%%", use)), inodes)
		}
		t.Write()
	})
}

func runDiskUsage(c *Call) error {
	d, err := c.device(c.Args[0])
	if err != nil {
		return err
	}
	dir := "/"
	if len(c.Args) > 1 {
		dir = c.Args[1]
	}
	cl, err := c.Client()
	if err != nil {
		return err
	}
	f, err := cl.DiskUsage(c.Ctx, d.ID, dir, c.Bool("fresh"))
	if err != nil {
		return err
	}
	return c.Print(f, func(v *View) {
		head := f.Path + " on " + d.Name
		if !f.Partial {
			head += ", " + bytesLabel(f.Size)
		}
		v.Printf("%s, scanned %s\n\n", v.Paint(bold, head), v.since(f.ScannedAt))
		t := v.Table("SIZE", "FOLDER")
		for _, e := range f.Folders {
			t.Row(bytesLabel(e.Size), e.Name)
		}
		if !f.Partial && f.Files > 0 {
			t.Row(bytesLabel(f.Files), v.Paint(dim, "(files in "+f.Path+")"))
		}
		t.Write()
		if f.Partial {
			c.Notef("bield: du ran out of time, so this is only the folders it finished")
		}
		if f.Unreadable > 0 {
			c.Notef("bield: du couldn't read %d folders; the SSH user isn't root and can't use sudo without a password", f.Unreadable)
		}
	})
}

func percentOf(part, whole uint64) float64 {
	if whole == 0 {
		return 0
	}
	return float64(part) / float64(whole) * 100
}
