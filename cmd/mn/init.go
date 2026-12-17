package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/shogun-kub/termit/internal/colocated"
	"github.com/shogun-kub/termit/internal/decoy"
	"github.com/shogun-kub/termit/internal/i18n"
	"github.com/shogun-kub/termit/internal/mn/config"
	"github.com/shogun-kub/termit/internal/mn/secret"
	"github.com/shogun-kub/termit/internal/mn/store"
	uvconfig "github.com/shogun-kub/termit/internal/uv/config"
	"github.com/shogun-kub/termit/internal/version"
)

// masterKeyEnv, resolveMasterKey and the two sources live in masterkey.go: init and serve must read the key
// the same way, or a server would start with a key it was not given.

// defaultConfigPath is where the server keeps its configuration.
const defaultConfigPath = "/etc/termit/mn/config.yaml"

// runInit creates the server: configuration, master key, database and the first credentials.
func runInit(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("init", flag.ContinueOnError)
	flags.SetOutput(stderr)
	configPath := flags.String("config", defaultConfigPath, "path to config.yaml")
	domain := flags.String("domain", "", "the name this server answers on (required)")
	dataDir := flags.String("data-dir", "", "where the database and certificates live")
	listen := flags.String("listen", "", "listen address, host:port")
	acmeDirectory := flags.String("acme-ca", "", "ACME directory URL")
	acmeInsecure := flags.Bool("acme-skip-tls-verify", false, "lab only: do not verify the ACME server certificate")
	email := flags.String("email", "", "ACME account contact address")
	locale := flags.String("locale", "", "language of the interactive menu: ru or en")
	mode := flags.String("mode", "", "enrollment mode: invite, invite+approval or open")
	inviteUses := flags.Int("invite-uses", 1, "how many nodes the first invite code may register")
	adminName := flags.String("admin", "operator", "name of the first admin token")
	adminTokenOut := flags.String("admin-token-out", "",
		"write the new admin token to this file (0600) instead of printing it")
	apiPrefix := flags.String("api-prefix", "",
		"path the node API is served under (default: a random one; /api/v1 for the old shape)")
	decoyTemplate := flags.String("decoy-template", "",
		"masking site to serve: "+strings.Join(decoy.Templates(), ", ")+
			" (default: "+config.DefaultDecoyTemplate+")")
	fragment := flags.Bool("fragment", false, "ask sing-box clients to split the TLS ClientHello into TCP segments")
	recordFragment := flags.Bool("record-fragment", true, "ask sing-box clients to split it into TLS records instead")
	happFragment := flags.String("happ-fragment", config.DefaultHappFragment,
		"Happ's per-link fragment= value, empty to disable: length,interval,packets[,maxSplit]")
	noFragment := flags.Bool("no-fragmentation", false, "turn every client-side fragmentation off")
	if err := flags.Parse(args); err != nil {
		return flagExit(err)
	}
	if flags.NArg() > 0 {
		fmt.Fprintf(stderr, "termit-mn init: unexpected argument %q\n", flags.Arg(0))
		return exitUsage
	}
	set := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { set[f.Name] = true })

	cfg := config.Default()
	freshConfig := true
	if existing, err := config.Load(*configPath); err == nil {
		freshConfig = false
		// Re-running init on an installed server keeps every decision it already made.
		cfg = existing
	} else if !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(stderr, "termit-mn init: %v\n", err)
		return exitFailure
	}
	if *domain != "" {
		if cfg.Domain != "" && cfg.Domain != *domain {
			fmt.Fprintf(stderr, "termit-mn init: this server is already %q; refusing to rename it to %q\n", cfg.Domain, *domain)
			return exitFailure
		}
		cfg.Domain = *domain
	}
	if freshConfig {
		// A fresh install gets a prefix nobody can guess, unless the operator named one: /api/v1 is the
		// first thing a scanner tries, so it is never the default for a new server.
		if *apiPrefix != "" {
			cfg.APIPrefix = *apiPrefix
		} else {
			prefix, err := randomAPIPrefix()
			if err != nil {
				fmt.Fprintf(stderr, "termit-mn init: %v\n", err)
				return exitFailure
			}
			cfg.APIPrefix = prefix
		}
	} else if *apiPrefix != "" && *apiPrefix != cfg.APIPrefix {
		// Moving the prefix on an installed server would cut every node off, and the nodes only learn it
		// from the URL they were given: this is a migration, not a re-run.
		fmt.Fprintf(stderr, "termit-mn init: the API prefix is already %q; moving it to %q needs every node "+
			"re-enrolled, so it is not done from init\n", cfg.APIPrefix, *apiPrefix)
		return exitFailure
	}
	if *decoyTemplate != "" {
		if !decoy.KnownTemplate(*decoyTemplate) {
			fmt.Fprintf(stderr, "termit-mn init: --decoy-template %q is not one this build can generate (%s)\n",
				*decoyTemplate, strings.Join(decoy.Templates(), ", "))
			return exitUsage
		}
		cfg.Decoy.Template = *decoyTemplate
	}
	if cfg.Domain == "" {
		fmt.Fprintln(stderr, "termit-mn init: --domain is required on the first run")
		return exitUsage
	}
	if *dataDir != "" {
		cfg.DataDir = *dataDir
		cfg.DBPath = filepath.Join(*dataDir, "termit.db")
	}
	if freshConfig {
		// The master key belongs next to the configuration it serves: a --config elsewhere is a
		// deployment that keeps its secrets there too.
		cfg.MasterKeyFile = filepath.Join(filepath.Dir(*configPath), "master.key")
	}
	if *listen != "" {
		cfg.Listen = *listen
	}
	if *acmeDirectory != "" {
		cfg.ACME.Directory = *acmeDirectory
	}
	if *acmeInsecure {
		cfg.ACME.SkipTLSVerify = true
	}
	if *email != "" {
		cfg.ACME.Email = *email
	}
	if *locale != "" {
		lang, ok := i18n.Parse(*locale)
		if !ok {
			fmt.Fprintf(stderr, "termit-mn init: --locale %q is not one this build speaks (ru, en)\n", *locale)
			return exitUsage
		}
		cfg.Locale = lang.String()
	}
	if *mode != "" {
		cfg.Enrollment.Mode = *mode
	}
	switch {
	case *noFragment && (set["fragment"] || set["record-fragment"] || set["happ-fragment"]):
		fmt.Fprintln(stderr, "termit-mn init: --no-fragmentation contradicts the other fragmentation flags")
		return exitUsage
	case *noFragment:
		cfg.Subscription = config.Subscription{}
	case set["fragment"], set["record-fragment"], set["happ-fragment"]:
		if set["fragment"] {
			cfg.Subscription.Fragment = *fragment
		}
		if set["record-fragment"] {
			cfg.Subscription.RecordFragment = *recordFragment
		}
		if set["happ-fragment"] {
			cfg.Subscription.HappFragment = strings.TrimSpace(*happFragment)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// The second role on one machine enters co-located mode by itself: nginx already owns :80/:443
	// for the node, so the server moves to a loopback HTTP port, gets its own challenge webroot and,
	// when the operator did not name a decoy, picks the other archetype from the node's.
	uvPresent := colocated.UVInstalled()
	if uvPresent && !cfg.BehindNginx {
		nodeTemplate := config.DefaultDecoyTemplate
		if nodeCfg, err := uvconfig.Load(colocated.UVConfigPath); err == nil {
			nodeTemplate = nodeCfg.Decoy.Template
		}
		applyCoLocatedDefaults(cfg, freshConfig, set["listen"], set["decoy-template"], nodeTemplate)
	}
	if cfg.BehindNginx || uvPresent {
		if serverTablePresent(ctx) {
			fmt.Fprintln(stderr, "termit-mn init: this host runs both the management server and a node, and a "+
				"leftover `inet termit_mn` table is still applied. The node's `inet termit_uv` table is the "+
				"single firewall owner on a co-located host: remove the old table with `termit-mn firewall off` "+
				"or `nft delete table inet termit_mn`, then run init again")
			return exitFailure
		}
	}
	if err := cfg.Validate(); err != nil {
		fmt.Fprintf(stderr, "termit-mn init: %v\n", err)
		return exitUsage
	}

	dirs := []struct {
		path string
		mode os.FileMode
	}{
		{filepath.Dir(*configPath), 0o750},
		{cfg.DataDir, 0o750},
		{cfg.CertDir(), 0o700},
	}
	if cfg.BehindNginx {
		dirs = append(dirs, struct {
			path string
			mode os.FileMode
		}{cfg.ACME.ChallengeWebroot, 0o755})
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir.path, dir.mode); err != nil {
			fmt.Fprintf(stderr, "termit-mn init: create %s: %v\n", dir.path, err)
			return exitFailure
		}
		if err := os.Chmod(dir.path, dir.mode); err != nil {
			fmt.Fprintf(stderr, "termit-mn init: chmod %s: %v\n", dir.path, err)
			return exitFailure
		}
	}

	masterKey, created, err := ensureMasterKey(cfg.MasterKeyFile)
	if err != nil {
		fmt.Fprintf(stderr, "termit-mn init: %v\n", err)
		return exitFailure
	}
	if err := cfg.Save(*configPath); err != nil {
		fmt.Fprintf(stderr, "termit-mn init: %v\n", err)
		return exitFailure
	}

	db, err := store.Open(ctx, store.Options{Path: cfg.DBPath})
	if err != nil {
		fmt.Fprintf(stderr, "termit-mn init: %v\n", err)
		return exitFailure
	}
	defer func() { _ = db.Close() }()

	now := time.Now().UTC()
	if err := recordSettings(ctx, db, cfg, now); err != nil {
		fmt.Fprintf(stderr, "termit-mn init: %v\n", err)
		return exitFailure
	}

	adminToken, err := ensureAdmin(ctx, db, *adminName, now, stdout, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "termit-mn init: %v\n", err)
		return exitFailure
	}
	inviteCode, err := ensureInvite(ctx, db, *inviteUses, now, stdout, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "termit-mn init: %v\n", err)
		return exitFailure
	}
	// The masking site is generated from this seed on every start: minting it here means the site a
	// prober sees today is the site it sees after the next restart.
	if _, err := decoySeed(ctx, db); err != nil {
		fmt.Fprintf(stderr, "termit-mn init: %v\n", err)
		return exitFailure
	}

	fmt.Fprintf(stdout, "domain:       %s\n", cfg.Domain)
	fmt.Fprintf(stdout, "listen:       %s\n", cfg.Listen)
	fmt.Fprintf(stdout, "api prefix:   %s\n", cfg.APIPrefix)
	fmt.Fprintf(stdout, "masking site: %s (what a prober gets for every path the API does not claim)\n",
		cfg.Decoy.Template)
	fmt.Fprintf(stdout, "config:       %s\n", *configPath)
	fmt.Fprintf(stdout, "database:     %s (schema %d)\n", cfg.DBPath, store.SchemaVersion)
	fmt.Fprintf(stdout, "master key:   %s%s\n", cfg.MasterKeyFile, map[bool]string{true: " (generated now)", false: " (kept)"}[created])
	fmt.Fprintf(stdout, "master key id: %s\n", secret.Fingerprint(hex.EncodeToString(sha256Of(masterKey))))
	if adminToken != "" {
		if err := writeAdminToken(stdout, *adminTokenOut, adminToken); err != nil {
			fmt.Fprintf(stderr, "termit-mn init: %v\n", err)
			return exitFailure
		}
	}
	if inviteCode != "" {
		fmt.Fprintf(stdout, "\nfirst invite code (shown once, %d use(s)):\n  %s\n", *inviteUses, inviteCode)
	}
	fmt.Fprintf(stdout, "\nshow a node the way in (the prefix is part of the URL; without it the node cannot reach the API):\n")
	fmt.Fprintf(stdout, "  termit-uv enroll --mn https://%s%s --invite <code>\n", cfg.Domain, cfg.APIPrefix)
	fmt.Fprintf(stdout, "\nback up %s together with the database: without it no pair credential can be derived.\n",
		cfg.MasterKeyFile)
	return exitOK
}

