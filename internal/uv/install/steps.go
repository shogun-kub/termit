package install

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/shogun-kub/termit/internal/uv/config"
	"github.com/shogun-kub/termit/internal/uv/service"
	"github.com/shogun-kub/termit/internal/uv/state"
	"github.com/shogun-kub/termit/internal/uv/warp"
)

// serviceUser owns the proxy core. It exists so Xray does not run as root: it listens on a loopback
// port and needs no capability.
const serviceUser = "termit"

// transportUser runs the QUIC transport. It is a second account because that process reads the
// certificate's private key and the core must not be able to: the key is group-readable for this user
// only. It joins the core's group so it can traverse the state directory to reach the certificate.
const transportUser = "termit-hy"

// aptEnv keeps a package install from asking anything.
var aptEnv = []string{
	"DEBIAN_FRONTEND=noninteractive",
	"APT_LISTCHANGES_FRONTEND=none",
}

// requiredPackages are the only packages Termit installs. nginx terminates TLS and serves both the
// decoy and the proxy path; ca-certificates lets ACME verify the CA's own chain.
// curl is here for the WARP step's apt-repository setup: the key for Cloudflare's repository is
// fetched with it, and a minimal Debian image does not ship curl.
var requiredPackages = []string{"nginx", "ca-certificates", "curl"}

// warpPackage is installed by the warp step, not by the packages step: only a host that can run
// WARP and is asked to should get the WARP client, while the packages step runs on every host.
// It is part of the declared dependency set all the same, from Cloudflare's signed apt repository.
const warpPackage = "cloudflare-warp"

// aptRefresh is how long an apt index is considered current before `termit-uv init` updates it again.
const aptRefresh = 6 * time.Hour

// stepEnv is the shared state every step works with.
type stepEnv struct {
	cfg       *config.Config
	st        *state.State
	statePath string
	exec      Executor
	http      *http.Client
	log       *slog.Logger
	now       func() time.Time
	arch      string
	// configPath is the file this run was started with; executable is the binary the units run.
	configPath string
	executable string
	// warpHost overrides the platform facts the WARP step judges; tests set it, production leaves it
	// nil so the real host is checked.
	warpHost *warp.Host
	// registrar creates the WARP identity on the wireguard transport. The zero value talks to
	// Cloudflare; a test points its BaseURL at a local server.
	registrar warp.Registrar
	// probeWarp verifies that the tunnel carries traffic. It is a seam because the real one starts the
	// core; tests answer with a trace.
	probeWarp func(context.Context, *config.Config, *state.State) (warp.Trace, error)
	// readyWait bounds how long the egress probe waits for the MASQUE relay to listen. The start step
	// enabled it a moment earlier, and a probe before it listens goes through the balancer's fallback,
	// which reports the node's own address as the exit. Zero means a single attempt.
	readyWait time.Duration
	// forced is true while a step that the run explicitly forced is executing. A step whose Run is
	// not idempotent (renewing a certificate) needs to know the difference between "converge" and
	// "do it again".
	forced bool
	// waitFor waits until a co-located management server answers on its loopback address. Tests set
	// it to a no-op so a fake host does not need a listener.
	waitFor func(ctx context.Context, addr string) error
}

// binaryPath is the Termit binary the generated units run. It defaults to the running executable, so
// a node renews its certificate with the same build that installed it.
func (e *stepEnv) binaryPath() (string, error) {
	if e.executable != "" {
		return e.executable, nil
	}
	path, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("find the running binary: %w", err)
	}
	return path, nil
}

// saveState persists the state if a step changed it.
func (e *stepEnv) saveState() error {
	if !e.st.Dirty() {
		return nil
	}
	return e.st.SaveAt(e.statePath, e.now())
}

// dirs are the directories the agent owns, with the mode each must have.
type dir struct {
	path string
	mode os.FileMode
}

