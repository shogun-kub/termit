package install

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shogun-kub/termit/internal/uv/config"
	"github.com/shogun-kub/termit/internal/uv/service"
	"github.com/shogun-kub/termit/internal/uv/state"
	"github.com/shogun-kub/termit/internal/uv/warp"
)

var engineNow = time.Date(2026, 11, 9, 15, 0, 0, 0, time.UTC)

// sandbox is a fake host: it tracks the user and the packages the steps created.
// skippedSteps counts the steps the suite never runs: preflight reports every host check, the
// certificate step talks to a CA, and the WARP step installs a package, none of which a unit test
// may do. The WARP step has its own tests with a fake executor.
const skippedSteps = 3

// presentOnAFreshNode counts the steps that report "already done" on a node that has none of the work:
// the egress probe, whose sandboxed core never becomes active, the two retire steps, which have
// nothing to retire because neither transport was ever enabled, and the co-location check, which
// finds no management server on this host.
const presentOnAFreshNode = 4

type sandbox struct {
	exec     *fakeExecutor
	user     bool
	packages bool
	aptFails bool
	active   map[string]bool
	// table is the node's firewall table, as the kernel would report it.
	table bool
}

func newSandbox() *sandbox {
	s := &sandbox{active: map[string]bool{}}
	s.exec = &fakeExecutor{handler: func(cmd Cmd) (Result, error) {
		switch cmd.Name {
		case "id":
			if s.user {
				return okResult("999\n")
			}
			return failedResult(cmd, 1, "")
		case "useradd":
			s.user = true
			return okResult("")
		case "dpkg-query":
			if s.packages {
				return okResult("install ok installed\n")
			}
			return failedResult(cmd, 1, "")
		case "apt-get":
			if s.aptFails {
				return failedResult(cmd, 100, "E: Unable to fetch some archives")
			}
			s.packages = true
			return okResult("")
		case "timedatectl":
			return okResult("yes")
		case "ss":
			return okResult("")
		case "systemctl":
			return s.systemctl(cmd)
		case "nginx", "chown", "usermod":
			return okResult("")
		case "nft":
			return s.nft(cmd)
		case "userdel":
			s.user = false
			return okResult("")
		}
		if len(cmd.Args) > 0 && (cmd.Args[0] == "version" || cmd.Args[0] == "run" || cmd.Args[0] == "api") {
			if cmd.Args[0] == "version" {
				return okResult("Xray 26.11.9 (Xray, Penetrates Everything.) abcdef (go1.27.3 linux/amd64)\n")
			}
			return okResult("")
		}
		return failedResult(cmd, 127, "unexpected command "+cmd.String())
	}}
	return s
}

// systemctl answers like a host where nothing has been started yet, and remembers what starts.
func (s *sandbox) systemctl(cmd Cmd) (Result, error) {
	if len(cmd.Args) == 0 {
		return okResult("")
	}
	unit := cmd.Args[len(cmd.Args)-1]
	unit = strings.TrimPrefix(unit, "--quiet")
	switch cmd.Args[0] {
	case "is-active":
		for _, arg := range cmd.Args[1:] {
			if arg != "--quiet" {
				unit = arg
				break
			}
		}
		if s.active[unit] {
			return okResult("active\n")
		}
		return failedResult(cmd, 3, "inactive\n")
	case "enable", "start", "restart", "reload-or-restart":
		for _, arg := range cmd.Args[1:] {
			if arg != "--now" && arg != "--quiet" {
				s.active[arg] = true
			}
		}
		return okResult("")
	case "daemon-reload", "reload":
		return okResult("")
	}
	return okResult("")
}

