package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shogun-kub/termit/internal/mn/config"
)

func TestUninstallServerLeavesTheNodeServing(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	configDir := filepath.Join(dir, "etc", "termit", "mn")
	dataDir := filepath.Join(dir, "var", "lib", "termit", "mn")
	webroot := filepath.Join(dir, "var", "www", "termit", "mn-acme")
	for _, d := range []string{configDir, dataDir, webroot} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	site := filepath.Join(dir, "nginx", "sites-available", "termit-mn.conf")
	enabled := filepath.Join(dir, "nginx", "sites-enabled", "termit-mn.conf")
	nodeEnabled := filepath.Join(dir, "nginx", "sites-enabled", "termit.conf")
	parked := filepath.Join(dir, "nginx", "sites-available", "default.termit-disabled")
	for _, path := range []string{site, enabled, nodeEnabled, parked} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir for %s: %v", path, err)
		}
		if err := os.WriteFile(path, []byte("vhost\n"), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	unitDir := filepath.Join(dir, "systemd")
	if err := os.MkdirAll(unitDir, 0o755); err != nil {
		t.Fatalf("mkdir units: %v", err)
	}
	for _, unit := range []string{"termit-mn.service", "termit-mn-guard.service", "termit-mn-firewall.service"} {
		if err := os.WriteFile(filepath.Join(unitDir, unit), []byte("[Service]\n"), 0o644); err != nil {
			t.Fatalf("write %s: %v", unit, err)
		}
	}
	nodeUnit := filepath.Join(unitDir, "termit-uv-agent.service")
	if err := os.WriteFile(nodeUnit, []byte("[Service]\n"), 0o644); err != nil {
		t.Fatalf("write node unit: %v", err)
	}
	configPath := filepath.Join(configDir, "config.yaml")
	cfg := config.Default()
	cfg.Domain = "mn.example.com"
	cfg.DataDir = dataDir
	cfg.BehindNginx = true
	cfg.ACME.ChallengeWebroot = webroot
	if err := cfg.Save(configPath); err != nil {
		t.Fatalf("save config: %v", err)
	}

	exec := &mnExecutor{}
	opts := mnUninstallOptions{ConfigPath: configPath, Exec: exec, NginxSite: site, NginxEnabled: enabled, Webroot: webroot, UnitDir: unitDir}
	report := uninstallServer(context.Background(), cfg, opts)
	if _, err := os.Lstat(site); !os.IsNotExist(err) {
		t.Errorf("server vhost was not removed: %v", err)
	}
	if _, err := os.Lstat(enabled); !os.IsNotExist(err) {
		t.Errorf("enabled server vhost was not removed: %v", err)
	}
	if _, err := os.Lstat(nodeEnabled); err != nil {
		t.Errorf("node vhost was touched: %v", err)
	}
	if _, err := os.Lstat(parked); err != nil {
		t.Errorf("stock vhost returned while the node vhost remains: %v", err)
	}
	for _, unit := range []string{"termit-mn.service", "termit-mn-guard.service", "termit-mn-firewall.service"} {
		if _, err := os.Lstat(filepath.Join(unitDir, unit)); !os.IsNotExist(err) {
			t.Errorf("server unit file %s was not removed: %v", unit, err)
		}
	}
	if _, err := os.Lstat(nodeUnit); err != nil {
		t.Errorf("node unit file was touched: %v", err)
	}
	for _, keep := range []string{configPath, dataDir, webroot} {
		if _, err := os.Stat(keep); err != nil {
			t.Errorf("without --purge, %s was removed: %v", keep, err)
		}
	}
	joined := strings.Join(exec.cmds, "\n")
	for _, want := range []string{"systemctl disable --now termit-mn.service", "systemctl daemon-reload", "nginx -t", "systemctl reload nginx"} {
		if !strings.Contains(joined, want) {
			t.Errorf("commands %q lack %q", joined, want)
		}
	}
	if len(report.Warnings) > 0 {
		t.Errorf("unexpected warnings: %v", report.Warnings)
	}

	purgeReport := uninstallServer(context.Background(), cfg, mnUninstallOptions{
		ConfigPath: configPath, Exec: exec, Purge: true, NginxSite: site, NginxEnabled: enabled, Webroot: webroot, UnitDir: unitDir,
	})
	for _, gone := range []string{configDir, dataDir, webroot} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("--purge left %s: %v", gone, err)
		}
	}
	if _, err := os.Lstat(nodeEnabled); err != nil {
		t.Errorf("--purge removed the node vhost: %v", err)
	}
	if len(purgeReport.Warnings) > 0 {
		t.Errorf("unexpected purge warnings: %v", purgeReport.Warnings)
	}
}

func TestApplyCoLocatedDefaults(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Domain = "mn.example.com"
	applyCoLocatedDefaults(cfg, true, false, false, "portal")
	if !cfg.BehindNginx || cfg.Listen != "127.0.0.1:9443" || cfg.ACME.ChallengeWebroot != "/var/www/termit/mn-acme" {
		t.Fatalf("co-located defaults = %+v", cfg)
	}
	if cfg.Decoy.Template != "product" {
		t.Errorf("decoy template = %q, want product (the other archetype)", cfg.Decoy.Template)
	}

	named := config.Default()
	named.Domain = "mn.example.com"
	applyCoLocatedDefaults(named, true, false, true, "portal")
	if named.Decoy.Template != config.DefaultDecoyTemplate {
		t.Errorf("an operator-named template was overwritten to %q", named.Decoy.Template)
	}

	custom := config.Default()
	custom.Domain = "mn.example.com"
	custom.Listen = "127.0.0.1:9555"
	applyCoLocatedDefaults(custom, true, true, true, "portal")
	if custom.Listen != "127.0.0.1:9555" {
		t.Errorf("an explicit loopback listen was overwritten to %q", custom.Listen)
	}
}
