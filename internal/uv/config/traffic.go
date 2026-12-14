package config

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/shogun-kub/termit/internal/uv/traffic"
)

// Bytes is a byte count as the configuration writes it: a plain integer means bytes, a string may
// carry a unit. Binary units are spelled with an "i" (KiB, MiB, GiB, TiB) and decimal ones without
// (KB, MB, GB, TB), because that is the difference the suffixes already name.
type Bytes uint64

// byteUnits are tried longest-first, so "MiB" is not read as "B".
var byteUnits = []struct {
	suffix string
	scale  uint64
}{
	{"TiB", 1 << 40}, {"GiB", 1 << 30}, {"MiB", 1 << 20}, {"KiB", 1 << 10},
	{"TB", 1_000_000_000_000}, {"GB", 1_000_000_000}, {"MB", 1_000_000}, {"KB", 1_000},
}

// ParseBytes reads a size: "5GiB", "512 MiB", "1TB" or a plain number of bytes.
func ParseBytes(text string) (Bytes, error) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return 0, errors.New("a size is empty")
	}
	upper := strings.ToUpper(trimmed)
	scale := uint64(1)
	for _, unit := range byteUnits {
		if strings.HasSuffix(upper, strings.ToUpper(unit.suffix)) {
			scale = unit.scale
			upper = strings.TrimSpace(strings.TrimSuffix(upper, strings.ToUpper(unit.suffix)))
			break
		}
	}
	value, err := strconv.ParseUint(upper, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%q is not a size: write bytes, or a number with KiB, MiB, GiB, TiB, KB, MB, GB or TB", text)
	}
	if value > ^uint64(0)/scale {
		return 0, fmt.Errorf("%q is too large", text)
	}
	return Bytes(value * scale), nil
}

// UnmarshalYAML accepts both a YAML integer and a string with a unit.
func (b *Bytes) UnmarshalYAML(node *yaml.Node) error {
	value, err := ParseBytes(node.Value)
	if err != nil {
		return err
	}
	*b = value
	return nil
}

// MarshalYAML writes the largest whole unit, so a saved configuration stays readable and the bytes
// do not drift.
func (b Bytes) MarshalYAML() (any, error) { return b.String(), nil }

// IsZero lets `omitempty` drop the key when nothing is set.
func (b Bytes) IsZero() bool { return b == 0 }

// String is the size in the largest unit that divides it exactly.
func (b Bytes) String() string {
	if b == 0 {
		return "0"
	}
	for _, unit := range byteUnits {
		if uint64(b)%unit.scale == 0 {
			return strconv.FormatUint(uint64(b)/unit.scale, 10) + unit.suffix
		}
	}
	return strconv.FormatUint(uint64(b), 10)
}

// Traffic is the node's byte budget for a period. Absent means no meter at all: a node that never
// set a limit writes no block and behaves exactly as before.
type Traffic struct {
	// Cap is the full limit: every byte the interface carries, proxied or not.
	Cap Bytes `yaml:"cap,omitempty"`
	// MeshCap is the part of it the mesh's users may spend. The owner's own devices are not mesh
	// users and are counted against Cap only.
	MeshCap Bytes `yaml:"mesh_cap,omitempty"`
	// Reserve stays free under Cap for SSH, ACME, the decoy and the agent.
	Reserve Bytes `yaml:"reserve,omitempty"`
	// PeriodStart is the day of the month the provider's billing period starts on.
	PeriodStart int `yaml:"period_start,omitempty"`
	// Direction is the traffic that counts: egress (the default), ingress, or both.
	Direction string `yaml:"direction,omitempty"`
	// Interface is the interface counted; empty means the one the default route leaves through.
	Interface string `yaml:"interface,omitempty"`
}

// Traffic counting directions, as the meter names them.
const (
	DirectionEgress  = traffic.DirectionEgress
	DirectionIngress = traffic.DirectionIngress
	DirectionBoth    = traffic.DirectionBoth
)

// DefaultReserve is what stays free under the cap when the operator does not say.
const DefaultReserve = 5 << 30

// DirectionOrDefault is the counted direction, egress when unset.
func (t Traffic) DirectionOrDefault() string {
	if t.Direction == "" {
		return DirectionEgress
	}
	return t.Direction
}

// PeriodDayOrDefault is the day the period starts on, the first when unset.
func (t Traffic) PeriodDayOrDefault() int {
	if t.PeriodStart == 0 {
		return 1
	}
	return t.PeriodStart
}

// MeshCapOrDefault is the mesh's share: the whole cap unless the operator narrowed it.
func (t Traffic) MeshCapOrDefault() Bytes {
	if t.MeshCap == 0 {
		return t.Cap
	}
	return t.MeshCap
}

// ReserveOrDefault is the headroom under the cap. Five gibibytes is plenty for a month of SSH, ACME
// and sync on a normal plan; a smaller cap gets a tenth of itself instead, because a reserve that
// does not fit the plan is not a reserve.
func (t Traffic) ReserveOrDefault() Bytes {
	if t.Reserve != 0 {
		return t.Reserve
	}
	if t.Cap > DefaultReserve {
		return DefaultReserve
	}
	if tenth := t.Cap / 10; tenth > 0 {
		return tenth
	}
	return 1
}

// validate reports everything wrong with the block, so one run lists all of it.
func (t Traffic) validate() []error {
	var problems []error
	if t.Cap == 0 {
		if t.MeshCap != 0 || t.Reserve != 0 || t.PeriodStart != 0 || t.Direction != "" || t.Interface != "" {
			problems = append(problems, errors.New(
				"traffic.cap is what turns the meter on: set it, or drop the rest of the traffic block"))
		}
		return problems
	}
	switch t.DirectionOrDefault() {
	case DirectionEgress, DirectionIngress, DirectionBoth:
	default:
		problems = append(problems, fmt.Errorf("traffic.direction %q must be egress, ingress or both", t.Direction))
	}
	if day := t.PeriodDayOrDefault(); day < 1 || day > 28 {
		// Every month has a 28th; a later day would skip February rather than mean the last day.
		problems = append(problems, fmt.Errorf("traffic.period_start must be between 1 and 28, got %d", day))
	}
	mesh := t.MeshCapOrDefault()
	if mesh < t.Cap/2 {
		problems = append(problems, fmt.Errorf(
			"traffic.mesh_cap %s is below half of traffic.cap %s; the mesh keeps at least half",
			mesh, t.Cap))
	}
	if mesh > t.Cap {
		problems = append(problems, fmt.Errorf("traffic.mesh_cap %s is above traffic.cap %s", mesh, t.Cap))
	}
	if reserve := t.ReserveOrDefault(); reserve >= t.Cap {
		problems = append(problems, fmt.Errorf("traffic.reserve %s leaves nothing of traffic.cap %s",
			reserve, t.Cap))
	}
	if t.Interface != "" && !interfacePattern.MatchString(t.Interface) {
		problems = append(problems, fmt.Errorf("traffic.interface %q is not an interface name", t.Interface))
	}
	return problems
}
