package release

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// RequestFile is the name of the file in Bield's data directory that asks
// the install script's bield-upgrade service to install the latest release.
// install.sh's bield-upgrade.path unit starts the service when it appears,
// and the service deletes it first.
const RequestFile = "upgrade-requested"

// RollbackFile asks the bield-rollback service for the version from before
// the last upgrade, the same way.
const RollbackFile = "rollback-requested"

// StateDir is where install.sh, which runs as root, says how an upgrade is
// going and keeps what it needs to undo it. Bield can only read it.
const StateDir = "/var/lib/bield-upgrade"

// InstallTimeout is how long an upgrade may go without a sign of life before
// Bield says it failed. The service restarts Bield when it's done, so a Bield
// still running that long after asking knows it didn't work.
const InstallTimeout = 10 * time.Minute

// watchEvery is how often Watch looks at what install.sh wrote.
const watchEvery = time.Second

// maxStateFile is more than any file that install.sh writes in StateDir and
// Bield reads.
const maxStateFile = 8 << 10

// ErrNotInstalled means Bield wasn't installed with install.sh, so nothing
// would pick up a request.
var ErrNotInstalled = errors.New("bield wasn't installed with install.sh, so it can't upgrade itself")

// ErrNoPrevious means there's no version to go back to.
var ErrNoPrevious = errors.New("bield has no earlier version to go back to")

// ErrBusy means install.sh is already changing the version.
var ErrBusy = errors.New("bield is already changing its version")

// A Step is what install.sh does now, or how it ended.
type Step string

// The steps, in order. An upgrade goes through all of the first four, and
// going back doesn't download or back anything up.
const (
	StepDownload Step = "download"
	StepBackup   Step = "backup"
	StepInstall  Step = "install"
	// StepStart is Bield starting, which updates the database.
	StepStart Step = "start"
	StepDone  Step = "done"
	// StepFailed means it stopped, and the version before still runs.
	StepFailed Step = "failed"
	// StepReverted means the new version didn't start, and install.sh put
	// the one before back.
	StepReverted Step = "reverted"
)

// ended reports whether nothing comes after s.
func (s Step) ended() bool { return s == StepDone || s == StepFailed || s == StepReverted }

// Status is how the last run of install.sh that changed Bield's version went,
// or how far it is.
type Status struct {
	// Rollback says it goes back to the version before.
	Rollback bool
	From, To string
	Step     Step
	// Error is why it failed or put the version before back.
	Error string
	// Started is when it began, and Updated when it got to Step.
	Started, Updated time.Time
}

// Running reports whether install.sh is still at it. One that was killed
// never says so, and counts as over after a while.
func (s Status) Running(now time.Time) bool {
	return !s.Step.ended() && now.Sub(s.Updated) < InstallTimeout
}

// Previous is the version from before the last upgrade, which Bield can go
// back to.
type Previous struct {
	Version string
	// Upgraded is when it was replaced.
	Upgraded time.Time
	// LosesData says going back means going back to the database from before
	// the upgrade, since the upgrade changed it in a way that Version can't
	// read. Otherwise nothing is lost.
	LosesData bool
}

// InstallerOptions configures NewInstaller.
type InstallerOptions struct {
	// DataDir is Bield's data directory, where requests go.
	DataDir string
	// StateDir is where install.sh says how it's going. "" is StateDir.
	StateDir string
	// Version is the version that runs.
	Version string
	// Schema is the version of the database that runs.
	Schema int
}

// An Installer asks the install script's services to change Bield's version,
// and reads how that goes.
type Installer struct {
	opts InstallerOptions

	mu          sync.Mutex
	requestedAt time.Time
	rollback    bool
}

