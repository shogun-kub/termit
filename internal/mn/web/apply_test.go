package web_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/shogun-kub/termit/internal/mn/web"
)

func TestApplyWritesEnablesAndReloadsAfterValidation(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	site := filepath.Join(dir, "sites-available", "termit-mn.conf")
	enabled := filepath.Join(dir, "sites-enabled", "termit-mn.conf")
	var calls []string
	run := func(_ context.Context, name string, args ...string) (string, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		if name == "nginx" && len(args) > 0 && args[0] == "-v" {
			return "nginx version: nginx/1.26.3", nil
		}
		return "", nil
	}
	applySpec := spec()
	applySpec.ACMEWebroot = filepath.Join(dir, "mn-acme")
	if err := os.MkdirAll(applySpec.ACMEWebroot, 0o700); err != nil {
		t.Fatalf("mkdir webroot: %v", err)
	}
	if err := web.Apply(context.Background(), web.ApplyOptions{
		Spec:        applySpec,
		SitePath:    site,
		EnabledPath: enabled,
		Run:         run,
	}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if info, err := os.Stat(applySpec.ACMEWebroot); err != nil {
		t.Fatalf("stat webroot: %v", err)
	} else if runtime.GOOS != "windows" && info.Mode().Perm() != 0o755 {
		t.Errorf("ACME webroot mode = %o, want 755", info.Mode().Perm())
	}
	if _, err := os.Stat(site); err != nil {
		t.Fatalf("site not written: %v", err)
	}
	if _, err := os.Lstat(enabled); err != nil {
		t.Fatalf("enabled path not created: %v", err)
	}
	if len(calls) != 2 || calls[0] != "nginx -t -q" || calls[1] != "systemctl reload nginx" {
		t.Errorf("commands = %v, want nginx -t then reload", calls)
	}
}

func TestApplyRestoresThePreviousSiteWhenNginxRefusesIt(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	site := filepath.Join(dir, "sites-available", "termit-mn.conf")
	enabled := filepath.Join(dir, "sites-enabled", "termit-mn.conf")
	if err := os.MkdirAll(filepath.Dir(site), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(site, []byte("the previous good vhost\n"), 0o644); err != nil {
		t.Fatalf("write previous: %v", err)
	}
	run := func(_ context.Context, name string, args ...string) (string, error) {
		if name == "nginx" && len(args) > 0 && args[0] == "-t" {
			return "nginx: configuration file test failed", errors.New("exit status 1")
		}
		return "", nil
	}
	if err := web.Apply(context.Background(), web.ApplyOptions{
		Spec: func() web.SiteSpec {
			s := spec()
			s.ACMEWebroot = filepath.Join(dir, "mn-acme")
			return s
		}(),
		SitePath:    site,
		EnabledPath: enabled,
		Run:         run,
	}); err == nil || !strings.Contains(err.Error(), "nginx rejected") {
		t.Fatalf("Apply error = %v, want a refusal naming nginx", err)
	}
	after, err := os.ReadFile(site)
	if err != nil {
		t.Fatalf("read site: %v", err)
	}
	if string(after) != "the previous good vhost\n" {
		t.Errorf("site after a refused vhost = %q, want the previous one", after)
	}
	if _, err := os.Lstat(enabled); !os.IsNotExist(err) {
		t.Errorf("a refused vhost was left enabled: %v", err)
	}
}
