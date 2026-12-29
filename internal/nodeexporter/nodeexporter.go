// Package nodeexporter reads machines' metrics from the Prometheus
// node_exporter that already runs on them, over the tailnet, so they need no
// agent for CPU, memory, disks, network, load and uptime. It only asks the
// machines an admin gave a port for.
package nodeexporter

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/manasseh-fikadu/bield/internal/hostmetrics"
	"github.com/manasseh-fikadu/bield/internal/tailnet"
)

const (
	// Interval is how often Bield asks each machine, as often as an agent
	// reports.
	Interval = 15 * time.Second
	// StaleAfter is how long a machine can go without an answer before its
	// node_exporter counts as stopped, as for an agent.
	StaleAfter = 90 * time.Second
	// followUp is how soon Bield asks again after a machine's first answer,
	// since the CPU and network take two.
	followUp = 3 * time.Second
	// timeout is how long a machine has to answer.
	timeout = 10 * time.Second
	// maxRateGap is the longest time between two answers that rates are worked
	// out over.
	maxRateGap = 10 * time.Minute
)

// Reading is what Bield knows of a machine from its node_exporter.
type Reading struct {
	// Port is the one it was asked on.
	Port int
	// Since is when Bield began asking, or when the machine was last offline.
	Since time.Time
	// Sample is what the latest answer said, or nil before the first. Its At is
	// when it came.
	Sample *hostmetrics.Sample
	Info   hostmetrics.Info
	// Err is why the latest try failed, if it did.
	Err error
}

// Stale reports whether the node_exporter of a machine that's online has given
// no answer for StaleAfter by now.
func (r Reading) Stale(now time.Time) bool {
	last := r.Since
	if r.Sample != nil && r.Sample.At.After(last) {
		last = r.Sample.At
	}
	return now.Sub(last) > StaleAfter
}

// Fresh reports whether Sample says what's true at now.
func (r Reading) Fresh(now time.Time) bool {
	return r.Sample != nil && now.Sub(r.Sample.At) <= StaleAfter
}

// Options configures New.
type Options struct {
	// Dial connects to machines on the tailnet. Required.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// Tailnet returns what Bield last learned about the tailnet. Required.
	Tailnet func() tailnet.Snapshot
	// Ports returns the port of each machine to ask, by device ID. Required.
	Ports func(context.Context) (map[string]int, error)
	// Window is how far back a machine's sustained CPU averages. Nil is
	// hostmetrics.DefaultWindow.
	Window func() time.Duration
	// Logger receives errors. Nil discards them.
	Logger *slog.Logger
}

// Poller asks machines for their metrics every Interval and keeps the latest
// of each. It's safe for concurrent use.
type Poller struct {
	opts    Options
	client  *http.Client
	log     *slog.Logger
	changes chan struct{}
	poked   chan struct{}
	// portsErr is why reading the ports last failed. Only Run uses it.
	portsErr error

	mu       sync.Mutex
	machines map[string]*machine
}

// A machine is one that Bield asks. The Poller's mu guards it.
type machine struct {
	reading Reading
	// busy says that Bield is asking it, so the next round leaves it out.
	busy bool
	prev *scrape
	cpu  hostmetrics.CPUWindow
}

// New returns a Poller. It asks nothing until Run.
func New(opts Options) *Poller {
	p := &Poller{
		opts: opts, log: opts.Logger, changes: make(chan struct{}, 1), poked: make(chan struct{}, 1),
		machines: map[string]*machine{},
		client: &http.Client{
			Transport: &http.Transport{
				DialContext: opts.Dial, DisableKeepAlives: true, MaxResponseHeaderBytes: 16 << 10,
			},
			Timeout: timeout,
			// An answer only counts from the machine that was asked.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	if p.log == nil {
		p.log = slog.New(slog.DiscardHandler)
	}
	if p.opts.Window == nil {
		p.opts.Window = func() time.Duration { return hostmetrics.DefaultWindow }
	}
	return p
}

// Run asks the machines now, then every Interval and after each Poke, until
// ctx ends. Each machine is asked on its own, so a slow one doesn't hold up the
// others.
func (p *Poller) Run(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		p.round(ctx, &wg)
		t := time.NewTimer(Interval)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		case <-p.poked:
			t.Stop()
		}
	}
}

// Poke makes Run ask again at once, such as after an admin changes a port.
func (p *Poller) Poke() {
	select {
	case p.poked <- struct{}{}:
	default:
	}
}

// Changes receives a value when Readings' answer changes. Only one goroutine
// should receive from it.
func (p *Poller) Changes() <-chan struct{} { return p.changes }

// Readings returns what's known of each machine Bield asks, by device ID.
func (p *Poller) Readings() map[string]Reading {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make(map[string]Reading, len(p.machines))
	for id, m := range p.machines {
		out[id] = m.reading
	}
	return out
}