// NewInstaller returns an Installer. A request left over from before Bield
// started is deleted, so it can't start an upgrade nobody is waiting for.
func NewInstaller(opts InstallerOptions) (*Installer, error) {
	if opts.StateDir == "" {
		opts.StateDir = StateDir
	}
	for _, name := range []string{RequestFile, RollbackFile} {
		if err := os.Remove(filepath.Join(opts.DataDir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return &Installer{opts: opts}, nil
}

// Request asks for the latest release to be installed, and returns when
// it did. The service runs as root, so the file says nothing: what it
// installs is up to install.sh, not to whoever can write to the data
// directory.
func (i *Installer) Request(now time.Time) error { return i.request(now, RequestFile) }

// RequestRollback asks for the version from before the last upgrade. The
// file says nothing either, so all it can lead to is the binary and the
// backup that install.sh kept.
func (i *Installer) RequestRollback(now time.Time) error {
	if i == nil {
		return ErrNotInstalled
	}
	if i.Previous() == nil {
		return ErrNoPrevious
	}
	return i.request(now, RollbackFile)
}

func (i *Installer) request(now time.Time, name string) error {
	if i == nil {
		return ErrNotInstalled
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if st := i.status(); st != nil && st.Running(now) {
		return ErrBusy
	}
	f, err := os.OpenFile(filepath.Join(i.opts.DataDir, name), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600) //nolint:gosec // G304: name is one of the two constants above.
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	i.requestedAt, i.rollback = now, name == RollbackFile
	return nil
}

// Requested returns when Request or RequestRollback was last called, and
// whether it was the latter. The time is zero if neither was since Bield
// started.
func (i *Installer) Requested() (at time.Time, rollback bool) {
	if i == nil {
		return time.Time{}, false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.requestedAt, i.rollback
}

// Status returns how the last change of version went, or nil if install.sh
// hasn't made one that it kept track of.
func (i *Installer) Status() *Status {
	if i == nil {
		return nil
	}
	return i.status()
}

func (i *Installer) status() *Status {
	v := readState(filepath.Join(i.opts.StateDir, "status"))
	st := &Status{
		Rollback: v["action"] == "rollback", From: v["from"], To: v["to"], Step: Step(v["step"]),
		Error: v["error"], Started: unixTime(v["started"]), Updated: unixTime(v["updated"]),
	}
	if st.From == "" || st.To == "" || st.Started.IsZero() || st.Updated.IsZero() {
		return nil
	}
	switch st.Step {
	case StepDownload, StepBackup, StepInstall, StepStart, StepDone, StepFailed, StepReverted:
		return st
	default:
		return nil
	}
}

// Previous returns the version Bield can go back to, or nil if there's none:
// install.sh kept none, something else replaced this version's binary since,
// or the backup that going back needs is gone.
func (i *Installer) Previous() *Previous {
	if i == nil {
		return nil
	}
	dir := filepath.Join(i.opts.StateDir, "previous")
	v := readState(filepath.Join(dir, "info"))
	if v["version"] == "" || v["version"] == i.opts.Version || v["replaced_by"] != i.opts.Version {
		return nil
	}
	if _, err := os.Stat(filepath.Join(dir, "bield")); err != nil {
		return nil
	}
	schema, err := strconv.Atoi(v["schema"])
	p := &Previous{Version: v["version"], Upgraded: unixTime(v["at"]), LosesData: err != nil || schema != i.opts.Schema}
	if p.LosesData {
		if v["backup"] == "" {
			return nil
		}
		if _, err := os.Stat(v["backup"]); err != nil {
			return nil
		}
	}
	return p
}

// Watch calls changed each time install.sh gets to another step, until ctx
// ends.
func (i *Installer) Watch(ctx context.Context, changed func()) {
	t := time.NewTicker(watchEvery)
	defer t.Stop()
	last := i.stamp()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if now := i.stamp(); now != last {
			last = now
			changed()
		}
	}
}

// stamp changes when install.sh writes its status, which it does by putting a
// new file in place, or keeps another version to go back to.
func (i *Installer) stamp() string {
	var b strings.Builder
	for _, name := range []string{"status", filepath.Join("previous", "info")} {
		if info, err := os.Stat(filepath.Join(i.opts.StateDir, name)); err == nil {
			b.WriteString(info.ModTime().String() + strconv.FormatInt(info.Size(), 10))
		}
		b.WriteByte('|')
	}
	return b.String()
}

// readState reads a file of name=value lines. It returns an empty map if
// there's none.
func readState(path string) map[string]string {
	out := map[string]string{}
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return out
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(io.LimitReader(f, maxStateFile))
	for sc.Scan() {
		if name, value, ok := strings.Cut(sc.Text(), "="); ok {
			out[name] = strings.ToValidUTF8(value, "\uFFFD")
		}
	}
	return out
}

func unixTime(s string) time.Time {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}
	}
	return time.Unix(n, 0)
}
