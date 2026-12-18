package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/shogun-kub/termit/internal/colocated"
	"github.com/shogun-kub/termit/internal/firewall"
	"github.com/shogun-kub/termit/internal/mn/config"
	"github.com/shogun-kub/termit/internal/uv/install"
)

// serverUnits are all the units the management server owns. The node's units are not in this list;
// `uninstall` on either role leaves the other role serving.
var serverUnits = []string{
	"termit-mn.service",
	"termit-mn-guard.service",
	"termit-mn-blocklist.service",
	"termit-mn-blocklist.timer",
	"termit-mn-firewall.service",
	"termit-mn-firewall-rollback.service",
	"termit-mn-firewall-rollback.timer",
}

type mnUninstallOptions struct {
	ConfigPath string
	Purge      bool
	DryRun     bool
	Exec       install.Executor
	Stdout     io.Writer
	Stderr     io.Writer
	// Optional path overrides, so a test can build a combined host in a temporary directory.
	NginxSite    string
	NginxEnabled string
	Webroot      string
	UnitDir      string
}

type mnUninstallReport struct {
	Removed  []string
	Kept     []string
	Warnings []string
}

func runUninstall(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("termit-mn uninstall", flag.ContinueOnError)
	flags.SetOutput(stderr)
	configPath := flags.String("config", defaultConfigPath, "path to config.yaml")
	purge := flags.Bool("purge", false, "also remove configuration, database, certificates, webroot and service user")
	dryRun := flags.Bool("dry-run", false, "show what would be removed without changing anything")
	if err := flags.Parse(args); err != nil {
		return flagExit(err)
	}
	if flags.NArg() > 0 {
		fmt.Fprintf(stderr, "termit-mn uninstall: unexpected argument %q\n", flags.Arg(0))
		return exitUsage
	}
	cfg, err := config.Load(*configPath)
	if errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(stdout, "termit-mn is not installed: no configuration at %s\n", *configPath)
		return exitOK
	}
	if err != nil {
		fmt.Fprintf(stderr, "termit-mn uninstall: %v\n", err)
		return exitFailure
	}
	ctx := context.Background()
	report := uninstallServer(ctx, cfg, mnUninstallOptions{
		ConfigPath:   *configPath,
		Purge:        *purge,
		DryRun:       *dryRun,
		Exec:         install.OSExecutor{},
		Stdout:       stdout,
		Stderr:       stderr,
		NginxSite:    colocated.MNNginxSite,
		NginxEnabled: colocated.MNNginxEnabled,
		Webroot:      cfg.ACME.ChallengeWebroot,
		UnitDir:      "/etc/systemd/system",
	})
	verb := "removed"
	if *dryRun {
		verb = "would remove"
	}
	if len(report.Removed) == 0 {
		fmt.Fprintf(stdout, "%s: nothing\n", verb)
	} else {
		fmt.Fprintf(stdout, "%s:\n", verb)
		for _, entry := range report.Removed {
			fmt.Fprintf(stdout, "  %s\n", entry)
		}
	}
	if len(report.Kept) > 0 {
		fmt.Fprintln(stdout, "kept:")
		for _, entry := range report.Kept {
			fmt.Fprintf(stdout, "  %s\n", entry)
		}
	}
	for _, warning := range report.Warnings {
		fmt.Fprintf(stderr, "warning: %s\n", warning)
	}
	if !*purge {
		fmt.Fprintln(stdout, "\nconfiguration, database, certificates and the service user were kept; use --purge to remove them as well")
	}
	return exitOK
}

