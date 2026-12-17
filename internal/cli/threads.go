package cli

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/client"
)

// threadIDLen is how many characters of a thread's ID bield threads shows, and
// the fewest that bield threads stop takes.
const threadIDLen = 8

func threadCommands() []*Command {
	device := Flag{Name: "device", Arg: "device", Usage: "only the threads on this device"}
	return []*Command{
		{
			Name: "threads", Run: runThreads,
			Summary: "list the live threads of the coding tools on every machine",
			What: "A thread is a session of Claude Code, Codex, OpenCode or Pi whose process runs, on a machine whose AI tools Bield watches. " +
				"Admins see each one's title; viewers see its tool and the start of its ID.",
			Flags: []Flag{
				{Name: "state", Arg: "working|waiting|idle", Usage: "only the threads in this state"},
				{Name: "tool", Arg: "tool", Usage: "only the threads of this tool, such as claude or codex"},
				device,
			},
		},
		{
			Name: "threads stop", Args: "<thread>", Min: 1, Max: 1, Admin: true, Destructive: true, Run: runStopThread,
			Summary: "stop a thread of a coding tool",
			What: "<thread> is its ID, or the first 8 or more characters of it, as bield threads lists them. " +
				"Bield sends its process SIGTERM over SSH, once it has checked the PID is still that thread's, " +
				"so SSH access to the device must be set up. A thread still running 5 seconds later gets SIGKILL from the next stop " +
				"in the 10 minutes after; a stop after that sends SIGTERM again.",
			Flags: []Flag{{Name: "device", Arg: "device", Usage: "the device the thread runs on, if its ID is on more than one"}},
		},
	}
}

// threadsOf lists the threads, on the device that --device names, if it does.
func (c *Call) threadsOf(q client.ThreadsQuery) (api.ThreadList, error) {
	if c.Given("device") {
		d, err := c.device(c.Str("device"))
		if err != nil {
			return api.ThreadList{}, err
		}
		q.Device = d.ID
	}
	cl, err := c.Client()
	if err != nil {
		return api.ThreadList{}, err
	}
	return cl.Threads(c.Ctx, q)
}

func threadDevices(l api.ThreadList) map[string]string {
	m := make(map[string]string, len(l.Devices))
	for _, d := range l.Devices {
		m[d.ID] = d.Name
	}
	return m
}

func runThreads(c *Call) error {
	l, err := c.threadsOf(client.ThreadsQuery{State: c.Str("state"), Tool: c.Str("tool")})
	if err != nil {
		return err
	}
	cl, err := c.Client()
	if err != nil {
		return err
	}
	me, err := cl.Me(c.Ctx)
	if err != nil {
		return err
	}
	admin := me.Role == api.RoleAdmin
	names := threadDevices(l)
	return c.Print(l, func(v *View) {
		head := []string{"DEVICE", "ID", "TOOL", "STATE", "ACTIVE"}
		if admin {
			head = append(head, "TITLE")
		}
		t := v.Table(head...)
		for _, th := range l.Threads {
			state := th.State
			if th.Stale {
				state += " " + v.Paint(dim, "stale")
			}
			if th.Force {
				// A stop left it running, so the next one is a Force stop.
				state += " " + v.Paint(dim, "SIGKILL next")
			}
			row := []string{names[th.DeviceID], th.ID[:min(len(th.ID), threadIDLen)], th.Tool, state, v.ago(th.LastActivityAt)}
			if admin {
				row = append(row, oneLine(th.Title, 70))
			}
			t.Row(row...)
		}
		t.Write()
		if t.Len() == 0 {
			v.Line("No threads.")
		}
	})
}

// thread finds the thread whose ID is query, or starts with it, if query
// has at least threadIDLen characters and starts only one.
func (c *Call) thread(query string) (api.Thread, string, error) {
	l, err := c.threadsOf(client.ThreadsQuery{})
	if err != nil {
		return api.Thread{}, "", err
	}
	names := threadDevices(l)
	var exact, prefix []api.Thread
	for _, t := range l.Threads {
		switch {
		case t.ID == query:
			exact = append(exact, t)
		case len(query) >= threadIDLen && strings.HasPrefix(t.ID, query):
			prefix = append(prefix, t)
		}
	}
	found := exact
	if len(found) == 0 {
		found = prefix
	}
	switch {
	case len(found) == 1:
		return found[0], names[found[0].DeviceID], nil
	case len(found) > 1:
		// A viewer can stop none of them, so the server's refusal comes first.
		cl, err := c.Client()
		if err != nil {
			return api.Thread{}, "", err
		}
		me, err := cl.Me(c.Ctx)
		if err != nil {
			return api.Thread{}, "", err
		}
		if me.Role != api.RoleAdmin {
			return api.Thread{}, "", &client.Error{Status: http.StatusForbidden, Message: "only admins can stop a thread"}
		}
		var list []string
		for _, t := range found {
			list = append(list, fmt.Sprintf("%s (%s on %s: %s)", t.ID, t.Tool, names[t.DeviceID], t.Title))
		}
		return api.Thread{}, "", usagef(nil, "%q matches several threads, so Bield stopped none: %s; give more of the ID, or --device",
			query, strings.Join(list, ", "))
	case len(query) < threadIDLen:
		return api.Thread{}, "", usagef(c.cmd, "give the thread's full ID or at least its first %d characters, not %q", threadIDLen, query)
	}
	return api.Thread{}, "", notFound("no thread has the ID %q; bield threads lists them", query)
}

func runStopThread(c *Call) error {
	t, device, err := c.thread(c.Args[0])
	if err != nil {
		return err
	}
	cl, err := c.Client()
	if err != nil {
		return err
	}
	res, err := cl.StopThread(c.Ctx, t.DeviceID, t.ID)
	if err != nil {
		return err
	}
	out := struct {
		Device string `json:"device"`
		ID     string `json:"id"`
		Tool   string `json:"tool"`
		Title  string `json:"title"`
		api.ThreadStopResult
	}{t.DeviceID, t.ID, t.Tool, t.Title, res}
	return c.Print(out, func(v *View) {
		kill := res.Signal == "KILL"
		switch {
		case res.Running && kill:
			v.Printf("%s on %s is still running, even after SIGKILL\n", t.Title, device)
		case res.Running:
			v.Printf("%s on %s is still running after SIGTERM; stop it again to force it with SIGKILL\n", t.Title, device)
		case kill:
			v.Printf("Force stopped %s on %s with SIGKILL\n", t.Title, device)
		default:
			v.Printf("Stopped %s on %s\n", t.Title, device)
		}
	})
}
