package traffic

import (
	"testing"
	"time"
)

// The mesh total is arithmetic across restarts: a smaller total is the core restarting, not negative
// traffic, and the period keeps what it already counted.
func TestObserveMeshSurvivesACoreRestart(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	var snap Snapshot
	snap.PeriodStart = start
	snap.ObserveMesh(1000)
	if snap.MeshUsed != 0 {
		t.Fatalf("the baseline was counted: %d", snap.MeshUsed)
	}
	snap.ObserveMesh(1600)
	if snap.MeshUsed != 600 {
		t.Fatalf("mesh used = %d, want 600", snap.MeshUsed)
	}
	snap.ObserveMesh(50) // the core restarted
	if snap.MeshUsed != 650 {
		t.Fatalf("after a restart mesh used = %d, want 650", snap.MeshUsed)
	}
}
