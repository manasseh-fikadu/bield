package api

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"time"

	"github.com/manasseh-fikadu/bield/internal/alerts"
	"github.com/manasseh-fikadu/bield/internal/threads"
)

const (
	// threadQuestionAfter is how long a thread waits on a question before
	// an alert.
	threadQuestionAfter = 2 * time.Minute
	// threadQuietAfter is how long a working thread can go with no activity
	// before an alert says it may be waiting. No tool writes down a
	// permission prompt, and Pi none of its questions, so they look like
	// this, as does a long command with no output.
	threadQuietAfter = 10 * time.Minute
)

// toolNames are the names of the coding tools that threads come from.
var toolNames = map[string]string{"claude": "Claude Code", "codex": "Codex", "opencode": "OpenCode", "pi": "Pi"}

// threadConditions returns the alerts of the threads that wait on the user,
// of the devices in keys, by the key their history is kept under. A thread
// whose turn finished is idle, which never alerts, and so is a device whose
// agent went stale. The text names the tool, the machine and the project,
// never the title, so titles stay in Bield. Only admins get the project (see
// hideThreadProject).
func threadConditions(st *threads.Store, keys map[string]Device, now time.Time) []alerts.Condition {
	var out []alerts.Condition
	for key, d := range keys {
		v, ok := st.Device(key, now)
		if !ok || v.Stale {
			continue
		}
		for _, t := range v.Threads {
			if t.LastActivityAt.IsZero() {
				continue
			}
			tool := cmp.Or(toolNames[t.Tool], t.Tool)
			project := ""
			if t.Project != "" {
				project = " (project " + t.Project + ")"
			}
			c := alerts.Condition{
				Key: "thread:" + d.ID + ":" + t.Tool + ":" + t.ID, Source: string(AlertSourceThread), DeviceID: d.ID,
				Severity: alerts.Warning,
			}
			switch quiet := now.Sub(t.LastActivityAt); {
			case t.State == threads.Waiting && quiet >= threadQuestionAfter:
				c.Title = tool + " on " + d.Name + " is waiting on you" + project
				c.Detail = "It asked a question " + ago(quiet) + "."
			case t.State == threads.Working && quiet >= threadQuietAfter:
				c.Title = fmt.Sprintf("%s on %s may be waiting on you: no activity for %d min%s", tool, d.Name, int(quiet/time.Minute), project)
				c.Detail = "A permission prompt looks like this, and so does a long command with no output."
			default:
				continue
			}
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b alerts.Condition) int { return cmp.Compare(a.Key, b.Key) })
	return out
}

// threadProject matches the project in a thread alert's title, and in the
// activity log's lines that quote it, from where it starts to the end. A
// folder can hold any text, ")" included, so nothing after its start can be
// told apart from it, and it all goes.
var threadProject = regexp.MustCompile(`(?s)( is waiting on you| may be waiting on you: no activity for \d+ min) \(project .*`)

// hideThreadProject returns text without the project of a thread alert, for
// viewers: project names are for admins only, like a thread's Project.
// Titles are saved with it, and the activity log keeps them, so it's taken
// out as they're read, which hides it in alerts and lines saved before too.
func hideThreadProject(text string) string { return threadProject.ReplaceAllString(text, "$1") }

func (a *Alert) forViewers() { a.Title = hideThreadProject(a.Title) }

// The title goes first, as it could hold what looks like a project.
func (e *Event) forViewers() { e.Message = hideThreadProject(hideThreadTitle(e.Message)) }
