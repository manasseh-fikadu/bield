package release_test

import (
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/manasseh-fikadu/bield/internal/release"
)

func writeState(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	// As install.sh does: a new file in place of the old one.
	if err := os.WriteFile(path+".new", []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".new", path); err != nil {
		t.Fatal(err)
	}
}

func newInstaller(t *testing.T, version string, schema int) (i *release.Installer, data, state string) {
	t.Helper()
	data, state = t.TempDir(), t.TempDir()
	i, err := release.NewInstaller(release.InstallerOptions{DataDir: data, StateDir: state, Version: version, Schema: schema})
	if err != nil {
		t.Fatal(err)
	}
	return i, data, state
}

func TestInstaller_Status(t *testing.T) {
	t.Parallel()
	const ok = "action=upgrade\nfrom=v0.9.0\nto=v0.10.0\nstep=start\nstarted=1000\nupdated=1060\nerror=\n"
	start := release.Status{From: "v0.9.0", To: "v0.10.0", Step: release.StepStart, Started: time.Unix(1000, 0), Updated: time.Unix(1060, 0)}
	reverted := start
	reverted.Step, reverted.Error = release.StepReverted, "open x: a=b"
	for _, tt := range []struct {
		name, body string
		want       *release.Status
	}{
		{name: "nothing"},
		{name: "under way", body: ok, want: &start},
		{
			name: "an error with an equals sign", want: &reverted,
			body: "action=upgrade\nfrom=v0.9.0\nto=v0.10.0\nstep=reverted\nstarted=1000\nupdated=1060\nerror=open x: a=b\n",
		},
		{name: "a step this version doesn't know", body: "from=a\nto=b\nstep=dance\nstarted=1\nupdated=1\n"},
		{name: "cut short", body: "action=upgrade\nfrom=v0.9.0\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			i, _, state := newInstaller(t, "v0.9.0", 1)
			if tt.body != "" {
				writeState(t, filepath.Join(state, "status"), tt.body)
			}
			got := i.Status()
			if (got == nil) != (tt.want == nil) || (got != nil && *got != *tt.want) {
				t.Errorf("Status() = %+v, want %+v", got, tt.want)
			}
		})
	}
	if !start.Running(time.Unix(1070, 0)) || start.Running(time.Unix(1060, 0).Add(release.InstallTimeout)) || reverted.Running(time.Unix(1070, 0)) {
		t.Error("Running() is wrong about an upgrade that's under way, one that was killed, or one that ended")
	}
	var none *release.Installer
	if none.Status() != nil || none.Previous() != nil {
		t.Error("a nil Installer has a status or a version to go back to")
	}
}

func TestInstaller_Previous(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, version, replacedBy, schema string
		noBinary, noBackup                bool
		want, loses                       bool
	}{
		{name: "same database", version: "v0.9.0", replacedBy: "v0.10.0", schema: "33", noBackup: true, want: true},
		{name: "changed database", version: "v0.9.0", replacedBy: "v0.10.0", schema: "32", want: true, loses: true},
		{name: "unknown database", version: "v0.9.0", replacedBy: "v0.10.0", want: true, loses: true},
		{name: "changed database and no backup", version: "v0.9.0", replacedBy: "v0.10.0", schema: "32", noBackup: true},
		{name: "no binary", version: "v0.9.0", replacedBy: "v0.10.0", schema: "33", noBinary: true},
		{name: "another version was installed since", version: "v0.9.0", replacedBy: "v0.9.5", schema: "33"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			i, data, state := newInstaller(t, "v0.10.0", 33)
			backup := filepath.Join(data, "backups", "b.tar.gz")
			if !tt.noBackup {
				writeState(t, backup, "backup")
			}
			if !tt.noBinary {
				writeState(t, filepath.Join(state, "previous", "bield"), "binary")
			}
			writeState(t, filepath.Join(state, "previous", "info"),
				"version="+tt.version+"\nreplaced_by="+tt.replacedBy+"\nschema="+tt.schema+"\nbackup="+backup+"\nat=1000\n")

			got := i.Previous()
			err := i.RequestRollback(time.Now())
			_, statErr := os.Stat(filepath.Join(data, release.RollbackFile))
			if !tt.want {
				if got != nil || !errors.Is(err, release.ErrNoPrevious) || statErr == nil {
					t.Fatalf("Previous() = %+v, RequestRollback() = %v, request %v, want none", got, err, statErr)
				}
				return
			}
			want := release.Previous{Version: "v0.9.0", Upgraded: time.Unix(1000, 0), LosesData: tt.loses}
			if got == nil || *got != want {
				t.Fatalf("Previous() = %+v, want %+v", got, want)
			}
			if err != nil || statErr != nil {
				t.Errorf("RequestRollback() = %v, request %v, want one", err, statErr)
			}
			if _, rollback := i.Requested(); !rollback {
				t.Error("Requested() doesn't say it's a rollback")
			}
		})
	}
}

func TestInstaller_busy(t *testing.T) {
	t.Parallel()
	i, data, state := newInstaller(t, "v0.9.0", 1)
	now := time.Unix(1070, 0)
	writeState(t, filepath.Join(state, "status"), "from=v0.9.0\nto=v0.10.0\nstep=backup\nstarted=1000\nupdated=1060\n")
	if err := i.Request(now); !errors.Is(err, release.ErrBusy) {
		t.Errorf("Request() during an upgrade = %v, want ErrBusy", err)
	}
	if _, err := os.Stat(filepath.Join(data, release.RequestFile)); err == nil {
		t.Error("Request() during an upgrade asked for another")
	}
	if err := i.Request(now.Add(release.InstallTimeout)); err != nil {
		t.Errorf("Request() after an upgrade was killed = %v, want none", err)
	}
}

func TestInstaller_Watch(t *testing.T) {
	i, _, state := newInstaller(t, "v0.9.0", 1)
	synctest.Test(t, func(t *testing.T) {
		var changes atomic.Int32
		go i.Watch(t.Context(), func() { changes.Add(1) })
		synctest.Wait()
		for n, step := range []string{"download", "backup", "install"} {
			writeState(t, filepath.Join(state, "status"), "step="+step)
			time.Sleep(5 * time.Second)
			synctest.Wait()
			if got := changes.Load(); got != int32(n+1) {
				t.Fatalf("after %s, %d changes, want %d", step, got, n+1)
			}
		}
	})
}
