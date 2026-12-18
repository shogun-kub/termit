package web

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/shogun-kub/termit/internal/atomicfile"
)

// Command runs one host command and returns its combined output; nginx -t, nginx -v and systemctl
// reload are what the vhost application needs. The seam keeps tests away from the host's nginx and
// systemd.
type Command func(ctx context.Context, name string, args ...string) (string, error)

// ApplyOptions describe one vhost write.
type ApplyOptions struct {
	Spec        SiteSpec
	SitePath    string
	EnabledPath string
	Run         Command
}

// Apply renders the server's vhost, enables it and reloads nginx only after `nginx -t` accepts the
// result. If nginx refuses the generated file, the previous vhost (or its absence) is restored so a
// combined host never loses the node's site because the server's template was bad.
func Apply(ctx context.Context, opts ApplyOptions) error {
	if opts.SitePath == "" || opts.EnabledPath == "" {
		return errors.New("web: the nginx site and enabled paths are required")
	}
	if opts.Run == nil {
		return errors.New("web: a command runner is required")
	}
	data, err := GenerateSite(opts.Spec)
	if err != nil {
		return err
	}
	previous, previousErr := os.ReadFile(opts.SitePath) // #nosec G304 -- the configured nginx path.
	hadPrevious := previousErr == nil
	if err := os.MkdirAll(filepath.Dir(opts.SitePath), 0o755); err != nil {
		return fmt.Errorf("web: create %s: %w", filepath.Dir(opts.SitePath), err)
	}
	if err := os.MkdirAll(filepath.Dir(opts.EnabledPath), 0o755); err != nil {
		return fmt.Errorf("web: create %s: %w", filepath.Dir(opts.EnabledPath), err)
	}
	if opts.Spec.ACMEWebroot != "" {
		if err := os.MkdirAll(opts.Spec.ACMEWebroot, 0o755); err != nil {
			return fmt.Errorf("web: create %s: %w", opts.Spec.ACMEWebroot, err)
		}
		// The caller may run under UMask=0077; nginx must be able to traverse this public webroot.
		if err := os.Chmod(opts.Spec.ACMEWebroot, 0o755); err != nil {
			return fmt.Errorf("web: make %s public: %w", opts.Spec.ACMEWebroot, err)
		}
	}
	if err := atomicfile.Write(opts.SitePath, data, 0o644); err != nil {
		return fmt.Errorf("web: write %s: %w", opts.SitePath, err)
	}
	enabledPrevious := ""
	if target, err := os.Readlink(opts.EnabledPath); err == nil {
		enabledPrevious = target
	}
	if err := replaceLink(opts.SitePath, opts.EnabledPath, data); err != nil {
		restoreFile(opts.SitePath, previous, hadPrevious)
		return err
	}
	if _, err := opts.Run(ctx, "nginx", "-t", "-q"); err != nil {
		restoreFile(opts.SitePath, previous, hadPrevious)
		restoreLink(enabledPrevious, opts.EnabledPath)
		return fmt.Errorf("web: nginx rejected the management server vhost: %w", err)
	}
	if _, err := opts.Run(ctx, "systemctl", "reload", "nginx"); err != nil {
		return fmt.Errorf("web: reload nginx: %w", err)
	}
	return nil
}

// replaceLink points the enabled path at the available site, whether or not a link was already there.
func replaceLink(site, enabled string, content []byte) error {
	if current, err := os.Readlink(enabled); err == nil && filepath.Clean(current) == filepath.Clean(site) {
		return nil
	}
	if err := os.Remove(enabled); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("web: replace %s: %w", enabled, err)
	}
	if err := os.Symlink(site, enabled); err != nil {
		// Windows and other hosts that do not let an ordinary user create a symlink get the file.
		if writeErr := atomicfile.Write(enabled, content, 0o644); writeErr != nil {
			return fmt.Errorf("web: enable %s: %w", enabled, err)
		}
	}
	return nil
}

func restoreFile(path string, previous []byte, hadPrevious bool) {
	if hadPrevious {
		_ = atomicfile.Write(path, previous, 0o644)
		return
	}
	_ = os.Remove(path)
}

func restoreLink(previous, enabled string) {
	if previous == "" {
		_ = os.Remove(enabled)
		return
	}
	_ = os.Remove(enabled)
	_ = os.Symlink(previous, enabled)
}
