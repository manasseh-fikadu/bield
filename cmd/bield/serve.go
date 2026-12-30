package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/manasseh-fikadu/bield/internal/agents"
	"github.com/manasseh-fikadu/bield/internal/alerts"
	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/checks"
	"github.com/manasseh-fikadu/bield/internal/cli"
	"github.com/manasseh-fikadu/bield/internal/cloud"
	"github.com/manasseh-fikadu/bield/internal/config"
	"github.com/manasseh-fikadu/bield/internal/demo"
	"github.com/manasseh-fikadu/bield/internal/desktop"
	"github.com/manasseh-fikadu/bield/internal/docker"
	"github.com/manasseh-fikadu/bield/internal/editor"
	"github.com/manasseh-fikadu/bield/internal/hostmetrics"
	"github.com/manasseh-fikadu/bield/internal/inference"
	"github.com/manasseh-fikadu/bield/internal/metrics"
	"github.com/manasseh-fikadu/bield/internal/nodeexporter"
	"github.com/manasseh-fikadu/bield/internal/notify"
	"github.com/manasseh-fikadu/bield/internal/oidc"
	"github.com/manasseh-fikadu/bield/internal/relay"
	"github.com/manasseh-fikadu/bield/internal/release"
	"github.com/manasseh-fikadu/bield/internal/settings"
	"github.com/manasseh-fikadu/bield/internal/ssh"
	"github.com/manasseh-fikadu/bield/internal/store"
	"github.com/manasseh-fikadu/bield/internal/systemd"
	"github.com/manasseh-fikadu/bield/internal/tailnet"
	"github.com/manasseh-fikadu/bield/internal/threads"
	"github.com/manasseh-fikadu/bield/internal/tsmetrics"
	"github.com/manasseh-fikadu/bield/internal/usage"
	"github.com/manasseh-fikadu/bield/web"
)

// shutdownTimeout is how long in-flight requests get to finish after a stop signal.
const shutdownTimeout = 10 * time.Second

// openNodeFunc connects Bield to the tailnet. Tests pass a fake.
type openNodeFunc func(ctx context.Context, cfg config.Config, logger *slog.Logger) (tailnet.Node, error)

func serve(ctx context.Context, args []string, stderr io.Writer) error {
	cfg, err := config.Parse(args, os.Getenv, stderr)
	if err != nil {
		return err
	}
	if cfg.Demo {
		// A demo keeps nothing, and never touches the data of a Bield that
		// is run for real.
		dir, err := os.MkdirTemp("", "bield-demo-")
		if err != nil {
			return fmt.Errorf("make a directory for the demo: %w", err)
		}
		defer func() { _ = os.RemoveAll(dir) }()
		cfg.DataDir = dir
	}
	return runServe(ctx, cfg, stderr, openNode)
}

// openNode starts the embedded node, or connects to the machine's tailscaled
// or NetBird, as cfg says.
func openNode(ctx context.Context, cfg config.Config, logger *slog.Logger) (tailnet.Node, error) {
	files := tailnet.TLSFiles{CertFile: cfg.TLSCertFile, KeyFile: cfg.TLSKeyFile}
	if cfg.Network == config.NetBird {
		if strings.HasPrefix(cfg.NetBirdURL, "http://") {
			logger.Warn("BIELD_NETBIRD_URL isn't HTTPS, so anyone between Bield and the server can read the token", "url", cfg.NetBirdURL)
		}
		return tailnet.NewNetBird(tailnet.NetBirdOptions{
			Port: cfg.Port, Logger: logger, TLS: files,
			Socket: cfg.NetBirdSocket, URL: cfg.NetBirdURL, Token: cfg.NetBirdToken,
		}), nil
	}
	if cfg.Tailscale == config.Host {
		return tailnet.NewHost(ctx, tailnet.HostOptions{Port: cfg.Port, Logger: logger, TLS: files})
	}
	return tailnet.NewEmbedded(tailnet.EmbeddedOptions{
		TLS:        files,
		Dir:        filepath.Join(cfg.DataDir, "tailscale"),
		Hostname:   cfg.Hostname,
		ControlURL: cfg.ControlURL,
		Logger:     logger,
	})
}

