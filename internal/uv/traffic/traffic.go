// Package traffic meters the bytes a node's interface carries in a billing period, so the node can
// stop proxying before its provider does.
//
// The meter reads the kernel's counters, keeps the arithmetic in the agent's state file and survives
// a restart or a reboot: a counter that went backwards means the interface or the machine restarted,
// so the reading itself becomes the delta instead of a negative step.
package traffic

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The directions a period can count. Egress is the default: it is what most providers bill
// and what a proxy mostly sends.
const (
	DirectionEgress  = "egress"
	DirectionIngress = "ingress"
	DirectionBoth    = "both"
)

// Reading is one interface's cumulative counters, in bytes since boot.
type Reading struct {
	RX uint64 `json:"rx"`
	TX uint64 `json:"tx"`
}

// NetworkRoot is where the counters live. A test points it at a fixture directory.
var NetworkRoot = "/sys/class/net"

// Read returns the counters of one interface.
func Read(iface string) (Reading, error) {
	rx, err := readCounter(iface, "rx_bytes")
	if err != nil {
		return Reading{}, err
	}
	tx, err := readCounter(iface, "tx_bytes")
	if err != nil {
		return Reading{}, err
	}
	return Reading{RX: rx, TX: tx}, nil
}

func readCounter(iface, name string) (uint64, error) {
	data, err := os.ReadFile(filepath.Join(NetworkRoot, iface, "statistics", name)) // #nosec G304 -- the interface name is validated by the configuration.
	if err != nil {
		return 0, fmt.Errorf("read %s of %s: %w", name, iface, err)
	}
	value, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%s of %s is not a number: %w", name, iface, err)
	}
	return value, nil
}

// DefaultInterface is the interface the default route leaves through: the v4 table first, then the
// v6 one, because a node without an IPv4 default route still has traffic to count.
func DefaultInterface() (string, error) {
	if data, err := os.ReadFile("/proc/net/route"); err == nil { // #nosec G304 -- a proc file.
		if iface := parseRouteTable(strings.NewReader(string(data))); iface != "" {
			return iface, nil
		}
	}
	if data, err := os.ReadFile("/proc/net/ipv6_route"); err == nil { // #nosec G304 -- a proc file.
		if iface := parseRouteTable6(strings.NewReader(string(data))); iface != "" {
			return iface, nil
		}
	}
	return "", errors.New("no default route: name the interface in traffic.interface")
}

// parseRouteTable finds the interface of the v4 default route in /proc/net/route.
func parseRouteTable(r io.Reader) string {
	scanner := bufio.NewScanner(r)
	scanner.Scan() // the header
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 8 {
			continue
		}
		if fields[1] == "00000000" && fields[7] == "00000000" {
			return fields[0]
		}
	}
	return ""
}

// parseRouteTable6 finds the interface of the v6 default route in /proc/net/ipv6_route.
func parseRouteTable6(r io.Reader) string {
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 10 {
			continue
		}
		if fields[0] == strings.Repeat("0", 32) && fields[1] == "00" && fields[9] != "lo" {
			return fields[9]
		}
	}
	return ""
}

// Usage is what a period has counted so far, per direction.
type Usage struct {
	RX uint64 `json:"rx"`
	TX uint64 `json:"tx"`
}

// Total is the usage in the configured direction.
func (u Usage) Total(direction string) uint64 {
	switch direction {
	case DirectionIngress:
		return u.RX
	case DirectionBoth:
		return u.RX + u.TX
	default:
		return u.TX
	}
}

