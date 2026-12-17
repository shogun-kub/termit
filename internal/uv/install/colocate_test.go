package install

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/shogun-kub/termit/internal/colocated"
	mnconfig "github.com/shogun-kub/termit/internal/mn/config"
)

func TestColocationMovesTheManagementServerBehindNginx(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	configPath := filepath.Join(dir, "mn-config.yaml")
	cfg := mnconfig.Default()
	cfg.Domain = "mn.example.com"
	cfg.Listen = ":443"
	cfg.DataDir = filepath.Join(dir, "mn-state")
	webroot := filepath.Join(dir, "mn-acme")
	cfg.ACME.ChallengeWebroot = webroot
	if err := cfg.Save(configPath); err != nil {
		t.Fatalf("save MN config: %v", err)
	}
	site := filepath.Join(dir, "nginx", "sites-available", "termit-mn.conf")
	enabled := filepath.Join(dir, "nginx", "sites-enabled", "termit-mn.conf")

	exec := &fakeExecutor{handler: func(Cmd) (Result, error) { return okResult("") }}
	var waited string
	step := &colocationStep{
		e: &stepEnv{
			exec: exec,
			log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
			waitFor: func(_ context.Context, addr string) error {
				waited = addr
				return nil
			},
		},
		configPath:  configPath,
		nginxSite:   site,
		nginxEnable: enabled,
		service:     colocated.MNServiceName,
	}

	if check, err := step.Check(context.Background()); err != nil || check.Satisfied {
		t.Fatalf("before transition Check = %+v, %v; want not satisfied", check, err)
	}
	if err := step.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	updated, err := mnconfig.Load(configPath)
	if err != nil {
		t.Fatalf("load updated MN config: %v", err)
	}
	if !updated.BehindNginx || updated.Listen != colocated.DefaultMNListen ||
		updated.ACME.ChallengeWebroot != webroot {
		t.Errorf("updated MN config = behind_nginx=%v listen=%q webroot=%q", updated.BehindNginx,
			updated.Listen, updated.ACME.ChallengeWebroot)
	}
	if waited != colocated.DefaultMNListen {
		t.Errorf("waited on %q, want %q", waited, colocated.DefaultMNListen)
	}
	if len(exec.calls) != 1 || exec.calls[0].String() != "systemctl restart "+colocated.MNServiceName {
		t.Errorf("commands = %v, want one restart of the management server", exec.calls)
	}

	// A vhost that exists is the signal that the server has taken the new shape and the next init
	// leaves it alone.
	if err := os.MkdirAll(filepath.Dir(site), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(enabled), 0o755); err != nil {
		t.Fatalf("mkdir enabled: %v", err)
	}
	if err := os.WriteFile(site, []byte("# vhost\n"), 0o644); err != nil {
		t.Fatalf("write site: %v", err)
	}
	if err := os.WriteFile(enabled, []byte("# vhost\n"), 0o644); err != nil {
		t.Fatalf("write enabled: %v", err)
	}
	check, err := step.Check(context.Background())
	if err != nil || !check.Satisfied {
		t.Fatalf("after transition Check = %+v, %v; want satisfied", check, err)
	}
	if err := step.Run(context.Background()); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	if len(exec.calls) != 1 {
		t.Errorf("a converged host ran %v", exec.calls)
	}
}
