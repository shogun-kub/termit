package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/shogun-kub/termit/internal/uv/config"
	"github.com/shogun-kub/termit/internal/uv/state"
	"github.com/shogun-kub/termit/internal/uv/traffic"
)

// jsonTraffic is the meter as the state file and the live interface counters describe it. It is a
// report, not a promise: the agent enforces the cap, `status` only shows what it would decide.
type jsonTraffic struct {
	Cap         uint64    `json:"cap"`
	MeshCap     uint64    `json:"mesh_cap"`
	Reserve     uint64    `json:"reserve"`
	Used        uint64    `json:"used"`
	MeshUsed    uint64    `json:"mesh_used,omitempty"`
	Direction   string    `json:"direction"`
	Interface   string    `json:"interface"`
	PeriodStart time.Time `json:"period_start"`
	PeriodEnd   time.Time `json:"period_end"`
	Limited     bool      `json:"limited"`
	Scope       string    `json:"scope,omitempty"`
	Detail      string    `json:"detail,omitempty"`
}

// describeTraffic builds the report. A counter that cannot be read is a detail, not a failure: the
// rest of the status is still worth printing on a host whose interface was renamed.
func describeTraffic(cfg *config.Config, node *state.State, now time.Time) jsonTraffic {
	block := cfg.Traffic
	out := jsonTraffic{
		Cap:       uint64(block.Cap),
		MeshCap:   uint64(block.MeshCapOrDefault()),
		Reserve:   uint64(block.ReserveOrDefault()),
		Direction: block.DirectionOrDefault(),
	}
	loc := time.Local
	start := traffic.PeriodStart(now, block.PeriodDayOrDefault(), loc)
	out.PeriodStart = start
	out.PeriodEnd = traffic.PeriodEnd(start, loc)

	iface := block.Interface
	if iface == "" {
		named, err := traffic.DefaultInterface()
		if err != nil {
			out.Detail = err.Error()
			return out
		}
		iface = named
	}
	out.Interface = iface
	reading, err := traffic.Read(iface)
	if err != nil {
		out.Detail = err.Error()
		return out
	}

	// A snapshot from an earlier period says nothing about this one: the agent resets it on its first
	// sample after the boundary, and until then the honest number is zero.
	if node.Traffic != nil && node.Traffic.PeriodStart.Equal(start) {
		out.Used = node.Traffic.Estimate(now, reading).Total(block.DirectionOrDefault())
		out.Limited = node.Traffic.Limited
		out.Scope = node.Traffic.Scope
		out.MeshUsed = node.Traffic.MeshUsed
	}
	if out.Limited {
		out.Detail = "the cap is spent; proxying is off until the period ends"
	}
	return out
}

// describeTrafficLine is the one line `termit-uv status` prints for the meter.
func describeTrafficLine(t jsonTraffic) string {
	used := humanBytes(t.Used)
	cap := humanBytes(t.Cap)
	share := "cap"
	if t.Scope == "mesh" {
		share = "mesh share"
	}
	if t.Limited {
		return fmt.Sprintf("%s reached: %s of %s; proxying is off until %s",
			share, used, cap, t.PeriodEnd.Format("2006-01-02"))
	}
	line := fmt.Sprintf("%s of %s used (%s kept free), ends %s",
		used, cap, humanBytes(t.Reserve), t.PeriodEnd.Format("2006-01-02"))
	if t.MeshCap > 0 && t.MeshCap != t.Cap {
		line += fmt.Sprintf("; mesh %s of %s", humanBytes(t.MeshUsed), humanBytes(t.MeshCap))
	}
	if t.Detail != "" {
		line += "; " + t.Detail
	}
	return line
}

// humanBytes is a size for the eye: one decimal in the largest unit that fits.
func humanBytes(n uint64) string {
	units := []struct {
		suffix string
		scale  uint64
	}{{"TiB", 1 << 40}, {"GiB", 1 << 30}, {"MiB", 1 << 20}, {"KiB", 1 << 10}}
	for _, unit := range units {
		if n >= unit.scale {
			return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/float64(unit.scale)), ".0") + " " + unit.suffix
		}
	}
	return fmt.Sprintf("%d B", n)
}
