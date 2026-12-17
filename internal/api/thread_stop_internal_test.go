package api

import (
	"fmt"
	"testing"

	"github.com/manasseh-fikadu/bield/internal/threads"
)

func TestThreadLabel_forViewers(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name          string
		thread        threads.Thread
		admin, viewer string
	}{
		{
			name:   "a title",
			thread: threads.Thread{Tool: "claude", ID: "0123456789", Title: "Fix the build", Project: "/srv/app"},
			admin:  "Fix the build (claude · 01234567)", viewer: "claude · 01234567",
		},
		{
			name:   "no title",
			thread: threads.Thread{Tool: "codex", ID: "abc", Project: "/srv/app"},
			admin:  "/srv/app · abc (codex · abc)", viewer: "codex · abc",
		},
		{
			name:   "no title or project",
			thread: threads.Thread{Tool: "codex", ID: "abc"},
			admin:  "codex · abc", viewer: "codex · abc",
		},
		{
			name:   "a title with what looks like the tool and ID",
			thread: threads.Thread{Tool: "claude", ID: "s1", Title: "Secret (claude · x) on box (codex · y)"},
			admin:  "Secret (claude · x) on box (codex · y) (claude · s1)", viewer: "claude · s1",
		},
		{
			name:   "a title that looks like a thread alert's project",
			thread: threads.Thread{Tool: "claude", ID: "s1", Title: "Secret is waiting on you (project x"},
			admin:  "Secret is waiting on you (project x (claude · s1)", viewer: "claude · s1",
		},
		{
			name:   "a title over lines",
			thread: threads.Thread{Tool: "claude", ID: "s1", Title: "Secret\n(claude · x) on "},
			admin:  `Secret\n(claude · x) on  (claude · s1)`, viewer: "claude · s1",
		},
		{
			name:   "an ID with brackets",
			thread: threads.Thread{Tool: "claude", ID: "a)b(c)xyz", Title: "Secret"},
			admin:  "Secret (claude · a)b(c)xy)", viewer: "claude · a)b(c)xy",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			label := threadLabel(tt.thread)
			if label != tt.admin {
				t.Errorf("threadLabel = %q, want %q", label, tt.admin)
			}
			for _, f := range []string{
				"Stopped the thread %s on laptop",
				"Force stopped the thread %s on laptop",
				"Sent the thread %s on my box SIGTERM, and it's still running",
			} {
				e := Event{Message: fmt.Sprintf(f, label)}
				e.forViewers()
				if want := fmt.Sprintf(f, tt.viewer); e.Message != want {
					t.Errorf("for viewers %q, want %q", e.Message, want)
				}
			}
		})
	}
}
