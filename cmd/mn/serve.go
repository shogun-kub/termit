package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/shogun-kub/termit/internal/decoy"
	"github.com/shogun-kub/termit/internal/mn/admin"
	"github.com/shogun-kub/termit/internal/mn/cert"
	"github.com/shogun-kub/termit/internal/mn/config"
	"github.com/shogun-kub/termit/internal/mn/dns"
	"github.com/shogun-kub/termit/internal/mn/enroll"
	"github.com/shogun-kub/termit/internal/mn/mesh"
	"github.com/shogun-kub/termit/internal/mn/metrics"
	"github.com/shogun-kub/termit/internal/mn/probe"
	"github.com/shogun-kub/termit/internal/mn/sched"
	"github.com/shogun-kub/termit/internal/mn/server"
	"github.com/shogun-kub/termit/internal/mn/store"
	"github.com/shogun-kub/termit/internal/version"
)

// shutdownGrace is how long in-flight requests get after a termination signal.
const shutdownGrace = 15 * time.Second

// runServe runs the HTTP surface: health, metrics and (from M2.2) the agent API.
//
// TLS comes from the certificate in the data directory. Until ACME has issued one the server runs on
// plain HTTP and says so on every start: an unencrypted management server is a development state, not
// a deployment one.
func runServe(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.SetOutput(stderr)
	configPath := flags.String("config", defaultConfigPath, "path to config.yaml")
	verbose := flags.Bool("v", false, "log at info level")
	plainHTTP := flags.Bool("http", false, "serve plain HTTP; development only, never on a public address")
	if err := flags.Parse(args); err != nil {
		return flagExit(err)
	}

	level := slog.LevelWarn
	if *verbose {
		level = slog.LevelInfo
	}
	logger := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: level}))

	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintf(stderr, "termit-mn serve: %v\n", err)
		return exitFailure
	}

	// The process's own start, shared by the metrics gauges and the admin dashboard.
	start := time.Now().UTC()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	db, err := store.Open(ctx, store.Options{Path: cfg.DBPath})
	if err != nil {
		fmt.Fprintf(stderr, "termit-mn serve: %v\n", err)
		return exitFailure
	}
	defer func() { _ = db.Close() }()

	// One registry feeds /metrics; the scheduler and the HTTP handlers write to it, nothing reads it
	// back. It shares the process start, so the uptime gauge and the dashboard agree.
	registry := metrics.New(start)

	schedulerProber, proberInfo := schedProber(cfg, logger)
	scheduler := newScheduler(schedulerConfig{
		CheckInterval: cfg.Policy.CheckInterval,
		Retries:       cfg.Policy.ProbeRetries,
		BlockAfter:    cfg.Policy.BlockAfterFailedCycles,
		Logger:        logger,
	}, db, schedulerProber, newCertChecker(cfg))
	scheduler.PolicyFn = policyFromSettings(cfg, db)
	scheduler.Metrics = registry
	scheduler.Vantage = vantageFor(cfg, mustMasterKey(cfg, logger), logger)

	mask, err := decoySite(ctx, cfg, db)
	if err != nil {
		fmt.Fprintf(stderr, "termit-mn serve: %v\n", err)
		return exitFailure
	}
	logger.Info("masking site ready", "template", mask.Template, "digest", mask.Digest[:12])

	handler, err := buildHandler(cfg, db, logger, registry, proberInfo, mask, schedulerProber)
	if err != nil {
		fmt.Fprintf(stderr, "termit-mn serve: %v\n", err)
		return exitFailure
	}
	server := &http.Server{
		Addr:              cfg.Listen,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}

	// The admin socket is best-effort at startup: a server that cannot offer its CLI must still serve
	// the agents, and the operator sees exactly why the CLI is missing.
	var adminService *admin.Service
	if listener, err := listenAdmin(cfg.AdminSocket); err != nil {
		logger.Warn("admin socket unavailable", "path", cfg.AdminSocket, "err", err)
	} else {
		adminService, err = admin.New(db)
		if err == nil {
			adminService.Master = mustMasterKey(cfg, logger)
			adminService.Runner = scheduler
			adminService.Mesh = cfg.Mesh
			// The dashboard's server block: what this process is, and whether its checks can run.
			adminService.Server = admin.ServerInfo{
				Domain:        cfg.Domain,
				Version:       version.Version,
				Listen:        cfg.Listen,
				APIPrefix:     cfg.APIPrefix,
				Started:       start,
				SchemaVersion: store.SchemaVersion,
				ProberUp:      proberInfo.Up,
				ProberDetail:  proberInfo.Detail,
				// Where the key came from, not just whether it exists: a standby keeps it on disk, a host
				// that must not take over is given nothing, and an operator has to be able to tell.
				MasterKeySource: masterKeySource(cfg, logger),
			}
		}
		if err != nil {
			fmt.Fprintf(stderr, "termit-mn serve: %v\n", err)
			return exitFailure
		}
		logger.Info("admin socket ready", "path", cfg.AdminSocket)
		go func() {
			if err := admin.Serve(ctx, listener, adminService, logger); err != nil && ctx.Err() == nil {
				logger.Error("admin socket stopped", "err", err)
			}
		}()
	}

	// Replication with the peer management servers, if the configuration names any. A single-server
	// install has no peers and pays nothing but this check.
	if len(cfg.Mesh.Peers) > 0 {
		puller := &mesh.Puller{
			Store:     db,
			Mesh:      cfg.Mesh,
			MasterKey: mustMasterKey(cfg, logger),
			Logger:    logger,
		}
		logger.Info("mesh: pulling", "peers", len(cfg.Mesh.Peers), "every", cfg.Mesh.PullEveryInterval())
		go puller.Run(ctx)
	}

	// Retention runs in the server because nothing else is running: probe results are telemetry and age
	// out at 90 days, audit records are evidence and age out at a year.
	go retention(ctx, db, logger)

	// The scheduler is what turns probe results into state changes. It is optional: without a prober
	// every node would simply be unknown, and the server would still serve.
	go func() {
		if err := scheduler.Run(ctx); err != nil && ctx.Err() == nil {
			logger.Warn("scheduler stopped", "err", err)
		}
	}()

	serveErr := make(chan error, 1)
	ln, err := listen(cfg, logger)
	if err != nil {
		fmt.Fprintf(stderr, "termit-mn serve: %v\n", err)
		return exitFailure
	}
	if cfg.BehindNginx {
		// Co-located on the node's machine: nginx owns :80/:443, terminates TLS with this server's
		// own certificate and forwards plain HTTP to the loopback listener. The certificate and the
		// vhost are validated before nginx is reloaded, and Renew keeps doing the same.
		tlsPaths, err := ensureMNBehindNginx(ctx, cfg, logger, nginxRunner{}.Run)
		if err != nil {
			fmt.Fprintf(stderr, "termit-mn serve: %v\n", err)
			return exitFailure
		}
		if adminService != nil {
			adminService.Server.CertificatePath = tlsPaths.CertPath
		}
		applied := tlsPaths.NotAfter
		go cert.KeepFresh(ctx, 6*time.Hour, func(attempt context.Context) (bool, error) {
			paths, err := cert.Ensure(attempt, cert.Options{Config: cfg, Logger: logger})
			if err != nil {
				return false, err
			}
			// A failed vhost validation or reload leaves the certificate file new but nginx old;
			// comparing the expiry makes the next tick retry the reload without issuing again.
			if !paths.Renewed && paths.NotAfter.Equal(applied) {
				return false, nil
			}
			if err := applyMNWeb(attempt, cfg, nginxRunner{}.Run); err != nil {
				return false, fmt.Errorf("apply the vhost after certificate renewal: %w", err)
			}
			applied = paths.NotAfter
			return paths.Renewed, nil
		}, logger)
		logger.Info("serving plain HTTP behind nginx", "domain", cfg.Domain, "listen", cfg.Listen,
			"not_after", tlsPaths.NotAfter.UTC().Format(time.RFC3339))
		go func() { serveErr <- server.Serve(ln) }()
	} else if *plainHTTP {
		fmt.Fprintln(stderr, "termit-mn serve: --http is set; the API is not encrypted")
		go func() { serveErr <- server.Serve(ln) }()
	} else {
		// Issuing blocks startup on purpose: a management API that silently falls back to HTTP is
		// worse than one that refuses to start.
		tlsPaths, err := cert.Ensure(ctx, cert.Options{Config: cfg, Logger: logger})
		if err != nil {
			fmt.Fprintf(stderr, "termit-mn serve: %v\n", err)
			return exitFailure
		}
		if adminService != nil {
			adminService.Server.CertificatePath = tlsPaths.CertPath
		}
		// The certificate is served through a loader rather than loaded once, so a renewal reaches
		// this running process: the loop below re-evaluates it, and the next handshake picks up the
		// new pair. Without it a server that outlives its first certificate would expire in service.
		loader := cert.NewLoader(tlsPaths.CertPath, tlsPaths.KeyPath)
		server.TLSConfig = &tls.Config{GetCertificate: loader.GetCertificate}
		go cert.KeepFresh(ctx, 6*time.Hour, func(attempt context.Context) (bool, error) {
			renewed, err := cert.Ensure(attempt, cert.Options{Config: cfg, Logger: logger})
			return renewed.Renewed, err
		}, logger)
		logger.Info("serving TLS", "domain", cfg.Domain, "listen", cfg.Listen,
			"not_after", tlsPaths.NotAfter.UTC().Format(time.RFC3339))
		go func() { serveErr <- server.ServeTLS(ln, "", "") }()
	}

	select {
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintf(stderr, "termit-mn serve: %v\n", err)
			return exitFailure
		}
		return exitOK
	case <-ctx.Done():
	}

	logger.Info("shutting down", "grace", shutdownGrace.String())
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		fmt.Fprintf(stderr, "termit-mn serve: shutdown: %v\n", err)
		return exitFailure
	}
	return exitOK
}

