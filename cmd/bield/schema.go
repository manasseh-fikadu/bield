package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"

	"github.com/manasseh-fikadu/bield/internal/store"
)

const schemaUsage = `Usage: bield schema [--data-dir directory]

Prints two numbers: the version of the database, 0 if there's none, and the
version this Bield uses. If the first is lower, Bield updates the database the
next time it starts. It changes nothing, and works while Bield is running. The
install script uses it to tell whether going back to an older Bield needs the
older database too.
`

// schema runs "bield schema".
func schema(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("bield schema", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, schemaUsage) }
	dataDir := envDataDir()
	fs.StringVar(&dataDir, "data-dir", dataDir, "`directory` that holds Bield's data (env BIELD_DATA_DIR)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		fs.Usage()
		return errUsage
	}
	if dataDir == "" {
		return errors.New("no data directory: set --data-dir or BIELD_DATA_DIR")
	}
	database, latest, err := store.Schema(ctx, filepath.Join(dataDir, dbName))
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, database, latest)
	return nil
}
