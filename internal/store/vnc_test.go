package store_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/store"
)

func TestStore_VNCPasswords(t *testing.T) {
	t.Parallel()
	s := openStore(t, filepath.Join(t.TempDir(), "bield.db"), nil)
	ctx := t.Context()
	get := func(id string) (store.VNCPassword, bool) {
		t.Helper()
		v, ok, err := s.VNCPassword(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return v, ok
	}
	del := func(id string) bool {
		t.Helper()
		ok, err := s.DeleteVNCPassword(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}

	if _, ok := get("pc"); ok {
		t.Fatal("a VNC password before anyone saved one")
	}
	at := time.UnixMilli(1796230000000)
	first := store.VNCPassword{DeviceID: "pc", Password: "first", SetAt: at, SetBy: "alice@example.com"}
	if err := s.SetVNCPassword(ctx, first); err != nil {
		t.Fatal(err)
	}
	if got, ok := get("pc"); !ok || got != first {
		t.Fatalf("after alice saved one, %+v, %v; want %+v", got, ok, first)
	}
	second := store.VNCPassword{DeviceID: "pc", Password: "second", SetAt: at.Add(time.Hour), SetBy: "bob@example.com"}
	if err := s.SetVNCPassword(ctx, second); err != nil {
		t.Fatal(err)
	}
	if got, _ := get("pc"); got != second {
		t.Errorf("after bob replaced it, %+v; want %+v", got, second)
	}
	if _, ok := get("laptop"); ok {
		t.Error("another machine has one too")
	}
	if !del("pc") {
		t.Error("forgetting it said none was saved")
	}
	if _, ok := get("pc"); ok {
		t.Error("it's still saved")
	}
	if del("pc") {
		t.Error("forgetting it again said one was saved")
	}
}