func uninstallServer(ctx context.Context, cfg *config.Config, opts mnUninstallOptions) *mnUninstallReport {
	if opts.Exec == nil {
		opts.Exec = install.OSExecutor{}
	}
	if opts.NginxSite == "" {
		opts.NginxSite = colocated.MNNginxSite
	}
	if opts.NginxEnabled == "" {
		opts.NginxEnabled = colocated.MNNginxEnabled
	}
	if opts.UnitDir == "" {
		opts.UnitDir = "/etc/systemd/system"
	}
	report := &mnUninstallReport{}
	configDir := filepath.Dir(opts.ConfigPath)
	dataDir := cfg.DataDir
	webroot := opts.Webroot
	if webroot == "" && cfg.BehindNginx {
		webroot = cfg.ACME.ChallengeWebroot
	}

	if opts.DryRun {
		report.Removed = append(report.Removed, "systemd units: "+strings.Join(serverUnits, ", "))
	} else {
		args := append([]string{"disable", "--now"}, serverUnits...)
		if _, err := opts.Exec.Run(ctx, install.Cmd{Name: "systemctl", Args: args}); err != nil {
			// Missing units are normal on a partly installed server; the report does not fail for them.
			_ = err
		}
		for _, unit := range serverUnits {
			path := filepath.Join(opts.UnitDir, unit)
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				report.Warnings = append(report.Warnings, "remove unit file "+path+": "+err.Error())
			}
		}
		if _, err := opts.Exec.Run(ctx, install.Cmd{Name: "systemctl", Args: []string{"daemon-reload"}}); err != nil {
			report.Warnings = append(report.Warnings, "reload systemd after removing unit files: "+err.Error())
		}
		report.Removed = append(report.Removed, "systemd units: "+strings.Join(serverUnits, ", "))
	}

	// The management server's own table, if it predates the combined host, goes too. On a combined
	// host the node's inet termit_uv is not touched: this command only removes what belongs to MN.
	if serverTablePresent(ctx) {
		applier := firewall.Applier{Runner: nftOSRunner{}}
		if opts.DryRun {
			report.Removed = append(report.Removed, "table inet "+firewall.ServerTable)
		} else if err := applier.Remove(ctx, firewall.ServerTable); err != nil {
			report.Warnings = append(report.Warnings, "remove table inet "+firewall.ServerTable+": "+err.Error())
		} else {
			report.Removed = append(report.Removed, "table inet "+firewall.ServerTable)
		}
	}

	removeNginxVhost(opts, report)

	if opts.Purge {
		for _, target := range []struct {
			path  string
			label string
		}{
			{configDir, "configuration and master key"},
			{dataDir, "database, certificates and state"},
		} {
			if target.path == "" || !safeMNTarget(target.path) {
				report.Warnings = append(report.Warnings, "refusing to remove "+target.path+": not a Termit-owned path")
				continue
			}
			if opts.DryRun {
				report.Removed = append(report.Removed, target.path+" ("+target.label+")")
				continue
			}
			if err := os.RemoveAll(target.path); err != nil {
				report.Warnings = append(report.Warnings, "remove "+target.path+": "+err.Error())
				continue
			}
			report.Removed = append(report.Removed, target.path+" ("+target.label+")")
		}
		if webroot != "" && safeMNTarget(webroot) {
			if opts.DryRun {
				report.Removed = append(report.Removed, webroot+" (ACME webroot)")
			} else if err := os.RemoveAll(webroot); err != nil && !errors.Is(err, os.ErrNotExist) {
				report.Warnings = append(report.Warnings, "remove "+webroot+": "+err.Error())
			} else {
				report.Removed = append(report.Removed, webroot+" (ACME webroot)")
			}
		}
		for _, parent := range []string{filepath.Dir(configDir), filepath.Dir(dataDir), filepath.Dir(webroot)} {
			parent = filepath.Clean(parent)
			if parent == "." || parent == string(filepath.Separator) || !strings.HasSuffix(parent, "termit") || webroot == "" && parent == filepath.Clean(filepath.Dir(webroot)) {
				continue
			}
			if opts.DryRun {
				report.Removed = append(report.Removed, parent+" (if empty)")
				continue
			}
			_ = os.Remove(parent) // only succeeds when empty, which is the point
		}
		if opts.DryRun {
			report.Removed = append(report.Removed, "user termit-mn (if present)")
		} else if _, err := opts.Exec.Run(ctx, install.Cmd{Name: "userdel", Args: []string{"termit-mn"}}); err == nil {
			report.Removed = append(report.Removed, "user termit-mn")
		}
	} else {
		report.Kept = append(report.Kept, configDir, dataDir)
		if webroot != "" {
			report.Kept = append(report.Kept, webroot)
		}
	}
	return report
}

func removeNginxVhost(opts mnUninstallOptions, report *mnUninstallReport) {
	site, enabled := opts.NginxSite, opts.NginxEnabled
	_, siteErr := os.Lstat(site)
	_, enabledErr := os.Lstat(enabled)
	if siteErr != nil && enabledErr != nil {
		return
	}
	if opts.DryRun {
		report.Removed = append(report.Removed, site, enabled)
		return
	}
	for _, path := range []string{enabled, site} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			report.Warnings = append(report.Warnings, "remove "+path+": "+err.Error())
		} else if err == nil {
			report.Removed = append(report.Removed, path)
		}
	}
	// The stock vhost returns only when no Termit vhost remains. The node's termit.conf still being
	// enabled means nginx keeps serving it and the stock page stays parked.
	nodeEnabled := filepath.Join(filepath.Dir(enabled), filepath.Base(colocated.UVNginxEnabled))
	if _, err := os.Lstat(nodeEnabled); err == nil {
		report.Kept = append(report.Kept, "the stock nginx vhost stays parked because the node's vhost remains at "+nodeEnabled)
	} else {
		parked := filepath.Join(filepath.Dir(site), "default.termit-disabled")
		stock := filepath.Join(filepath.Dir(enabled), "default")
		if _, err := os.Lstat(parked); err == nil {
			if _, err := os.Lstat(stock); errors.Is(err, os.ErrNotExist) {
				if err := os.Rename(parked, stock); err == nil {
					report.Removed = append(report.Removed, parked+" (restored to "+stock+")")
				} else {
					report.Warnings = append(report.Warnings, "restore the stock nginx vhost: "+err.Error())
				}
			}
		}
	}
	ctx := context.Background()
	if _, err := opts.Exec.Run(ctx, install.Cmd{Name: "nginx", Args: []string{"-t"}}); err != nil {
		report.Warnings = append(report.Warnings, "nginx -t failed after removing the vhost: "+err.Error())
		return
	}
	if _, err := opts.Exec.Run(ctx, install.Cmd{Name: "systemctl", Args: []string{"reload", "nginx"}}); err != nil {
		report.Warnings = append(report.Warnings, "reload nginx: "+err.Error())
	}
}

func safeMNTarget(path string) bool {
	clean := filepath.Clean(path)
	if clean == "." || clean == string(filepath.Separator) || clean == "" {
		return false
	}
	switch clean {
	case "/etc", "/var", "/var/lib", "/var/www", "/usr", "/root", "/home":
		return false
	}
	return strings.Count(clean, string(filepath.Separator)) >= 3
}