// round starts asking every machine that's online and isn't being asked still,
// in goroutines of wg.
func (p *Poller) round(ctx context.Context, wg *sync.WaitGroup) {
	ports, err := p.opts.Ports(ctx)
	if err != nil {
		if ctx.Err() == nil && p.portsErr == nil {
			p.log.Warn("read which machines have a node_exporter", "error", err)
		}
		p.portsErr = err
		return
	}
	p.portsErr = nil
	st := p.opts.Tailnet().Status
	if st == nil {
		return
	}

	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	next := map[string]*machine{}
	for _, d := range st.Peers {
		port := ports[d.ID]
		// Bield measures its own machine without one.
		if port == 0 || d.SameMachine {
			continue
		}
		m := p.machines[d.ID]
		if m == nil || m.reading.Port != port {
			m = &machine{reading: Reading{Port: port, Since: now}}
		}
		next[d.ID] = m
		if !d.Online || len(d.IPs) == 0 {
			m.reading.Since = now
			continue
		}
		if m.busy {
			continue
		}
		m.busy = true
		addr := netip.AddrPortFrom(d.IPs[0], uint16(port)) //nolint:gosec // G115: the API takes ports up to 65535.
		wg.Go(func() { p.ask(ctx, m, d.ID, addr) })
	}
	gone := len(p.machines) != len(next)
	p.machines = next
	if gone {
		p.changed()
	}
}

// ask asks machine m, and again followUp later if it answered for the first
// time.
func (p *Poller) ask(ctx context.Context, m *machine, id string, addr netip.AddrPort) {
	defer func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		m.busy = false
	}()
	if !p.askOnce(ctx, m, id, addr) {
		return
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(followUp):
	}
	p.mu.Lock()
	current := p.machines[id] == m
	p.mu.Unlock()
	if current {
		p.askOnce(ctx, m, id, addr)
	}
}

// askOnce asks machine m, keeps what it says, and reports whether it answered
// for the first time.
func (p *Poller) askOnce(ctx context.Context, m *machine, id string, addr netip.AddrPort) (first bool) {
	s, err := p.fetch(ctx, addr)
	if ctx.Err() != nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.machines[id] != m {
		return false // An admin changed its port meanwhile, or it left.
	}
	defer p.changed()
	was := m.reading
	if err != nil {
		m.reading.Err = err
		if was.Err == nil {
			p.log.Warn("read a machine's node_exporter", "device", id, "address", addr, "error", err)
		}
		return false
	}
	m.take(s, p.opts.Window())
	switch {
	case was.Sample == nil:
		p.log.Info("a machine's node_exporter answers", "device", id, "address", addr)
	case was.Err != nil:
		p.log.Info("a machine's node_exporter answers again", "device", id, "address", addr)
	}
	return was.Sample == nil
}

// changed tells the receiver of Changes that Readings' answer changed.
func (p *Poller) changed() {
	select {
	case p.changes <- struct{}{}:
	default:
	}
}

// take makes s the machine's latest answer, with its rates since the one
// before.
func (m *machine) take(s scrape, window time.Duration) {
	sample := s.sample
	if prev := m.prev; prev != nil {
		if gap := s.at.Sub(prev.at); gap > 0 && gap < maxRateGap {
			sample.CPU = s.cpuSince(*prev)
			sample.NetRx, sample.NetTx = s.trafficSince(*prev, gap)
		}
	}
	if sample.CPU != nil {
		m.cpu.Add(s.at, *sample.CPU)
	}
	sample.CPUSustained = m.cpu.Average(s.at, window)
	m.prev = &s
	m.reading.Sample, m.reading.Info, m.reading.Err = &sample, s.info, nil
}

// cpuSince returns how busy the CPUs were since prev, in percent. Counters
// start again when the machine boots, so there's no answer if they went back.
func (s scrape) cpuSince(prev scrape) *float64 {
	if s.total <= prev.total || s.busy < prev.busy {
		return nil
	}
	return new(min(100, (s.busy-prev.busy)/(s.total-prev.total)*100))
}

// trafficSince returns the bytes per second received and sent since prev, gap
// ago, on the interfaces that were there then too.
func (s scrape) trafficSince(prev scrape, gap time.Duration) (rx, tx *float64) {
	for name, cur := range s.net {
		old, ok := prev.net[name]
		if !ok || cur.rx < old.rx || cur.tx < old.tx {
			continue
		}
		if rx == nil {
			rx, tx = new(float64), new(float64)
		}
		*rx += (cur.rx - old.rx) / gap.Seconds()
		*tx += (cur.tx - old.tx) / gap.Seconds()
	}
	if rx != nil && max(*rx, *tx) > maxValue {
		return nil, nil
	}
	return rx, tx
}

// fetch asks the node_exporter at addr.
func (p *Poller) fetch(ctx context.Context, addr netip.AddrPort) (scrape, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr.String()+"/metrics", nil)
	if err != nil {
		return scrape{}, err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return scrape{}, explain(err, addr.Port())
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return scrape{}, errors.New("it wants a password, which Bield can't give it")
	case http.StatusBadRequest:
		return scrape{}, errors.New("it answered HTTP 400, as it does if it only takes HTTPS, which Bield can't use for it")
	default:
		return scrape{}, fmt.Errorf("it answered HTTP %d", resp.StatusCode)
	}
	s, err := parse(resp.Body, time.Now())
	if err != nil {
		return scrape{}, explain(err, addr.Port())
	}
	return s, nil
}

// explain says in plain words why a request to a port failed, if it's one of
// the usual reasons.
func explain(err error, port uint16) error {
	var timedOut net.Error
	switch {
	// The embedded node's network has an error of its own for this.
	case errors.Is(err, syscall.ECONNREFUSED), strings.Contains(err.Error(), "refused"):
		return errors.New("nothing listens on port " + strconv.Itoa(int(port)) + " at its tailnet address")
	case errors.As(err, &timedOut) && timedOut.Timeout():
		return fmt.Errorf("port %d didn't answer within %v; a firewall or the tailnet policy may block it", port, timeout)
	}
	return err
}
