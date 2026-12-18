package install

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime"
	"strings"
	"time"

	"github.com/shogun-kub/termit/internal/uv/config"
	"github.com/shogun-kub/termit/internal/uv/state"
	"github.com/shogun-kub/termit/internal/uv/warp"
)

// CheckResult is a step's answer to "is my effect already present?".
type CheckResult struct {
	// Satisfied means nothing needs to be done; a re-run of the step would be a no-op.
	Satisfied bool
	// Detail explains what was found, for the operator and for the journal.
	Detail string
}

// Step is one idempotent unit of installation.
type Step interface {
	// Name identifies the step in the journal, in --only/--skip and in the summary.
	Name() string
	// Check reports whether the step's effect is already in place.
	Check(ctx context.Context) (CheckResult, error)
	// Run produces the effect. It must be safe to call after a partial failure.
	Run(ctx context.Context) error
}

// Options configure an Installer. Only Config is required.
type Options struct {
	Config *config.Config
	Exec   Executor
	HTTP   *http.Client
	Logger *slog.Logger
	Now    func() time.Time
	// Version is the agent build that wrote this journal entry.
	Version string
	// Arch is the architecture of the target host; the host's own by default.
	Arch string
	// ConfigPath is the configuration file this run was started with. The renewal unit needs it: a
	// second process cannot guess which --config the installer used. Empty means the default path.
	ConfigPath string
	// Executable overrides the binary path written into the units; empty means os.Executable().
	Executable string
	// WarpHost overrides the platform facts the WARP step judges. Tests set it; production leaves it
	// nil so the real host decides.
	WarpHost *warp.Host
	// Registrar creates the WARP identity on the wireguard transport. The zero value talks to
	// Cloudflare; tests point its BaseURL at a local server.
	Registrar warp.Registrar
	// WarpProbe verifies that the tunnel carries traffic. Tests answer with a trace; production starts
	// the core as a temporary client.
	WarpProbe func(context.Context, *config.Config, *state.State) (warp.Trace, error)
}

// Installer runs the install steps in order and records them in the journal.
type Installer struct {
	cfg         *config.Config
	st          *state.State
	journal     *state.Journal
	journalPath string
	version     string
	env         *stepEnv
	steps       []Step
}