func (e *stepEnv) dirs() []dir {
	certMode := os.FileMode(0o700)
	if e.cfg.Hysteria != nil {
		// The transport reads the certificate's private key, and the core must not: the directory
		// belongs to the transport's group, so the core's user cannot even list it.
		certMode = 0o750
	}
	return []dir{
		{e.cfg.Paths.ConfigDir, 0o750},
		// The parent of the state directory is traversable by the service group, which both the core's
		// user and the transport's use: without it a non-root process cannot reach what it was given.
		{filepath.Dir(e.cfg.Paths.StateDir), 0o750},
		{e.cfg.Paths.StateDir, 0o750},
		{e.cfg.Paths.CertDir, certMode},
		{e.cfg.Paths.ACMEWebroot, 0o755},
		{e.cfg.Paths.SiteDir, 0o755},
		{e.cfg.Paths.BinDir, 0o755},
	}
}

// preflightStep runs the host checks before anything is written. It never reports itself as
// satisfied: the host can change between runs, and the checks are cheap.
type preflightStep struct{ e *stepEnv }

func (*preflightStep) Name() string { return "preflight" }

func (*preflightStep) Check(context.Context) (CheckResult, error) {
	return CheckResult{Detail: "host checks run on every install"}, nil
}

func (s *preflightStep) Run(ctx context.Context) error {
	report := RunPreflight(ctx, PreflightOptions{
		Config: s.e.cfg,
		Exec:   s.e.exec,
		HTTP:   s.e.http,
		Arch:   s.e.arch,
		Now:    s.e.now,
	})
	for _, warning := range report.Warnings() {
		s.e.log.Debug("preflight warning", "check", warning.Name, "detail", warning.Detail, "hint", warning.Hint)
	}
	failures := report.Failures()
	if len(failures) == 0 {
		return nil
	}
	parts := make([]string, 0, len(failures))
	for _, failure := range failures {
		part := failure.Name + ": " + failure.Detail
		if failure.Hint != "" {
			part += " (" + failure.Hint + ")"
		}
		parts = append(parts, part)
	}
	return fmt.Errorf("preflight failed: %s", strings.Join(parts, "; "))
}

// userStep creates the unprivileged account the proxy core runs as.
type userStep struct{ e *stepEnv }

func (*userStep) Name() string { return "user" }

func (s *userStep) Check(ctx context.Context) (CheckResult, error) {
	var missing []string
	for _, user := range s.e.serviceUsers() {
		_, err := s.e.exec.Run(ctx, Cmd{Name: "id", Args: []string{"-u", user}})
		switch {
		case err == nil:
		case exitCode(err) == 1 || notFound(err):
			missing = append(missing, user)
		default:
			return CheckResult{}, fmt.Errorf("query user %s: %w", user, err)
		}
	}
	if len(missing) > 0 {
		return CheckResult{Detail: "system user " + strings.Join(missing, ", ") + " does not exist"}, nil
	}
	return CheckResult{Satisfied: true, Detail: "system users " + strings.Join(s.e.serviceUsers(), ", ")}, nil
}

func (s *userStep) Run(ctx context.Context) error {
	for _, user := range s.e.serviceUsers() {
		if _, err := s.e.exec.Run(ctx, Cmd{Name: "id", Args: []string{"-u", user}}); err == nil {
			continue
		}
		_, err := s.e.exec.Run(ctx, Cmd{Name: "useradd", Args: []string{
			"--system",
			"--no-create-home",
			"--home-dir", "/nonexistent",
			"--shell", "/usr/sbin/nologin",
			"--user-group",
			user,
		}})
		if err != nil {
			return fmt.Errorf("create user %s: %w", user, err)
		}
		s.e.st.AddPath(user, state.KindUser, "user", s.e.now())
	}
	// The transports reach the certificate and the sidecar's device file through directories that belong
	// to the core's group: without the membership they cannot traverse the path.
	var transports []string
	if s.e.cfg.Hysteria != nil {
		transports = append(transports, transportUser)
	}
	if s.e.cfg.Warp.UsesUsque() {
		transports = append(transports, service.UsqueUser)
	}
	for _, user := range transports {
		if _, err := s.e.exec.Run(ctx, Cmd{Name: "usermod", Args: []string{"-a", "-G", serviceUser, user}}); err != nil {
			return fmt.Errorf("add %s to group %s: %w", user, serviceUser, err)
		}
	}
	return nil
}

// serviceUsers are the accounts a node needs: the core's, and a transport's when it is enabled.
func (e *stepEnv) serviceUsers() []string {
	users := []string{serviceUser}
	if e.cfg.Hysteria != nil {
		users = append(users, transportUser)
	}
	if e.cfg.Warp.UsesUsque() {
		users = append(users, service.UsqueUser)
	}
	return users
}