// applyCoLocatedDefaults moves a server into the co-located shape without an extra flag: loopback
// HTTP behind the node's nginx, its own ACME webroot, and the other decoy archetype on a fresh
// install unless the operator named one. Existing configuration decisions are preserved.
func applyCoLocatedDefaults(cfg *config.Config, fresh, listenSet, templateSet bool, nodeTemplate string) {
	cfg.BehindNginx = true
	if !listenSet || cfg.Listen == "" || cfg.Listen == ":443" {
		cfg.Listen = colocated.DefaultMNListen
	}
	if cfg.ACME.ChallengeWebroot == "" {
		cfg.ACME.ChallengeWebroot = colocated.MNWebroot
	}
	if fresh && !templateSet {
		cfg.Decoy.Template = colocated.OtherDecoyTemplate(nodeTemplate)
	}
}

// randomAPIPrefix is one path segment of random characters: long enough that a scanner walking a word
// list will not find it, and unambiguous when read aloud or copied by hand.
func randomAPIPrefix() (string, error) {
	const alphabet = "abcdefghijkmnopqrstuvwxyz23456789" // no l, no 0 or 1: these get misread
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("random API prefix: %w", err)
	}
	var b strings.Builder
	b.WriteString("/")
	for _, value := range buf {
		b.WriteByte(alphabet[int(value)%len(alphabet)])
	}
	return b.String(), nil
}

