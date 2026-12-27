package cli

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/client"
)

// rolloutPoll is how often bield agents update asks how far Bield is.
const rolloutPoll = time.Second

// rolloutPatience is how long it keeps asking while Bield restarts.
const rolloutPatience = 2 * time.Minute

func agentCommands() []*Command {
	const byHand = "changing the agents of many machines is for a person, who can tell which of them can wait"
	all := Flag{Name: "all", Kind: Bool, Usage: "every machine it can"}
	return []*Command{
		{
			Name: "agents", Run: runAgents,
			Summary: "list the machines' agents, their versions and what they can go back to",
		},
		{
			Name: "agents update", Args: "[device...]", Max: -1, Admin: true, Destructive: true, NoTool: byHand,
			Run: runRollout(api.AgentRolloutUpdate), Wait: 30 * time.Minute, Flags: []Flag{all},
			Summary: "update the agents of the machines you name, or of --all",
			What: "Bield runs the install over SSH: on one machine first, and if that works, on the others a few at a time. " +
				"It goes on if you stop waiting, and updates a machine that's offline when it's back. It needs --yes.",
		},
		{
			Name: "agents rollback", Args: "[device...]", Max: -1, Admin: true, Destructive: true, NoTool: byHand,
			Run: runRollout(api.AgentRolloutRollback), Wait: 30 * time.Minute, Flags: []Flag{all},
			Summary: "put back the agents' version from before their last update",
			What: "It works like agents update. A machine keeps the version before since agent 1.9.1, and what the agent reported stays in Bield. " +
				"It needs --yes.",
		},
	}
}

// An agentRow is a machine's agent, as bield agents --json prints it.
type agentRow struct {
	Device     string `json:"device"`
	DeviceName string `json:"deviceName"`
	Online     bool   `json:"online"`
	api.Agent
}

func runAgents(c *Call) error {
	snap, err := c.Snapshot()
	if err != nil {
		return err
	}
	rows := []agentRow{}
	for _, d := range snap.Devices {
		if d.Agent != nil {
			rows = append(rows, agentRow{Device: d.ID, DeviceName: d.Name, Online: d.Online, Agent: *d.Agent})
		}
	}
	return c.Print(rows, func(v *View) {
		if len(rows) == 0 {
			v.Line("No machine has an agent. bield enroll makes the command that installs one.")
			return
		}
		t := v.Table("DEVICE", "VERSION", "BEFORE", "STATUS")
		for _, r := range rows {
			status := v.Paint(good, "reporting")
			switch {
			case !r.Online:
				status = v.Paint(dim, "offline")
			case r.LastSeen == nil:
				status = "waiting for a heartbeat"
			case r.Stale:
				status = v.Paint(warn, "stopped reporting")
			case r.Outdated:
				status = v.Paint(warn, "update available")
			}
			t.Row(r.DeviceName, cmp.Or(r.Version, "-"), cmp.Or(r.Previous, "-"), status)
		}
		t.Write()
	})
}

func runRollout(action api.AgentRolloutAction) func(*Call) error {
	return func(c *Call) error {
		if (len(c.Args) == 0) != c.Bool("all") {
			return usagef(nil, "name the machines, or use --all for every machine")
		}
		set := api.SetAgentRollout{Action: action}
		for _, name := range c.Args {
			d, err := c.device(name)
			if err != nil {
				return err
			}
			set.Devices = append(set.Devices, d.ID)
		}
		cl, err := c.Client()
		if err != nil {
			return err
		}
		r, err := cl.StartAgentRollout(c.Ctx, set)
		if err != nil {
			return err
		}
		started, answered := r.StartedAt, time.Now()
		said := map[string]api.AgentRolloutState{}
		for {
			for _, m := range r.Machines {
				if said[m.ID] != m.State {
					said[m.ID] = m.State
					c.Notef("%s", rolloutLine(m))
				}
			}
			if !r.Running {
				break
			}
			select {
			case <-c.Ctx.Done():
				return c.Ctx.Err()
			case <-time.After(rolloutPoll):
			}
			next, err := cl.AgentRollout(c.Ctx)
			if restarting(err) && time.Since(answered) < rolloutPatience {
				continue
			}
			if err != nil {
				return err
			}
			answered = time.Now()
			if next == nil || !next.StartedAt.Equal(started) {
				return errors.New("someone dismissed it, or started another; bield agents shows the versions")
			}
			r = next
		}
		if err := c.Print(r, func(v *View) {
			v.Line(rolloutSummary(r))
		}); err != nil {
			return err
		}
		if slices.ContainsFunc(r.Machines, func(m api.AgentRolloutMachine) bool { return m.State == api.AgentRolloutFailed }) {
			return errors.New("not every machine worked")
		}
		return nil
	}
}

// restarting says whether err is what a Bield that restarts gives.
func restarting(err error) bool {
	if e, ok := errors.AsType[*client.Error](err); ok {
		return e.Status >= 500
	}
	_, unreachable := errors.AsType[*client.UnreachableError](err)
	return unreachable
}

func rolloutLine(m api.AgentRolloutMachine) string {
	switch m.State {
	case api.AgentRolloutRunning:
		return m.Name + ": " + m.From + " to " + m.To + " ..."
	case api.AgentRolloutDone:
		return m.Name + ": done"
	case api.AgentRolloutOffline:
		return m.Name + ": offline, so it's done when it's back"
	case api.AgentRolloutFailed:
		return m.Name + ": failed: " + m.Error
	case api.AgentRolloutSkipped:
		return strings.TrimSuffix(m.Name+": left as it is. "+m.Error, " ")
	default:
		return m.Name + ": waiting"
	}
}

func rolloutSummary(r *api.AgentRollout) string {
	n := map[api.AgentRolloutState]int{}
	for _, m := range r.Machines {
		n[m.State]++
	}
	verb := "Updated"
	if r.Action == api.AgentRolloutRollback {
		verb = "Took back"
	}
	out := verb + " " + plural(n[api.AgentRolloutDone], "agent", "agents")
	if f := n[api.AgentRolloutFailed]; f > 0 {
		out += ", " + plural(f, "machine", "machines") + " failed"
	}
	if s := n[api.AgentRolloutSkipped]; s > 0 {
		out += ", " + plural(s, "machine", "machines") + " left as before"
	}
	if o := n[api.AgentRolloutOffline]; o > 0 {
		out += ", and " + plural(o, "machine", "machines") + " will follow when back online"
	}
	return out
}