// New loads the node's state and journal and wires the steps. It never touches the host beyond
// reading its state file: everything that changes the host happens inside Run.
func New(opts Options) (*Installer, error) {
	if opts.Config == nil {
		return nil, errors.New("install: a configuration is required")
	}
	if err := opts.Config.Validate(); err != nil {
		return nil, err
	}
	cfg := opts.Config
	if opts.Exec == nil {
		opts.Exec = OSExecutor{}
	}
	if opts.HTTP == nil {
		opts.HTTP = &http.Client{Timeout: 15 * time.Minute}
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Arch == "" {
		opts.Arch = runtime.GOARCH
	}

	st, err := state.LoadInstalled(cfg.Paths.StatePath())
	switch {
	case errors.Is(err, state.ErrNotInstalled):
		st = state.New(cfg.Domain, opts.Now())
	case err != nil:
		return nil, err
	}
	if st.Domain != "" && st.Domain != cfg.Domain {
		return nil, fmt.Errorf(
			"state at %s belongs to domain %q, configuration says %q; run `termit-uv migrate` instead of reinstalling",
			cfg.Paths.StatePath(), st.Domain, cfg.Domain)
	}
	if st.Domain == "" {
		st.Domain = cfg.Domain
		st.Touch()
	}

	journal, err := state.LoadJournal(cfg.Paths.JournalPath())
	if err != nil {
		return nil, err
	}

	env := &stepEnv{
		cfg:        cfg,
		st:         st,
		statePath:  cfg.Paths.StatePath(),
		exec:       opts.Exec,
		http:       opts.HTTP,
		log:        opts.Logger,
		now:        opts.Now,
		arch:       opts.Arch,
		configPath: opts.ConfigPath,
		executable: opts.Executable,
		waitFor:    waitForLoopback,
	}
	if env.configPath == "" {
		env.configPath = cfg.Paths.ConfigFile
	}
	if opts.WarpHost != nil {
		env.warpHost = opts.WarpHost
	}
	env.registrar = opts.Registrar
	env.probeWarp = probeWarpEgress
	env.readyWait = 3 * time.Second
	if opts.WarpProbe != nil {
		env.probeWarp = opts.WarpProbe
	}
	// The transport's steps exist only when the transport does: an install that never enables it must
	// not report work it is not going to do, and the journal must not grow steps nobody asked for.
	steps := []Step{
		&preflightStep{env},
		&userStep{env},
		&dirsStep{env},
		&packagesStep{env},
		&colocationStep{e: env},
		&warpStep{env},
		&xrayStep{env},
	}
	if cfg.Hysteria != nil {
		steps = append(steps, &hysteriaBinStep{env})
	}
	if cfg.Warp.UsesUsque() {
		steps = append(steps, &usqueBinaryStep{env})
	}
	steps = append(steps,
		&identityStep{env},
		&decoyStep{env},
		&xrayConfigStep{env},
	)
	if cfg.Warp.UsesUsque() {
		steps = append(steps, &usqueRegisterStep{env})
	}
	steps = append(steps,
		&webStep{env},
		&unitsStep{env},
	)
	// The other direction of the switch: a node whose configuration no longer carries the block must end
	// up without the unit, the config and the binary, or `init` would converge only one way.
	if cfg.Hysteria == nil {
		steps = append(steps, &hysteriaOffStep{env})
	}
	if !cfg.Warp.UsesUsque() {
		steps = append(steps, &usqueOffStep{env})
	}
	steps = append(steps,
		&certificateStep{env},
	)
	// After the certificate, not before it: the transport config names tls.cert, and a trial start
	// against a file that does not exist yet fails with "tls.cert: stat ...: no such file or directory".
	// That made a clean install with the transport enabled fail before it had issued anything.
	if cfg.Hysteria != nil {
		steps = append(steps, &hysteriaConfigStep{env})
	}
	steps = append(steps,
		&startStep{env},
		&warpProbeStep{env},
	)
	return &Installer{
		cfg:         cfg,
		st:          st,
		journal:     journal,
		journalPath: cfg.Paths.JournalPath(),
		version:     opts.Version,
		env:         env,
		steps:       steps,
	}, nil
}

// Steps returns the pipeline in execution order.
func (i *Installer) Steps() []Step { return i.steps }

// State is the node's state, which steps update in place.
func (i *Installer) State() *state.State { return i.st }

// Journal is the install history.
func (i *Installer) Journal() *state.Journal { return i.journal }

// RunOptions select and shape one run.
type RunOptions struct {
	// Command names the run in the journal, for example "init".
	Command string
	// Only restricts the run to the named steps; empty means all of them.
	Only []string
	// Skip excludes the named steps.
	Skip []string
	// Force re-runs the named steps even when their Check reports the effect as present. It is what
	// `termit-uv renew-site` needs: the site is complete and must still be regenerated.
	Force []string
	// DryRun reports what would happen without touching the host and without journaling.
	DryRun bool
	// KeepGoing continues after a failing step. The report carries every error; later steps that
	// depend on the failed one will usually fail too.
	KeepGoing bool
}

// Warning is what a step returns when it cannot achieve its effect but the node is still a working node:
// a WARP registration Cloudflare refuses because the network cannot reach it, for instance. The run
// continues, the report says why, and the exit code stays success — an install that a blocked
// third-party service can fail is an install nobody can finish behind that block.
type Warning struct{ Reason string }

func (w *Warning) Error() string { return w.Reason }

// StepReport is the outcome of one step in one run.
type StepReport struct {
	Name     string
	Status   string
	Detail   string
	Err      error
	Duration time.Duration
}

// Report is the outcome of one run.
type Report struct {
	Started  time.Time
	Finished time.Time
	Steps    []StepReport
	Run      *state.Run
}

// Counts returns how many steps ended in each status.
func (r *Report) Counts() map[string]int {
	counts := make(map[string]int, 5)
	for _, step := range r.Steps {
		counts[step.Status]++
	}
	return counts
}

// Failed returns the steps that failed.
func (r *Report) Failed() []StepReport {
	var failed []StepReport
	for _, step := range r.Steps {
		if step.Err != nil {
			failed = append(failed, step)
		}
	}
	return failed
}

// Run executes the selected steps in order. A step whose Check reports satisfied is recorded as
// "present" and does nothing; that is what makes a re-run converge.
func (i *Installer) Run(ctx context.Context, opts RunOptions) (*Report, error) {
	steps, err := i.selectSteps(opts)
	if err != nil {
		return nil, err
	}
	started := i.env.now()
	report := &Report{Started: started}
	forced := make(map[string]bool, len(opts.Force))
	for _, name := range opts.Force {
		forced[name] = true
	}

	if opts.DryRun {
		for _, step := range steps {
			stepStarted := i.env.now()
			res, checkErr := step.Check(ctx)
			entry := StepReport{Name: step.Name(), Duration: i.env.now().Sub(stepStarted)}
			switch {
			case checkErr != nil:
				entry.Status = state.StepFailed
				entry.Err = checkErr
			case res.Satisfied && !forced[step.Name()]:
				entry.Status = state.StepPresent
				entry.Detail = res.Detail
			default:
				entry.Status = state.StepPlanned
				if res.Satisfied {
					entry.Detail = "would regenerate: " + res.Detail
				} else {
					entry.Detail = res.Detail
				}
			}
			report.Steps = append(report.Steps, entry)
		}
		report.Finished = i.env.now()
		return report, nil
	}

	run := i.journal.StartRun(started, i.version, opts.Command)
	report.Run = run
	if err := i.journal.Save(i.journalPath); err != nil {
		return nil, err
	}

	var failures []error
	for _, step := range steps {
		run.BeginStep(step.Name(), i.env.now())
		if err := i.journal.Save(i.journalPath); err != nil {
			return nil, err
		}
		stepStarted := i.env.now()

		res, checkErr := step.Check(ctx)
		if checkErr == nil && res.Satisfied && !forced[step.Name()] {
			report.Steps = append(report.Steps, StepReport{
				Name: step.Name(), Status: state.StepPresent, Detail: res.Detail,
				Duration: i.env.now().Sub(stepStarted),
			})
			run.FinishStep(step.Name(), state.StepPresent, res.Detail, i.env.now())
			if err := i.journal.Save(i.journalPath); err != nil {
				return nil, err
			}
			continue
		}
		if checkErr == nil {
			i.env.log.Info("running install step", "step", step.Name(), "reason", res.Detail)
		}

		runErr := checkErr
		if runErr == nil {
			i.env.forced = forced[step.Name()]
			runErr = step.Run(ctx)
			i.env.forced = false
		}
		if runErr == nil {
			runErr = i.env.saveState()
		}
		var warning *Warning
		stop := false
		switch {
		case errors.As(runErr, &warning):
			// Converged into a state the operator has to know about, not a failure: the node keeps
			// working with direct egress and the report says so.
			i.env.log.Warn("install step converged with a warning", "step", step.Name(), "reason", warning.Reason)
			report.Steps = append(report.Steps, StepReport{
				Name: step.Name(), Status: state.StepPresent, Detail: warning.Reason,
				Duration: i.env.now().Sub(stepStarted),
			})
			run.FinishStep(step.Name(), state.StepPresent, warning.Reason, i.env.now())
		case runErr != nil:
			report.Steps = append(report.Steps, StepReport{
				Name: step.Name(), Status: state.StepFailed, Err: runErr,
				Duration: i.env.now().Sub(stepStarted),
			})
			run.FinishStep(step.Name(), state.StepFailed, runErr.Error(), i.env.now())
			failures = append(failures, fmt.Errorf("%s: %w", step.Name(), runErr))
			stop = !opts.KeepGoing
		default:
			report.Steps = append(report.Steps, StepReport{
				Name: step.Name(), Status: state.StepOK, Duration: i.env.now().Sub(stepStarted),
			})
			run.FinishStep(step.Name(), state.StepOK, "", i.env.now())
		}
		if err := i.journal.Save(i.journalPath); err != nil {
			return nil, err
		}
		if stop {
			break
		}
	}

	report.Finished = i.env.now()
	if len(failures) > 0 {
		message := errors.Join(failures...)
		run.Finish(state.RunFailed, message.Error(), report.Finished)
		_ = i.journal.Save(i.journalPath)
		return report, message
	}
	run.Finish(state.RunOK, "", report.Finished)
	if err := i.journal.Save(i.journalPath); err != nil {
		return report, err
	}
	return report, nil
}

// selectSteps applies Only and Skip, rejecting names the pipeline does not know: a typo must not
// silently install something else.
func (i *Installer) selectSteps(opts RunOptions) ([]Step, error) {
	known := make(map[string]bool, len(i.steps))
	for _, step := range i.steps {
		known[step.Name()] = true
	}
	skip := make(map[string]bool, len(opts.Skip))
	for _, name := range opts.Skip {
		if !known[name] {
			return nil, fmt.Errorf("unknown step %q in --skip (steps: %s)", name, strings.Join(i.names(), ", "))
		}
		skip[name] = true
	}
	only := make(map[string]bool, len(opts.Only))
	for _, name := range opts.Only {
		if !known[name] {
			return nil, fmt.Errorf("unknown step %q in --only (steps: %s)", name, strings.Join(i.names(), ", "))
		}
		only[name] = true
	}
	for _, name := range opts.Force {
		if !known[name] {
			return nil, fmt.Errorf("unknown step %q in --force (steps: %s)", name, strings.Join(i.names(), ", "))
		}
	}

	var selected []Step
	for _, step := range i.steps {
		if skip[step.Name()] {
			continue
		}
		if len(only) > 0 && !only[step.Name()] {
			continue
		}
		selected = append(selected, step)
	}
	return selected, nil
}

func (i *Installer) names() []string {
	names := make([]string, 0, len(i.steps))
	for _, step := range i.steps {
		names = append(names, step.Name())
	}
	return names
}
