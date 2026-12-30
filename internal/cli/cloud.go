package cli

func cloudCommands() []*Command {
	return []*Command{
		{
			Name: "cloud status", Admin: true, ReadOnly: true, Run: runCloudStatus,
			Summary: "show whether Bield is linked to Bield Cloud, and how its heartbeats go",
			What: "Bield Cloud is an optional add-on that tells you when Bield itself goes down. " +
				"Bield sends it nothing until an admin links it, and then only its version and the time.",
		},
		{
			Name: "cloud link", Args: "<code>", Min: 1, Max: 1, Admin: true, Run: runCloudLink,
			Summary: "link Bield to Bield Cloud with a one-time code",
			What:    "Make the code in Bield Cloud, under Link a hub. It works once, for 10 minutes.",
		},
		{
			Name: "cloud unlink", Admin: true, Destructive: true, Run: runCloudUnlink,
			Summary: "stop the heartbeats to Bield Cloud, and delete its token",
			What:    "Linking again takes a new code.",
		},
	}
}

func runCloudStatus(c *Call) error {
	cl, err := c.Client()
	if err != nil {
		return err
	}
	l, err := cl.Cloud(c.Ctx)
	if err != nil {
		return err
	}
	return c.Print(l, func(v *View) {
		switch {
		case l.Linked:
			v.Printf("Linked to %s in Bield Cloud as %s, by %s %s\n", l.Organization, l.Name, l.LinkedBy, v.ago(*l.LinkedAt))
			if l.Error != "" {
				v.Line(v.Paint(bad, "The last heartbeat didn't get there: "+l.Error))
			}
			if l.SentAt != nil {
				v.Printf("Last heartbeat sent %s\n", v.ago(*l.SentAt))
			}
		case l.EndedAt != nil:
			v.Printf("Not linked. Someone unlinked it in Bield Cloud %s.\n", v.ago(*l.EndedAt))
		default:
			v.Printf("Not linked. Make a code at %s, then run: bield cloud link <code>\n", l.URL)
		}
	})
}

func runCloudLink(c *Call) error {
	cl, err := c.Client()
	if err != nil {
		return err
	}
	l, err := cl.LinkCloud(c.Ctx, c.Args[0])
	if err != nil {
		return err
	}
	return c.Print(l, func(v *View) {
		v.Printf("Linked to %s in Bield Cloud as %s\n", l.Organization, l.Name)
	})
}

func runCloudUnlink(c *Call) error {
	cl, err := c.Client()
	if err != nil {
		return err
	}
	u, err := cl.UnlinkCloud(c.Ctx)
	if err != nil {
		return err
	}
	return c.Print(u, func(v *View) {
		v.Line("Unlinked from Bield Cloud")
		if u.Warning != "" {
			c.Notef("%s", u.Warning)
		}
	})
}
