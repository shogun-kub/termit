// Package server is the management server's HTTP surface: the agent API, the subscription endpoint,
// the two operational endpoints, and the masking site that answers everything else.
//
// Admin operations are deliberately absent. They live on a unix socket (M2.6) so that the public
// surface stays small enough to reason about: enrollment needs an invite, everything else needs an
// agent key or a subscription token.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/shogun-kub/termit/internal/acme"
	"github.com/shogun-kub/termit/internal/decoy"
	"github.com/shogun-kub/termit/internal/mn/config"
	"github.com/shogun-kub/termit/internal/mn/enroll"
	"github.com/shogun-kub/termit/internal/mn/metrics"
	"github.com/shogun-kub/termit/internal/mn/probe"
	"github.com/shogun-kub/termit/internal/mn/store"
	"github.com/shogun-kub/termit/internal/proto"
	"github.com/shogun-kub/termit/internal/version"
)

// maxBody bounds a request body. An enrollment is a few hundred bytes.
const maxBody = 64 << 10

// Options wire a Handler.
type Options struct {
	Store      *store.Store
	Enrollment *enroll.Service
	Domain     string
	// APIPrefix is the path the node API lives under, so a scanner cannot find it by trying /api/v1.
	// Empty means the built-in default, which is what tests and a configuration written before the
	// option existed expect.
	APIPrefix string
	Logger    *slog.Logger
	// Attempts is how many enrollments one address may try inside Window.
	Attempts int
	Window   time.Duration
	Now      func() time.Time
	// MasterKey derives pair credentials; it never leaves the process.
	MasterKey []byte
	// CheckInterval and SyncInterval are the timing hints a node receives.
	CheckInterval time.Duration
	SyncInterval  time.Duration
	// MinSyncDelay is how long a fresh node waits before its first own cycle.
	MinSyncDelay time.Duration
	// MinAgentVersion is the oldest node build the server declares it supports, sent in every sync
	// answer. Empty means it declares none. Read at startup, so a change needs a restart.
	MinAgentVersion string
	// MeshPoll is how often a node may ask /healthz whether the mesh changed. Zero turns the poll off
	// and every node learns a join at its next scheduled sync.
	MeshPoll time.Duration
	// Fragment and RecordFragment are carried into the sing-box subscription: they split the TLS
	// ClientHello, and the server itself never looks at them.
	Fragment       bool
	RecordFragment bool
	// FragmentParam is written into the plain list as Happ's per-link fragmentation parameter. The
	// sing-box profile carries the two switches above instead; neither transport sees the other's.
	FragmentParam string
	// Metrics receives the counters behind /metrics. Optional: a test or a plain handler runs without
	// one, and the endpoint then reports only the gauges it can read from the database.
	Metrics *metrics.Registry
	// ProberUp says whether checks can actually run. The server keeps serving either way; this is
	// what makes "every node is unknown" visible instead of mysterious.
	ProberUp bool
	// Prober runs one check and returns its result. Set when this server may be asked by a peer
	// what it sees of a node (docs/IMPLEMENTATION_PLAN.md §5.2.4); nil means it answers 503.
	Prober func(ctx context.Context, target probe.Target) (probe.Result, error)
	// CertPath is the server's own certificate; its expiry is a gauge, because a management server
	// that renews only on restart is a failure an alert should catch.
	CertPath string
	// Decoy is the masking site served at / and for every path the API does not claim. Nil means none:
	// a test, or an operator who turned it off, gets the bare 404.
	Decoy *decoy.Site
	// FailureLog is where refused requests are written for the ban engine; empty turns the input off.
	// A node's guard reads nginx's access log, and the server has no nginx in front of it, so it writes
	// the same shape itself.
	FailureLog string
	// FailureLines and FailureWindow bound the lines one source may add inside the window. The guard
	// bans long before the budget is spent, and a flood cannot grow the file without bound.
	FailureLines  int
	FailureWindow time.Duration
	// TrustLoopbackHeaders takes the client address from X-Real-IP when the peer is loopback. It is
	// set for a server behind nginx on the same host: nginx overwrites that header with
	// $remote_addr, so a public client cannot spoof it, and a public listener never sees loopback.
	TrustLoopbackHeaders bool
}

// Handler is the router plus its state.
type Handler struct {
	opts     Options
	limiter  *limiter
	subs     *limiter
	subsrc   *limiter
	failures *failureLog
	mux      *http.ServeMux
}