// dirsStep creates the agent's directories with the modes the safety rules require.
type dirsStep struct{ e *stepEnv }

func (*dirsStep) Name() string { return "dirs" }

func (s *dirsStep) Check(ctx context.Context) (CheckResult, error) {
	var missing []string
	for _, d := range s.e.dirs() {
		info, err := os.Stat(d.path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			missing = append(missing, d.path)
			continue
		case err != nil:
			return CheckResult{}, fmt.Errorf("stat %s: %w", d.path, err)
		case !info.IsDir():
			return CheckResult{}, fmt.Errorf("%s exists but is not a directory", d.path)
		}
		// Ownership and mode are part of the effect: a directory that exists but cannot be entered by
		// the process it was made for is a failure nobody sees until that process starts.
		if chmodIsReal && info.Mode().Perm() != d.mode {
			missing = append(missing, fmt.Sprintf("%s has mode %04o, want %04o", d.path, info.Mode().Perm(), d.mode))
			continue
		}
		if group := s.e.dirGroup(d.path); group != "" {
			if actual, ok := s.groupOwner(ctx, d.path); ok && actual != group {
				missing = append(missing, d.path+" belongs to group "+actual+", want "+group)
			}
		}
	}
	if len(missing) > 0 {
		return CheckResult{Detail: "missing: " + strings.Join(missing, ", ")}, nil
	}
	return CheckResult{Satisfied: true, Detail: "all directories exist"}, nil
}

func (s *dirsStep) Run(ctx context.Context) error {
	for _, d := range s.e.dirs() {
		if err := os.MkdirAll(d.path, d.mode); err != nil {
			return fmt.Errorf("create %s: %w", d.path, err)
		}
		// MkdirAll applies the process umask, so the mode is set explicitly afterwards.
		if err := os.Chmod(d.path, d.mode); err != nil {
			return fmt.Errorf("chmod %s: %w", d.path, err)
		}
		if d.path == s.e.cfg.Paths.ConfigDir {
			if err := s.allowServiceUser(ctx, d.path); err != nil {
				return err
			}
		}
		if group := s.e.dirGroup(d.path); group != "" {
			if _, err := s.e.exec.Run(ctx, Cmd{Name: "chown", Args: []string{"root:" + group, d.path}}); err != nil {
				return fmt.Errorf("give %s to root:%s: %w", d.path, group, err)
			}
		}
		s.e.st.AddPath(d.path, state.KindDir, "dirs", s.e.now())
	}
	return nil
}

// dirGroup is the group a directory must belong to, or "" when the distribution's default is fine. The
// trailing two are the transport's: it reads the certificate, and the core must not, so `certs` belongs
// to the transport's group and the state directory stays traversable for both.
func (e *stepEnv) dirGroup(path string) string {
	switch path {
	case e.cfg.Paths.ConfigDir, filepath.Dir(e.cfg.Paths.StateDir), e.cfg.Paths.StateDir:
		return serviceUser
	case e.cfg.Paths.CertDir:
		if e.cfg.Hysteria != nil {
			return transportUser
		}
	}
	return ""
}

// groupOwner reports the group of a path using stat(1), so the check needs no platform code. The
// second result is false when the tool cannot answer, which must not turn into a false failure.
func (s *dirsStep) groupOwner(ctx context.Context, path string) (string, bool) {
	res, err := s.e.exec.Run(ctx, Cmd{Name: "stat", Args: []string{"-c", "%G", path}})
	if err != nil {
		return "", false
	}
	group := strings.TrimSpace(res.Stdout)
	return group, group != ""
}

// allowServiceUser lets the proxy core read its own configuration. It runs as an unprivileged user,
// so the directory belongs to that user's group and stays 0750: the config is readable by the core
// and by root, by nobody else. Its parent has to be traversable, and that parent is ours.
func (s *dirsStep) allowServiceUser(ctx context.Context, dir string) error {
	parent := filepath.Dir(dir)
	if filepath.Base(parent) == "termit" {
		if err := os.Chmod(parent, 0o755); err != nil {
			return fmt.Errorf("chmod %s: %w", parent, err)
		}
	}
	if _, err := s.e.exec.Run(ctx, Cmd{Name: "chown", Args: []string{"root:" + serviceUser, dir}}); err != nil {
		return fmt.Errorf("give %s to root:%s: %w", dir, serviceUser, err)
	}
	return nil
}

