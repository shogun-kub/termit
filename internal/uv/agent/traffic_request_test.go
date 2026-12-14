package agent_test

import (
	"testing"
	"time"

	"github.com/shogun-kub/termit/internal/uv/agent"
	"github.com/shogun-kub/termit/internal/uv/config"
	"github.com/shogun-kub/termit/internal/uv/state"
	"github.com/shogun-kub/termit/internal/uv/traffic"
)

// The report is gated on the server's last answer, and a node without a budget still answers: silence
// would leave a limit the operator removed standing on the server.
func TestTrafficRequest(t *testing.T) {
	t.Parallel()
	cfg := &config.Traffic{Cap: 1000, MeshCap: 500}
	snap := &traffic.Snapshot{
		PeriodStart: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		Used:        traffic.Usage{TX: 700}, Limited: true, Scope: "full", Reason: "spent",
	}

	if got := agent.TrafficRequest(cfg, &state.State{}); got != nil {
		t.Fatalf("a server that declared nothing got a report: %+v", got)
	}

	budgeted := &state.State{ServerTrafficReports: true, Traffic: snap}
	got := agent.TrafficRequest(cfg, budgeted)
	if got == nil || got.Cap != 1000 || got.MeshCap != 500 || !got.Limited || got.Scope != "full" {
		t.Fatalf("report = %+v", got)
	}
	if got.Used != 700 || got.PeriodEnd.IsZero() {
		t.Fatalf("report = %+v, want the measured bytes and the period's end", got)
	}

	empty := agent.TrafficRequest(nil, &state.State{ServerTrafficReports: true})
	if empty == nil || empty.Cap != 0 || empty.Limited {
		t.Fatalf("a node without a budget sent %+v, want an empty report", empty)
	}
}
