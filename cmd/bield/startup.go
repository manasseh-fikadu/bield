package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/config"
	"github.com/manasseh-fikadu/bield/internal/settings"
	"github.com/manasseh-fikadu/bield/internal/store"
)

// An opening is the database while it opens. An upgrade can make Bield go
// through all of its history first, which takes minutes if there's a lot, so
// that runs next to the rest of the start, and people can see how far it is.
type opening struct {
	// slow says the database has to be updated first.
	slow bool
	// schema is the version of the database this Bield uses.
	schema int
	// done is closed when st and err are set.
	done chan struct{}
	st   *store.Store
	err  error

	mu       sync.Mutex
	progress api.Startup
}

// openStore starts to open the database in cfg's data directory, and gives
// status what it's doing if that has to be updated.
func openStore(ctx context.Context, cfg config.Config, status func(string), logger *slog.Logger) *opening {
	path := filepath.Join(cfg.DataDir, dbName)
	o := &opening{done: make(chan struct{}), progress: api.Startup{StartedAt: time.Now()}}
	// Whatever is wrong with the database, opening it says so too.
	version, latest, err := store.Schema(ctx, path)
	o.slow, o.schema = err == nil && version > 0 && version < latest, latest
	go func() {
		defer close(o.done)
		o.st, o.err = store.Open(ctx, path, store.Options{
			Logger: logger, Retention: settings.StoreRetention,
			Progress: func(p store.Progress) {
				logger.Info("updating the database", "step", p.Label, "done", p.Done, "of", p.Total)
				if p.Done < p.Total {
					status(fmt.Sprintf("Updating the database: %s (%d of %d)", p.Label, p.Done+1, p.Total))
				}
				o.mu.Lock()
				defer o.mu.Unlock()
				o.progress.Label, o.progress.Done, o.progress.Total = p.Label, p.Done, p.Total
			},
		})
	}()
	return o
}

// wait returns the database once it's open.
func (o *opening) wait() (*store.Store, error) {
	<-o.done
	return o.st, o.err
}

// status says how far it is.
func (o *opening) status() api.Startup {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.progress
}

// A gate is a handler whose work goes to another one, which can change while
// it's serving.
type gate struct{ to atomic.Pointer[http.Handler] }

func newGate(h http.Handler) *gate {
	g := &gate{}
	g.set(h)
	return g
}

func (g *gate) set(h http.Handler) { g.to.Store(&h) }

func (g *gate) ServeHTTP(w http.ResponseWriter, r *http.Request) { (*g.to.Load()).ServeHTTP(w, r) }