// writeAdminToken puts the token where the operator asked for it. Printing it is the fallback, not the
// default, when a file was requested: the token exists in the database now, so a failed write that
// swallowed it would leave a server nobody can administer.
func writeAdminToken(stdout io.Writer, path, token string) error {
	if path == "" {
		fmt.Fprintf(stdout, "\nadmin token (shown once, store it now):\n  %s\n", token)
		return nil
	}
	if err := writeTokenFile(path, token); err != nil {
		fmt.Fprintf(stdout, "\nadmin token (the file could not be written, so it is printed instead):\n  %s\n", token)
		return fmt.Errorf("admin token file: %w", err)
	}
	fmt.Fprintf(stdout, "\nadmin token written to %s (mode 0600)\n"+
		"the file is a credential: keep it out of backups and out of version control\n", path)
	return nil
}

// ensureMasterKey returns the master key, generating it on the first run. An existing key is never
// replaced: every pair credential in the mesh depends on it.
func ensureMasterKey(path string) ([]byte, bool, error) {
	if key, _, err := resolveMasterKey(&config.Config{MasterKeyFile: path}); err == nil {
		return key, false, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, false, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, false, fmt.Errorf("read randomness: %w", err)
	}
	if err := store.WriteMasterKey(path, []byte(hex.EncodeToString(key)+"\n")); err != nil {
		return nil, false, err
	}
	return key, true, nil
}

