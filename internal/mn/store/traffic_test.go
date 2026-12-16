package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shogun-kub/termit/internal/mn/store"
)

// The registry keeps the node's own account of its budget: the numbers read back as they were
// written, and a limited node is in the one set every peer filter consults.
func TestTrafficReportRoundTrip(t *testing.T) {
	t.Parallel()
	db := openTestStore(t)
	ctx := context.Background()
	node := store.UV{
		ID: "uv_traffic", Domain: "traffic.example.com", State: store.StateActive,
		CreatedAt: time.Now().UTC(), AgentKeyHash: "hash",
	}
	if err := db.CreateUV(ctx, node); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := db.Traffic(ctx, node.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a node that never reported: %v", err)
	}

	periodEnd := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	record := store.TrafficRecord{
		Used: 12 << 30, Cap: 100 << 30, MeshUsed: 60 << 30, MeshCap: 50 << 30,
		PeriodEnd: periodEnd, Limited: true, Scope: "mesh", Reason: "the mesh's share is spent",
		At: time.Now().UTC().Truncate(time.Second),
	}
	if err := db.SaveTraffic(ctx, node.ID, record); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, err := db.Traffic(ctx, node.ID)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if got.Used != record.Used || got.Cap != record.Cap || got.MeshUsed != record.MeshUsed ||
		got.MeshCap != record.MeshCap || got.Scope != record.Scope || got.Reason != record.Reason {
		t.Fatalf("read back %+v, want %+v", got, record)
	}
	if !got.Limited || !got.PeriodEnd.Equal(periodEnd) {
		t.Fatalf("the verdict or the period changed: %+v", got)
	}

	limited, err := db.TrafficLimited(ctx)
	if err != nil {
		t.Fatalf("limited set: %v", err)
	}
	if !limited[node.ID] || len(limited) != 1 {
		t.Fatalf("limited set = %v, want the one node", limited)
	}

	// A second report replaces the first, and a cleared verdict leaves the set.
	record.Limited, record.Scope, record.Reason = false, "", ""
	if err := db.SaveTraffic(ctx, node.ID, record); err != nil {
		t.Fatalf("second save: %v", err)
	}
	limited, err = db.TrafficLimited(ctx)
	if err != nil || len(limited) != 0 {
		t.Fatalf("limited set after the reset = %v, err=%v", limited, err)
	}
}
