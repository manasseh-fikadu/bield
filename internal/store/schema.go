package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
)

// Schema returns the schema version of the database at path, 0 if there's no
// database, and the version this Bield uses. Open migrates a database whose
// version is older. It works while Bield is running, and changes nothing.
func Schema(ctx context.Context, path string) (database, latest int, err error) {
	migrations, err := loadMigrations(migrationFiles())
	if err != nil {
		return 0, 0, err
	}
	latest = len(migrations)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return 0, latest, nil
	} else if err != nil {
		return 0, 0, err
	}
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		return 0, 0, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&database); err != nil {
		return 0, 0, fmt.Errorf("read the version of %s: %w", path, err)
	}
	return database, latest, nil
}