// testConfig is a configuration whose paths all live under one temporary tree.
func testConfig(t *testing.T) *config.Config {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Domain = "node.example.com"
	// These tests skip the WARP step, so the node must not need a WARP identity to generate the core
	// config: that is what the proxy transport means. The wireguard pipeline has its own test.
	cfg.Warp.Transport = config.WarpTransportProxy
	cfg.Paths.ConfigDir = filepath.Join(dir, "etc")
	cfg.Paths.StateDir = filepath.Join(dir, "var")
	cfg.Paths.CertDir = filepath.Join(cfg.Paths.StateDir, "certs")
	cfg.Paths.ACMEWebroot = filepath.Join(cfg.Paths.StateDir, "acme")
	cfg.Paths.SiteDir = filepath.Join(cfg.Paths.StateDir, "site")
	cfg.Paths.BinDir = filepath.Join(dir, "sbin")
	cfg.Paths.XrayConfig = filepath.Join(cfg.Paths.ConfigDir, "xray.json")
	cfg.Paths.HysteriaConfig = filepath.Join(cfg.Paths.ConfigDir, "hysteria.yaml")
	cfg.Paths.NginxSite = filepath.Join(dir, "nginx", "sites-available", "termit.conf")
	cfg.Paths.SitesEnabled = filepath.Join(dir, "nginx", "sites-enabled", "termit.conf")
	cfg.Paths.UnitDir = filepath.Join(dir, "systemd")
	cfg.Paths.NginxDropIn = filepath.Join(cfg.Paths.UnitDir, "nginx.service.d", "termit.conf")
	cfg.Paths.DecoySnippet = filepath.Join(cfg.Paths.StateDir, "nginx", "decoy.conf")
	cfg.Paths.AccessLog = filepath.Join(dir, "log", "access.log")
	cfg.Paths.ErrorLog = filepath.Join(dir, "log", "error.log")

	// A local release directory, so the test never touches the network.
	archive := buildZip(t, []zipEntry{{name: "xray", body: "#!/bin/sh\nexit 0\n", mode: 0o755}})
	releaseDir := filepath.Join(dir, "release", "v"+cfg.Xray.Version)
	if err := os.MkdirAll(releaseDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(releaseDir, "Xray-linux-64.zip"), archive, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	cfg.Xray.DownloadBase = filepath.Join(dir, "release")
	cfg.Xray.SHA256 = map[string]string{"amd64": digestOf(archive)}
	return cfg
}

// newTestInstaller builds an installer whose host is declared, not measured.
//
// The WARP step asks the machine whether it has /dev/net/tun. Left real, these tests pass on the
// developer's Windows box and fail on a Linux runner that has the device — which is exactly how this
// suite first reached CI. The step that needs a runnable WARP is tested in warp_test.go, with its own
// host and a scripted executor.
func newTestInstaller(t *testing.T, cfg *config.Config, sb *sandbox) *Installer {
	t.Helper()
	installer, err := New(Options{
		Config:   cfg,
		Exec:     sb.exec,
		Logger:   slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{})),
		Now:      func() time.Time { return engineNow },
		Version:  "test",
		Arch:     "amd64",
		WarpHost: &warp.Host{GOOS: "windows", GOARCH: "amd64"},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	// This suite may run on a machine that also hosts a management server (the lab MN): point the
	// colocation step at a path inside the test tree that cannot exist, so a test never reads or
	// rewrites /etc/termit/mn/config.yaml.
	for _, step := range installer.steps {
		if colocation, ok := step.(*colocationStep); ok {
			colocation.configPath = filepath.Join(cfg.Paths.ConfigDir, "no-management-server.yaml")
		}
	}
	return installer
}

func TestEngineInstallsAndReusesState(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t)
	sb := newSandbox()
	ctx := context.Background()

	first := newTestInstaller(t, cfg, sb)
	report, err := first.Run(ctx, RunOptions{Command: "init", Skip: []string{"preflight", "certificate", "warp"}})
	if err != nil {
		t.Fatalf("Run: %v\n%+v", err, report)
	}
	// The egress probe is the one step the sandbox reports as present: its core never becomes active, so
	// there is no tunnel to verify and it says so instead of running.
	if counts := report.Counts(); counts[state.StepOK] != len(first.Steps())-skippedSteps-presentOnAFreshNode {
		t.Fatalf("first run counts = %v, want every step after preflight to be ok: %+v", counts, report.Steps)
	}

	node := first.State()
	if !node.Installed() {
		t.Error("state has no identity after install")
	}
	if node.Xray.Version != cfg.Xray.Version || node.Xray.SHA256 == "" {
		t.Errorf("core not recorded: %+v", node.Xray)
	}
	if _, err := os.Stat(cfg.Paths.XrayBinary()); err != nil {
		t.Errorf("core binary missing: %v", err)
	}
	if !node.HasPath(serviceUser) {
		t.Error("manifest does not record the service user")
	}
	if !node.HasPath(cfg.Paths.XrayBinary()) {
		t.Error("manifest does not record the installed core")
	}
	if node.Decoy.Digest == "" {
		t.Error("state does not record the decoy digest")
	}
	index, err := os.ReadFile(filepath.Join(cfg.Paths.SiteDir, "index.html"))
	if err != nil {
		t.Fatalf("read the generated site: %v", err)
	}
	if !strings.Contains(string(index), "<form") {
		t.Error("generated page has no sign-in form")
	}
	// The agent re-renders the subscription page into the site after a sync, and its unit runs with
	// ProtectSystem=strict: a site the unit cannot write is a page that never gets updated, which is
	// the EROFS warning the production nodes logged on every cycle.
	agentUnit, err := os.ReadFile(filepath.Join(cfg.Paths.UnitDir, service.AgentUnitName))
	if err != nil {
		t.Fatalf("read the agent unit: %v", err)
	}
	if !strings.Contains(string(agentUnit), cfg.Paths.SiteDir) {
		t.Errorf("the agent unit does not let the agent write %s:\n%s", cfg.Paths.SiteDir, agentUnit)
	}
	snippet, err := os.ReadFile(cfg.Paths.DecoySnippet)
	if err != nil {
		t.Fatalf("read the nginx fragment: %v", err)
	}
	if !strings.Contains(string(snippet), "location = /") {
		t.Errorf("nginx fragment has no location block:\n%s", snippet)
	}
	if !node.HasPath(cfg.Paths.DecoySnippet) {
		t.Error("manifest does not record the nginx fragment")
	}
	identity := node.Identity.SelfUUID
	if identity == "" || node.Decoy.Seed == "" {
		t.Fatalf("identity incomplete: %+v", node)
	}

	statePath := cfg.Paths.StatePath()
	before, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}

	second := newTestInstaller(t, cfg, sb)
	secondReport, err := second.Run(ctx, RunOptions{Command: "init", Skip: []string{"preflight", "certificate", "warp"}})
	if err != nil {
		t.Fatalf("second Run: %v", err)
	}
	// Every generated artifact is present; `start` alone runs, because it restarts the agent so a
	// replaced binary or unit takes effect. That restart is the upgrade, not a loss of idempotency.
	if counts := secondReport.Counts(); counts[state.StepPresent] != len(second.Steps())-skippedSteps-1 ||
		counts[state.StepOK] != 1 {
		t.Fatalf("second run counts = %v, want every step after preflight present except start: %+v", counts, secondReport.Steps)
	}
	if second.State().Identity.SelfUUID != identity {
		t.Error("a re-run regenerated the identity")
	}
	after, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(before) != string(after) {
		t.Error("a no-op re-run rewrote the state file")
	}
}

