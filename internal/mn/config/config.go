// Package config is the management server's configuration: strict YAML, one schema version, and
// defaults that make a fresh file self-explanatory.
//
// The file holds decisions only. Everything generated once — the master key, the database, tokens,
// invite codes — lives elsewhere: the key in its own 0600 file, the rest in the database.
package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/shogun-kub/termit/internal/acme"
	"github.com/shogun-kub/termit/internal/atomicfile"
	"github.com/shogun-kub/termit/internal/colocated"
	"github.com/shogun-kub/termit/internal/decoy"
	"github.com/shogun-kub/termit/internal/harden"
	"github.com/shogun-kub/termit/internal/i18n"
	"github.com/shogun-kub/termit/internal/proto"
	"github.com/shogun-kub/termit/internal/version"
)

// DefaultHappFragment is what a fresh server writes into subscription.happ_fragment.
const DefaultHappFragment = proto.DefaultHappFragment

// SchemaVersion is the configuration schema this build understands.
const SchemaVersion = 1

// Enrollment modes, from docs/DESCRIPTION.md §7.6.
const (
	// ModeInvite activates a node as soon as checks pass.
	ModeInvite = "invite"
	// ModeInviteApproval parks a node in pending until an operator approves it.
	ModeInviteApproval = "invite+approval"
	// ModeOpen needs no invite. Only for a private group that knows what it is doing.
	ModeOpen = "open"
)

// DefaultDecoyTemplate is the masking site a management server serves unless the operator picks another
// archetype. It is the same generator the nodes use, so the server does not look like a different
// product from its own nodes.
const DefaultDecoyTemplate = "portal"

// DefaultAPIPrefix is what a configuration written before the prefix existed, and every test, expects.
// `termit-mn init` replaces it with a random one unless the operator passes --api-prefix.
const DefaultAPIPrefix = "/api/v1"

// Config is the whole file.
type Config struct {
	SchemaVersion int    `yaml:"schema_version"`
	Domain        string `yaml:"domain"`
	// Locale is the language of the interactive menu: the CLI output itself stays English, because it
	// is read by scripts and quoted in bug reports.
	Locale string `yaml:"locale"`
	Listen string `yaml:"listen"`
	// BehindNginx is co-located mode: nginx owns :80/:443 and this server speaks plain HTTP on a
	// loopback address behind it (docs/QUESTIONS.md §0d). It is set when the second of the two roles
	// is installed on one machine and persists in the file, so a restart keeps the topology.
	BehindNginx bool `yaml:"behind_nginx,omitempty"`
	// APIPrefix is the path the node API is served under. It is random on a fresh install so a
	// scanner cannot find the API by trying the usual names; the node learns it as part of its MN URL.
	APIPrefix     string `yaml:"api_prefix"`
	AdminSocket   string `yaml:"admin_socket"`
	DataDir       string `yaml:"data_dir"`
	DBPath        string `yaml:"db_path"`
	MasterKeyFile string `yaml:"master_key_file"`
	// MinAgentVersion is the oldest node build this mesh still supports, such as v0.7.0; empty means no
	// floor. It is handed to every node in its sync answer, which reports that it is below it. Nothing
	// is refused: a refusal keyed on the server's word can strand a node that is working.
	MinAgentVersion string `yaml:"min_agent_version,omitempty"`
	// TrustedProxies are the addresses (an IP, or a CIDR block) of reverse proxies in front of this
	// server. A connection from one of them has its version-1 PROXY protocol header read and removed,
	// so the recorded client address — and with it the enrollment DNS proof and the rate-limit key —
	// is the node's own instead of the proxy's.
	//
	// Empty means the server is exposed directly and the peer is always the client. Listing an address
	// that never sends the header is harmless: a trusted peer without one keeps its own address.
	TrustedProxies []string     `yaml:"trusted_proxies,omitempty"`
	ACME           ACME         `yaml:"acme"`
	Decoy          Decoy        `yaml:"decoy"`
	Enrollment     Enrollment   `yaml:"enrollment"`
	Policy         Policy       `yaml:"policy"`
	DNS            DNS          `yaml:"dns"`
	Prober         Prober       `yaml:"prober"`
	Subscription   Subscription `yaml:"subscription"`
	// Security is the opt-in host table, the ban engine and the blocklist: the same block a node has,
	// minus the options that are about a proxy core. The server has its own table name and ports.
	Security harden.Config `yaml:"security"`
	// Mesh is this server's place in a mesh of management servers: the peers it replicates with. Empty
	// is a single-server mesh, which is every install until an operator adds a peer.
	Mesh Mesh `yaml:"mesh"`
}