// packagesStep installs nginx and the CA bundle through apt.
type packagesStep struct{ e *stepEnv }

func (*packagesStep) Name() string { return "packages" }

func (s *packagesStep) Check(ctx context.Context) (CheckResult, error) {
	for _, pkg := range requiredPackages {
		installed, err := dpkgInstalled(ctx, s.e.exec, pkg)
		if err != nil {
			return CheckResult{}, err
		}
		if !installed {
			return CheckResult{Detail: pkg + " is not installed"}, nil
		}
	}
	return CheckResult{Satisfied: true, Detail: strings.Join(requiredPackages, ", ") + " are installed"}, nil
}

func (s *packagesStep) Run(ctx context.Context) error {
	stale, err := s.e.aptListsStale()
	if err != nil {
		return err
	}
	if stale {
		if _, err := s.e.exec.Run(ctx, Cmd{Name: "apt-get", Args: []string{"update", "-q"}, Env: aptEnv}); err != nil {
			return fmt.Errorf("apt-get update: %w", err)
		}
		if err := s.e.markAptUpdated(); err != nil {
			return err
		}
	}

	args := []string{
		"--yes", "--quiet", "--no-install-recommends",
		"-o", "Dpkg::Options::=--force-confdef",
		"-o", "Dpkg::Options::=--force-confold",
		"install",
	}
	args = append(args, requiredPackages...)
	if _, err := s.e.exec.Run(ctx, Cmd{Name: "apt-get", Args: args, Env: aptEnv}); err != nil {
		return fmt.Errorf("apt-get install %s: %w", strings.Join(requiredPackages, " "), err)
	}
	return nil
}

// aptListsStale reports whether the package index should be refreshed.
func (e *stepEnv) aptListsStale() (bool, error) {
	info, err := os.Stat(e.aptStampPath())
	switch {
	case errors.Is(err, os.ErrNotExist):
		return true, nil
	case err != nil:
		return false, fmt.Errorf("stat %s: %w", e.aptStampPath(), err)
	}
	return e.now().Sub(info.ModTime()) > aptRefresh, nil
}

func (e *stepEnv) aptStampPath() string { return filepath.Join(e.cfg.Paths.StateDir, "apt-updated") }

func (e *stepEnv) markAptUpdated() error {
	if err := state.WriteFileAtomic(e.aptStampPath(), []byte(e.now().UTC().Format(time.RFC3339)+"\n"), 0o644); err != nil {
		return fmt.Errorf("write apt stamp: %w", err)
	}
	return nil
}

// xrayStep installs the pinned proxy core.
type xrayStep struct{ e *stepEnv }

func (*xrayStep) Name() string { return "xray-binary" }

func (s *xrayStep) Check(ctx context.Context) (CheckResult, error) {
	binary := filepath.Clean(s.e.cfg.Paths.XrayBinary())
	if filepath.Clean(s.e.st.Xray.Path) != binary || s.e.st.Xray.Version != s.e.cfg.Xray.Version || s.e.st.Xray.SHA256 == "" {
		return CheckResult{Detail: "no installed core recorded in state"}, nil
	}
	digest, err := fileSHA256(binary)
	if err != nil {
		return CheckResult{Detail: "installed core is unreadable or missing"}, nil
	}
	if digest != s.e.st.Xray.SHA256 {
		return CheckResult{Detail: "installed core does not match the recorded digest"}, nil
	}
	version, err := binaryVersion(ctx, s.e.exec, binary)
	if err != nil {
		return CheckResult{Detail: "installed core does not run: " + err.Error()}, nil
	}
	if version != s.e.cfg.Xray.Version {
		return CheckResult{Detail: fmt.Sprintf("installed core reports %s, want %s", version, s.e.cfg.Xray.Version)}, nil
	}
	return CheckResult{Satisfied: true, Detail: "xray " + version + " at " + binary}, nil
}