// listen binds the API listener, wrapped so that a proxy on http.trusted_proxies may name the client
// in a PROXY protocol header. A server with no trusted proxies is exposed directly: the listener is
// returned untouched and every peer is the client.
func listen(cfg *config.Config, logger *slog.Logger) (net.Listener, error) {
	bound, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return nil, fmt.Errorf("listen %s: %w", cfg.Listen, err)
	}
	if len(cfg.TrustedProxies) == 0 {
		return bound, nil
	}
	trusted, err := server.ParseTrustedProxies(cfg.TrustedProxies)
	if err != nil {
		_ = bound.Close()
		return nil, err
	}
	logger.Info("reading the PROXY protocol", "trusted", cfg.TrustedProxies)
	return server.NewProxyProtoListener(bound, trusted, 0), nil
}

// buildHandler wires the HTTP surface: the enrollment service needs a store, resolvers and a prober.
func buildHandler(cfg *config.Config, db *store.Store, logger *slog.Logger,
	registry *metrics.Registry, proberInfo proberState, mask *decoy.Site,
	schedulerProber sched.Prober) (http.Handler, error) {
	resolvers := []enroll.Resolver{dns.System{}}
	if cfg.DNS.Secondary != "" {
		resolvers = append(resolvers, dns.Server{Addr: cfg.DNS.Secondary})
	}
	prober, _, err := newProber(cfg, logger)
	if err != nil {
		return nil, err
	}
	service, err := enroll.New(enroll.Options{
		Store:     db,
		Mode:      cfg.Enrollment.Mode,
		Policy:    cfg.Policy,
		Resolvers: resolvers,
		Prober:    prober,
		Certs:     newCertChecker(cfg),
		Master:    mustMasterKey(cfg, logger),
	})
	if err != nil {
		return nil, err
	}
	masterKey, err := store.ReadMasterKey(cfg.MasterKeyFile)
	if err != nil {
		return nil, err
	}
	return server.New(server.Options{
		Store:           db,
		Enrollment:      service,
		Domain:          cfg.Domain,
		APIPrefix:       cfg.APIPrefix,
		Logger:          logger,
		Attempts:        cfg.Enrollment.Attempts,
		Window:          time.Duration(cfg.Enrollment.WindowSeconds) * time.Second,
		MasterKey:       masterKey,
		CheckInterval:   cfg.Policy.CheckInterval,
		SyncInterval:    cfg.Policy.SyncInterval,
		MinSyncDelay:    2 * time.Hour,
		MinAgentVersion: cfg.MinAgentVersion,
		MeshPoll:        cfg.Policy.MeshPollInterval(),
		Fragment:        cfg.Subscription.Fragment,
		RecordFragment:  cfg.Subscription.RecordFragment,
		FragmentParam:   cfg.Subscription.HappFragment,
		Metrics:         registry,
		ProberUp:        proberInfo.Up,
		// The peer endpoint answers with this process's own prober, one target at a time.
		Prober: func(ctx context.Context, target probe.Target) (probe.Result, error) {
			results, err := schedulerProber.Probe(ctx, []probe.Target{target})
			if err != nil {
				return probe.Result{}, err
			}
			if len(results) == 0 {
				return probe.Result{}, errors.New("the prober returned no result")
			}
			return results[0], nil
		},
		CertPath: filepath.Join(cfg.CertDir(), "fullchain.pem"),
		Decoy:    mask,
		// Four lines per refusal the guard wants: a threshold raised in the configuration still gets
		// enough input, and the per-source budget still bounds the file.
		FailureLog:           failureLogPath(cfg),
		FailureLines:         4 * cfg.Security.Guard.Path404.Attempts,
		FailureWindow:        cfg.Security.Guard.Path404.Window.Std(),
		TrustLoopbackHeaders: cfg.BehindNginx,
	})
}