// Mesh is replication with other management servers (docs/IMPLEMENTATION_PLAN.md §5.2.1).
type Mesh struct {
	// Peers are the servers this one pulls from. A peer's url carries its API prefix, the same way a
	// node's mn.url does, because the replication endpoints live under it.
	Peers []Peer `yaml:"peers,omitempty"`
	// PullEvery is how often a peer's journal is read. Nil means DefaultMeshPull.
	PullEvery *PollInterval `yaml:"pull_every"`
	// LagMax is how many journal entries a replica may be behind and still take a handoff of a node;
	// beyond it the operator has to say --force. Zero means DefaultMeshLagMax.
	LagMax int `yaml:"lag_max"`
}

// Peer is one other management server in the mesh.
type Peer struct {
	// Name labels the peer in logs and status. It is the operator's, not the protocol's: the journal is
	// keyed by the peer's mesh id, which the first answered call teaches this server.
	Name string `yaml:"name"`
	// URL is the peer's base address including its API prefix, e.g. https://mn2.example.com/34xpus3fnghw.
	URL string `yaml:"url"`
	// LeafSHA256 pins the peer's TLS leaf certificate (hex, colons allowed). Empty means the system's
	// roots decide, which is what a mesh behind a real CA wants.
	LeafSHA256 string `yaml:"leaf_sha256,omitempty"`
}

// Vantage names the peer that acts as a second observer and the nodes it is asked about. The list of
// domains is explicit on purpose: an automatic "delegate my own domain" rule would hard-code a topology,
// and a delegation made by accident hands a peer the credential to a node it does not own.
type Vantage struct {
	// Peer names an entry under mesh.peers; its URL, pin and credential are that peer's.
	Peer string `yaml:"peer"`
	// Domains are the nodes this vantage is asked about. Empty delegates nothing.
	Domains []string `yaml:"domains,omitempty"`
}

// Valid reports whether the delegation names a peer and at least one domain.
func (v *Vantage) Valid() bool { return v != nil && v.Peer != "" && len(v.Domains) > 0 }

// Covers reports whether a node with this domain is delegated to the vantage.
func (v *Vantage) Covers(domain string) bool {
	for _, candidate := range v.Domains {
		if strings.EqualFold(candidate, domain) {
			return true
		}
	}
	return false
}

// Replication defaults: a journal read every five minutes is fast enough for a state change to reach the
// other half of a mesh within one polling period, and 500 events is a comfortable handoff margin for a
// registry of this size.
const (
	DefaultMeshPull   = 5 * time.Minute
	DefaultMeshLagMax = 500
)

// PullEveryInterval is how often a peer's journal is read, with the default applied.
func (m Mesh) PullEveryInterval() time.Duration {
	if m.PullEvery == nil || time.Duration(*m.PullEvery) <= 0 {
		return DefaultMeshPull
	}
	return time.Duration(*m.PullEvery)
}

// LagLimit is how far behind a replica may be and still take a handoff, with the default applied.
func (m Mesh) LagLimit() int {
	if m.LagMax <= 0 {
		return DefaultMeshLagMax
	}
	return m.LagMax
}