// Subscription limits are looser than enrollment's and counted separately. An enrollment limit
// defends a guessable invite code; a subscription token is a 256-bit secret that cannot be guessed,
// so its counter is load control. Ten requests per quarter hour is what an app doing one refresh at
// launch would hit in a week of restarts, and a client that reconnects in a loop would look like an
// attack to the owner.
const (
	subscriptionAttempts = 60
	subscriptionWindow   = 15 * time.Minute
	// subscriptionSourceAttempts is the per-address budget: one household fetching several subscriptions
	// is normal, so it is looser than the per-token one. It is also the only budget a guesser cannot
	// dodge, because every guessed token is a new key and the per-token counter starts over.
	subscriptionSourceAttempts = 2 * subscriptionAttempts
)

// New builds the router.
func New(opts Options) (*Handler, error) {
	if opts.Store == nil {
		return nil, errors.New("server: a store is required")
	}
	if opts.Enrollment == nil {
		return nil, errors.New("server: an enrollment service is required")
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Attempts == 0 {
		opts.Attempts = 10
	}
	if opts.Window == 0 {
		opts.Window = 15 * time.Minute
	}
	if opts.FailureLog != "" {
		if opts.FailureLines <= 0 {
			opts.FailureLines = defaultFailureLines
		}
		if opts.FailureWindow <= 0 {
			opts.FailureWindow = defaultFailureWindow
		}
	}
	h := &Handler{opts: opts, limiter: newLimiter(opts.Attempts, opts.Window, opts.Now),
		subs:   newLimiter(subscriptionAttempts, subscriptionWindow, opts.Now),
		subsrc: newLimiter(subscriptionSourceAttempts, subscriptionWindow, opts.Now)}
	h.failures = newFailureLog(opts.FailureLog, opts.FailureLines, opts.FailureWindow, opts.Now)
	if h.opts.APIPrefix == "" {
		h.opts.APIPrefix = config.DefaultAPIPrefix
	}
	prefix := strings.TrimRight(h.opts.APIPrefix, "/")
	h.mux = http.NewServeMux()
	// Health and the node API live under the prefix: a probe looking for /healthz or /api/v1 must find
	// nothing, or the prefix would only hide the endpoints from somebody who did not read the source.
	h.mux.HandleFunc("GET "+prefix+"/healthz", h.health)
	h.mux.HandleFunc("POST "+prefix+"/enroll", h.enroll)
	h.mux.HandleFunc("POST "+prefix+"/agent/sync", h.sync)
	h.mux.HandleFunc("POST "+prefix+"/agent/unblock", h.unblock)
	h.mux.HandleFunc("POST "+prefix+"/agent/relocate", h.relocate)

	// The replication endpoints a peer reads to keep its copy of this registry in step. They live under
	// the prefix like everything else, and the mesh credential — not the configuration — is the boundary,
	// so a server whose mesh is not configured yet still answers and can be added later without a restart.
	h.mux.HandleFunc("GET "+prefix+"/peer/snapshot", h.peerSnapshot)
	h.mux.HandleFunc("GET "+prefix+"/peer/events", h.peerEvents)
	h.mux.HandleFunc("POST "+prefix+"/peer/report", h.peerReport)
	h.mux.HandleFunc("POST "+prefix+proto.PeerProbePath, h.peerProbe)
	h.mux.HandleFunc("GET "+prefix+"/peer/state", h.peerState)
	h.mux.HandleFunc("POST "+prefix+"/peer/handoff", h.peerHandoff)
	// Metrics stay where a scrape configuration expects them, and are refused off loopback: the path is
	// not a secret, the access is.
	h.mux.HandleFunc("GET /metrics", h.metrics)
	// Subscriptions stay at /sub: the URL is handed to a client and has to survive, and the token in it
	// is a 256-bit secret, not a path a scanner can enumerate.
	h.mux.HandleFunc("GET /sub/{token}", h.subscription)
	h.mux.HandleFunc("GET /sub/{token}/json", h.subscription)
	if h.opts.Decoy != nil {
		// The catch-all is the site: every path the API does not claim is a page of an ordinary-looking
		// website, and a path that does not exist is that site's own 404 rather than Go's plain text.
		h.mux.Handle("/", newDecoyHandler(h.opts.Decoy))
	} else {
		h.mux.HandleFunc("/", h.notFound)
	}
	return h, nil
}

// ServeHTTP makes Handler an http.Handler. Every answer passes the refusal recorder, which is what gives
// the ban engine on this host the same input a node's guard gets from nginx.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	r = h.trustedRequest(r)
	if h.failures == nil {
		h.mux.ServeHTTP(w, r)
		return
	}
	recorder := &statusRecorder{ResponseWriter: w}
	h.mux.ServeHTTP(recorder, r)
	h.failures.record(r, recorder)
}