// failureLogPath hands the server a refusal log only when the guard will read it: a file nobody reads is
// a file that only grows.
func failureLogPath(cfg *config.Config) string {
	if !cfg.Security.Guard.Enabled {
		return ""
	}
	return cfg.FailuresPath()
}

// mustMasterKey reads the master key once at startup. Without it neither enrollment nor sync can work,
// so a failure here is a refusal to start rather than a degraded mode.
func mustMasterKey(cfg *config.Config, logger *slog.Logger) []byte {
	key, source, err := resolveMasterKey(cfg)
	if err != nil {
		logger.Error("cannot read the master key", "path", cfg.MasterKeyFile, "env", masterKeyEnv, "err", err)
		return nil
	}
	logger.Debug("master key loaded", "source", source)
	return key
}

// masterKeySource names where the key came from, for the dashboard. An unreadable key is an empty source, not
// a wrong one: `status` then says the process holds none, which is what it can act on.
func masterKeySource(cfg *config.Config, logger *slog.Logger) string {
	if _, source, err := resolveMasterKey(cfg); err == nil {
		return source
	} else {
		logger.Debug("master key source unknown", "err", err)
	}
	return ""
}

// retention prunes on a daily tick. It runs once shortly after start as well, so a server that is
// restarted often still keeps up.
func retention(ctx context.Context, db *store.Store, logger *slog.Logger) {
	const (
		checkRetention = 90 * 24 * time.Hour
		auditRetention = 365 * 24 * time.Hour
	)
	prune := func() {
		now := time.Now().UTC()
		checks, err := db.PruneChecks(ctx, now.Add(-checkRetention))
		if err != nil && ctx.Err() == nil {
			logger.Warn("retention: checks", "err", err)
		}
		audit, err := db.PruneAudit(ctx, now.Add(-auditRetention))
		if err != nil && ctx.Err() == nil {
			logger.Warn("retention: audit", "err", err)
		}
		// The journal is the one table that only grows while the mesh runs: a replica applies a peer's entry
		// once and then has no use for it, and our own entries only serve a peer that is slightly behind.
		journal, err := db.PruneJournal(ctx, store.KeepJournal)
		if err != nil && ctx.Err() == nil {
			logger.Warn("retention: journal", "err", err)
		}
		if checks > 0 || audit > 0 || journal > 0 {
			logger.Info("retention pruned", "checks", checks, "audit", audit, "journal", journal)
		}
	}
	select {
	case <-time.After(time.Minute):
		prune()
	case <-ctx.Done():
		return
	}
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			prune()
		case <-ctx.Done():
			return
		}
	}
}