// recordSettings writes the mutable configuration the scheduler reads at runtime.
func recordSettings(ctx context.Context, db *store.Store, cfg *config.Config, now time.Time) error {
	settings := map[string]string{
		"enrollment.mode":                  cfg.Enrollment.Mode,
		"policy.block_after_failed_cycles": fmt.Sprint(cfg.Policy.BlockAfterFailedCycles),
		"policy.probe_retries":             fmt.Sprint(cfg.Policy.ProbeRetries),
		"policy.check_interval":            cfg.Policy.CheckInterval.String(),
		"policy.sync_interval":             cfg.Policy.SyncInterval.String(),
		"server.created_at":                now.Format(time.RFC3339),
		"server.version":                   version.Version,
	}
	for key, value := range settings {
		if _, err := db.GetSetting(ctx, key); err == nil {
			continue // a re-run keeps what the operator set
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if err := db.SetSetting(ctx, key, value); err != nil {
			return err
		}
	}
	return nil
}

// ensureAdmin creates the first admin token, or reports that one already exists.
func ensureAdmin(ctx context.Context, db *store.Store, name string, now time.Time, stdout, stderr io.Writer) (string, error) {
	// A re-run must not mint a second operator token: the operator would have two and no record of
	// which one the old scripts use.
	if count, err := db.AdminCount(ctx); err != nil {
		return "", err
	} else if count > 0 {
		fmt.Fprintln(stdout, "admin token: already set, not replaced")
		return "", nil
	}
	token, err := secret.Token()
	if err != nil {
		return "", err
	}
	hash := secret.Digest(token)
	id := "admin_" + secret.Fingerprint(token)
	if err := db.CreateAdmin(ctx, store.Admin{ID: id, Name: name, TokenHash: hash, CreatedAt: now}); err != nil {
		if errors.Is(err, store.ErrDuplicate) {
			fmt.Fprintln(stdout, "admin token: already set")
			return "", nil
		}
		return "", err
	}
	return token, nil
}

// ensureInvite creates the first invite code, or reports that invites already exist.
func ensureInvite(ctx context.Context, db *store.Store, uses int, now time.Time, stdout, stderr io.Writer) (string, error) {
	if count, err := db.InviteCount(ctx); err != nil {
		return "", err
	} else if count > 0 {
		fmt.Fprintln(stdout, "invite: already present, run `termit-mn invite create` for another")
		return "", nil
	}
	code, err := secret.Code()
	if err != nil {
		return "", err
	}
	hash := secret.Digest(code)
	id := "inv_" + secret.Fingerprint(code)
	if err := db.CreateInvite(ctx, store.Invite{
		ID:        id,
		CodeHash:  hash,
		CreatedAt: now,
		CreatedBy: "termit-mn init",
		MaxUses:   uses,
		Note:      "created by termit-mn init",
	}); err != nil {
		return "", err
	}
	return code, nil
}

// sha256Of is the short identity of the master key: never the key itself, only a way to tell two
// deployments apart in a log line.
func sha256Of(key []byte) []byte {
	sum := sha256.Sum256(key)
	return sum[:]
}
