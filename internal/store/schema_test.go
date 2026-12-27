package store_test

import (
	"io/fs"
	"path/filepath"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/manasseh-fikadu/bield/internal/store"
)

func TestSchema(t *testing.T) {
	t.Parallel()
	all, err := fs.Glob(store.Migrations(), "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "bield.db")
	check := func(when string, want int) {
		t.Helper()
		database, latest, err := store.Schema(t.Context(), path)
		if err != nil || database != want || latest != len(all) {
			t.Errorf("%s, Schema() = %d, %d, %v, want %d, %d", when, database, latest, err, want, len(all))
		}
	}
	check("without a database", 0)
	if _, _, err := store.Schema(t.Context(), path); err != nil {
		t.Fatal(err)
	}

	some := fstest.MapFS{}
	for _, name := range all[:len(all)-1] {
		b, err := fs.ReadFile(store.Migrations(), name)
		if err != nil {
			t.Fatal(err)
		}
		some[name] = &fstest.MapFile{Data: b}
	}
	older, err := store.OpenWith(t.Context(), path, store.Options{NoPrune: true}, some)
	if err != nil {
		t.Fatal(err)
	}
	check("while an older Bield runs", len(all)-1)
	if err := older.Close(); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(t.Context(), path, store.Options{NoPrune: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	check("after Open", len(all))
}

// Open says what it does before it does it, by the marks in the migrations.
func TestOpen_progress(t *testing.T) {
	t.Parallel()
	first := fstest.MapFS{"0001_a.sql": {Data: []byte("CREATE TABLE a (x);")}}
	both := fstest.MapFS{
		"0001_a.sql": first["0001_a.sql"],
		"0002_b.sql": {Data: []byte("CREATE TABLE b (x);\n")},
		"0003_c.sql": {Data: []byte("-- About this one.\n\n-- step: Converting a\nINSERT INTO a VALUES (1); -- step: not a mark\n" +
			"-- step: Converting b\nINSERT INTO b\nSELECT x FROM a;\n")},
	}
	path := filepath.Join(t.TempDir(), "bield.db")
	open := func(files fs.FS) (*store.Store, []store.Progress) {
		t.Helper()
		var got []store.Progress
		st, err := store.OpenWith(t.Context(), path, store.Options{
			NoPrune: true, Progress: func(p store.Progress) { got = append(got, p) },
		}, files)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		return st, got
	}

	if _, got := open(first); !slices.Equal(got, []store.Progress{{Label: "Updating the database", Total: 1}}) {
		t.Errorf("a new database's progress = %+v, want one part and no copy", got)
	}
	st, got := open(both)
	want := []store.Progress{
		{Label: "Saving a copy of the database", Done: 0, Total: 4},
		{Label: "Updating the database", Done: 1, Total: 4},
		{Label: "Converting a", Done: 2, Total: 4},
		{Label: "Converting b", Done: 3, Total: 4},
	}
	if !slices.Equal(got, want) {
		t.Errorf("progress = %+v, want %+v", got, want)
	}
	var n int
	if err := st.DB().QueryRowContext(t.Context(), "SELECT count(*) FROM b").Scan(&n); err != nil || n != 1 {
		t.Errorf("b has %d rows, %v, want the one from a", n, err)
	}
	if _, got := open(both); len(got) != 0 {
		t.Errorf("progress of a database that's up to date = %+v, want none", got)
	}
}