func TestEngineResumesAfterFailure(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t)
	sb := newSandbox()
	sb.aptFails = true
	ctx := context.Background()

	failing := newTestInstaller(t, cfg, sb)
	report, err := failing.Run(ctx, RunOptions{Command: "init", Skip: []string{"preflight", "certificate", "warp"}})
	if err == nil {
		t.Fatal("Run succeeded even though apt failed")
	}
	if !strings.Contains(err.Error(), "packages") {
		t.Errorf("error %q does not name the failing step", err)
	}
	failed := report.Counts()[state.StepFailed]

	if failed != 1 {
		t.Errorf("failed steps = %d, want 1: %+v", failed, report.Steps)
	}
	if failing.State().Installed() {
		t.Error("a failed install should not have generated an identity")
	}
	if !sb.user {
		t.Error("steps before the failure should have run")
	}

	sb.aptFails = false
	resumed := newTestInstaller(t, cfg, sb)
	resumeReport, err := resumed.Run(ctx, RunOptions{Command: "init", Skip: []string{"preflight", "certificate", "warp"}})
	if err != nil {
		t.Fatalf("resume Run: %v", err)
	}
	counts := resumeReport.Counts()
	// Seven now: the two steps before the failure, the co-location check (no management server on this
	// host), the egress probe, which the fake sandbox reports as skipped because its core is never
	// active, and the two transport retire steps, which find nothing.
	if counts[state.StepPresent] != 6 || counts[state.StepOK] != len(resumed.Steps())-skippedSteps-6 {
		t.Errorf("resume counts = %v, want the two steps before the failure present and the rest ok: %+v", counts, resumeReport.Steps)
	}
	if !resumed.State().Installed() {
		t.Error("resumed install has no identity")
	}
}

