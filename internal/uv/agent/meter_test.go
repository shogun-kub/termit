package agent_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/shogun-kub/termit/internal/uv/agent"
	"github.com/shogun-kub/termit/internal/uv/config"
	"github.com/shogun-kub/termit/internal/uv/state"
	"github.com/shogun-kub/termit/internal/uv/traffic"
)

// meterFixture is one installed node with a budget and a scriptable interface.
type meterFixture struct {
	loop  *agent.Loop
	hot   *fakeHot
	state string
	now   time.Time
}

func newMeterFixture(t *testing.T) *meterFixture {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	st := state.New("node.example.com", now)
	st.Identity.SelfUUID = "owner-uuid"
	st.Credentials = &state.Credentials{AgentKey: "key", ProbeUUID: "probe-uuid"}
	if err := st.Save(path); err != nil {
		t.Fatalf("save state: %v", err)
	}
	hot := &fakeHot{live: []agent.LiveUser{
		{Email: "probe@termit"}, {Email: "owner"}, {Email: "peer-uv_1@termit"},
	}}
	reading := traffic.Reading{}
	f := &meterFixture{hot: hot, state: path, now: now}
	f.loop = &agent.Loop{
		StatePath: path,
		Traffic: &config.Traffic{
			Cap:         config.Bytes(1000),
			MeshCap:     config.Bytes(500),
			Reserve:     config.Bytes(100),
			PeriodStart: 1,
			Direction:   config.DirectionEgress,
			Interface:   "eth0",
		},
		Hot:     hot,
		Now:     func() time.Time { return f.now },
		Reading: func(string) (traffic.Reading, error) { return reading, nil },
	}
	return f
}

// The first sample is the baseline: nothing is enforced, but it does ask for a reconcile, because that is
// what writes the per-user counters into a config made before the budget existed. Once the reserve is
// crossed the node is limited, the state says so and every client but the probe is dropped at once.
func TestMeterStepLimitsAtTheReserve(t *testing.T) {
	t.Parallel()
	f := newMeterFixture(t)

	reconcile, err := f.loop.MeterStep(context.Background())
	if err != nil {
		t.Fatalf("first sample: %v", err)
	}
	if !reconcile {
		t.Fatal("the first sample did not ask for a reconcile")
	}
	if len(f.hot.removes) != 0 {
		t.Fatalf("the first sample dropped clients: %v", f.hot.removes)
	}

	// 899 of the 900 that the cap minus the reserve allows: still serving.
	f.loop.Reading = func(string) (traffic.Reading, error) { return traffic.Reading{TX: 899}, nil }
	if reconcile, err := f.loop.MeterStep(context.Background()); err != nil || reconcile {
		t.Fatalf("below the reserve: reconcile=%v err=%v", reconcile, err)
	}

	f.loop.Reading = func(string) (traffic.Reading, error) { return traffic.Reading{TX: 901}, nil }
	reconcile, err = f.loop.MeterStep(context.Background())
	if err != nil {
		t.Fatalf("over the reserve: %v", err)
	}
	if !reconcile {
		t.Fatal("crossing the reserve did not ask for a reconcile")
	}
	want := []string{"owner", "peer-uv_1@termit"}
	if len(f.hot.removes) != len(want) {
		t.Fatalf("dropped %v, want %v", f.hot.removes, want)
	}
	for i, email := range want {
		if f.hot.removes[i] != email {
			t.Errorf("dropped %q at %d, want %q", f.hot.removes[i], i, email)
		}
	}

	st, err := state.LoadInstalled(f.state)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if st.Traffic == nil || !st.Traffic.Limited || st.Traffic.Reason == "" {
		t.Fatalf("the limit was not recorded: %+v", st.Traffic)
	}

	// The next tick inside the same limit changes nothing and asks for nothing.
	reconcile, err = f.loop.MeterStep(context.Background())
	if err != nil || reconcile {
		t.Fatalf("still limited: reconcile=%v err=%v", reconcile, err)
	}
}

// The month turning over is the way back: the count restarts and the node asks for a cycle that
// hands the mesh its clients again.
func TestMeterStepResetsWithThePeriod(t *testing.T) {
	t.Parallel()
	f := newMeterFixture(t)
	if _, err := f.loop.MeterStep(context.Background()); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	f.loop.Reading = func(string) (traffic.Reading, error) { return traffic.Reading{TX: 5000}, nil }
	if _, err := f.loop.MeterStep(context.Background()); err != nil {
		t.Fatalf("crossing: %v", err)
	}

	f.now = time.Date(2027, 1, 15, 12, 0, 0, 0, time.UTC)
	reconcile, err := f.loop.MeterStep(context.Background())
	if err != nil {
		t.Fatalf("after the rollover: %v", err)
	}
	if !reconcile {
		t.Fatal("the new period did not ask for a reconcile")
	}
	st, err := state.LoadInstalled(f.state)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if st.Traffic.Limited {
		t.Fatal("the node is still limited in a new period")
	}
	if got := st.Traffic.Used.Total(config.DirectionEgress); got != 0 {
		t.Fatalf("the new period started with %d bytes counted", got)
	}
}

// A reading that cannot be taken is not a verdict: the node keeps serving and the error is reported.
func TestMeterStepLeavesTheNodeAloneWhenTheCountersFail(t *testing.T) {
	t.Parallel()
	f := newMeterFixture(t)
	f.loop.Reading = func(string) (traffic.Reading, error) {
		return traffic.Reading{}, errors.New("no such interface")
	}
	reconcile, err := f.loop.MeterStep(context.Background())
	if err == nil || reconcile {
		t.Fatalf("a failed read: reconcile=%v err=%v", reconcile, err)
	}
	if len(f.hot.removes) != 0 {
		t.Fatalf("a failed read dropped clients: %v", f.hot.removes)
	}
}
