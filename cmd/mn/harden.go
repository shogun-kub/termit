package main

import (
	"context"
	"fmt"
	"io"
	"net/netip"
	"time"

	"github.com/shogun-kub/termit/internal/colocated"
	"github.com/shogun-kub/termit/internal/firewall"
	"github.com/shogun-kub/termit/internal/hardencmd"
	"github.com/shogun-kub/termit/internal/mn/config"
	uvconfig "github.com/shogun-kub/termit/internal/uv/config"
	"github.com/shogun-kub/termit/internal/uv/install"
)

// The server's unit names. Its units come from the package in deploy/systemd, not from a renderer: the
// server is deployed as a package, and a binary that rewrites its own units is a binary that can break a
// host nobody is watching. `firewall on` therefore refuses to run until the rollback timer is installed.
const (
	serverGuardUnitName      = "termit-mn-guard.service"
	serverBlocklistUnitName  = "termit-mn-blocklist.service"
	serverBlocklistTimerName = "termit-mn-blocklist.timer"
	serverRollbackUnitName   = "termit-mn-firewall-rollback.service"
	serverRollbackTimerName  = "termit-mn-firewall-rollback.timer"
	serverConfigPath         = "/etc/termit/mn/config.yaml"
)

// mnHarden is the server's half of the shared security commands.
type mnHarden struct {
	exec install.Executor
	now  func() time.Time
	root func() bool
	// colocated reports whether a node is installed on this host too. Tests set it so the machine
	// running the suite cannot change the answer.
	colocated func() bool
}

func (h *mnHarden) isColocated() bool {
	if h.colocated != nil {
		return h.colocated()
	}
	return colocated.UVInstalled()
}

func (*mnHarden) Name() string { return "termit-mn" }

func (*mnHarden) Table() (string, []int) { return firewall.ServerTable, firewall.ServerPorts }

// SharedTable is the table the server's guard and ban commands use. On a combined host the node's
// inet termit_uv table is the single owner of the input hook, so both guards and both ban commands
// write into its sets; the server's own table is never created there.
func (h *mnHarden) SharedTable() (string, []int) {
	if h.isColocated() {
		return firewall.NodeTable, firewall.NodePorts
	}
	return firewall.ServerTable, firewall.ServerPorts
}

func (*mnHarden) Units() hardencmd.Units {
	return hardencmd.Units{
		Guard:          serverGuardUnitName,
		Blocklist:      serverBlocklistUnitName,
		BlocklistTimer: serverBlocklistTimerName,
		Rollback:       serverRollbackUnitName,
		RollbackTimer:  serverRollbackTimerName,
	}
}

// Open loads the server's configuration. The server is its own web server: it writes every refused
// request to the failure log, and the guard reads that file with the same parser it uses for a node's
// nginx log, so a path scanner and a token guesser meet the same ladder here.
func (h *mnHarden) Open(path string) (*hardencmd.Component, error) {
	cfg, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	component := &hardencmd.Component{
		Security:   &cfg.Security,
		ConfigPath: path,
		Paths: hardencmd.Paths{
			Firewall:  cfg.FirewallPath(),
			Bans:      cfg.BansPath(),
			Blocklist: cfg.BlocklistPath(),
		},
		AccessLog: cfg.FailuresPath(),
		// The built-in ranges are the whole protected set on the server: it has no management server of its
		// own to keep reachable, and ssh_from is already part of that set.
		Never: nil,
	}
	if h.isColocated() {
		component.SharedBans = []string{uvBansPath()}
		// The node's ssh_from networks are the operator's way in; a ban on this shared table must
		// never cut them either.
		var protected []netip.Prefix
		if nodeCfg, err := uvconfig.Load(colocated.UVConfigPath); err == nil {
			if prefixes, err := firewall.Prefixes(nodeCfg.Security.Firewall.SSHFrom); err == nil {
				protected = prefixes
			}
		}
		if len(protected) > 0 {
			component.Never = func(context.Context) []netip.Prefix { return protected }
		}
	}
	return component, nil
}

func uvBansPath() string {
	if cfg, err := uvconfig.Load(colocated.UVConfigPath); err == nil {
		return cfg.Paths.BansPath()
	}
	return colocated.UVBansPath
}

// refuseFirewallOn is the one-host firewall rule: on a combined box the node's inet termit_uv
// table owns the input hook and the server refuses to apply a second table.
func (h *mnHarden) refuseFirewallOn() string {
	if !h.isColocated() {
		return ""
	}
	return "this host also runs a node: inet " + firewall.NodeTable + " is the single firewall owner; " +
		"run `termit-uv firewall on` instead"
}

// env is the shared command's view of this process.
func (h *mnHarden) env(stdout, stderr io.Writer) *hardencmd.Env {
	return &hardencmd.Env{
		Target:           h,
		ConfigPath:       serverConfigPath,
		Stdout:           stdout,
		Stderr:           stderr,
		Exec:             h.exec,
		Now:              h.now,
		Root:             h.root,
		Rollback:         h.rollback,
		RefuseFirewallOn: h.refuseFirewallOn,
	}
}

// rollback is the server's confirm-or-remove timer: the pair is installed by the package, so Arm can only
// restart it and Disarm can only stop it. Arm failing is the safe outcome — an apply with no way back is
// worse than a refused command.
func (h *mnHarden) rollback(*hardencmd.Component) hardencmd.Rollback {
	return staticRollback{exec: h.exec, timer: serverRollbackTimerName}
}

// staticRollback starts and stops a unit that is already installed.
type staticRollback struct {
	exec  install.Executor
	timer string
}

func (r staticRollback) Arm(ctx context.Context) error {
	if _, err := r.exec.Run(ctx, install.Cmd{Name: "systemctl", Args: []string{"restart", r.timer}}); err != nil {
		return fmt.Errorf("%s is not installed: install the units from deploy/systemd before applying the table (%w)", r.timer, err)
	}
	return nil
}

func (r staticRollback) Disarm(ctx context.Context) error {
	_, _ = r.exec.Run(ctx, install.Cmd{Name: "systemctl", Args: []string{"disable", "--now", r.timer}})
	return nil
}
