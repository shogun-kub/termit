package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/shogun-kub/termit/internal/mn/store"
)

// A report reaches a replica through the journal and through a snapshot, and a node that leaves takes
// its report with it: a limit nobody can see is a limit half the mesh would ignore.
func TestTheTrafficReportReplicates(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	home, replica := twoStores(t)

	node := enrolled(t, home, "uv_meter", "meter.example.com")
	periodEnd := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	record := store.TrafficRecord{
		Used: 12 << 30, Cap: 100 << 30, MeshUsed: 60 << 30, MeshCap: 50 << 30,
		PeriodEnd: periodEnd, Limited: true, Scope: "mesh", Reason: "spent", At: time.Now().UTC().Truncate(time.Second),
	}
	if err := home.SaveTraffic(ctx, node.ID, record); err != nil {
		t.Fatalf("SaveTraffic: %v", err)
	}

	mnID, err := home.MeshID(ctx)
	if err != nil {
		t.Fatalf("MeshID: %v", err)
	}
	if _, err := replica.ApplyEvents(ctx, journal(t, home, mnID)); err != nil {
		t.Fatalf("ApplyEvents: %v", err)
	}
	got, err := replica.Traffic(ctx, node.ID)
	if err != nil {
		t.Fatalf("replica Traffic: %v", err)
	}
	if !got.Limited || got.Used != record.Used || got.Scope != record.Scope {
		t.Fatalf("replicated report = %+v, want %+v", got, record)
	}
	if limited, err := replica.TrafficLimited(ctx); err != nil || !limited[node.ID] {
		t.Fatalf("replica limited set = %v, %v", limited, err)
	}

	// A replica that starts from nothing gets it from the snapshot.
	snap, err := home.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if _, ok := snap.Traffic[node.ID]; !ok {
		t.Fatal("the snapshot carries no traffic report")
	}
	_, third := twoStores(t)
	if err := third.ApplySnapshot(ctx, snap); err != nil {
		t.Fatalf("ApplySnapshot: %v", err)
	}
	if got, err := third.Traffic(ctx, node.ID); err != nil || !got.Limited {
		t.Fatalf("snapshot report = %+v, %v; want the limit", got, err)
	}

	// The node leaves, and so does its report.
	if _, err := home.SetUVState(ctx, node.ID, store.StateRemoved, "forgotten", "admin", time.Now().UTC()); err != nil {
		t.Fatalf("SetUVState: %v", err)
	}
	if err := home.ForgetUV(ctx, node.ID); err != nil {
		t.Fatalf("ForgetUV: %v", err)
	}
	if _, err := replica.ApplyEvents(ctx, journal(t, home, mnID)[1:]); err != nil {
		t.Fatalf("ApplyEvents(after the removal): %v", err)
	}
	if _, err := replica.Traffic(ctx, node.ID); err == nil {
		t.Fatal("the report outlived its node")
	}
	if _, err := home.Traffic(ctx, node.ID); err == nil {
		t.Fatal("the home kept the report of a forgotten node")
	}
}
