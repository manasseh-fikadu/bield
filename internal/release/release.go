// Package release finds out whether a newer release of Bield is out, and asks
// the install script's upgrade service to install it.
package release

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"
)

// DefaultURL is where Bield's releases are published.
const DefaultURL = "https://github.com/manasseh-fikadu/bield/releases"

const (
	// checkEvery is how often a Checker looks for a newer release.
	checkEvery = 12 * time.Hour
	// firstCheck is how long after Bield starts it first looks, so a
	// service that keeps restarting doesn't ask GitHub each time.
	firstCheck = time.Minute
	// retryEvery is how soon it looks again after it couldn't.
	retryEvery = time.Hour
)

// A Release is one of Bield's releases.
type Release struct {
	// Version is its tag, such as v0.10.0.
	Version string
	// URL is its page, which says what changed.
	URL string
}

// Options configures NewChecker.
type Options struct {
	// Current is the version that's running, such as v0.9.0. A build that
	// isn't a release, such as "dev", never looks.
	Current string
	// URL is the page of releases, DefaultURL if it's "".
	URL string
	// Enabled says whether admins want Bield to look. Nil means always.
	Enabled func() bool
	// Client makes the requests, http.DefaultClient if it's nil.
	Client *http.Client
	Logger *slog.Logger
}

// A Checker looks for a newer release of Bield now and then.
type Checker struct {
	opts Options
	// demo makes Newer report latest whatever runs.
	demo bool

	mu     sync.Mutex
	latest *Release
}

// NewChecker returns a Checker. Run makes it look.
func NewChecker(opts Options) *Checker {
	if opts.URL == "" {
		opts.URL = DefaultURL
	}
	if opts.Client == nil {
		opts.Client = http.DefaultClient
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	return &Checker{opts: opts}
}

// Demo returns a Checker that never looks, and reports the release after
// current as out, so a demo can show what an admin sees then.
func Demo(current string) *Checker {
	next := "v1.0.0"
	if v := canonical(current); v != "" {
		var major, minor int
		if _, err := fmt.Sscanf(semver.MajorMinor(v), "v%d.%d", &major, &minor); err == nil {
			next = fmt.Sprintf("v%d.%d.0", major, minor+1)
		}
	}
	return &Checker{
		opts:   Options{Current: current, URL: DefaultURL},
		demo:   true,
		latest: &Release{Version: next, URL: DefaultURL},
	}
}

// Run looks for a newer release a minute after it starts and then twice a
// day, until ctx is done. It doesn't look while Enabled says not to, or if
// the running build isn't a release.
func (c *Checker) Run(ctx context.Context) {
	if c.demo || canonical(c.opts.Current) == "" {
		return
	}
	wait := firstCheck
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = checkEvery
		if !c.enabled() {
			continue
		}
		r, err := Latest(ctx, c.opts.Client, c.opts.URL)
		if err != nil {
			if ctx.Err() == nil {
				c.opts.Logger.Info("couldn't look for a newer release of Bield", "error", err)
				wait = retryEvery
			}
			continue
		}
		c.mu.Lock()
		c.latest = &r
		c.mu.Unlock()
	}
}

// Newer returns the latest release if it's newer than the one running, or
// nil if it isn't, Bield hasn't found out yet, or admins don't want it to
// look.
func (c *Checker) Newer() *Release {
	if c == nil || !c.enabled() {
		return nil
	}
	c.mu.Lock()
	r := c.latest
	c.mu.Unlock()
	if r == nil {
		return nil
	}
	if !c.demo {
		cur := canonical(c.opts.Current)
		if cur == "" || semver.Compare(r.Version, cur) <= 0 {
			return nil
		}
	}
	out := *r
	return &out
}

func (c *Checker) enabled() bool {
	return c.opts.Enabled == nil || c.opts.Enabled()
}

// Latest asks the page of releases at base which is the latest. GitHub
// answers base/latest with a redirect to the latest's page, which ends in
// its tag, as install.sh expects too.
func Latest(ctx context.Context, client *http.Client, base string) (Release, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, strings.TrimSuffix(base, "/")+"/latest", nil)
	if err != nil {
		return Release{}, err
	}
	noFollow := *client
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := noFollow.Do(req)
	if err != nil {
		return Release{}, err
	}
	_ = resp.Body.Close()
	if resp.StatusCode < 300 || resp.StatusCode >= 400 {
		return Release{}, fmt.Errorf("%s answered %s, not a redirect to the latest release", req.URL, resp.Status)
	}
	loc, err := resp.Location()
	if err != nil {
		return Release{}, fmt.Errorf("%s redirected nowhere: %w", req.URL, err)
	}
	tag := path.Base(loc.Path)
	if path.Base(path.Dir(loc.Path)) != "tag" || canonical(tag) != tag || semver.Prerelease(tag) != "" {
		return Release{}, fmt.Errorf("%s redirected to %s, which isn't a release's page", req.URL, loc.Redacted())
	}
	return Release{Version: tag, URL: loc.String()}, nil
}

// canonical returns v as a semantic version with its leading v, such as
// v0.9.0, or "" if it isn't one.
func canonical(v string) string {
	if !strings.HasPrefix(v, "v") {
		v = "v" + v
	}
	if !semver.IsValid(v) || semver.Canonical(v) != v {
		return ""
	}
	return v
}

// RequestFile is the name of the file in Bield's data directory that asks
// the install script's bield-upgrade service to install the latest release.
// install.sh's bield-upgrade.path unit starts the service when it appears,
// and the service deletes it first.
const RequestFile = "upgrade-requested"

// InstallTimeout is how long an upgrade may take before Bield says it
// failed. The service restarts Bield when it's done, so a Bield still
// running that long after asking knows it didn't work.
const InstallTimeout = 10 * time.Minute

// ErrNotInstalled means Bield wasn't installed with install.sh, so nothing
// would pick up a request.
var ErrNotInstalled = errors.New("bield wasn't installed with install.sh, so it can't upgrade itself")

// An Installer asks the install script's upgrade service to install the
// latest release.
type Installer struct {
	path string

	mu          sync.Mutex
	requestedAt time.Time
}

// NewInstaller returns an Installer for a Bield whose data directory is
// dataDir. A request left over from before Bield started is deleted, so it
// can't start an upgrade nobody is waiting for.
func NewInstaller(dataDir string) (*Installer, error) {
	p := filepath.Join(dataDir, RequestFile)
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return &Installer{path: p}, nil
}

// Request asks for the latest release to be installed, and returns when
// it did. The service runs as root, so the file says nothing: what it
// installs is up to install.sh, not to whoever can write to the data
// directory.
func (i *Installer) Request(now time.Time) error {
	if i == nil {
		return ErrNotInstalled
	}
	f, err := os.OpenFile(i.path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	i.mu.Lock()
	i.requestedAt = now
	i.mu.Unlock()
	return nil
}

// RequestedAt returns when Request was last called, or the zero time if it
// hasn't been since Bield started.
func (i *Installer) RequestedAt() time.Time {
	if i == nil {
		return time.Time{}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.requestedAt
}
