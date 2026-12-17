package install

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"time"

	"github.com/shogun-kub/termit/internal/colocated"
	mnconfig "github.com/shogun-kub/termit/internal/mn/config"
)

// colocationStep moves an existing, standalone management server onto the loopback address behind
// the node's nginx before the node's own vhosts take :80/:443. The server keeps its own config,
// database, certificate and unit; only the listen shape changes. If the management server is not
// installed this step is a no-op, so a normal node pays nothing.
type colocationStep struct {
	e *stepEnv
	// The paths are fields so a test can build a fake combined host in a temporary directory.
	configPath  string
	nginxSite   string
	nginxEnable string
	service     string
}

func (*colocationStep) Name() string { return "colocation" }

func (s *colocationStep) paths() (configPath, site, enabled, service string) {
	configPath, site, enabled, service = s.configPath, s.nginxSite, s.nginxEnable, s.service
	if configPath == "" {
		configPath = colocated.MNConfigPath
	}
	if site == "" {
		site = colocated.MNNginxSite
	}
	if enabled == "" {
		enabled = colocated.MNNginxEnabled
	}
	if service == "" {
		service = colocated.MNServiceName
	}
	return configPath, site, enabled, service
}

func (s *colocationStep) Check(context.Context) (CheckResult, error) {
	configPath, site, enabled, _ := s.paths()
	if _, err := os.Stat(configPath); errors.Is(err, os.ErrNotExist) {
		return CheckResult{Satisfied: true, Detail: "no management server on this host"}, nil
	} else if err != nil {
		return CheckResult{}, fmt.Errorf("stat %s: %w", configPath, err)
	}
	cfg, err := mnconfig.Load(configPath)
	if err != nil {
		return CheckResult{}, fmt.Errorf("read the management server configuration: %w", err)
	}
	if !cfg.BehindNginx || !isLoopbackListen(cfg.Listen) {
		return CheckResult{Detail: "the management server is still standalone on " + cfg.Listen}, nil
	}
	if _, err := os.Stat(site); err != nil {
		return CheckResult{Detail: "the management server nginx vhost is missing"}, nil
	}
	if _, err := os.Lstat(enabled); err != nil {
		return CheckResult{Detail: "the management server nginx vhost is not enabled"}, nil
	}
	if _, err := os.Stat(cfg.ACME.ChallengeWebroot); err != nil {
		return CheckResult{Detail: "the management server ACME webroot is missing"}, nil
	}
	return CheckResult{Satisfied: true, Detail: "the management server shares nginx on " + cfg.Listen}, nil
}

func (s *colocationStep) Run(ctx context.Context) error {
	configPath, site, enabled, service := s.paths()
	cfg, err := mnconfig.Load(configPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the management server configuration: %w", err)
	}
	needsRestart := false
	if !cfg.BehindNginx || !isLoopbackListen(cfg.Listen) {
		cfg.BehindNginx = true
		if cfg.Listen == "" || cfg.Listen == ":443" || !isLoopbackListen(cfg.Listen) {
			cfg.Listen = colocated.DefaultMNListen
		}
		if cfg.ACME.ChallengeWebroot == "" {
			cfg.ACME.ChallengeWebroot = colocated.MNWebroot
		}
		if err := cfg.Validate(); err != nil {
			return fmt.Errorf("move the management server behind nginx: %w", err)
		}
		if err := cfg.Save(configPath); err != nil {
			return fmt.Errorf("save the management server configuration: %w", err)
		}
		needsRestart = true
	}
	if _, err := os.Stat(cfg.ACME.ChallengeWebroot); err != nil {
		if err := os.MkdirAll(cfg.ACME.ChallengeWebroot, 0o755); err != nil {
			return fmt.Errorf("create the management server ACME webroot %s: %w", cfg.ACME.ChallengeWebroot, err)
		}
		needsRestart = true
	}
	if _, siteErr := os.Stat(site); siteErr != nil {
		needsRestart = true
	}
	if _, enabledErr := os.Lstat(enabled); enabledErr != nil {
		needsRestart = true
	}
	if !needsRestart {
		return nil
	}
	if _, err := s.e.exec.Run(ctx, Cmd{Name: "systemctl", Args: []string{"restart", service}}); err != nil {
		return fmt.Errorf("restart the management server behind nginx: %w", err)
	}
	if s.e.waitFor != nil {
		if err := s.e.waitFor(ctx, cfg.Listen); err != nil {
			return fmt.Errorf("the management server did not answer on %s after moving behind nginx: %w",
				cfg.Listen, err)
		}
	}
	s.e.log.Info("co-located the management server behind nginx", "listen", cfg.Listen)
	return nil
}

func isLoopbackListen(listen string) bool {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// waitForLoopback waits until the management server's loopback listener accepts a connection. A unit
// can be active for a moment before its process has bound the port, and the node's next steps
// assume the server's nginx vhost has already been written.
func waitForLoopback(ctx context.Context, addr string) error {
	deadline := time.Now().Add(20 * time.Second)
	var lastErr error
	for {
		dialCtx, cancel := context.WithTimeout(ctx, time.Second)
		var dialer net.Dialer
		conn, err := dialer.DialContext(dialCtx, "tcp", addr)
		cancel()
		if err == nil {
			_ = conn.Close()
			return nil
		}
		lastErr = err
		if time.Now().After(deadline) {
			return lastErr
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}
