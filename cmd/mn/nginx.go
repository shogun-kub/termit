package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/shogun-kub/termit/internal/acme"
	"github.com/shogun-kub/termit/internal/colocated"
	"github.com/shogun-kub/termit/internal/firewall"
	"github.com/shogun-kub/termit/internal/mn/cert"
	"github.com/shogun-kub/termit/internal/mn/config"
	"github.com/shogun-kub/termit/internal/mn/web"
)

const (
	mnAccessLog = "/var/log/nginx/termit-mn.access.log"
	mnErrorLog  = "/var/log/nginx/termit-mn.error.log"
)

// nginxRunner is the production command runner for the management server's nginx integration.
type nginxRunner struct{}

func (nginxRunner) Run(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s %s: %w (%s)", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

// nftOSRunner adapts os/exec to the firewall package's runner for the one question init asks: is a
// leftover management-server table still in the kernel?
type nftOSRunner struct{}

func (nftOSRunner) Run(ctx context.Context, name string, args []string, stdin string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = strings.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

// serverTablePresent reports whether a legacy `inet termit_mn` table is present. A host without nft
// (or without permission to ask) answers false: the check exists to refuse a co-located init on a
// conflict, not to make an unrelated init depend on nftables being installed.
func serverTablePresent(ctx context.Context) bool {
	present, err := firewall.Applier{Runner: nftOSRunner{}}.Present(ctx, firewall.ServerTable)
	return err == nil && present
}

func readableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// mnSiteSpec builds the vhost spec from the server's configuration. nginx is asked for its version
// every time because the vhost syntax follows the binary that will parse it.
func mnSiteSpec(ctx context.Context, cfg *config.Config, run web.Command) (web.SiteSpec, error) {
	spec := web.SiteSpec{
		Domain:      cfg.Domain,
		BackendAddr: cfg.Listen,
		ACMEWebroot: cfg.ACME.ChallengeWebroot,
		AccessLog:   mnAccessLog,
		ErrorLog:    mnErrorLog,
		HTTPPort:    web.DefaultHTTPPort,
		HTTPSPort:   web.DefaultHTTPSPort,
	}
	if banner, err := run(ctx, "nginx", "-v"); err == nil {
		spec.HTTP2Directive = web.SupportsHTTP2Directive(banner)
	}
	certPath := filepath.Join(cfg.CertDir(), "fullchain.pem")
	keyPath := filepath.Join(cfg.CertDir(), "privkey.pem")
	if readableFile(certPath) && readableFile(keyPath) {
		spec.CertPath, spec.KeyPath = certPath, keyPath
	}
	return spec, nil
}

// applyMNWeb writes and validates the management server's vhost. It is a no-op on a standalone
// server, which owns its own TLS listener.
func applyMNWeb(ctx context.Context, cfg *config.Config, run web.Command) error {
	if !cfg.BehindNginx {
		return nil
	}
	spec, err := mnSiteSpec(ctx, cfg, run)
	if err != nil {
		return err
	}
	return web.Apply(ctx, web.ApplyOptions{
		Spec:        spec,
		SitePath:    colocated.MNNginxSite,
		EnabledPath: colocated.MNNginxEnabled,
		Run:         run,
	})
}

// ensureMNBehindNginx obtains a current certificate through nginx's shared :80 listener and puts the
// server's vhost in places. The first issuance needs the challenge vhost before nginx can serve the
// token; an already issued certificate only needs the TLS vhost.
func ensureMNBehindNginx(ctx context.Context, cfg *config.Config, logger *slog.Logger, run web.Command) (cert.Paths, error) {
	certPath := filepath.Join(cfg.CertDir(), "fullchain.pem")
	keyPath := filepath.Join(cfg.CertDir(), "privkey.pem")
	if _, err := acme.CertNotAfter(certPath); err != nil || !readableFile(keyPath) {
		if err := applyMNWeb(ctx, cfg, run); err != nil {
			return cert.Paths{}, fmt.Errorf("prepare the ACME challenge vhost: %w", err)
		}
		// `systemctl reload` returns before the new workers answer: wait until the challenge
		// webroot is actually served for this name, or the CA's first request lands on the old
		// default server and receives a 404.
		if err := waitForChallengeVhost(ctx, cfg); err != nil {
			return cert.Paths{}, err
		}
	}
	paths, err := cert.Ensure(ctx, cert.Options{Config: cfg, Logger: logger})
	if err != nil {
		return cert.Paths{}, err
	}
	if err := applyMNWeb(ctx, cfg, run); err != nil {
		return cert.Paths{}, err
	}
	return paths, nil
}

// waitForChallengeVhost creates a marker in the management server's webroot and waits until nginx
// answers it for the server's name, proving the reload completed before ACME asks for a challenge.
func waitForChallengeVhost(ctx context.Context, cfg *config.Config) error {
	dir := filepath.Join(cfg.ACME.ChallengeWebroot, ".well-known", "acme-challenge")
	// The service runs under UMask=0077; the marker is served by nginx as another user, so its
	// path and file need public modes rather than the umask's owner-only ones.
	for _, publicDir := range []string{cfg.ACME.ChallengeWebroot, filepath.Dir(dir), dir} {
		if err := os.MkdirAll(publicDir, 0o755); err != nil {
			return fmt.Errorf("create the ACME challenge directory: %w", err)
		}
		if err := os.Chmod(publicDir, 0o755); err != nil {
			return fmt.Errorf("make the ACME challenge directory public: %w", err)
		}
	}
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Errorf("make a challenge probe token: %w", err)
	}
	token := "termit-probe-" + hex.EncodeToString(raw[:])
	path := filepath.Join(dir, token)
	if err := os.WriteFile(path, []byte("ok\n"), 0o644); err != nil {
		return fmt.Errorf("write the challenge probe: %w", err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("make the challenge probe public: %w", err)
	}
	defer func() {
		_ = os.Remove(path)
		_ = os.Remove(filepath.Dir(path))
		_ = os.Remove(filepath.Dir(filepath.Dir(path)))
	}()
	client := &http.Client{
		Timeout:   2 * time.Second,
		Transport: &http.Transport{Proxy: nil},
	}
	deadline := time.Now().Add(10 * time.Second)
	var last string
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet,
			"http://127.0.0.1:80/.well-known/acme-challenge/"+token, nil)
		if err != nil {
			return err
		}
		req.Host = cfg.Domain
		resp, err := client.Do(req)
		if err == nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 64))
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK && strings.TrimSpace(string(body)) == "ok" {
				return nil
			}
			last = fmt.Sprintf("status %d", resp.StatusCode)
		} else {
			last = err.Error()
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("nginx does not serve the challenge webroot for %s yet: %s", cfg.Domain, last)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}