// validateVantage checks the delegation: it names a peer that exists and the domains it is asked about.
// A delegation to a peer nobody configured would silently do nothing, and a domain that is not one would
// hand the peer a target the prober cannot dial.
func (p Prober) validateVantage(mesh Mesh) []error {
	v := p.Vantage
	if v == nil {
		return nil
	}
	var problems []error
	known := false
	for _, peer := range mesh.Peers {
		if strings.EqualFold(peer.Name, v.Peer) {
			known = true
			break
		}
	}
	switch {
	case v.Peer == "":
		problems = append(problems, errors.New("prober.vantage.peer is empty"))
	case !known:
		problems = append(problems, fmt.Errorf("prober.vantage.peer %q is not in mesh.peers", v.Peer))
	}
	if len(v.Domains) == 0 {
		problems = append(problems, errors.New("prober.vantage.domains is empty; list the nodes to delegate or drop the block"))
	}
	for _, domain := range v.Domains {
		if err := validateDomain(domain); err != nil {
			problems = append(problems, fmt.Errorf("prober.vantage.domains: %w", err))
		}
	}
	return problems
}

// validate checks the mesh block: a peer needs a name a log line can use, a URL the puller can append to,
// and a pin that is hex if it is there at all. A repeated name is refused because the peer's learned mesh
// id is stored under it — two peers under one name would overwrite each other's cursor.
func (m Mesh) validate() []error {
	var problems []error
	seen := map[string]bool{}
	for i, peer := range m.Peers {
		where := fmt.Sprintf("mesh.peers[%d]", i)
		switch {
		case peer.Name == "":
			problems = append(problems, fmt.Errorf("%s: name is empty", where))
		case seen[peer.Name]:
			problems = append(problems, fmt.Errorf("%s: name %q is used twice", where, peer.Name))
		}
		seen[peer.Name] = true
		if err := validatePeerURL(peer.URL); err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", where, err))
		}
		if peer.LeafSHA256 != "" {
			if _, err := ParsePin(peer.LeafSHA256); err != nil {
				problems = append(problems, fmt.Errorf("%s: %w", where, err))
			}
		}
	}
	if m.LagMax < 0 {
		problems = append(problems, errors.New("mesh.lag_max cannot be negative"))
	}
	return problems
}

// ParsePin reads a leaf fingerprint the way an operator copies it: "sha256:01:23:…", bare hex, or any mix
// of the two spellings openssl prints.
func ParsePin(raw string) ([]byte, error) {
	clean := strings.TrimPrefix(strings.ReplaceAll(raw, ":", ""), "sha256")
	pin, err := hex.DecodeString(clean)
	if err != nil {
		return nil, fmt.Errorf("leaf_sha256 %q is not hex: %w", raw, err)
	}
	if len(pin) != sha256.Size {
		return nil, fmt.Errorf("leaf_sha256 %q is %d bytes, want %d", raw, len(pin), sha256.Size)
	}
	return pin, nil
}

// validatePeerURL keeps the puller away from an address it would have to guess about: no scheme, a query
// or a fragment means the operator meant something other than "the peer's base address".
func validatePeerURL(raw string) error {
	if raw == "" {
		return errors.New("url is empty")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("url %q: %w", raw, err)
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return fmt.Errorf("url %q must start with https:// (http:// is for a lab only)", raw)
	}
	if u.Host == "" {
		return fmt.Errorf("url %q has no host", raw)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("url %q must not carry a query or a fragment", raw)
	}
	return nil
}