// runServe runs the hub until ctx ends. The app listens on the tailnet and,
// if configured, on a separate HTTP address for a reverse proxy.
// In embedded mode, the setup page is also served on cfg.SetupListen, so
// someone can log the node in. A demo (cfg.Demo) runs against a made-up tailnet
// instead, and serves the app on cfg.DemoListen.
func runServe(ctx context.Context, cfg config.Config, stderr io.Writer, open openNodeFunc) (err error) {
	logger := slog.New(slog.NewTextHandler(stderr, nil))
	devUI, err := devUIURL(cfg.DevUI)
	if err != nil {
		return err
	}
	ui := web.FS()
	if ui == nil && devUI == nil {
		logger.Warn("built without the web UI, so only /api is served; `make build` embeds it")
	}

	// If the database needs an update first, everything up to the listeners
	// starts meanwhile, and they say how far it is. Only a stop signal cuts
	// that short: if something else fails, the update still finishes before
	// Bield exits, so the next start doesn't begin again.
	status := systemdStatus(logger)
	status("Starting")
	db := openStore(ctx, cfg, status, logger)
	defer func() {
		if st, _ := db.wait(); st != nil {
			err = errors.Join(err, st.Close())
		}
	}()
	openFailed := func(err error) error { return fmt.Errorf("open %s: %w", filepath.Join(cfg.DataDir, dbName), err) }
	if !db.slow {
		if _, err := db.wait(); err != nil {
			return openFailed(err)
		}
	}

	// Listen for the setup page before starting the node, so a bad address
	// fails at once.
	var world *demo.Demo
	if cfg.Demo {
		world = demo.New(demo.Options{Devices: cfg.DemoDevices, Listen: cfg.DemoListen, Logger: logger})
		defer world.Close()
		open = func(context.Context, config.Config, *slog.Logger) (tailnet.Node, error) { return world.Node(), nil }
		logger.Info("running a demo, with a made-up tailnet and data that goes away when Bield stops",
			"devices", cfg.DemoDevices, "history_days", cfg.DemoDays)
	}
	var setupLn net.Listener
	if cfg.Tailscale == config.Embedded && !cfg.Demo {
		var lc net.ListenConfig
		if setupLn, err = lc.Listen(ctx, "tcp", cfg.SetupListen); err != nil {
			return fmt.Errorf("listen on %s: %w", cfg.SetupListen, err)
		}
		// Shutting the setup server down closes it too, and closing twice is harmless.
		defer func() { _ = setupLn.Close() }()
	}

	node, err := open(ctx, cfg, logger)
	if err != nil {
		return fmt.Errorf("connect to the tailnet: %w", err)
	}
	defer func() { err = errors.Join(err, node.Close()) }()

	// Everything below stops before the node closes.
	var wg sync.WaitGroup
	defer wg.Wait()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	srvs := newServers(logger)
	var appURL atomic.Pointer[string]
	if setupLn != nil {
		setupURL := localURL(setupLn.Addr())
		srvs.start(api.Setup(api.SetupOptions{
			Tailnet: node,
			AppURL: func() string {
				if u := appURL.Load(); u != nil {
					return *u
				}
				return ""
			},
			Logger: logger,
		}), setupLn)
		if cfg.Installed == config.InstalledDocker && loopback(setupLn.Addr()) {
			// Nothing outside the container can open the container's loopback.
			setupURL = ""
		} else {
			logger.Info("serving the setup page", "url", setupURL)
		}
		if !loopback(setupLn.Addr()) {
			logger.Warn("other machines can reach the setup page, and until Bield is logged in, anyone who opens it "+
				"can add Bield to their own tailnet; listen on 127.0.0.1 (in a container, publish the port on "+
				"127.0.0.1 only), or log in with TS_AUTHKEY", "address", setupLn.Addr().String())
		}
		wg.Go(func() { announceLogin(ctx, node, setupURL, logger) })
	}

	type listenResult struct {
		ln  net.Listener
		url string
		err error
	}
	listened := make(chan listenResult, 1)
	wg.Go(func() {
		ln, url, err := node.Listen(ctx)
		listened <- listenResult{ln, url, err}
	})
	var res listenResult
	// An update of the database can fail while Bield waits for the tailnet.
	failedOpening := make(chan error, 1)
	if db.slow {
		wg.Go(func() {
			if _, err := db.wait(); err != nil {
				failedOpening <- err
			}
		})
	}
	select {
	case res = <-listened:
	case err := <-failedOpening:
		if ctx.Err() != nil {
			return srvs.stop(ctx)
		}
		return errors.Join(openFailed(err), srvs.stop(ctx))
	case <-srvs.failed:
		return srvs.stop(ctx)
	case <-ctx.Done():
		logger.Info("shutting down")
		return srvs.stop(ctx)
	}
	if res.err != nil {
		if ctx.Err() != nil {
			return srvs.stop(ctx)
		}
		return errors.Join(fmt.Errorf("listen on the tailnet: %w", res.err), srvs.stop(ctx))
	}

	// The app's listeners. While the database is updated, they serve what
	// Starting does, and the app takes over after.
	app := newGate(api.Starting(db.status))
	quit := func(err error) error { return errors.Join(err, res.ln.Close(), srvs.stop(ctx)) }
	var appServer *http.Server
	var httpLn net.Listener
	if db.slow {
		logger.Info("updating the database, and showing how far that is", "url", res.url)
		appServer = srvs.start(app, res.ln)
		// Stopping the servers closes the listener too.
		quit = func(err error) error { return errors.Join(err, srvs.stop(ctx)) }
		if cfg.HTTPListen != "" {
			if httpLn, err = listenHTTP(ctx, cfg.HTTPListen); err != nil {
				return quit(err)
			}
			srvs.start(api.ProxyHandler(app), httpLn)
		}
		select {
		case <-db.done:
		case <-srvs.failed:
			return srvs.stop(ctx)
		case <-ctx.Done():
			logger.Info("shutting down")
			return srvs.stop(ctx)
		}
	}
	st, err := db.wait()
	if err != nil {
		if ctx.Err() != nil {
			return quit(nil)
		}
		return quit(openFailed(err))
	}

	if world != nil {
		if err := world.Seed(ctx, st, time.Duration(cfg.DemoDays*float64(24*time.Hour))); err != nil {
			return quit(err)
		}
	}
	var provider *oidc.Service
	if cfg.OIDC.Mode != "" {
		provider, err = oidc.New(ctx, cfg.OIDC, st)
		if err != nil {
			return quit(fmt.Errorf("configure OIDC: %w", err))
		}
	}
	if cfg.OIDC.Mode != "oidc" {
		if err := addFirstAdmins(ctx, st, node, cfg.Admins, logger); err != nil {
			return quit(err)
		}
	}
	// Everything that follows reads what admins changed in the settings from
	// here, so a change applies at once.
	prefs := settings.NewCache(st, logger)
	cpuWindow := func() time.Duration { return prefs.Get(ctx).Thresholds.CPUWindow() }
	registry := agents.NewRegistry(st, logger)
	registry.SetWindow(cpuWindow)
	if err := registry.Load(ctx); err != nil {
		// The agents report again within seconds.
		logger.Warn("read the agents' last reports", "error", err)
	}
	recorder := usage.NewRecorder(st, logger)
	wg.Go(func() { recorder.Run(ctx) })
	// Checks dial through the node, which reaches the tailnet's addresses
	// and names as well as the internet.
	checkOpts := checks.Options{Dial: node.Dial, Logger: logger}
	if world != nil {
		checkOpts.Lookup = world.Lookup
	}
	runner := checks.NewRunner(st, checkOpts)
	if err := runner.Load(ctx); err != nil {
		return quit(fmt.Errorf("load the checks: %w", err))
	}
	wg.Go(func() { runner.Run(ctx) })
	engine := alerts.NewEngine(st, logger)
	if err := engine.Load(ctx); err != nil {
		return quit(fmt.Errorf("load the open alerts: %w", err))
	}

	poller := tailnet.NewPoller(node, logger)
	wg.Go(func() { poller.Run(ctx) })
	// SSH reaches peers through the node, and the machine Bield runs on
	// through its loopback address.
	sshOpts := ssh.Options{
		KeyDir:   filepath.Join(cfg.DataDir, "ssh"),
		Store:    st,
		Tailnet:  poller.Snapshot,
		Dial:     node.Dial,
		HostMode: cfg.Tailscale == config.Host,
		Logger:   logger,
	}
	if world != nil {
		sshOpts.DialLocal, sshOpts.HostMode = world.DialLocal, true
	}
	remote := ssh.NewManager(sshOpts)
	if err := remote.Load(ctx); err != nil {
		return quit(fmt.Errorf("load SSH access: %w", err))
	}
	if world != nil {
		key, err := remote.Key()
		if err != nil {
			return quit(fmt.Errorf("make Bield's SSH key: %w", err))
		}
		world.AuthorizeSSH(key.PublicKey())
	}
	// Each device's editor is served on a port of the node of its own. A
	// demo has no machines to run one on.
	var (
		editors  *editor.Manager
		desktops *desktop.Manager
		videos   *relay.Relay
		guacd    *desktop.Guacd
	)
	if world == nil {
		desktops = desktop.NewManager(desktop.SSH(remote), logger)
		if cfg.DesktopRelease != "" {
			r, err := desktop.ReadVideoRelease(cfg.DesktopRelease)
			if err != nil {
				return quit(fmt.Errorf("read the builds of bield-desktop: %w", err))
			}
			desktops.UseVideo(r)
		}
		videos = relay.New(node.ListenPacket)
		if cfg.Guacd != "" {
			guacd = &desktop.Guacd{Addr: cfg.Guacd, Dial: node.Dial, Log: logger}
		}
		editors = editor.NewManager(editor.Options{
			Remote:  remote,
			Store:   st,
			Tailnet: poller.Snapshot,
			Listen:  node.ListenPort,
			Ports:   editor.Ports{First: cfg.EditorPorts.First, Last: cfg.EditorPorts.Last},
			Logger:  logger,
		})
		if err := editors.Load(ctx); err != nil {
			return quit(fmt.Errorf("load the editors: %w", err))
		}
	}
	releases := release.Demo(buildVersion())
	var upgrades *release.Installer
	if world == nil {
		releases = release.NewChecker(release.Options{
			Current: buildVersion(),
			URL:     cfg.ReleasesURL,
			Enabled: func() bool { return prefs.Get(ctx).General.CheckForUpdates },
			Client:  &http.Client{Timeout: 30 * time.Second},
			Logger:  logger,
		})
		wg.Go(func() { releases.Run(ctx) })
		if cfg.Installed == config.InstalledScript {
			if upgrades, err = release.NewInstaller(release.InstallerOptions{
				DataDir: cfg.DataDir, Version: buildVersion(), Schema: db.schema,
			}); err != nil {
				return quit(fmt.Errorf("clear an old upgrade request: %w", err))
			}
		}
	}
	cloudLink := cloud.New(cloud.Options{Store: st, URL: cfg.CloudURL, Version: buildVersion(), Logger: logger})
	if world == nil {
		if err := cloudLink.Load(ctx); err != nil {
			return quit(err)
		}
		wg.Go(func() { cloudLink.Run(ctx) })
	}
	// The live threads of the coding tools, which agents report to the API
	// and the demo's made-up ones to the store, for the feed's alerts of the
	// ones that wait on the user.
	threadStore := threads.NewStore()
	// The model runners that agents report, and the demo's made-up ones.
	inferenceStore := inference.NewStore()
	exporters := nodeexporter.New(nodeexporter.Options{
		Dial: node.Dial, Tailnet: poller.Snapshot, Ports: st.ExporterPorts, Window: cpuWindow, Logger: logger,
	})
	feedOpts := api.FeedOptions{
		Version:        buildVersion(),
		Releases:       releases,
		Upgrades:       upgrades,
		InDocker:       cfg.Installed == config.InstalledDocker,
		Demo:           world != nil,
		Tailnet:        poller.Snapshot,
		TailnetChanged: poller.Changes(),
		Agents:         registry,
		Exporters:      exporters,
		Threads:        threadStore,
		Checks:         runner,
		Alerts:         engine,
		SSH:            remote.Access,
		SSHChanged:     remote.Changes(),
		Store:          st,
		Settings:       prefs,
		Logger:         logger,
	}
	switch {
	case world != nil:
		// The machine Bield pretends to run on is measured by the demo.
		host := world.Host()
		host.SetWindow(cpuWindow)
		wg.Go(func() { world.Run(ctx) })
		wg.Go(func() {
			world.Report(ctx, demo.Sinks{Agents: registry, Usage: recorder, Threads: threadStore, Inference: inferenceStore})
		})
		feedOpts.Host, feedOpts.HostChanged = host.Reading, host.Changes()
	case hostmetrics.Supported:
		// Tests build a Config by hand, without the default.
		hostRoot := cmp.Or(cfg.HostRoot, config.DefaultHostRoot)
		host := hostmetrics.NewCollector(hostmetrics.Local(hostRoot), logger)
		host.SetWindow(cpuWindow)
		wg.Go(func() { host.Run(ctx) })
		feedOpts.Host, feedOpts.HostChanged = host.Reading, host.Changes()
		sampler := usage.NewSampler(os.DirFS(hostRoot))
		wg.Go(func() {
			sampler.Run(ctx, logger, func(s usage.Sample) { recorder.Record(ctx, store.HubID, s) })
		})
	}
	var localDocker *docker.Client
	switch socket, ok := docker.Socket(); {
	case world != nil:
		if dial := world.HubDocker(); dial != nil {
			localDocker = docker.NewClient(dial)
		}
	case ok:
		localDocker = docker.NewClient(docker.SocketDialer(socket))
	}
	if localDocker != nil {
		containers := docker.NewCollector(localDocker, logger)
		wg.Go(func() { containers.Run(ctx) })
		feedOpts.Docker, feedOpts.DockerChanged = containers.Reading, containers.Changes()
	}
	// The Docker of the machine Bield runs on is on its socket, and the
	// others' are on theirs, over SSH.
	fleet := docker.NewFleet(localDocker, remote.DialDocker)
	defer fleet.Close()
	sampler := docker.NewSampler(docker.SamplerOptions{
		Targets: func() []docker.Target { return dockerTargets(fleet, poller.Snapshot(), remote.Access()) },
		Record:  st.AddContainerMetrics,
		Logger:  logger,
	})
	wg.Go(func() { sampler.Run(ctx) })
	var units *systemd.Collector
	if world != nil || systemd.Available() {
		unitOpts := systemd.Options{
			Watched: func() []string { return prefs.Get(ctx).WatchedUnits },
			Logger:  logger,
		}
		if world != nil {
			unitOpts.Run = world.Systemctl
		} else {
			unitOpts.UserScope = systemd.HasUserScope()
		}
		units = systemd.NewCollector(unitOpts)
		wg.Go(func() { units.Run(ctx) })
		feedOpts.Systemd, feedOpts.SystemdChanged = units.Reading, units.Changes()
	}
	var clients *tsmetrics.Poller
	if m := cfg.ClientMetrics; len(m.Tags) > 0 {
		clients = tsmetrics.New(node.Dial, poller.Snapshot, m.Tags, m.Interval)
		feedOpts.ClientMetrics = clients.Snapshot
	}
	feed := api.NewFeed(feedOpts)
	// Notifications go out through the node too, so a channel can send to a
	// server on the tailnet as well as to one on the internet.
	notifier := notify.NewDispatcher(notify.Options{
		Store:         st,
		Open:          engine.Open,
		Tailnet:       poller.Snapshot,
		Settings:      prefs,
		AppURL:        res.url,
		OIDCPublicURL: cfg.OIDC.PublicURL,
		Env:           notify.NewEnv(node.Dial),
		Changed:       feed.Poke,
		Logger:        logger,
	})
	// The app checks requests against Bield's own names, from the first status.
	select {
	case <-poller.Polled():
	case <-ctx.Done():
		logger.Info("shutting down")
		return quit(nil)
	}
	wg.Go(func() { exporters.Run(ctx) })
	if clients != nil {
		wg.Go(func() { clients.Run(ctx, feed.Poke) })
	}
	var scrape http.Handler
	if m := cfg.Metrics; m.Auth != "" {
		handler, err := metrics.New(ctx, m, metrics.Sources{Clients: feedOpts.ClientMetrics, Snapshot: poller.Snapshot, Checks: runner.Checks, WhoIs: node.WhoIs})
		if err != nil {
			return quit(err)
		}
		if m.Listen == "" && m.Port == 0 {
			scrape = handler
		} else {
			var ln net.Listener
			if m.Port != 0 {
				ln, _, err = node.ListenPort(ctx, m.Port)
			} else {
				var lc net.ListenConfig
				ln, err = lc.Listen(ctx, "tcp", m.Listen)
			}
			if err != nil {
				return quit(fmt.Errorf("listen for metrics: %w", err))
			}
			srvs.start(handler, ln)
			logger.Info("serving metrics separately", "address", ln.Addr().String(), "auth", m.Auth)
		}
	}
	wg.Go(func() { feed.Run(ctx) })
	if upgrades != nil {
		wg.Go(func() { upgrades.Watch(ctx, feed.Poke) })
	}
	wg.Go(func() { notifier.Run(ctx) })
	wg.Go(func() { remote.Run(ctx) })
	stopping := make(chan struct{})
	handler := api.New(api.Options{
		AuthMode:           cmp.Or(cfg.OIDC.Mode, "tailscale"),
		OIDC:               provider,
		OIDCPublicURL:      cfg.OIDC.PublicURL,
		OIDCTrustedProxies: cfg.OIDC.TrustedProxies,
		HTTPListener:       cfg.HTTPListen != "",

		Metrics:         scrape,
		ExternalMetrics: cfg.Metrics.External,
		Version:         buildVersion(),
		UI:              ui,
		DevUI:           devUI,
		WhoIs:           node.WhoIs,
		Snapshot:        poller.Snapshot,
		Feed:            feed,
		Store:           st,
		Agents:          registry,
		Threads:         threadStore,
		Usage:           recorder,
		Checks:          runner,
		Alerts:          engine,
		SSH:             remote,
		// Runners that /v1 reaches at a machine's tailnet address.
		Dial:     node.Dial,
		Docker:   fleet,
		Settings: prefs,
		Notify:   notifier,
		Cloud:    cloudLink,
		Systemd:  units,
		Editors:  editors,
		Desktops: desktops,
		// It only listens while a desktop that comes as video is open.
		DesktopRelay: videos,
		Guacd:        guacd,
		// config.Parse has checked it.
		Tailscale: api.TailscaleMode(cfg.Tailscale),
		Demo:      world != nil,
		Inference: inferenceStore,
		AppURL:    res.url,
		Stopping:  stopping,
		Logger:    logger,
	})
	if cfg.MCPEnabled {
		handler, err = withMCP(handler, cfg, provider)
		if err != nil {
			return quit(err)
		}
	}
	app.set(handler)
	if appServer == nil {
		appServer = srvs.start(app, res.ln)
	}
	// Shutdown waits for every response to finish, and live streams don't
	// until they're told to.
	appServer.RegisterOnShutdown(func() { close(stopping) })
	if editors != nil {
		wg.Go(func() { editors.Run(ctx) })
	}
	if cfg.HTTPListen != "" {
		if httpLn == nil {
			if httpLn, err = listenHTTP(ctx, cfg.HTTPListen); err != nil {
				return errors.Join(err, srvs.stop(ctx))
			}
			srvs.start(api.ProxyHandler(app), httpLn)
		}
		logger.Info("serving HTTP behind a proxy", "address", httpLn.Addr().String())
	}
	appURL.Store(&res.url)
	status(running + " at " + res.url)
	logger.Info("bield is running", "version", buildVersion(), "url", res.url, "data_dir", cfg.DataDir)

	select {
	case <-srvs.failed:
	case <-ctx.Done():
		logger.Info("shutting down")
	}
	return srvs.stop(ctx)
}

