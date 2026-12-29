package api

import (
	"context"
	"errors"
	"maps"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestTellApart(t *testing.T) {
	t.Parallel()
	names := map[string]string{"aaaaaaaaaaaa": "web", "bbbbbbbbbbbb": "web", "cccccccccccc": "db"}
	tellApart(names)
	want := map[string]string{"aaaaaaaaaaaa": "web (aaaaaaaaaaaa)", "bbbbbbbbbbbb": "web (bbbbbbbbbbbb)", "cccccccccccc": "db"}
	if !maps.Equal(names, want) {
		t.Errorf("tellApart = %v, want %v", names, want)
	}
}

// A machine that's slow to answer doesn't hold up a page, and the next answer
// has what it said. One that fails isn't asked every time.
func TestUnitNotes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var (
			n     unitNotes
			calls atomic.Int32
			fail  atomic.Bool
		)
		units := map[string]unitID{"user-service:web": {device: "laptop", user: "bob", name: "web"}}
		get := func() string {
			ctx, cancel := context.WithTimeout(t.Context(), nameWait)
			defer cancel()
			return n.get(ctx, units, func(ctx context.Context, user string, names []string) (map[string]string, error) {
				calls.Add(1)
				if user != "bob" || len(names) != 1 || names[0] != "web" {
					t.Errorf("looked up %q of %q, want web of bob", names, user)
				}
				select {
				case <-time.After(5 * time.Second):
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				if fail.Load() {
					return nil, errors.New("the machine is gone")
				}
				return map[string]string{"web": "The website"}, nil
			})["user-service:web"]
		}
		check := func(when, want string, wantCalls int32) {
			t.Helper()
			start := time.Now()
			got := get()
			synctest.Wait()
			if c := calls.Load(); got != want || c != wantCalls {
				t.Errorf("%s: %q after %d lookups, want %q after %d", when, got, c, want, wantCalls)
			}
			if d := time.Since(start); d > nameWait {
				t.Errorf("%s: took %v, want %v at most", when, d, nameWait)
			}
		}

		check("at first", "", 1)
		check("while it looks", "", 1)
		time.Sleep(5 * time.Second)
		check("once it's done", "The website", 1)
		time.Sleep(describedFor)
		fail.Store(true)
		check("once it's old", "", 2)
		time.Sleep(5 * time.Second)
		check("right after it failed", "", 2)
		time.Sleep(describeRetry)
		fail.Store(false)
		check("a while after it failed", "", 3)
		time.Sleep(5 * time.Second)
		check("once it works again", "The website", 3)
	})
}
