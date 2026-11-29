package server_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shogun-kub/termit/internal/mn/secret"
	"github.com/shogun-kub/termit/internal/mn/server"
	"github.com/shogun-kub/termit/internal/mn/store"
)

// failureLine is what internal/guard parses out of a line: the source is the first field, and the status
// is the first token after the quoted request. The test pins both, because the guard never reads the
// rest and would count a line it cannot parse as nothing.
var failureLine = regexp.MustCompile(`^(\S+) - - \[[^\]]+\] "[^"]*" (4\d\d) \d+ "-" "-"$`)

// TestTheSubscriptionTokenIsNotWritten pins the one secret a refusal line could carry: the token in a
// subscription URL is a capability, and the failure log is a file on disk.
func TestTheSubscriptionTokenIsNotWritten(t *testing.T) {
	t.Parallel()
	path := t.TempDir() + "/failures.log"
	fx := newFixtureWith(t, okProber{}, func(opts *server.Options) {
		opts.FailureLog, opts.FailureLines, opts.FailureWindow = path, 10, time.Minute
	})

	refusal(t, fx.handler, http.MethodGet, "/sub/guessed-token-abc", "203.0.113.7")
	lines := readLines(t, path)
	if len(lines) != 1 {
		t.Fatalf("lines = %q, want one", lines)
	}
	if strings.Contains(lines[0], "guessed-token-abc") {
		t.Fatalf("the line carries the subscription token: %q", lines[0])
	}
	if !strings.Contains(lines[0], "/sub/redacted") {
		t.Fatalf("the line lost the route: %q", lines[0])
	}
}

// TestAStaleLogIsTruncatedAtStart pins the only place the file shrinks: the guard re-reads from zero
// when the size drops, so a log left by months of scanners costs one write, not a re-read.
func TestAStaleLogIsTruncatedAtStart(t *testing.T) {
	t.Parallel()
	path := t.TempDir() + "/failures.log"
	if err := os.WriteFile(path, make([]byte, 9<<20), 0o600); err != nil {
		t.Fatalf("write a stale log: %v", err)
	}
	fx := newFixtureWith(t, okProber{}, func(opts *server.Options) {
		opts.FailureLog, opts.FailureLines, opts.FailureWindow = path, 10, time.Minute
	})

	refusal(t, fx.handler, http.MethodGet, "/nope", "203.0.113.7")
	lines := readLines(t, path)
	if len(lines) != 1 || !failureLine.MatchString(lines[0]) {
		t.Fatalf("after the truncation the file holds %d bytes of %q, want one line", len(lines), lines)
	}
}

// TestADisabledNodesLinkIsNotFoundButNotCounted pins the trade the operator asked for: a node that was
// disabled keeps a real token, so its client still polls and still gets 404 — and the ban engine must not
// read that as a guess. An unknown token keeps counting.
func TestADisabledNodesLinkIsNotFoundButNotCounted(t *testing.T) {
	t.Parallel()
	path := t.TempDir() + "/failures.log"
	fx := newFixtureWith(t, okProber{}, func(opts *server.Options) {
		opts.FailureLog, opts.FailureLines, opts.FailureWindow = path, 10, time.Minute
	})

	const token = "real-token-of-a-disabled-node"
	sealed, err := secret.Seal(masterKey, token)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	ctx := context.Background()
	if err := fx.store.SetSubTokenHash(ctx, fx.nodeID, secret.Digest(token), sealed); err != nil {
		t.Fatalf("SetSubTokenHash: %v", err)
	}
	if _, err := fx.store.SetUVState(ctx, fx.nodeID, store.StateRemoved, "test", "test", testNow); err != nil {
		t.Fatalf("SetUVState: %v", err)
	}

	if got := refusal(t, fx.handler, http.MethodGet, "/sub/"+token, "203.0.113.7"); got != http.StatusNotFound {
		t.Fatalf("a disabled node's link = %d, want 404", got)
	}
	if lines := readLines(t, path); len(lines) != 0 {
		t.Fatalf("the disabled node's refusal was counted: %q", lines)
	}

	if got := refusal(t, fx.handler, http.MethodGet, "/sub/not-a-real-token", "203.0.113.7"); got != http.StatusNotFound {
		t.Fatalf("an unknown token = %d, want 404", got)
	}
	if lines := readLines(t, path); len(lines) != 1 {
		t.Fatalf("an unknown token was not counted: %q", lines)
	}
}