// trustedRequest takes the public client from X-Real-IP only when the server is configured behind
// nginx and the peer is loopback. Every other connection keeps the kernel's peer address.
func (h *Handler) trustedRequest(r *http.Request) *http.Request {
	if !h.opts.TrustLoopbackHeaders || !isLoopback(r.RemoteAddr) {
		return r
	}
	return withLoopbackClientIP(r)
}

// withLoopbackClientIP copies a request whose loopback peer is nginx and takes the public client
// from X-Real-IP. nginx's proxy_set_header replaces any value the client sent, so the header is
// trustworthy only when the peer is loopback and the vhost wrote it.
func withLoopbackClientIP(r *http.Request) *http.Request {
	raw := strings.TrimSpace(r.Header.Get("X-Real-IP"))
	if raw == "" {
		return r
	}
	addr, err := netip.ParseAddr(raw)
	if err != nil {
		return r
	}
	if addr.Is4In6() {
		addr = addr.Unmap()
	}
	clone := r.Clone(r.Context())
	clone.RemoteAddr = net.JoinHostPort(addr.String(), "0")
	return clone
}

func (h *Handler) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	body := map[string]any{
		"status":         "ok",
		"api_version":    proto.APIVersion,
		"build":          version.Version,
		"schema_version": store.SchemaVersion,
		"domain":         h.opts.Domain,
	}
	// The nodes poll this unauthenticated read between scheduled syncs: the digest tells them the mesh
	// they are in has changed, and the answer carries no names, only a shape.
	if mesh, err := h.meshGeneration(ctx); err != nil {
		h.opts.Logger.Error("health check: mesh generation", "err", err)
	} else {
		body["mesh_generation"] = mesh
	}
	if err := h.opts.Store.Ping(ctx); err != nil {
		body["status"] = "degraded"
		body["database"] = "unavailable"
		h.opts.Logger.Error("health check: database", "err", err)
		writeJSON(w, http.StatusServiceUnavailable, body)
		return
	}
	writeJSON(w, http.StatusOK, body)
}

