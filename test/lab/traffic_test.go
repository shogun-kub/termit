//go:build lab

package lab_test

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shogun-kub/termit/test/lab"
)

// TestLabTrafficCap gives a node a budget it has already spent and follows the consequence the whole way:
// the node keeps the server's probe and drops every client, the registry says so, and the other nodes stop
// offering it. Then the budget is taken away and the reverse has to happen on its own — including the
// server forgetting the limit, which is the part that would otherwise outlive its cause.
func TestLabTrafficCap(t *testing.T) {
	l := lab.FromEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()

	const config = "/etc/termit/uv/config.yaml"
	backup := "/root/termit-lab-traffic.bak"
	uv := l.UV1
	witness := l.UV2
	domain := statusDomain(t, ctx, uv)

	// A crashed earlier run leaves its budget behind: the backup is the only record of the file it
	// replaced, so restoring it first is what makes this test re-runnable.
	if out, err := uv.Run(ctx, "test -f "+backup+" && echo yes"); err == nil && strings.TrimSpace(out) == "yes" {
		uv.MustRun(t, ctx, "cp "+backup+" "+config)
	}
	uv.MustRun(t, ctx, "cp "+config+" "+backup)
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cleanCancel()
		uv.MustRun(t, cleanCtx, "cp "+backup+" "+config+"; rm -f "+backup)
		uv.MustRun(t, cleanCtx, "systemctl restart termit-uv-agent")
		_, _ = uv.Run(cleanCtx, "termit-uv sync")
		_, _ = witness.Run(cleanCtx, "termit-uv sync")
	})

	baseline := peerCount(t, ctx, witness)
	if baseline < 1 {
		t.Fatalf("the witness sees %d peer(s) before the budget", baseline)
	}

	// A cap below what the node has already carried this month: the next sample crosses it without the
	// test having to generate traffic, and the default reserve is a tenth of the cap.
	uv.MustRun(t, ctx, "printf '\\ntraffic:\\n  cap: 1KiB\\n' >> "+config)
	uv.MustRun(t, ctx, "systemctl restart termit-uv-agent")

	if err := lab.WaitFor(ctx, 3*time.Minute, 10*time.Second, "the node to reach its cap", func(ctx context.Context) (bool, error) {
		return strings.Contains(uv.MustRun(t, ctx, "termit-uv status"), "cap reached"), nil
	}); err != nil {
		t.Fatalf("%v\n%s", err, uv.MustRun(t, ctx, "termit-uv status"))
	}

	// The server learns it from the report the meter sends with the next sync.
	if err := lab.WaitFor(ctx, 2*time.Minute, 5*time.Second, "the registry to say the node is limited", func(ctx context.Context) (bool, error) {
		return strings.Contains(l.MustMNAdmin(t, ctx, "uv", "show", domain), "limited"), nil
	}); err != nil {
		t.Fatalf("%v\n%s", err, l.MustMNAdmin(t, ctx, "uv", "show", domain))
	}

	// And every other node stops offering it: a link to a node that refuses clients answers nothing.
	witnessPeers := func() int {
		witness.MustRun(t, ctx, "termit-uv sync")
		return peerCount(t, ctx, witness)
	}
	if err := lab.WaitFor(ctx, 2*time.Minute, 5*time.Second, "the witness to drop the limited node", func(context.Context) (bool, error) {
		return witnessPeers() == baseline-1, nil
	}); err != nil {
		t.Fatalf("%v\n%s", err, witness.MustRun(t, ctx, "termit-uv status"))
	}

	// Taking the budget away has to clear the limit everywhere: the node serves again, the registry
	// forgets, and the witness offers it again.
	uv.MustRun(t, ctx, "cp "+backup+" "+config+"; rm -f "+backup+"; systemctl restart termit-uv-agent")
	uv.MustRun(t, ctx, "termit-uv sync")
	if out := uv.MustRun(t, ctx, "termit-uv status"); strings.Contains(out, "cap reached") {
		t.Fatalf("the node still reports a cap after the budget was removed:\n%s", out)
	}
	if err := lab.WaitFor(ctx, 2*time.Minute, 5*time.Second, "the registry to forget the limit", func(ctx context.Context) (bool, error) {
		return !strings.Contains(l.MustMNAdmin(t, ctx, "uv", "show", domain), "limited"), nil
	}); err != nil {
		t.Fatalf("%v\n%s", err, l.MustMNAdmin(t, ctx, "uv", "show", domain))
	}
	if err := lab.WaitFor(ctx, 2*time.Minute, 5*time.Second, "the witness to offer the node again", func(context.Context) (bool, error) {
		return witnessPeers() == baseline, nil
	}); err != nil {
		t.Fatalf("%v\n%s", err, witness.MustRun(t, ctx, "termit-uv status"))
	}
}

// peerCount is what `termit-uv status` says the node's mesh has.
func peerCount(t *testing.T, ctx context.Context, m *lab.Machine) int {
	t.Helper()
	out := m.MustRun(t, ctx, "termit-uv status")
	i := strings.Index(out, "peers:")
	if i < 0 {
		t.Fatalf("status does not say how many peers there are:\n%s", out)
	}
	rest := strings.TrimSpace(out[i+len("peers:"):])
	end := 0
	for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
		end++
	}
	if end == 0 {
		t.Fatalf("status does not say how many peers there are:\n%s", out)
	}
	n, err := strconv.Atoi(rest[:end])
	if err != nil {
		t.Fatalf("peer count %q: %v", rest[:end], err)
	}
	return n
}