// Subscription is what the sing-box profile at /sub/<token>/json asks of the client beyond the peer
// list. Both options are client-side defences against a middlebox that decides by the first packet:
// the server does nothing with them, and the plain base64 URI list cannot carry them at all.
//
// Off by default. A client that does not know the fields — stock sing-box before 1.12, or any client
// reading something other than the /json form — never sees them, because only that document changes.
type Subscription struct {
	// Fragment splits the TLS ClientHello across TCP segments, so a filter that matches the first
	// packet whole no longer sees it whole.
	Fragment bool `yaml:"fragment"`
	// RecordFragment splits the ClientHello across TLS records instead, which also defeats a filter
	// that reassembles segments but expects one record. Measured on a path that froze every Chrome
	// ClientHello: 0 of 15 connections without it, 15 of 15 with it.
	RecordFragment bool `yaml:"record_fragment"`
	// HappFragment is the "length,interval,packets[,maxSplit]" value Happ reads from the link itself
	// (fragment=…), so the base64 list can carry fragmentation to a phone without the user finding a
	// setting. Empty leaves the links alone. Keep maxSplit: it is what bounds the handshake delay,
	// and an unbounded small length turns a 40 ms handshake into five seconds.
	HappFragment string `yaml:"happ_fragment"`
}

// Decoy is the site the server answers a prober with: an ordinary-looking page instead of a bare 404
// that announces a machine nobody intended to be found.
type Decoy struct {
	// Template selects the archetype. Empty means DefaultDecoyTemplate.
	Template string `yaml:"template"`
}

// DNS is the second resolver enrollment asks beside the system one. Empty means the system resolver
// alone, which is what a machine without outbound DNS wants.
type DNS struct {
	Secondary string `yaml:"secondary"`
}

// Prober configures the xray-core worker the server uses to check nodes.
type Prober struct {
	// XrayBinary is the xray-core executable. Empty means no prober: every check is then "unknown",
	// and an unknown check never blocks a node.
	XrayBinary string `yaml:"xray_binary"`
	// URL is fetched through each tunnel to prove the tunnel carries traffic.
	URL string `yaml:"url"`
	// Vantage asks a peer on another network what it sees, for the domains listed, and folds that
	// answer into this server's own verdict. Nil means every node is judged from here alone, which
	// is what a single-server mesh does (docs/IMPLEMENTATION_PLAN.md §5.2.4).
	Vantage *Vantage `yaml:"vantage,omitempty"`
	// CAFile is a PEM bundle the prober trusts instead of the system roots.
	CAFile string `yaml:"ca_file"`
}

// ACME is the certificate authority this server uses for its own TLS.
type ACME struct {
	Directory string `yaml:"directory"`
	Email     string `yaml:"email"`
	// ChallengeListen is where HTTP-01 challenges are answered while an order is in flight. The
	// listener exists only for the duration of the order. It is unused behind nginx: there the
	// challenge is a file under ChallengeWebroot, served by nginx's single :80 listener.
	ChallengeListen string `yaml:"challenge_listen"`
	// ChallengeWebroot is the directory nginx serves at /.well-known/acme-challenge/ for this
	// server's name when BehindNginx is set. Empty defaults to colocated.MNWebroot.
	ChallengeWebroot string `yaml:"challenge_webroot,omitempty"`
	SkipTLSVerify    bool   `yaml:"skip_tls_verify,omitempty"`
	RenewBeforeDays  int    `yaml:"renew_before_days"`
}

// Enrollment decides what happens to a node that registers.
type Enrollment struct {
	Mode string `yaml:"mode"`
	// Attempts and WindowSeconds rate-limit enrollment per source address.
	Attempts      int `yaml:"attempts"`
	WindowSeconds int `yaml:"window_seconds"`
}

// Policy holds the scheduler thresholds an operator may tune without a rebuild.
type Policy struct {
	// BlockAfterFailedCycles is how many consecutive failed cycles move a node to blocked. A cycle is
	// one check: the retries inside it are attempts and count once. 2 means one grace check.
	BlockAfterFailedCycles int `yaml:"block_after_failed_cycles"`
	// ProbeRetries is how many attempts one cycle makes before it counts as failed.
	ProbeRetries int `yaml:"probe_retries"`
	// CheckInterval is the daily check period; the scheduler jitters it per node.
	CheckInterval time.Duration `yaml:"check_interval"`
	// SyncInterval is how often a node is asked to sync.
	SyncInterval time.Duration `yaml:"sync_interval"`
	// MeshPoll is how often a node is told to ask /healthz whether the mesh changed. 0 turns the poll
	// off — a node then learns a join at its next scheduled sync — and an absent key means the default.
	MeshPoll *PollInterval `yaml:"mesh_poll"`
}

