package cli

import (
	"strconv"

	"github.com/manasseh-fikadu/bield/internal/api"
)

// allowProtected is the flag that confirms stopping Bield, Tailscale or sshd.
var allowProtected = Flag{
	Name: "allow-protected", Kind: Bool,
	Usage: "confirm stopping Bield, tailscaled or sshd, which cuts Bield off from the device",
}

func controlCommands() []*Command {
	const sshWhat = "It runs over SSH, so SSH access to the device must be set up, and its user must be root or use sudo without a password."
	user := Flag{Name: "user", Arg: "user", Usage: "whose user service it is; without it, a system service"}
	return []*Command{
		{
			Name: "services stop", Args: "<device> <unit>", Min: 2, Max: 2, Admin: true, Destructive: true,
			Run: serviceAction("stop"), Summary: "stop a systemd service", What: sshWhat,
			Flags: []Flag{user, allowProtected},
		},
		{
			Name: "services restart", Args: "<device> <unit>", Min: 2, Max: 2, Admin: true, Destructive: true,
			Run: serviceAction("restart"), Summary: "restart a systemd service", What: sshWhat,
			Flags: []Flag{user, allowProtected},
		},
		{
			Name: "processes stop", Args: "<device> <pid>", Min: 2, Max: 2, Admin: true, Destructive: true,
			Run: runStopProcess, Summary: "stop a process",
			What: "Bield sends SIGTERM, or SIGKILL with --force, to a process in the device's latest sample, as `bield devices usage` " +
				"lists them, once it has checked the PID is still that process. " + sshWhat,
			Flags: []Flag{
				{Name: "force", Kind: Bool, Usage: "send SIGKILL, for a process that ignores SIGTERM"},
				allowProtected,
			},
		},
	}
}

func serviceAction(action string) func(*Call) error {
	return func(c *Call) error {
		d, err := c.device(c.Args[0])
		if err != nil {
			return err
		}
		cl, err := c.Client()
		if err != nil {
			return err
		}
		res, err := cl.ServiceAction(c.Ctx, d.ID, action, api.ServiceAction{
			Unit: c.Args[1], User: c.Str("user"), AllowProtected: c.Bool("allow-protected"),
		})
		if err != nil {
			return err
		}
		out := struct {
			Device string `json:"device"`
			Unit   string `json:"unit"`
			User   string `json:"user,omitempty"`
			Action string `json:"action"`
		}{d.ID, res.Unit, res.User, action}
		return c.Print(out, func(v *View) {
			past := map[string]string{"stop": "Stopped", "restart": "Restarted"}[action]
			v.Printf("%s %s on %s\n", past, res.Unit, d.Name)
		})
	}
}

func runStopProcess(c *Call) error {
	d, err := c.device(c.Args[0])
	if err != nil {
		return err
	}
	pid, err := strconv.Atoi(c.Args[1])
	if err != nil || pid <= 0 {
		return usagef(c.cmd, "a PID is a number above 0, not %q", c.Args[1])
	}
	cl, err := c.Client()
	if err != nil {
		return err
	}
	res, err := cl.StopProcess(c.Ctx, d.ID, pid, api.ProcessStop{Force: c.Bool("force"), AllowProtected: c.Bool("allow-protected")})
	if err != nil {
		return err
	}
	out := struct {
		Device string `json:"device"`
		api.ProcessStopResult
	}{d.ID, res}
	return c.Print(out, func(v *View) {
		v.Printf("Sent SIG%s to %s (PID %d) on %s\n", res.Signal, res.Name, res.PID, d.Name)
	})
}