// metrics is loopback-only: it describes the server's internals, and the monitoring agent that reads
// it runs on the same host.
//
// The counters are aggregates and the gauges are read here rather than cached, because a number that
// disagrees with `termit-mn status` would cost more to explain than one small query costs to run.
func (h *Handler) metrics(w http.ResponseWriter, r *http.Request) {
	if !isLoopback(r.RemoteAddr) {
		http.Error(w, "metrics are available on loopback only", http.StatusForbidden)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	snap := metrics.Snapshot{
		Version:       version.Version,
		SchemaVersion: store.SchemaVersion,
		Now:           h.opts.Now().UTC(),
		ProberUp:      h.opts.ProberUp,
	}
	if counts, err := h.opts.Store.StateCounts(ctx); err != nil {
		h.opts.Logger.Warn("metrics: state counts", "err", err)
	} else {
		snap.Nodes = counts
	}
	if queue, err := h.opts.Store.Queue(ctx, snap.Now); err != nil {
		h.opts.Logger.Warn("metrics: check queue", "err", err)
	} else {
		snap.Due, snap.OldestDue, snap.NextDue = queue.Due, queue.OldestDue, queue.NextDue
	}
	if h.opts.CertPath != "" {
		if notAfter, err := acme.CertNotAfter(h.opts.CertPath); err == nil {
			snap.CertificateNotAfter = &notAfter
		}
	}

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	if h.opts.Metrics != nil {
		h.opts.Metrics.Write(w, snap)
		return
	}
	metrics.New(snap.Now).Write(w, snap)
}

func (h *Handler) notFound(w http.ResponseWriter, r *http.Request) {
	h.opts.Logger.Debug("unknown request", "method", r.Method, "path", r.URL.Path)
	http.NotFound(w, r)
}

// enroll handles POST /api/v1/enroll.
func (h *Handler) enroll(w http.ResponseWriter, r *http.Request) {
	// Every path out of this handler is one enrollment attempt: refused unless the last line says
	// otherwise. The counter is what makes a wave of refusals visible without reading logs.
	outcome := metrics.ResultRefused
	defer func() { h.observeEnrollment(outcome) }()

	ip := sourceIP(r)
	if !h.limiter.allow(ip) {
		// The limit exists because an invite code is a guessable-length secret and enrollment is the
		// only endpoint an unauthenticated caller can reach.
		writeProblem(w, http.StatusTooManyRequests, proto.NewProblem(http.StatusTooManyRequests,
			proto.CodeRateLimited, "Too Many Requests", "too many enrollment attempts; wait and retry"))
		return
	}

	var req proto.EnrollRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		writeProblem(w, http.StatusBadRequest, proto.NewProblem(http.StatusBadRequest,
			proto.CodeURLInvalid, "Bad Request", "the body is not a valid enrollment request: "+err.Error()))
		return
	}

	result, err := h.opts.Enrollment.Enroll(r.Context(), req, ip, strings.TrimSpace(r.UserAgent()))
	if err != nil {
		var refused *enroll.Error
		if errors.As(err, &refused) {
			// Warn, not Info: a refused enrollment is the one line an operator hunting a node that
			// cannot join needs, and the service runs at Warn by default.
			h.opts.Logger.Warn("enrollment refused",
				"domain", req.Domain, "code", refused.Code, "status", refused.Status,
				"detail", refused.Detail, "ip", ip)
			writeProblem(w, refused.Status, proto.NewProblem(refused.Status, refused.Code, titleFor(refused.Status), refused.Detail))
			return
		}
		h.opts.Logger.Error("enrollment failed", "domain", req.Domain, "err", err)
		writeProblem(w, http.StatusInternalServerError, proto.NewProblem(http.StatusInternalServerError,
			proto.CodeInternal, "Internal Server Error", "the server could not complete the enrollment"))
		return
	}

	h.opts.Logger.Info("node enrolled",
		"uv", result.UV.ID, "domain", result.UV.Domain, "state", result.UV.State, "ip", ip)
	if result.UV.State == store.StatePending {
		outcome = metrics.ResultPending
	} else {
		outcome = metrics.ResultOK
	}
	// The secrets are in this response and nowhere else: no log line above carries them.
	writeJSON(w, http.StatusCreated, result.Secrets)
}

// observeEnrollment records one attempt, tolerating a handler built without a registry.
func (h *Handler) observeEnrollment(outcome string) {
	if h.opts.Metrics != nil {
		h.opts.Metrics.ObserveEnrollment(outcome)
	}
}

func titleFor(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "Bad Request"
	case http.StatusConflict:
		return "Conflict"
	case http.StatusUnauthorized:
		return "Unauthorized"
	case http.StatusTooManyRequests:
		return "Too Many Requests"
	case http.StatusServiceUnavailable:
		return "Service Unavailable"
	case http.StatusBadGateway:
		return "Bad Gateway"
	}
	return "Error"
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeProblem(w http.ResponseWriter, status int, body proto.Problem) {
	w.Header().Set("Content-Type", "application/problem+json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// sourceIP is the peer of the TCP connection. Forwarded headers are ignored on purpose: the DNS check
// exists to prove the request came from the node's own address, and a header any client can set would
// make that proof meaningless.
func sourceIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func isLoopback(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// limiter is a fixed-window counter per address: enough to stop a script guessing invite codes, and
// small enough to be obviously correct.
type limiter struct {
	mu       sync.Mutex
	attempts int
	window   time.Duration
	now      func() time.Time
	seen     map[string]*window
}

type window struct {
	count int
	start time.Time
}

func newLimiter(attempts int, period time.Duration, now func() time.Time) *limiter {
	return &limiter{attempts: attempts, window: period, now: now, seen: map[string]*window{}}
}

func (l *limiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	entry, ok := l.seen[key]
	if !ok || now.Sub(entry.start) >= l.window {
		l.seen[key] = &window{count: 1, start: now}
		// Bound the map: an attacker with a range of addresses must not grow it without limit.
		if len(l.seen) > 4096 {
			for k, v := range l.seen {
				if now.Sub(v.start) >= l.window {
					delete(l.seen, k)
				}
			}
		}
		return true
	}
	entry.count++
	return entry.count <= l.attempts
}