// PollInterval is `policy.mesh_poll`: a duration such as 15m, and the bare 0 that means "do not poll".
// YAML reads a duration as a string and a bare 0 as an integer, so the two spellings meet here instead
// of in every operator's error message.
type PollInterval time.Duration

// UnmarshalYAML accepts both spellings and rejects a negative interval at the door.
func (p *PollInterval) UnmarshalYAML(node *yaml.Node) error {
	if node.Tag == "!!int" {
		var n int64
		if err := node.Decode(&n); err != nil {
			return err
		}
		if n != 0 {
			return errors.New("mesh_poll must be a duration such as 15m, or 0 to turn the poll off")
		}
		*p = 0
		return nil
	}
	var text string
	if err := node.Decode(&text); err != nil {
		return err
	}
	parsed, err := time.ParseDuration(text)
	if err != nil {
		return fmt.Errorf("mesh_poll %q: %w", text, err)
	}
	if parsed < 0 {
		return errors.New("mesh_poll cannot be negative; 0 turns the poll off")
	}
	*p = PollInterval(parsed)
	return nil
}

// MarshalYAML keeps the file readable: `15m`, not nanoseconds.
func (p PollInterval) MarshalYAML() (any, error) { return time.Duration(p).String(), nil }

// DefaultMeshPoll is the poll interval a node is given when the operator has no opinion: often enough
// that a join lands in minutes, seldom enough to be a rounding error on a node's traffic.
const DefaultMeshPoll = 15 * time.Minute

// MeshPollInterval is the interval to hand the nodes. A configured 0 is a decision to stop polling,
// not an omission, so it is returned as it stands.
func (p Policy) MeshPollInterval() time.Duration {
	if p.MeshPoll == nil {
		return DefaultMeshPoll
	}
	return time.Duration(*p.MeshPoll)
}

// Default returns a configuration with every default applied and no domain.
func Default() *Config {
	c := &Config{SchemaVersion: SchemaVersion}
	c.applyDefaults()
	// Fragmentation is on for a fresh server: the paths this project is deployed against freeze a
	// plain ClientHello often enough that the defence should not depend on somebody remembering a
	// switch. It is written into the file rather than applied on load, so an existing server that
	// never had these keys keeps behaving exactly as before until its operator asks for the change.
	c.Subscription = Subscription{
		RecordFragment: true,
		HappFragment:   DefaultHappFragment,
	}
	return c
}

// Load reads, defaults and validates the configuration at filename.
func Load(filename string) (*Config, error) {
	data, err := os.ReadFile(filename) // #nosec G304 -- the operator chooses the path.
	if err != nil {
		return nil, err
	}
	c, err := Parse(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("config: %s: %w", filename, err)
	}
	return c, nil
}

// Parse decodes a single YAML document, rejecting unknown keys and a newer schema.
func Parse(r io.Reader) (*Config, error) {
	dec := yaml.NewDecoder(r)
	dec.KnownFields(true)
	c := &Config{}
	if err := dec.Decode(c); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, errors.New("decode: the file must hold exactly one document")
	}
	switch {
	case c.SchemaVersion == 0:
		c.SchemaVersion = SchemaVersion
	case c.SchemaVersion > SchemaVersion:
		return nil, fmt.Errorf("schema_version %d is newer than this build understands (%d)", c.SchemaVersion, SchemaVersion)
	}
	c.applyDefaults()
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return c, nil
}

// Marshal renders the file deterministically.
func (c *Config) Marshal() ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(c); err != nil {
		return nil, fmt.Errorf("config: encode: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("config: encode: %w", err)
	}
	return buf.Bytes(), nil
}

// Save writes the configuration with public permissions: it holds no secret.
func (c *Config) Save(filename string) error {
	data, err := c.Marshal()
	if err != nil {
		return err
	}
	return atomicfile.Write(filename, data, 0o644)
}

