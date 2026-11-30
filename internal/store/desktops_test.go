package store_test

import (
	"path/filepath"
	"testing"

	"github.com/manasseh-fikadu/bield/internal/store"
)

func TestStore_Desktops(t *testing.T) {
	t.Parallel()
	s := openStore(t, filepath.Join(t.TempDir(), "bield.db"), nil)
	ctx := t.Context()
	get := func(id string) (store.Desktop, bool) {
		t.Helper()
		d, on, err := s.Desktop(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return d, on
	}
	set := func(id string, on bool, by string) bool {
		t.Helper()
		changed, err := s.SetDesktop(ctx, id, on, by)
		if err != nil {
			t.Fatal(err)
		}
		return changed
	}

	if _, on := get("laptop"); on {
		t.Fatal("a desktop is on before anyone turned it on")
	}
	if !set("laptop", true, "alice@example.com") {
		t.Error("turning it on changed nothing")
	}
	first, on := get("laptop")
	if !on || first.EnabledBy != "alice@example.com" || first.EnabledAt.IsZero() {
		t.Fatalf("after alice turned it on, %+v, %v", first, on)
	}
	// Turning it on again keeps who did it first.
	if set("laptop", true, "bob@example.com") {
		t.Error("turning it on again changed something")
	}
	if again, _ := get("laptop"); again != first {
		t.Errorf("after bob turned it on again, %+v, want %+v", again, first)
	}
	if _, on := get(store.HubID); on {
		t.Error("the hub's desktop is on too")
	}
	if !set("laptop", false, "") {
		t.Error("turning it off changed nothing")
	}
	if _, on := get("laptop"); on {
		t.Error("it's still on")
	}
	if set("laptop", false, "") {
		t.Error("turning it off again changed something")
	}
}