// Snapshot is the meter's arithmetic as the state file keeps it. The raw counters are kept beside the
// usage so the next reading only has to add what happened in between.
type Snapshot struct {
	// PeriodStart is the first instant of the period this usage belongs to.
	PeriodStart time.Time `json:"period_start,omitempty"`
	// SampledAt is when Raw was read.
	SampledAt time.Time `json:"sampled_at,omitempty"`
	// Raw is the kernel's cumulative counters at SampledAt.
	Raw Reading `json:"raw"`
	// Used is what the period has counted, in both directions.
	Used Usage `json:"used"`
	// Limited is set when the budget ran out and proxying was stopped.
	Limited   bool      `json:"limited,omitempty"`
	LimitedAt time.Time `json:"limited_at,omitempty"`
	// Scope names what tripped: "full" or "mesh". Empty while the node is not limited.
	Scope string `json:"scope,omitempty"`
	// Reason names the cap that stopped it, for the status line and the server's report.
	Reason string `json:"reason,omitempty"`
	// MeshRaw is the core's per-user total for the mesh's clients at the last sample, MeshUsed
	// what the period counted of them, and MeshSeen separates "not sampled yet" from zero.
	MeshRaw  uint64 `json:"mesh_raw,omitempty"`
	MeshUsed uint64 `json:"mesh_used,omitempty"`
	MeshSeen bool   `json:"mesh_seen,omitempty"`
}

// Observe folds a fresh reading into the snapshot. The first reading of a period only sets the
// baseline; after that the difference is added.
func (s *Snapshot) Observe(at time.Time, r Reading) {
	if s.SampledAt.IsZero() {
		s.Raw, s.SampledAt = r, at
		return
	}
	s.Used.RX += delta(s.Raw.RX, r.RX)
	s.Used.TX += delta(s.Raw.TX, r.TX)
	s.Raw, s.SampledAt = r, at
}

// delta is the bytes since the previous reading. A smaller reading means the counters were reset by
// a reboot or by the interface going down, so the reading itself is the new baseline.
func delta(before, after uint64) uint64 {
	if after < before {
		return after
	}
	return after - before
}

// ObserveMesh folds the core's per-user total for the mesh into the snapshot. The counters live
// in the core and reset when it restarts, so a total below the last one is a new baseline and
// not negative traffic.
func (s *Snapshot) ObserveMesh(total uint64) {
	if !s.MeshSeen {
		s.MeshRaw, s.MeshSeen = total, true
		return
	}
	s.MeshUsed += delta(s.MeshRaw, total)
	s.MeshRaw = total
}

// Estimate is what the period would show with a reading taken now, without writing anything. It is
// what a read-only command uses; the agent calls Observe instead.
func (s Snapshot) Estimate(now time.Time, r Reading) Usage {
	usage := s.Used
	if s.SampledAt.IsZero() {
		usage = Usage{}
		return usage
	}
	usage.RX += delta(s.Raw.RX, r.RX)
	usage.TX += delta(s.Raw.TX, r.TX)
	return usage
}

// PeriodStart is the first instant of the period containing now: the configured day of the month at
// midnight in loc, or the previous month's when now is still before it.
func PeriodStart(now time.Time, day int, loc *time.Location) time.Time {
	if day < 1 || day > 28 {
		day = 1
	}
	local := now.In(loc)
	start := time.Date(local.Year(), local.Month(), day, 0, 0, 0, 0, loc)
	if local.Before(start) {
		start = time.Date(local.Year(), local.Month()-1, day, 0, 0, 0, 0, loc)
	}
	return start.UTC()
}

// PeriodEnd is when the next period starts: the same day of the following month.
func PeriodEnd(start time.Time, loc *time.Location) time.Time {
	local := start.In(loc)
	return time.Date(local.Year(), local.Month()+1, local.Day(), 0, 0, 0, 0, loc).UTC()
}

// Verdict is the meter's answer about the budget.
type Verdict struct {
	// Used is what the period has counted.
	Used uint64
	// Cap is the full limit; zero means there is no meter.
	Cap uint64
	// Reserve is the headroom that must stay free under Cap.
	Reserve uint64
	// Limited is set when proxying must stop.
	Limited bool
	// Reason names the limit that tripped, for the status line and the server's report.
	Reason string
}

// Decide says whether the budget is spent. Proxying stops at the reserve, not at the cap, because
// what is left has to cover the owner's SSH, the ACME renewal and the agent's own sync.
func Decide(used, cap, reserve uint64) Verdict {
	v := Verdict{Used: used, Cap: cap, Reserve: reserve}
	if cap == 0 {
		return v
	}
	limit := cap
	if reserve < cap {
		limit = cap - reserve
	}
	if used >= limit {
		v.Limited = true
		v.Reason = "the traffic cap is spent"
	}
	return v
}