// Validate collects every problem instead of stopping at the first one, because the operator fixes
// them in one pass.
func (c *Config) Validate() error {
	var problems []error
	if err := validateDomain(c.Domain); err != nil {
		problems = append(problems, err)
	}
	if _, _, err := net.SplitHostPort(c.Listen); err != nil {
		problems = append(problems, fmt.Errorf("listen %q is not host:port: %w", c.Listen, err))
	} else if c.BehindNginx {
		host, _, _ := net.SplitHostPort(c.Listen)
		if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
			problems = append(problems, fmt.Errorf("behind_nginx requires a loopback listen address such as %s, got %q",
				colocated.DefaultMNListen, c.Listen))
		}
	}
	if _, _, err := net.SplitHostPort(c.ACME.ChallengeListen); err != nil {
		problems = append(problems, fmt.Errorf("acme.challenge_listen %q is not host:port: %w", c.ACME.ChallengeListen, err))
	}
	if c.BehindNginx && c.ACME.ChallengeWebroot != "" &&
		!filepath.IsAbs(c.ACME.ChallengeWebroot) && !strings.HasPrefix(c.ACME.ChallengeWebroot, "/") {
		problems = append(problems, fmt.Errorf("acme.challenge_webroot must be an absolute path, got %q", c.ACME.ChallengeWebroot))
	}
	if c.MinAgentVersion != "" && !version.Release.MatchString(c.MinAgentVersion) {
		// A floor nobody can order against is worse than none: every node would read "cannot compare"
		// and the operator would believe a rule is in force.
		problems = append(problems, fmt.Errorf("min_agent_version %q is not a release; name one as vX.Y.Z",
			c.MinAgentVersion))
	}
	switch c.Enrollment.Mode {
	case ModeInvite, ModeInviteApproval, ModeOpen:
	default:
		problems = append(problems, fmt.Errorf("enrollment.mode %q is not one of %s, %s, %s",
			c.Enrollment.Mode, ModeInvite, ModeInviteApproval, ModeOpen))
	}
	if c.Policy.BlockAfterFailedCycles < 1 {
		problems = append(problems, errors.New("policy.block_after_failed_cycles must be at least 1"))
	}
	if c.Policy.ProbeRetries < 1 {
		problems = append(problems, errors.New("policy.probe_retries must be at least 1"))
	}
	if c.Policy.CheckInterval <= 0 {
		problems = append(problems, errors.New("policy.check_interval must be positive"))
	}
	if c.Policy.SyncInterval <= 0 {
		problems = append(problems, errors.New("policy.sync_interval must be positive"))
	}
	if c.Policy.MeshPoll != nil && time.Duration(*c.Policy.MeshPoll) < 0 {
		problems = append(problems, errors.New("policy.mesh_poll cannot be negative; 0 turns the poll off"))
	}
	problems = append(problems, c.Mesh.validate()...)
	problems = append(problems, c.Prober.validateVantage(c.Mesh)...)
	if c.Enrollment.Attempts < 1 {
		problems = append(problems, errors.New("enrollment.attempts must be at least 1"))
	}
	if c.Enrollment.WindowSeconds < 1 {
		problems = append(problems, errors.New("enrollment.window_seconds must be positive"))
	}
	if c.Prober.URL != "" {
		parsed, err := url.Parse(c.Prober.URL)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") {
			problems = append(problems, fmt.Errorf("prober.url %q is not an http(s) URL with a host", c.Prober.URL))
		}
	}
	if err := validateAPIPrefix(c.APIPrefix); err != nil {
		problems = append(problems, err)
	}
	for _, entry := range c.TrustedProxies {
		if err := validateProxyAddress(entry); err != nil {
			problems = append(problems, err)
		}
	}
	if !decoy.KnownTemplate(c.Decoy.Template) {
		problems = append(problems, fmt.Errorf("decoy.template %q is not one this build can generate (%s)",
			c.Decoy.Template, strings.Join(decoy.Templates(), ", ")))
	}
	if c.ACME.Directory == "" {
		problems = append(problems, errors.New("acme.directory is required"))
	}
	if c.ACME.RenewBeforeDays < 0 {
		problems = append(problems, errors.New("acme.renew_before_days cannot be negative"))
	}
	if c.ACME.Email != "" && !strings.Contains(c.ACME.Email, "@") {
		problems = append(problems, fmt.Errorf("acme.email %q is not an address", c.ACME.Email))
	}
	if _, ok := i18n.Parse(c.Locale); !ok {
		problems = append(problems, fmt.Errorf("locale %q is not one this build speaks (ru, en)", c.Locale))
	}
	if c.Subscription.HappFragment != "" && !proto.ValidHappFragment(c.Subscription.HappFragment) {
		problems = append(problems, fmt.Errorf("subscription.happ_fragment %q must look like length,interval,packets[,maxSplit]", c.Subscription.HappFragment))
	}
	for name, value := range map[string]string{
		"data_dir":        c.DataDir,
		"db_path":         c.DBPath,
		"master_key_file": c.MasterKeyFile,
		"admin_socket":    c.AdminSocket,
	} {
		if !filepath.IsAbs(value) && !strings.HasPrefix(value, "/") {
			problems = append(problems, fmt.Errorf("%s must be an absolute path, got %q", name, value))
		}
	}
	problems = append(problems, c.Security.Validate()...)
	if len(problems) > 0 {
		return fmt.Errorf("invalid configuration: %w", errors.Join(problems...))
	}
	return nil
}

