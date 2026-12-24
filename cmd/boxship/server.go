package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/auth"
	"github.com/fahed-alhammadi/boxship/internal/config"
	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hostprobe"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/metrics"
	"github.com/fahed-alhammadi/boxship/internal/secret"
	"github.com/fahed-alhammadi/boxship/internal/selfupdate"
	"github.com/fahed-alhammadi/boxship/internal/server"
	"github.com/fahed-alhammadi/boxship/internal/settings"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/updates"
	"github.com/fahed-alhammadi/boxship/internal/version"
	"github.com/fahed-alhammadi/boxship/internal/webui"
)

// runServer runs the HTTP server until ctx is cancelled.
func runServer(ctx context.Context, getenv func(string) string) error {
	started := time.Now()
	// The level comes from Settings → Server and changes without a restart.
	level := new(slog.LevelVar)
	logger := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	slog.SetDefault(logger)

	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}
	st, err := store.Open(filepath.Join(cfg.DataDir, "boxship.db"))
	if err != nil {
		return err
	}
	defer st.Close()
	if err := auth.EnsureAdmin(ctx, st, cfg); err != nil {
		return err
	}
	auth.WarmUp()
	svc, err := settings.New(ctx, st, level)
	if err != nil {
		return err
	}

	// A missing or unusable Docker socket must not stop the server: the local
	// host just shows as unreachable with the error text.
	dockerAPI, err := docker.NewClient(cfg.DockerHost)
	dockerOK := err == nil
	if err != nil {
		logger.Error("docker client", "err", err)
		dockerAPI = docker.Unavailable(err)
	}
	selfID := detectSelf(ctx, dockerAPI)
	if selfID != "" {
		logger.Info("running in a container; it is protected from stop and remove", "container", selfID[:12])
	}
	go removeLeftoverHelpers(ctx, dockerAPI, logger, started)

	// Milestone 3: the key that seals secrets at rest, and the hosts.
	box, err := secret.Load(cfg.DataDir)
	if err != nil {
		return err
	}
	localName := hosts.LocalID
	if row, err := st.HostByID(ctx, hosts.LocalID); err == nil {
		localName = row.Name
	} else {
		logger.Error("read the local host's name", "err", err)
	}
	local := hosts.NewLocal(dockerAPI, localName, selfID)
	hub := hosts.NewHub(st, logger)
	// An agent that says it shares the server's engine is checked against it.
	hub.SetLocal(local)
	// Milestone 4: stacks on the local host run in process (agents run the
	// same code on theirs). Without a Docker client there is no runner and
	// the Stacks tab says why.
	var localStacks stacks.Runner
	if dockerOK {
		localStacks = stacks.NewLocal(stacks.LocalConfig{
			Dir: cfg.StacksDir, DockerHost: cfg.DockerHost, API: dockerAPI, SelfID: selfID, Logger: logger,
		})
	}
	// Agents get 1001 at shutdown (also on an early return); a second call
	// is a no-op.
	defer hub.CloseAll()

	// Milestone 5: host metrics of the local host are read in process
	// (/host/proc when mounted, else the container's own /proc); only on
	// Linux, where /proc exists. Agents read their own hosts.
	var localProbe hostprobe.Probe
	if runtime.GOOS == "linux" {
		localProbe = hostprobe.NewLocal(hostprobe.LocalConfig{HostProc: hostprobe.HostProcPath, OwnProc: hostprobe.OwnProcPath})
	}
	registry := hosts.NewMulti(local, hub)
	collector := metrics.New(metrics.Config{
		Store: st, Hosts: registry, Settings: svc.Get, Logger: logger,
		Probe: func(h hosts.Host) hostprobe.Probe { return server.SelectHostProbe(h, localProbe, hub, nil) },
	})
	// The collector stops with the server, before the store is closed.
	metricsCtx, stopMetrics := context.WithCancel(ctx)
	metricsDone := make(chan struct{})
	go func() {
		defer close(metricsDone)
		collector.Run(metricsCtx)
	}()
	defer func() {
		stopMetrics()
		<-metricsDone
	}()

	// Milestone 6: update jobs (left-over running ones are marked
	// interrupted), the digest checker, the update engine and BoxShip's
	// own updates. Their loops stop with the server, before the
	// store is closed.
	jobs := updates.NewJobs(updates.JobsConfig{Store: st, Logger: logger})
	if err := jobs.Init(ctx); err != nil {
		logger.Error("update jobs", "err", err)
	}
	checker := updates.New(updates.Config{
		Store: st, Hosts: registry, Hub: updates.NewHub(updates.HubConfig{Logger: logger}),
		Logins: server.CheckerLogins(st, box, logger), Settings: svc.Get, Logger: logger,
	})
	updater := updates.NewUpdater(updates.UpdaterConfig{
		Store: st, Hosts: registry, Jobs: jobs, Checker: checker, Settings: svc.Get, Logger: logger,
	})
	selfUpdate := selfupdate.New(selfupdate.Config{
		Store: st, Hosts: registry, Hub: hub, Checker: checker, Jobs: jobs, Settings: svc.Get,
		DataDir: cfg.DataDir, DockerHost: cfg.DockerHost, Logger: logger,
	})
	updatesCtx, stopUpdates := context.WithCancel(ctx)
	var updatesDone sync.WaitGroup
	for _, run := range []func(context.Context){checker.Run, updater.Run, selfUpdate.Collect} {
		updatesDone.Go(func() { run(updatesCtx) })
	}
	defer func() {
		stopUpdates()
		updatesDone.Wait()
	}()

	handler := server.New(server.Deps{
		Cfg:      cfg,
		Store:    st,
		Sessions: &auth.Sessions{Store: st, TTL: func() time.Duration { return svc.Get().SessionTTL() }},
		Limiter: &auth.LoginLimiter{Limits: func() (int, time.Duration) {
			v := svc.Get()
			return v.LoginMaxFailures, v.LoginWindow()
		}},
		Hosts:     registry,
		UI:        webui.Handler(),
		Logger:    logger,
		Settings:  svc,
		Secrets:   box,
		Hub:       hub,
		LocalHost: local,

		LocalStacks: localStacks,

		LocalProbe: localProbe,
		Metrics:    collector,

		Updates:    checker,
		Updater:    updater,
		Jobs:       jobs,
		SelfUpdate: selfUpdate,

		Background: ctx,
	})

	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if _, err := st.DeleteExpiredSessions(ctx, time.Now()); err != nil && ctx.Err() == nil {
					logger.Error("delete expired sessions", "err", err)
				}
				if _, err := st.DeleteExpiredPasswordResets(ctx, time.Now()); err != nil && ctx.Err() == nil {
					logger.Error("delete expired password reset links", "err", err)
				}
			}
		}
	}()

	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       120 * time.Second,
		// No WriteTimeout: log downloads stream for as long as they need. The
		// live-log WebSocket hijacks the connection, which clears the read
		// deadline, so ReadTimeout does not cut it off either.
	}
	errc := make(chan error, 1)
	go func() {
		logger.Info("boxship listening", "version", version.Version, "addr", cfg.Listen, "tls", cfg.TLSCert != "")
		if cfg.TLSCert != "" {
			errc <- srv.ListenAndServeTLS(cfg.TLSCert, cfg.TLSKey)
		} else {
			errc <- srv.ListenAndServe()
		}
	}()

	select {
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}
	logger.Info("shutting down")
	// Agent sessions outlive their HTTP handlers (the connection is
	// hijacked), so Shutdown does not wait for them: close them first.
	hub.CloseAll()
	stopHTTP(srv, shutdownTimeout, logger)
	return nil
}

