package agent_test

import (
	"context"
	"testing"

	"github.com/shogun-kub/termit/internal/uv/agent"
	"github.com/shogun-kub/termit/internal/uv/state"
	"github.com/shogun-kub/termit/internal/uv/traffic"
)

// fakeMesh is the core's per-user counters in memory.
type fakeMesh struct {
	counters map[string]uint64
	err      error
}

func (f *fakeMesh) UserTraffic(context.Context) (map[string]uint64, error) {
	return f.counters, f.err
}

// The mesh cap trips on the core's counters for the mesh's clients alone: the owner's own device
// keeps serving, and it is not the one dropped from the running core.
func TestMeterStepLimitsTheMeshWithoutTheOwnersDevices(t *testing.T) {
	t.Parallel()
	f := newMeterFixture(t)
	mesh := &fakeMesh{counters: map[string]uint64{"peer-uv_1@termit": 0, "owner": 0}}
	f.loop.Mesh = mesh
	f.loop.Reading = func(string) (traffic.Reading, error) { return traffic.Reading{TX: 10}, nil }

	if _, err := f.loop.MeterStep(context.Background()); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	mesh.counters = map[string]uint64{"peer-uv_1@termit": 600, "owner": 50}
	reconcile, err := f.loop.MeterStep(context.Background())
	if err != nil {
		t.Fatalf("second sample: %v", err)
	}
	if !reconcile {
		t.Fatal("the mesh cap did not ask for a reconcile")
	}
	if len(f.hot.removes) != 1 || f.hot.removes[0] != "peer-uv_1@termit" {
		t.Fatalf("dropped %v, want the mesh client alone", f.hot.removes)
	}

	st, err := state.LoadInstalled(f.state)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if st.Traffic == nil || !st.Traffic.Limited || st.Traffic.Scope != "mesh" {
		t.Fatalf("the mesh limit was not recorded: %+v", st.Traffic)
	}
	if st.Traffic.MeshUsed != 600 {
		t.Fatalf("mesh used = %d, want 600", st.Traffic.MeshUsed)
	}
}

// An unreachable core API is an unknown, not a verdict: the mesh cap does not stop anything.
func TestMeterStepLeavesTheMeshAloneWhenTheCountersFail(t *testing.T) {
	t.Parallel()
	f := newMeterFixture(t)
	f.loop.Mesh = &fakeMesh{err: context.DeadlineExceeded}
	if _, err := f.loop.MeterStep(context.Background()); err != nil {
		t.Fatalf("the sample failed: %v", err)
	}
	if len(f.hot.removes) != 0 {
		t.Fatalf("an unknown mesh usage dropped clients: %v", f.hot.removes)
	}
}

var _ agent.MeshCounters = (*fakeMesh)(nil)
