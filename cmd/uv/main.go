// Command termit-uv is the installer, agent and CLI for one Termit node.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/shogun-kub/termit/internal/i18n"
	"github.com/shogun-kub/termit/internal/uv/config"
	"github.com/shogun-kub/termit/internal/uv/install"
	"github.com/shogun-kub/termit/internal/uv/warp"
	"github.com/shogun-kub/termit/internal/version"
)

// Exit statuses. A caller script can rely on these.
const (
	// exitOK means the command did what was asked.
	exitOK = 0
	// exitFailure means it did not, and the message says why.
	exitFailure = 1
	// exitUsage means the command line was wrong.
	exitUsage = 2
	// exitDrift is what `termit-uv sync --check` returns when the node differs from the server's set.
	exitDrift = 4
)

// logLevel is shared by every command. The default keeps stdout readable; -v raises it.
var logLevel = new(slog.LevelVar)

// verboseFlag raises the log level as soon as it is parsed, so every command gets it without
// repeating itself.
type verboseFlag struct{}

func (verboseFlag) String() string   { return "false" }
func (verboseFlag) IsBoolFlag() bool { return true }
func (verboseFlag) Set(string) error {
	logLevel.Set(slog.LevelInfo)
	return nil
}

// pendingWork is what the installer does not do yet. It shrinks as milestones land, and a successful
// init says so instead of pretending the node is complete.
var pendingWork []string

func main() {
	logLevel.Set(slog.LevelWarn)
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: logLevel})))
	app := &application{
		stdout: os.Stdout,
		stderr: os.Stderr,
		now:    time.Now,
		exec:   install.OSExecutor{},
		http:   &http.Client{Timeout: 15 * time.Minute},
	}
	os.Exit(app.run(os.Args[1:]))
}

// application is the CLI with its dependencies made explicit, so a test can run commands without a
// host and without a network.
type application struct {
	stdout io.Writer
	stderr io.Writer
	now    func() time.Time
	exec   install.Executor
	http   *http.Client
	// warpHost is the machine WARP availability is judged on; nil means this one. Tests set it, so
	// their expectations do not change with whether the machine running them has /dev/net/tun.
	warpHost *warp.Host
	// euid answers "is this process root"; nil means os.Geteuid. Tests set it so a suite run as root
	// and a suite run as a normal user assert the same thing.
	euid func() int
	// in is the interactive menu's input; nil means os.Stdin.
	in io.Reader
	// executable is the binary the generated units run; empty means the running executable.
	executable string
	// configPath overrides the default configuration path; tests point it at a temporary directory so
	// the menu does not inspect the machine it runs on.
	configPath string
	// interactiveFn answers "may the menu open"; nil means "ask the terminal".
	interactiveFn func() bool
	// completeFn answers "is this node fully installed" for the wizard; nil means run the pipeline in
	// dry-run mode. Tests set it, because a complete node needs units and a certificate.
	completeFn func(*config.Config, string) (bool, error)
	// tr is the language the owner is spoken to in, once a command that speaks has resolved it.
	tr i18n.Translator
	// getenv reads the environment for the locale check; nil means os.Getenv. Tests set it, so the
	// language of a menu never depends on the machine that runs the suite.
	getenv func(string) string
	// convergeFn runs the freshly installed binary after an upgrade; nil means `exe init`. Tests set it,
	// so an upgrade test never starts a second process.
	convergeFn func(context.Context, string, []string) error
	// syncFn runs the freshly installed binary's sync after the converge; nil means `exe sync`. Tests
	// set it, so an upgrade test never starts a second process.
	syncFn func(context.Context, string, []string) error
}

// translator is the language of the current session. A command that never resolves one gets the
// default rather than an empty screen.
func (a *application) translator() i18n.Translator {
	if a.tr.Lang() == "" {
		return i18n.New(i18n.Console(i18n.Default, a.env))
	}
	return a.tr
}

// env reads one environment variable, through the seam tests use.
func (a *application) env(name string) string {
	if a.getenv != nil {
		return a.getenv(name)
	}
	return os.Getenv(name)
}