func TestEngineDryRunTouchesNothing(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t)
	sb := newSandbox()

	installer := newTestInstaller(t, cfg, sb)
	report, err := installer.Run(context.Background(), RunOptions{DryRun: true, Skip: []string{"preflight", "certificate", "warp"}})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if counts := report.Counts(); counts[state.StepPlanned] != len(installer.Steps())-skippedSteps-presentOnAFreshNode {
		t.Errorf("dry run counts = %v, want every step but the egress probe planned: %+v", counts, report.Steps)
	}
	if _, err := os.Stat(cfg.Paths.StateDir); !os.IsNotExist(err) {
		t.Errorf("dry run created %s", cfg.Paths.StateDir)
	}
	if _, err := os.Stat(cfg.Paths.JournalPath()); !os.IsNotExist(err) {
		t.Errorf("dry run wrote a journal at %s", cfg.Paths.JournalPath())
	}
	if sb.user {
		t.Error("dry run created a user")
	}
}

func TestEngineRejectsUnknownStep(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t)
	installer := newTestInstaller(t, cfg, newSandbox())
	if _, err := installer.Run(context.Background(), RunOptions{Only: []string{"nope"}}); err == nil {
		t.Fatal("an unknown --only step was accepted")
	}
	if _, err := installer.Run(context.Background(), RunOptions{Skip: []string{"nope"}}); err == nil {
		t.Fatal("an unknown --skip step was accepted")
	}
}

func TestNewRejectsDomainChange(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t)
	sb := newSandbox()
	installer := newTestInstaller(t, cfg, sb)
	if _, err := installer.Run(context.Background(), RunOptions{Skip: []string{"preflight", "certificate", "warp"}}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	other := *cfg
	other.Domain = "other.example.com"
	_, err := New(Options{
		Config: &other,
		Exec:   sb.exec,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:    func() time.Time { return engineNow },
		Arch:   "amd64",
	})
	if err == nil || !strings.Contains(err.Error(), "termit-uv migrate") {
		t.Fatalf("New error = %v, want a migrate hint", err)
	}
}

func TestEngineJournalRecordsRun(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t)
	installer := newTestInstaller(t, cfg, newSandbox())
	if _, err := installer.Run(context.Background(), RunOptions{Command: "init", Skip: []string{"preflight", "certificate", "warp"}}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	journal, err := state.LoadJournal(cfg.Paths.JournalPath())
	if err != nil {
		t.Fatalf("LoadJournal: %v", err)
	}
	last := journal.Last()
	if last == nil || last.Result != state.RunOK {
		t.Fatalf("journal last run = %+v", last)
	}
	if last.Command != "init" || last.Version != "test" {
		t.Errorf("journal run identity = %+v", last)
	}
	if want := len(installer.Steps()) - skippedSteps; len(last.Steps) != want {
		t.Errorf("journal recorded %d steps, want %d: %+v", len(last.Steps), want, last.Steps)
	}
}

// nft answers the two questions the firewall code asks: is the table there, and destroy it.
func (s *sandbox) nft(cmd Cmd) (Result, error) {
	args := strings.Join(cmd.Args, " ")
	switch {
	case strings.Contains(args, "-j list tables"):
		body := `{"nftables": [{"metainfo": {"version": "1.1.3"}}`
		if s.table {
			body += `, {"table": {"family": "inet", "name": "termit_uv"}}`
		}
		return okResult(body + "]}")
	case strings.Contains(args, "-j list table"), strings.Contains(args, "-j list set"):
		return okResult(`{"nftables": []}`)
	case strings.HasSuffix(args, "-f -"):
		if strings.Contains(cmd.Stdin, "destroy table") {
			s.table = false
		}
		return okResult("")
	}
	return okResult("")
}

// TestTheTransportConfigFollowsTheCertificate pins the order a clean install paid for: the transport
// config names tls.cert, and the transport reads its whole file before it listens, so the trial start
// fails with "tls.cert: stat ...: no such file or directory" while the certificate is still missing.
// The step has to run after the one that issues it, not only when the operator re-runs init.
func TestTheTransportConfigFollowsTheCertificate(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t)
	cfg.Hysteria = &config.Hysteria{}
	installer := newTestInstaller(t, cfg, newSandbox())

	index := map[string]int{}
	for i, step := range installer.Steps() {
		index[step.Name()] = i
	}
	certificate, ok := index["certificate"]
	if !ok {
		t.Fatalf("no certificate step: %v", index)
	}
	transport, ok := index["hysteria-config"]
	if !ok {
		t.Fatalf("no transport config step with the transport enabled: %v", index)
	}
	if transport < certificate {
		t.Fatalf("the transport config runs at %d, the certificate at %d: a fresh install fails on the "+
			"transport's missing certificate", transport, certificate)
	}
}
