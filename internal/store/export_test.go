package store

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"time"
)

// Hooks for the store_test package.

const (
	PruneInterval = pruneInterval
	CheckHistory  = checkHistory
)

// OpenWith is Open with its migrations read from files instead of the embedded ones.
func OpenWith(ctx context.Context, path string, opts Options, files fs.FS) (*Store, error) {
	return open(ctx, path, opts, files)
}

// Migrations returns the embedded migration files.
func Migrations() fs.FS { return migrationFiles() }

// DB returns the store's connection pool.
func (s *Store) DB() *sql.DB { return s.db }

// ApplyFrom applies the migrations in files after version from, as Open does
// once it has read the database's version.
func (s *Store) ApplyFrom(ctx context.Context, files fs.FS, from int) error {
	migrations, err := loadMigrations(files)
	if err != nil {
		return err
	}
	_, err = s.upgrade(ctx, migrations[from:], func(string) {})
	return err
}

// RetentionQueries returns the queries that delete expired history, by the
// table and its place in the list.
func RetentionQueries() map[string]string {
	queries := make(map[string]string, len(retention))
	for i, r := range retention {
		queries[fmt.Sprintf("%s %d", r.table, i)] = r.query
	}
	return queries
}

// Prune deletes what has expired at now, as the store does once an hour.
func (s *Store) Prune(ctx context.Context, now time.Time) { s.prune(ctx, now) }

// FoldQueries returns the queries that sum up history into buckets, by series
// and the length of the buckets.
func FoldQueries() map[string]string {
	out := map[string]string{}
	for _, sr := range allSeries {
		out[sr.name+" fine"], out[sr.name+" coarse"] = sr.fine, sr.coarse
	}
	return out
}