func (a *application) run(args []string) int {
	// On a terminal the bare binary is the menu; anywhere else it stays the usage text, so a script
	// that runs `uv` by mistake gets exit 2 and a short page, not a prompt waiting for input.
	if len(args) == 0 && a.interactive() {
		return a.runMenu(nil)
	}
	if len(args) == 0 {
		a.usage(a.stderr)
		return exitUsage
	}
	command, rest := args[0], args[1:]
	switch command {
	case "init":
		return a.runInit(rest)
	case "doctor":
		return a.runDoctor(rest)
	case "net":
		return a.runNet(rest)
	case "status":
		return a.runStatus(rest)
	case "uninstall":
		return a.runUninstall(rest)
	case "device":
		return a.runDevice(rest)
	case "renew-site":
		return a.runRenewSite(rest)
	case "renew-cert":
		return a.runRenewCert(rest)
	case "enroll":
		return a.runEnroll(rest)
	case "sync":
		return a.runSync(rest)
	case "agent":
		return a.runAgent(rest)
	case "unblock":
		return a.runUnblock(rest)
	case "upgrade":
		return a.runUpgrade(rest)
	case "migrate":
		return a.runMigrate(rest)
	case "agentkey":
		return a.runAgentKey(rest)
	case "uri":
		return a.runURI(rest)
	case "options":
		return a.runOptions(rest)
	case "wizard":
		return a.runWizard(rest)
	case "completion":
		return a.runCompletion(rest)
	case "version":
		fmt.Fprintln(a.stdout, version.String("termit-uv"))
		return exitOK
	case "help", "-h", "--help":
		a.usage(a.stdout)
		return exitOK
	case "warp":
		return a.runWarp(rest)
	case "warp-relay":
		return a.runWarpRelay(rest)
	case "firewall":
		return a.runFirewall(rest)
	case "bans":
		return a.runBans(rest)
	case "guard":
		return a.runGuard(rest)
	case "menu":
		// `menu --config <path>` inspects and acts on that node, like every other command.
		return a.runMenu(rest)
	default:
		fmt.Fprintf(a.stderr, "termit-uv: unknown command %q\n\n", command)
		a.usage(a.stderr)
		return exitUsage
	}
}

func (a *application) usage(w io.Writer) {
	fmt.Fprint(w, `termit-uv — Termit node installer, agent and CLI

Usage:
  termit-uv <command> [flags]

Commands:
  init         install and configure this node (idempotent)
  doctor       run pre-flight and health diagnostics
  net          sample the TCP counters and untangle a lossy path from a broken node
  status       show node state, identity and last install
  device       list, add or remove the owner's own devices
  renew-cert   renew the TLS certificate (--force to replace it)
  uri          print the vless:// URI for this node's own device
  options      render the owner's private page of client links and print its address
  wizard       walk through a first installation, remembering each answer
  renew-site   regenerate the decoy site and its nginx fragment
  enroll       register this node with the management server
  sync         reconcile the core with the server's peer set; --check reports drift
  agent        run the long-running node loop (the systemd service); --once runs one cycle
  unblock      ask the server to verify this node and lift a block
  upgrade      replace this node's binary with a published release, converge and sync
  migrate      move this node to a new domain (--relocate)
  agentkey     show the credential identity, or install a key a new home issued
  completion   write a bash or zsh completion script
  warp         show the egress, or change its mode (all, selected, off)
  warp-relay   the loopback relay in front of the MASQUE sidecar (its systemd unit runs this)
  firewall     the host firewall: status, on, off, confirm — off until you say otherwise
  bans         what the guard banned, and your own permanent blocks
  guard        the ban engine: status, or run it in the foreground
  uninstall    remove Termit from this node
  version      print build and protocol version
  menu         the interactive menu (what the bare command does on a terminal); --config given
               here is the node it inspects and acts on
  help         show this help

Exit status: 0 success, 1 failure, 2 usage error, 4 sync --check found drift.

Configuration lives in /etc/termit/uv/config.yaml and state in /var/lib/termit/uv/;
both paths are overridable in the configuration file, and the configuration path with
--config or TERMIT_UV_CONFIG. See docs/DESCRIPTION.md §5 for service ownership.
`)
}