// listenHTTP listens on the address for a reverse proxy.
func listenHTTP(ctx context.Context, address string) (net.Listener, error) {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", address)
	if err != nil {
		return nil, fmt.Errorf("listen for HTTP on %s: %w", address, err)
	}
	return ln, nil
}

// dockerTargets returns the machines whose containers Bield records the use
// of: the one it runs on, if it has Docker, and the online ones whose SSH
// access found a Docker it can use.
func dockerTargets(fleet *docker.Fleet, snap tailnet.Snapshot, access map[string]ssh.Access) []docker.Target {
	var out []docker.Target
	if h, err := fleet.Host(store.HubID); err == nil {
		out = append(out, docker.Target{ID: store.HubID, Host: h})
	}
	if snap.Status == nil {
		return out
	}
	for _, d := range snap.Status.Peers {
		a := access[d.ID]
		// In embedded mode, the machine Bield runs on is a peer too, which
		// was added already.
		if d.SameMachine || !d.Online || a.State != ssh.StateOK || a.Docker == nil || !*a.Docker {
			continue
		}
		if h, err := fleet.Host(d.ID); err == nil {
			out = append(out, docker.Target{ID: d.ID, Host: h})
		}
	}
	return out
}

// addFirstAdmins makes the owner of Bield's node and the logins in admins
// Bield's admins, if it has none yet. A tagged node has no owner. Logins are
// whatever the tailnet calls its users: an email address on Tailscale, and a
// name or an email address on Headscale.
func addFirstAdmins(ctx context.Context, st *store.Store, tn tailnet.Tailnet, admins []string, logger *slog.Logger) error {
	status, err := tn.Status(ctx)
	if err != nil {
		return fmt.Errorf("get the tailnet status: %w", err)
	}
	logins := admins
	if owner := status.Self.Owner; owner != "" {
		logins = append([]string{owner}, admins...)
	}
	added, err := st.AddFirstAdmins(ctx, logins)
	if err != nil {
		return err
	}
	if added {
		logger.Info("made Bield's first admins", "logins", strings.Join(logins, ","))
		return nil
	}
	users, err := st.Users(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(users, func(u store.User) bool { return u.Role == store.Admin }) {
		logger.Warn("Bield has no admins, since its node has no owner (it's tagged, a NetBird setup key added it, or its tailnet hasn't said who owns it yet) " +
			"and BIELD_ADMINS is empty; restart Bield, or add one with `bield admin add <login>`")
	}
	return nil
}

// announceLogin logs the login URL each time Tailscale makes a new one, until
// the node is on the tailnet. setupURL is empty if nobody can open the setup
// page.
func announceLogin(ctx context.Context, tn tailnet.Tailnet, setupURL string, logger *slog.Logger) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	var last string
	for {
		if st, err := tn.Status(ctx); err == nil {
			if st.State == tailnet.StateRunning {
				return
			}
			if st.LoginURL != "" && st.LoginURL != last {
				last = st.LoginURL
				if setupURL == "" {
					logger.Info("log Bield in to your tailnet with the login URL", "login_url", st.LoginURL)
				} else {
					logger.Info("log Bield in to your tailnet with the setup page or the login URL",
						"setup_page", setupURL, "login_url", st.LoginURL)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// localURL returns an http URL for a local listener's address, naming
// localhost if it listens on every address.
func localURL(addr net.Addr) string {
	tcp, ok := addr.(*net.TCPAddr)
	if !ok || !tcp.IP.IsUnspecified() {
		return "http://" + addr.String()
	}
	return "http://" + net.JoinHostPort("localhost", strconv.Itoa(tcp.Port))
}

// loopback reports whether addr is a loopback address, which only this machine
// can reach.
func loopback(addr net.Addr) bool {
	tcp, ok := addr.(*net.TCPAddr)
	return ok && tcp.IP.IsLoopback()
}

func devUIURL(raw string) (*url.URL, error) {
	if raw == "" {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("dev UI: %w", err)
	}
	return u, nil
}

// servers runs HTTP servers and stops them together.
type servers struct {
	logger  *slog.Logger
	running []runningServer
	// failed is signaled when a server stops by itself. stop returns its error.
	failed chan struct{}
}

type runningServer struct {
	srv  *http.Server
	done chan error
}

func newServers(logger *slog.Logger) *servers {
	return &servers{logger: logger, failed: make(chan struct{}, 1)}
}

// start serves h on ln, and returns the server.
func (s *servers) start(h http.Handler, ln net.Listener) *http.Server {
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          slog.NewLogLogger(s.logger.Handler(), slog.LevelWarn),
	}
	done := make(chan error, 1)
	s.running = append(s.running, runningServer{srv: srv, done: done})
	go func() {
		err := srv.Serve(ln)
		done <- err
		if !errors.Is(err, http.ErrServerClosed) {
			select {
			case s.failed <- struct{}{}:
			default:
			}
		}
	}()
	return srv
}

// stop shuts every server down, giving in-flight requests shutdownTimeout to
// finish, and returns any error a server stopped with.
func (s *servers) stop(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	var errs []error
	for _, r := range s.running {
		if err := r.srv.Shutdown(ctx); err != nil {
			errs = append(errs, fmt.Errorf("shut down: %w", err))
		}
	}
	for _, r := range s.running {
		if err := <-r.done; !errors.Is(err, http.ErrServerClosed) {
			errs = append(errs, fmt.Errorf("serve: %w", err))
		}
	}
	return errors.Join(errs...)
}

// withMCP mounts the transport on the dashboard listener. Tool calls go
// through the original API handler, never back through the MCP endpoint.
func withMCP(dashboard http.Handler, cfg config.Config, provider *oidc.Service) (http.Handler, error) {
	viewer, err := cli.MCPHTTP(buildVersion(), cfg.OIDC.PublicURL, dashboard, false)
	if err != nil {
		return nil, err
	}
	var admin http.Handler
	if cfg.MCPAllowChanges {
		admin, err = cli.MCPHTTP(buildVersion(), cfg.OIDC.PublicURL, dashboard, true)
		if err != nil {
			return nil, err
		}
	}
	remote := provider.ProtectMCP(viewer, admin)
	limited := api.LimitMCP(remote, cfg.OIDC.TrustedProxies)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case oidc.MCPPath:
			limited.ServeHTTP(w, r)
		case oidc.MCPMetadata, "/.well-known/oauth-protected-resource":
			remote.ServeHTTP(w, r)
		default:
			dashboard.ServeHTTP(w, r)
		}
	}), nil
}