func (c *Config) applyDefaults() {
	c.Security.ApplyDefaults()
	if c.Listen == "" {
		if c.BehindNginx {
			c.Listen = colocated.DefaultMNListen
		} else {
			c.Listen = ":443"
		}
	}
	if c.APIPrefix == "" {
		c.APIPrefix = DefaultAPIPrefix
	}
	if c.Decoy.Template == "" {
		c.Decoy.Template = DefaultDecoyTemplate
	}
	if c.Locale == "" {
		c.Locale = i18n.Default.String()
	}
	if c.DataDir == "" {
		c.DataDir = "/var/lib/termit/mn"
	}
	if c.DBPath == "" {
		c.DBPath = path.Join(c.DataDir, "termit.db")
	}
	if c.MasterKeyFile == "" {
		c.MasterKeyFile = "/etc/termit/mn/master.key"
	}
	if c.AdminSocket == "" {
		c.AdminSocket = "/run/termit/mn/admin.sock"
	}
	if c.ACME.Directory == "" {
		c.ACME.Directory = acme.DefaultDirectory
	}
	if c.ACME.ChallengeListen == "" {
		c.ACME.ChallengeListen = ":80"
	}
	if c.BehindNginx && c.ACME.ChallengeWebroot == "" {
		c.ACME.ChallengeWebroot = colocated.MNWebroot
	}
	if c.ACME.RenewBeforeDays == 0 {
		c.ACME.RenewBeforeDays = int(acme.DefaultRenewBefore.Hours() / 24)
	}
	if c.Enrollment.Mode == "" {
		c.Enrollment.Mode = ModeInviteApproval
	}
	if c.Enrollment.Attempts == 0 {
		c.Enrollment.Attempts = 10
	}
	if c.Enrollment.WindowSeconds == 0 {
		c.Enrollment.WindowSeconds = 900
	}
	if c.Prober.URL == "" {
		c.Prober.URL = "https://example.com/"
	}
	if c.Policy.BlockAfterFailedCycles == 0 {
		c.Policy.BlockAfterFailedCycles = 2
	}
	if c.Policy.ProbeRetries == 0 {
		c.Policy.ProbeRetries = 3
	}
	if c.Policy.CheckInterval == 0 {
		c.Policy.CheckInterval = 24 * time.Hour
	}
	if c.Policy.SyncInterval == 0 {
		c.Policy.SyncInterval = 24 * time.Hour
	}
	if c.Policy.MeshPoll == nil {
		poll := PollInterval(DefaultMeshPoll)
		c.Policy.MeshPoll = &poll
	}
}