// newFlagSet builds a flag set that prints the command's own usage on -h and on a bad flag.
func (a *application) newFlagSet(name, summary string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	fs.Var(verboseFlag{}, "v", "log every step at info level")
	fs.Var(verboseFlag{}, "verbose", "log every step at info level")
	fs.Usage = func() {
		fmt.Fprintf(a.stderr, "Usage: termit-uv %s [flags]\n\n%s\n\nFlags:\n", name, summary)
		fs.PrintDefaults()
	}
	return fs
}

// flagError maps a flag parse result to an exit status.
func (a *application) flagError(err error) int {
	if errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	return exitUsage
}

// configPathDefault is the path the agent uses when no flag overrides it.
func configPathDefault() string {
	if fromEnv := os.Getenv(config.PathEnv); fromEnv != "" {
		return fromEnv
	}
	return config.DefaultPath
}

// splitList parses a comma-separated flag value, ignoring blanks.
func splitList(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// loadConfig reads a configuration file that must exist and be valid.
func (a *application) loadConfig(path string) (*config.Config, error) {
	cfg, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	return cfg, nil
}

// installOptions wires an Installer for this host.
func (a *application) installOptions(cfg *config.Config, configPath string) install.Options {
	return install.Options{
		Config:     cfg,
		Exec:       a.exec,
		HTTP:       a.http,
		Logger:     slog.Default(),
		Now:        a.now,
		Version:    version.Version,
		ConfigPath: configPath,
		WarpHost:   a.warpHost,
	}
}

// warpClient builds the client the CLI's WARP commands share.
func (a *application) warpClient() warp.Client {
	client := warp.New(warpRunner{exec: a.exec})
	if a.warpHost != nil {
		client.Host = *a.warpHost
	}
	return client
}

// printSteps renders a step table.
func (a *application) printSteps(report *install.Report) {
	width := 0
	for _, step := range report.Steps {
		if len(step.Name) > width {
			width = len(step.Name)
		}
	}
	for _, step := range report.Steps {
		detail := step.Detail
		if step.Err != nil {
			detail = step.Err.Error()
		}
		line := fmt.Sprintf("  %-*s  %-7s", width, step.Name, step.Status)
		if detail != "" {
			line += "  " + detail
		}
		fmt.Fprintln(a.stdout, line)
	}
}

// printChecks renders a preflight table.
func (a *application) printChecks(checks []install.Check) {
	width := 0
	for _, check := range checks {
		if len(check.Name) > width {
			width = len(check.Name)
		}
	}
	for _, check := range checks {
		fmt.Fprintf(a.stdout, "  %-*s  %-4s  %s\n", width, check.Name, check.Status, check.Detail)
		if check.Hint != "" && check.Status != install.StatusOK {
			fmt.Fprintf(a.stdout, "  %-*s  %-4s  %s\n", width, "", "", check.Hint)
		}
	}
}

// summarizeChecks returns a one-line tally.
func summarizeChecks(checks []install.Check) string {
	counts := map[install.CheckStatus]int{}
	for _, check := range checks {
		counts[check.Status]++
	}
	parts := make([]string, 0, 4)
	for _, status := range []install.CheckStatus{install.StatusOK, install.StatusWarn, install.StatusFail, install.StatusSkip} {
		if counts[status] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[status], status))
		}
	}
	return strings.Join(parts, ", ")
}

// summarizeReport returns a one-line tally of a step run.
func summarizeReport(report *install.Report) string {
	counts := report.Counts()
	parts := make([]string, 0, 4)
	for _, status := range []string{"ok", "present", "planned", "failed"} {
		if counts[status] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[status], status))
		}
	}
	return strings.Join(parts, ", ")
}

// context returns the command context: a signal-aware one is not needed yet, but every call site
// already takes a context so adding it later is local.
func (a *application) context() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 30*time.Minute)
}