func (s *xrayStep) Run(ctx context.Context) error {
	cacheDir := filepath.Join(s.e.cfg.Paths.StateDir, "cache")
	archivePath, err := fetchArchive(ctx, s.e.http, s.e.cfg, s.e.arch, cacheDir)
	if err != nil {
		return err
	}
	s.e.st.AddPath(cacheDir, state.KindDir, "xray-binary", s.e.now())

	installed, err := extractXray(archivePath, s.e.cfg.Paths.BinDir)
	if err != nil {
		return err
	}
	version, err := binaryVersion(ctx, s.e.exec, installed)
	if err != nil {
		_ = os.Remove(installed)
		return err
	}
	if version != s.e.cfg.Xray.Version {
		_ = os.Remove(installed)
		return fmt.Errorf("xray: installed core reports %s, expected %s", version, s.e.cfg.Xray.Version)
	}
	digest, err := fileSHA256(installed)
	if err != nil {
		return err
	}
	s.e.st.Xray = state.Xray{Version: version, SHA256: digest, Path: filepath.Clean(installed)}
	s.e.st.AddPath(filepath.Clean(installed), state.KindFile, "xray-binary", s.e.now())
	s.e.log.Info("installed proxy core", "version", version, "path", installed, "sha256", digest)
	return nil
}

// identityStep generates the node's own secrets once and never again.
type identityStep struct{ e *stepEnv }

func (*identityStep) Name() string { return "identity" }

func (s *identityStep) Check(context.Context) (CheckResult, error) {
	switch {
	case !s.e.st.Installed():
		return CheckResult{Detail: "identity has not been generated"}, nil
	case s.e.st.Decoy.Seed == "":
		return CheckResult{Detail: "decoy seed has not been generated"}, nil
	case s.e.st.Decoy.Template != s.e.cfg.Decoy.Template:
		return CheckResult{Detail: fmt.Sprintf("decoy template is %q, configuration says %q",
			s.e.st.Decoy.Template, s.e.cfg.Decoy.Template)}, nil
	}
	return CheckResult{Satisfied: true, Detail: "identity and decoy seed are present"}, nil
}

func (s *identityStep) Run(context.Context) error {
	if s.e.st.Identity.SelfUUID == "" {
		uuid, err := NewUUID()
		if err != nil {
			return err
		}
		s.e.st.Identity.SelfUUID = uuid
		s.e.log.Info("generated node identity", "fingerprint", state.Fingerprint(uuid))
	}
	if s.e.st.Identity.XHTTPPath == "" {
		path, err := randomHex(16)
		if err != nil {
			return err
		}
		s.e.st.Identity.XHTTPPath = path
		s.e.log.Info("generated proxy path", "fingerprint", state.Fingerprint(path))
	}
	if s.e.st.Decoy.Seed == "" {
		seed, err := randomHex(16)
		if err != nil {
			return err
		}
		s.e.st.Decoy.Seed = seed
		s.e.log.Info("generated decoy seed", "fingerprint", state.Fingerprint(seed))
	}
	if current := s.e.st.Decoy.Template; current != s.e.cfg.Decoy.Template {
		s.e.st.Decoy.Template = s.e.cfg.Decoy.Template
		if current == "" {
			s.e.log.Debug("decoy template recorded", "template", s.e.cfg.Decoy.Template)
		} else {
			s.e.log.Info("decoy template changed; run `termit-uv renew-site` to regenerate the site",
				"from", current, "to", s.e.cfg.Decoy.Template)
		}
	}
	s.e.st.Touch()
	return nil
}

// dpkgInstalled reports whether a package is in the "install ok installed" state.
func dpkgInstalled(ctx context.Context, exec Executor, pkg string) (bool, error) {
	res, err := exec.Run(ctx, Cmd{Name: "dpkg-query", Args: []string{"-W", "-f=${Status}", pkg}})
	if err != nil {
		switch {
		case notFound(err):
			return false, errors.New("dpkg-query is not available; this is not a Debian host")
		case exitCode(err) == 1:
			return false, nil // dpkg-query exits 1 for an unknown package
		default:
			return false, fmt.Errorf("query package %s: %w", pkg, err)
		}
	}
	return strings.TrimSpace(res.Stdout) == "install ok installed", nil
}