// shutdownTimeout is how long open requests may take to finish at a stop.
// Docker kills the container 10 s after "docker stop"; the update loops and
// the database are closed after this, so it must leave time for them.
const shutdownTimeout = 5 * time.Second

// stopHTTP stops srv: running requests may finish within limit, then their
// connections are closed (a log download, a pull). The live streams end by
// themselves when the server's context does.
func stopHTTP(srv *http.Server, limit time.Duration, logger *slog.Logger) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	err := srv.Shutdown(ctx)
	if errors.Is(err, context.DeadlineExceeded) {
		logger.Warn("some requests were still running and were cut off", "after", limit)
		err = srv.Close()
	}
	if err != nil {
		logger.Warn("stop the web server", "err", err)
	}
}

// detectSelf finds the container BoxShip runs in, so the server can
// refuse to stop or remove it. "" when not in a container or the engine is
// unreachable at startup.
func detectSelf(ctx context.Context, api docker.API) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return docker.SelfContainerID(ctx, os.DirFS("/"), api)
}

// removeLeftoverHelpers removes volume-browser helper containers left behind
// by an earlier run that stopped mid-browse. Only containers labelled
// boxship.helper=volume-browse and created before this process
// started are touched, so it can run while the server already serves.
func removeLeftoverHelpers(ctx context.Context, api docker.API, logger *slog.Logger, started time.Time) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	n, err := docker.RemoveLeftoverHelpers(ctx, api, started)
	if n > 0 {
		logger.Info("removed leftover volume helper containers", "count", n)
	}
	if err != nil && ctx.Err() == nil {
		logger.Warn("remove leftover volume helper containers", "err", err)
	}
}