func refusal(t *testing.T, handler http.Handler, method, path, source string) int {
	t.Helper()
	request := httptest.NewRequest(method, path, nil)
	request.RemoteAddr = source + ":51234"
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder.Code
}

func readLines(t *testing.T, path string) []string {
	t.Helper()
	body, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	text := strings.TrimSpace(string(body))
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// TestARefusalIsWrittenForTheGuard pins the shape: the ban engine on this host reads the same file a
// node's guard reads from nginx, so a line the parser cannot place is a refusal that never bans.
func TestARefusalIsWrittenForTheGuard(t *testing.T) {
	t.Parallel()
	path := t.TempDir() + "/failures.log"
	fx := newFixtureWith(t, okProber{}, func(opts *server.Options) {
		opts.FailureLog, opts.FailureLines, opts.FailureWindow = path, 10, time.Minute
	})

	if got := refusal(t, fx.handler, http.MethodGet, "/nope", "203.0.113.7"); got != http.StatusNotFound {
		t.Fatalf("GET /nope = %d, want 404", got)
	}
	lines := readLines(t, path)
	if len(lines) != 1 {
		t.Fatalf("lines = %d, want 1: %q", len(lines), lines)
	}
	match := failureLine.FindStringSubmatch(lines[0])
	if match == nil {
		t.Fatalf("the line is not one the guard can parse: %q", lines[0])
	}
	if match[1] != "203.0.113.7" {
		t.Fatalf("source = %q, want 203.0.113.7", match[1])
	}
	if match[2] != "404" {
		t.Fatalf("status = %q, want 404", match[2])
	}
}

// TestAnAnsweredRequestAndLoopbackAreNotWritten pins the two things a ban engine must not see: a page the
// server meant to serve, and the operator's own health check.
func TestAnAnsweredRequestAndLoopbackAreNotWritten(t *testing.T) {
	t.Parallel()
	path := t.TempDir() + "/failures.log"
	fx := newFixtureWith(t, okProber{}, func(opts *server.Options) {
		opts.FailureLog, opts.FailureLines, opts.FailureWindow = path, 10, time.Minute
	})

	if got := refusal(t, fx.handler, http.MethodGet, "/api/v1/healthz", "203.0.113.7"); got != http.StatusOK {
		t.Fatalf("healthz = %d, want 200", got)
	}
	if got := refusal(t, fx.handler, http.MethodGet, "/nope", "127.0.0.1"); got != http.StatusNotFound {
		t.Fatalf("loopback = %d, want 404", got)
	}
	if lines := readLines(t, path); len(lines) != 0 {
		t.Fatalf("lines = %q, want none", lines)
	}
}

// TestOneSourceCannotFloodTheFile pins the budget: the guard bans at its threshold, and a flood after
// that must not turn into an unbounded file. A second source keeps its own budget.
func TestOneSourceCannotFloodTheFile(t *testing.T) {
	t.Parallel()
	path := t.TempDir() + "/failures.log"
	fx := newFixtureWith(t, okProber{}, func(opts *server.Options) {
		opts.FailureLog, opts.FailureLines, opts.FailureWindow = path, 2, time.Minute
	})

	for i := 0; i < 5; i++ {
		refusal(t, fx.handler, http.MethodGet, "/nope", "203.0.113.7")
	}
	refusal(t, fx.handler, http.MethodGet, "/nope", "203.0.113.8")
	if lines := readLines(t, path); len(lines) != 3 {
		t.Fatalf("lines = %d, want 3 (two from one source, one from another): %q", len(lines), lines)
	}
}

// TestTheSubscriptionBudgetIsPerSource pins the fix the ban engine depends on: every guessed token is a
// new key for the per-token counter, so only a per-address budget can end a token brute force.
func TestTheSubscriptionBudgetIsPerSource(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)

	var limited int
	for i := 0; i < 200; i++ {
		status := refusal(t, fx.handler, http.MethodGet, "/sub/"+strconv.Itoa(i), "203.0.113.9")
		if status == http.StatusTooManyRequests {
			limited = i
			break
		}
		if status != http.StatusNotFound {
			t.Fatalf("guess %d = %d, want 404 until the budget is spent", i, status)
		}
	}
	if limited == 0 {
		t.Fatal("200 guesses from one address were all answered: the per-address budget never fired")
	}
	if status := refusal(t, fx.handler, http.MethodGet, "/sub/one", "203.0.113.10"); status != http.StatusNotFound {
		t.Fatalf("a second address = %d, want 404: one source's budget must not touch another", status)
	}
}