// Lang is the configured menu language. An unusable value falls back to the default; Validate catches
// it on load, so this only matters for a value that got in another way.
func (c *Config) Lang() i18n.Lang {
	lang, ok := i18n.Parse(c.Locale)
	if !ok {
		return i18n.Default
	}
	return lang
}

// CertDir is where the server's own certificate lives.
func (c *Config) CertDir() string { return path.Join(c.DataDir, "certs") }

// ListenPort is the numeric port from Listen, for logs.
func (c *Config) ListenPort() int {
	_, port, err := net.SplitHostPort(c.Listen)
	if err != nil {
		return 0
	}
	number, err := strconv.Atoi(port)
	if err != nil {
		return 0
	}
	return number
}

// validateAPIPrefix keeps the prefix to what an URL path segment may contain, because it is pasted into
// every node's configuration and every documented example.
func validateAPIPrefix(prefix string) error {
	switch {
	case prefix == "":
		return errors.New("api_prefix cannot be empty")
	case !strings.HasPrefix(prefix, "/"):
		return fmt.Errorf("api_prefix %q must start with /", prefix)
	case len(prefix) < 2:
		return fmt.Errorf("api_prefix %q is too short to be a path", prefix)
	case strings.HasSuffix(prefix, "/"):
		return fmt.Errorf("api_prefix %q must not end with /", prefix)
	case len(prefix) > 128:
		return fmt.Errorf("api_prefix %q is longer than 128 characters", prefix)
	}
	for _, r := range prefix[1:] {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '-' || r == '_' || r == '.' || r == '~' || r == '/':
		default:
			return fmt.Errorf("api_prefix %q contains %q, which an URL path cannot carry here", prefix, r)
		}
	}
	return nil
}

// validateProxyAddress keeps http.trusted_proxies to what the listener can match: an address, or a
// block. A name is not accepted on purpose — resolving it here would make the trust decision depend on
// whatever DNS said at startup.
func validateProxyAddress(entry string) error {
	entry = strings.TrimSpace(entry)
	if entry == "" {
		return errors.New("http.trusted_proxies contains an empty entry")
	}
	if strings.Contains(entry, "/") {
		if _, _, err := net.ParseCIDR(entry); err != nil {
			return fmt.Errorf("http.trusted_proxies %q is not a CIDR block: %w", entry, err)
		}
		return nil
	}
	if net.ParseIP(entry) == nil {
		return fmt.Errorf("http.trusted_proxies %q is neither an address nor a CIDR block", entry)
	}
	return nil
}

func validateDomain(domain string) error {
	switch {
	case domain == "":
		return errors.New("domain is required")
	case len(domain) > 253:
		return fmt.Errorf("domain %q is longer than 253 characters", domain)
	case net.ParseIP(domain) != nil:
		return fmt.Errorf("domain %q is an IP address, not a host name", domain)
	case !strings.Contains(domain, "."):
		return fmt.Errorf("domain %q has no dot", domain)
	case strings.ContainsAny(domain, " /:@?#"):
		return fmt.Errorf("domain %q contains a character a host name cannot carry", domain)
	}
	return nil
}

// The three state files the security commands keep. They live beside the database, in the data
// directory the operator already backs up.
func (c *Config) FirewallPath() string  { return path.Join(c.DataDir, "firewall.json") }
func (c *Config) BansPath() string      { return path.Join(c.DataDir, "bans.json") }
func (c *Config) BlocklistPath() string { return path.Join(c.DataDir, "blocklist.txt") }

// FailuresPath is where the server writes every refused request for the ban engine. It is the server's
// answer to a node's nginx access log, and it lives beside the other security files.
func (c *Config) FailuresPath() string { return path.Join(c.DataDir, "failures.log") }
