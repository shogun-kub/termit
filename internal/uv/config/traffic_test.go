package config_test

import (
	"strings"
	"testing"

	"github.com/shogun-kub/termit/internal/uv/config"
)

// A size is what the operator writes: bytes, or a number with a unit. Both binary and decimal units
// are spelled the way they are named, and the round trip through Save must not drift.
func TestTrafficSizes(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		want config.Bytes
	}{
		{"5GiB", 5 << 30},
		{"5 GiB", 5 << 30},
		{"512MiB", 512 << 20},
		{"1KiB", 1 << 10},
		{"1TB", 1_000_000_000_000},
		{"2GB", 2_000_000_000},
		{"123456789", 123456789},
	}
	for _, tc := range cases {
		got, err := config.ParseBytes(tc.in)
		if err != nil {
			t.Fatalf("ParseBytes(%q): %v", tc.in, err)
		}
		if got != tc.want {
			t.Errorf("ParseBytes(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
	if _, err := config.ParseBytes("5 bananas"); err == nil {
		t.Error("ParseBytes accepted a unit it does not know")
	}
	if got := config.Bytes(5 << 30).String(); got != "5GiB" {
		t.Errorf("String() = %q, want 5GiB", got)
	}
	if got := config.Bytes(1500).String(); got != "1500" {
		t.Errorf("String() = %q, want 1500", got)
	}
}

// A block without a cap is not a meter, and a block with stray keys is a mistake: saying so beats
// silently counting nothing.
func TestTrafficNeedsACap(t *testing.T) {
	t.Parallel()
	_, err := config.Parse(strings.NewReader(`schema_version: 1
domain: node.example.com
traffic:
  mesh_cap: 5GiB
`))
	if err == nil || !strings.Contains(err.Error(), "traffic.cap is what turns the meter on") {
		t.Fatalf("err = %v, want a refusal that names the missing cap", err)
	}
}

// The whole block: defaults filled in, the mesh floor respected, the reserve under the cap.
func TestTrafficDefaultsAndLimits(t *testing.T) {
	t.Parallel()
	cfg, err := config.Parse(strings.NewReader(`schema_version: 1
domain: node.example.com
traffic:
  cap: 50GiB
  mesh_cap: 25GiB
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.Traffic == nil {
		t.Fatal("the traffic block did not survive the parse")
	}
	if got := cfg.Traffic.DirectionOrDefault(); got != config.DirectionEgress {
		t.Errorf("direction = %q, want egress", got)
	}
	if got := cfg.Traffic.PeriodDayOrDefault(); got != 1 {
		t.Errorf("period_start = %d, want 1", got)
	}
	if got := cfg.Traffic.ReserveOrDefault(); got != config.DefaultReserve {
		t.Errorf("reserve = %d, want the default %d", got, config.DefaultReserve)
	}
	if got := cfg.Traffic.MeshCapOrDefault(); got != 25<<30 {
		t.Errorf("mesh_cap = %d, want 25GiB", got)
	}
}

// A mesh cap under half the full cap is the freeloader rule, and it is a refusal at load time.
func TestTrafficRefusesAMeshCapUnderHalf(t *testing.T) {
	t.Parallel()
	_, err := config.Parse(strings.NewReader(`schema_version: 1
domain: node.example.com
traffic:
  cap: 100GiB
  mesh_cap: 20GiB
`))
	if err == nil || !strings.Contains(err.Error(), "below half") {
		t.Fatalf("err = %v, want the floor refusal", err)
	}
}

// Above the cap makes no sense either: the mesh cannot be given more than everything.
func TestTrafficRefusesAMeshCapAboveTheFullOne(t *testing.T) {
	t.Parallel()
	_, err := config.Parse(strings.NewReader(`schema_version: 1
domain: node.example.com
traffic:
  cap: 100GiB
  mesh_cap: 120GiB
`))
	if err == nil || !strings.Contains(err.Error(), "above traffic.cap") {
		t.Fatalf("err = %v, want the ceiling refusal", err)
	}
}

// A period day has to exist in every month, and a reserve has to leave something under the cap.
func TestTrafficRefusesImpossibleNumbers(t *testing.T) {
	t.Parallel()
	for _, body := range []string{
		"traffic:\n  cap: 100GiB\n  period_start: 31\n",
		"traffic:\n  cap: 100GiB\n  reserve: 100GiB\n",
		"traffic:\n  cap: 100GiB\n  direction: sideways\n",
		"traffic:\n  cap: 100GiB\n  interface: ../../etc/passwd\n",
	} {
		_, err := config.Parse(strings.NewReader("schema_version: 1\ndomain: node.example.com\n" + body))
		if err == nil {
			t.Fatalf("Parse accepted %q", body)
		}
	}
}

// The block survives a save and reload: a size written back is still the same number of bytes.
func TestTrafficRoundTrip(t *testing.T) {
	t.Parallel()
	cfg, err := config.Parse(strings.NewReader(`schema_version: 1
domain: node.example.com
traffic:
  cap: 50GiB
  mesh_cap: 30GiB
  reserve: 2GiB
  period_start: 15
  direction: both
  interface: eth0
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	body, err := cfg.Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	again, err := config.Parse(strings.NewReader(string(body)))
	if err != nil {
		t.Fatalf("Parse of the saved body: %v\n%s", err, body)
	}
	if *again.Traffic != *cfg.Traffic {
		t.Errorf("round trip changed the block:\n got %+v\nwant %+v", again.Traffic, cfg.Traffic)
	}
}