// policyFromSettings lets `termit-mn policy set` take effect on the next pass without a restart. An empty
// setting means "use the configuration", which is what an unconfigured install gets anyway.
func policyFromSettings(cfg *config.Config, db *store.Store) func(ctx context.Context) sched.Policy {
	return func(ctx context.Context) sched.Policy {
		policy := sched.DefaultPolicy()
		if cfg.Policy.CheckInterval > 0 {
			policy.Interval = cfg.Policy.CheckInterval
		}
		if cfg.Policy.ProbeRetries > 0 {
			policy.Retries = sched.RetryPolicy{Attempts: cfg.Policy.ProbeRetries, Gap: 10}
		}
		if cfg.Policy.BlockAfterFailedCycles > 0 {
			policy.BlockAfter = cfg.Policy.BlockAfterFailedCycles
		}
		if value, err := db.GetSetting(ctx, "policy.check_interval"); err == nil && value != "" {
			if interval, err := time.ParseDuration(value); err == nil && interval > 0 {
				policy.Interval = interval
			}
		}
		if value, err := db.GetSetting(ctx, "policy.block_after_failed_cycles"); err == nil && value != "" {
			if cycles, err := strconv.Atoi(value); err == nil && cycles > 0 {
				policy.BlockAfter = cycles
			}
		}
		if value, err := db.GetSetting(ctx, "policy.probe_retries"); err == nil && value != "" {
			if retries, err := strconv.Atoi(value); err == nil && retries > 0 {
				policy.Retries = sched.RetryPolicy{Attempts: retries, Gap: 10}
			}
		}
		return policy
	}
}
