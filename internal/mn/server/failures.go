package server

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/shogun-kub/termit/internal/harden"
)

// failureLogMax bounds the file left by months of scanners. The guard re-reads from the beginning when
// the file shrinks, so the truncation costs nothing that still matters.
const failureLogMax = 8 << 20

// failureLine is the shape internal/guard parses: the source is the first field, and the status is the
// first token after the quoted request. Nothing else in the line is read, which is why the server may
// write a request that never happened as long as the two positions hold.
const failureLine = "%s - - [%s] %q %d 0 \"-\" \"-\"\n"

// failureLog is the ban engine's input on the server: a node's guard reads nginx's access log, and the
// server is its own web server, so it writes its refusals in the same shape. Only 4xx answers are
// written, one line per refused request, and the per-source budget stops a flood from becoming a disk
// flood: the guard bans well before the budget runs out.
type failureLog struct {
	path   string
	budget *limiter
	now    func() time.Time
}

// newFailureLog returns nil when the feature is off, so every caller can record unconditionally. A file
// above the cap is truncated here, at start-up, when the guard's offset has not been saved yet.
func newFailureLog(path string, lines int, window time.Duration, now func() time.Time) *failureLog {
	if path == "" || lines <= 0 || window <= 0 {
		return nil
	}
	if info, err := os.Stat(path); err == nil && info.Size() > failureLogMax {
		_ = os.Truncate(path, 0)
	}
	return &failureLog{path: path, budget: newLimiter(lines, window, now), now: now}
}

// markBenign marks the refusal this request is about to produce as not a guess, so the ban engine never
// counts it. A node the operator disabled still holds a real token: its client gets the same 404 an
// unknown token gets, and banning it would be punishing the participant for the operator's decision.
func markBenign(w http.ResponseWriter) {
	if recorder, ok := w.(*statusRecorder); ok {
		recorder.benign = true
	}
}

// record writes one line for a refused request and nothing for an answered one. Loopback is skipped:
// the health check and the operator's own curl are not an attack, and the guard refuses to ban a
// private address anyway. A write that fails delays a ban and is not worth an error the request path
// would have to carry.
func (f *failureLog) record(r *http.Request, recorder *statusRecorder) {
	if f == nil || recorder.benign || recorder.status < 400 || recorder.status > 499 || isLoopback(r.RemoteAddr) {
		return
	}
	ip := sourceIP(r)
	if !f.budget.allow(ip) {
		return
	}
	line := fmt.Sprintf(failureLine, ip, f.now().Format("02/Jan/2006:15:04:05 -0700"),
		quotedRequest(r), recorder.status)
	file, err := os.OpenFile(f.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o640) // #nosec G304 -- a path from the configuration.
	if err != nil {
		return
	}
	defer func() { _ = file.Close() }()
	_, _ = file.WriteString(line)
}

// quotedRequest keeps the request one quoted token. A quote or a control character in the path would let
// a line parse as a different request, and the content of this field is never read. A subscription path
// keeps nothing after /sub/: the token in it is a capability, and a log file that holds one is a
// credential on disk.
func quotedRequest(r *http.Request) string {
	path := r.URL.Path
	if _, ok := strings.CutPrefix(path, "/sub/"); ok {
		path = "/sub/redacted"
	}
	request := strings.TrimSpace(r.Method + " " + path + " HTTP/1.1")
	cleaned := strings.Map(func(c rune) rune {
		switch {
		case c == '"' || c == '\\':
			return '\''
		case c < 0x20 || c == 0x7f:
			return -1
		}
		return c
	}, request)
	if len(cleaned) > 200 {
		cleaned = cleaned[:200]
	}
	return cleaned
}

// statusRecorder remembers what the handler answered, so the refusals can be told from the pages.
type statusRecorder struct {
	http.ResponseWriter
	status int
	// benign marks a refusal the handler already explained: a disabled node's link is a 404 the client
	// should see, and a line the guard should not.
	benign bool
}

func (r *statusRecorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the real writer.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// defaultFailureLines and defaultFailureWindow are the built-in budget, four times the guard's default
// threshold: a configuration that raises the threshold through the server passes its own numbers.
const (
	defaultFailureLines  = 4 * harden.DefaultPath404Attempts
	defaultFailureWindow = harden.DefaultPath404Window
)
