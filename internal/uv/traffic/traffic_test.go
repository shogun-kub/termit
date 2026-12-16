package traffic

import (
	"strings"
	"testing"
	"time"
)

// The first reading is a baseline, the rest are differences: a period starts with nothing counted
// even though the kernel has been counting since boot.
func TestObserveCountsOnlyWhatHappenedInThePeriod(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var snap Snapshot
	snap.PeriodStart = start
	snap.Observe(start, Reading{RX: 1000, TX: 2000})
	if got := snap.Used; got != (Usage{}) {
		t.Fatalf("the baseline was counted: %+v", got)
	}
	snap.Observe(start.Add(time.Minute), Reading{RX: 1500, TX: 2500})
	want := Usage{RX: 500, TX: 500}
	if got := snap.Used; got != want {
		t.Fatalf("used = %+v, want %+v", got, want)
	}
}

// A counter that went backwards is a reboot, not negative traffic: the reading becomes the new
// baseline and is counted once.
func TestObserveTreatsAResetAsANewBaseline(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var snap Snapshot
	snap.Observe(at, Reading{RX: 9000, TX: 9000})
	snap.Observe(at.Add(time.Minute), Reading{RX: 100, TX: 200})
	want := Usage{RX: 100, TX: 200}
	if got := snap.Used; got != want {
		t.Fatalf("used after a reset = %+v, want %+v", got, want)
	}
}

// Estimate is what `status` reads: the same arithmetic, without writing the snapshot.
func TestEstimateAddsTheLiveDifference(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	snap := Snapshot{SampledAt: at, Raw: Reading{RX: 100, TX: 400}, Used: Usage{TX: 300}}
	usage := snap.Estimate(at.Add(time.Minute), Reading{RX: 150, TX: 500})
	if got, want := usage.Total(DirectionEgress), uint64(400); got != want {
		t.Fatalf("estimate (egress) = %d, want %d", got, want)
	}
	if got, want := usage.Total(DirectionBoth), uint64(450); got != want {
		t.Fatalf("estimate (both) = %d, want %d", got, want)
	}
	if got := snap.Used.TX; got != 300 {
		t.Fatalf("Estimate changed the snapshot: %+v", snap)
	}
}

// The period starts on the configured day, in the owner's zone, and the day before it still belongs
// to the previous month's period.
func TestPeriodStart(t *testing.T) {
	t.Parallel()
	loc := time.UTC
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, loc)
	cases := []struct {
		day  int
		want time.Time
	}{
		{1, time.Date(2026, 12, 1, 0, 0, 0, 0, loc)},
		{15, time.Date(2026, 11, 15, 0, 0, 0, 0, loc)},
		{8, time.Date(2026, 12, 8, 0, 0, 0, 0, loc)},
		{28, time.Date(2026, 11, 28, 0, 0, 0, 0, loc)},
	}
	for _, tc := range cases {
		if got := PeriodStart(now, tc.day, loc); !got.Equal(tc.want) {
			t.Errorf("PeriodStart(day %d) = %s, want %s", tc.day, got, tc.want)
		}
	}
	// January rolls back into December of the year before.
	jan := time.Date(2027, 1, 3, 0, 0, 0, 0, loc)
	if got, want := PeriodStart(jan, 15, loc), time.Date(2026, 12, 15, 0, 0, 0, 0, loc); !got.Equal(want) {
		t.Errorf("January start = %s, want %s", got, want)
	}
}

// The end of a period is the same day of the following month.
func TestPeriodEnd(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	if got, want := PeriodEnd(start, time.UTC), time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("PeriodEnd = %s, want %s", got, want)
	}
}

// Proxying stops at the reserve, not at the cap, because the reserve is what keeps SSH, ACME and the
// agent working; a node without a cap is never limited.
func TestDecide(t *testing.T) {
	t.Parallel()
	if v := Decide(94<<20, 100<<20, 5<<20); v.Limited {
		t.Errorf("94 MiB of 100 with 5 free was called limited")
	}
	if v := Decide(95<<20, 100<<20, 5<<20); !v.Limited || v.Reason == "" {
		t.Errorf("the reserve boundary did not limit: %+v", v)
	}
	if v := Decide(1<<40, 0, 0); v.Limited {
		t.Errorf("a node without a cap was called limited")
	}
}

// The direction decides which half of the counters counts.
func TestUsageTotal(t *testing.T) {
	t.Parallel()
	usage := Usage{RX: 100, TX: 900}
	cases := map[string]uint64{
		DirectionEgress:  900,
		DirectionIngress: 100,
		DirectionBoth:    1000,
		"":               900,
	}
	for direction, want := range cases {
		if got := usage.Total(direction); got != want {
			t.Errorf("Total(%q) = %d, want %d", direction, got, want)
		}
	}
}

// The default interface is the one the default route uses, and the parser reads the table the way
// the kernel writes it.
func TestParseRouteTable(t *testing.T) {
	t.Parallel()
	table := "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n" +
		"eth0\t00000000\t0102A8C0\t0003\t0\t0\t100\t00000000\t0\t0\t0\n" +
		"eth1\t0002A8C0\t00000000\t0001\t0\t0\t0\t00FFFFFF\t0\t0\t0\n"
	if got := parseRouteTable(strings.NewReader(table)); got != "eth0" {
		t.Errorf("the v4 default route is %q, want eth0", got)
	}
	if got := parseRouteTable(strings.NewReader("Iface\tDestination\tGateway\te\n")); got != "" {
		t.Errorf("a table without a default route produced %q", got)
	}
}
