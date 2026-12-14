package agent

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/shogun-kub/termit/internal/proto"
	"github.com/shogun-kub/termit/internal/uv/config"
	"github.com/shogun-kub/termit/internal/uv/state"
	"github.com/shogun-kub/termit/internal/uv/traffic"
)

const (
	// meterTick is how often the meter samples the interface. A minute costs nothing and is fine
	// enough for a budget of gibibytes.
	meterTick = time.Minute
	// probeEmail is the server's own client on this node. It stays when the node is limited: the prober
	// has to keep proving the node reachable, or a spent budget would read as a failure.
	probeEmail = "probe@termit"
	// meshEmailPrefix is how the applier names a mesh client: the owner's own devices and the
	// server's probe are the two kinds that are not one.
	meshEmailPrefix = "peer-"
)

// isMeshEmail reports whether a client is one the mesh brought: a peer's credential. The owner's
// own devices, the server's probe and the node's own device are not.
func isMeshEmail(email string) bool { return strings.HasPrefix(email, meshEmailPrefix) }

// MeshCounters reads the core's per-user counters, by email.
type MeshCounters interface {
	UserTraffic(ctx context.Context) (map[string]uint64, error)
}

// MeterStep samples the interface once, folds the reading into the state and reports whether the
// applied client set has to be reconciled. Both crossing the cap and starting a new period do.
func (l *Loop) MeterStep(ctx context.Context) (bool, error) {
	if l.Traffic == nil {
		return false, nil
	}
	unlock, err := state.Lock(l.StatePath + ".lock")
	if errors.Is(err, state.ErrLocked) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer unlock()

	st, err := state.LoadInstalled(l.StatePath)
	if err != nil {
		// Not installed, or being written: the next tick tries again.
		return false, nil
	}
	now := l.now()
	start := traffic.PeriodStart(now, l.Traffic.PeriodDayOrDefault(), time.Local)

	iface := l.Traffic.Interface
	if iface == "" {
		named, err := traffic.DefaultInterface()
		if err != nil {
			return false, err
		}
		iface = named
	}
	reading, err := l.read(iface)
	if err != nil {
		return false, err
	}

	// The per-user counters the mesh cap needs come from the core config, which only a reconcile
	// writes; a budget added to the file since the last sync would otherwise never reach it. The
	// first sample of a process, and the first with a snapshot at all, ask for one.
	firstSample := l.meterFirst || st.Traffic == nil
	l.meterFirst = false
	wasLimited := false
	switch {
	case st.Traffic == nil:
		st.Traffic = &traffic.Snapshot{PeriodStart: start}
	case !st.Traffic.PeriodStart.Equal(start):
		// A new period: the count starts over and the node serves again.
		wasLimited = st.Traffic.Limited
		st.Traffic = &traffic.Snapshot{PeriodStart: start}
	default:
		wasLimited = st.Traffic.Limited
	}

	st.Traffic.Observe(now, reading)
	full := traffic.Decide(st.Traffic.Used.Total(l.Traffic.DirectionOrDefault()),
		uint64(l.Traffic.Cap), uint64(l.Traffic.ReserveOrDefault()))

	// The mesh's share comes from the core's counters, which are a different source from the
	// interface. A core that cannot be asked is an unknown, not a verdict: the mesh cap is then
	// not enforced, because unknown never moves a node.
	scope := ""
	if full.Limited {
		scope = "full"
	} else if l.Mesh != nil {
		if counters, err := l.Mesh.UserTraffic(ctx); err == nil {
			var mesh uint64
			for email, bytes := range counters {
				if isMeshEmail(email) {
					mesh += bytes
				}
			}
			st.Traffic.ObserveMesh(mesh)
			meshVerdict := traffic.Decide(st.Traffic.MeshUsed, uint64(l.Traffic.MeshCapOrDefault()), 0)
			if meshVerdict.Limited {
				scope = "mesh"
			}
		} else {
			l.logger().Debug("agent: per-user counters", "err", err)
		}
	}

	reconcile := false
	switch {
	case scope != "" && !wasLimited:
		st.Traffic.Limited = true
		st.Traffic.LimitedAt = now
		st.Traffic.Scope = scope
		st.Traffic.Reason = reasonFor(scope)
		reconcile = true
		// Stop serving before the round trip, not after it: a node at its cap must not keep carrying
		// traffic while a sync is on the way.
		if err := l.dropClients(ctx, scope); err != nil {
			l.logger().Warn("agent: stop serving at the traffic cap", "err", err)
		}
	case scope == "" && wasLimited:
		st.Traffic.Limited = false
		st.Traffic.LimitedAt = time.Time{}
		st.Traffic.Scope = ""
		st.Traffic.Reason = ""
		reconcile = true
	}
	if err := st.Save(l.StatePath); err != nil {
		return reconcile, err
	}
	return reconcile || firstSample, nil
}

// TrafficRequest is what a node tells the server about its budget, or nil when the server's last
// answer did not say it reads the field. A node without a budget sends an empty report: the server
// has to be able to clear a limit an operator removed, and silence cannot.
func TrafficRequest(cfg *config.Traffic, st *state.State) *proto.TrafficReport {
	if st == nil || !st.ServerTrafficReports {
		return nil
	}
	if report := trafficReport(cfg, st.Traffic); report != nil {
		return report
	}
	return &proto.TrafficReport{}
}

// trafficReport is the wire projection of the meter: the numbers and the verdict, without the
// sampling arithmetic. The server stores it and keeps a limited node out of peer sets.
func trafficReport(cfg *config.Traffic, snap *traffic.Snapshot) *proto.TrafficReport {
	if cfg == nil || snap == nil {
		return nil
	}
	return &proto.TrafficReport{
		Used:      snap.Used.Total(cfg.DirectionOrDefault()),
		Cap:       uint64(cfg.Cap),
		MeshUsed:  snap.MeshUsed,
		MeshCap:   uint64(cfg.MeshCapOrDefault()),
		PeriodEnd: traffic.PeriodEnd(snap.PeriodStart, time.Local),
		Limited:   snap.Limited,
		Scope:     snap.Scope,
		Reason:    snap.Reason,
	}
}

// read is the interface sample, with the kernel as the default.
func (l *Loop) read(iface string) (traffic.Reading, error) {
	if l.Reading != nil {
		return l.Reading(iface)
	}
	return traffic.Read(iface)
}

// reasonFor is the one line the state, the status and the server's report show about a limit.
func reasonFor(scope string) string {
	if scope == "mesh" {
		return "the mesh's share of the traffic cap is spent"
	}
	return "the traffic cap is spent"
}

// dropClients takes clients out of the running core: at the full cap every one but the server's
// probe, at the mesh cap the mesh's own.
func (l *Loop) dropClients(ctx context.Context, scope string) error {
	if l.Hot == nil {
		return nil
	}
	live, err := l.Hot.Users(ctx)
	if err != nil {
		return err
	}
	remove := make([]string, 0, len(live))
	for _, user := range live {
		if user.Email == probeEmail {
			continue
		}
		if scope == "mesh" && !isMeshEmail(user.Email) {
			continue
		}
		remove = append(remove, user.Email)
	}
	if len(remove) == 0 {
		return nil
	}
	return l.Hot.Remove(ctx, remove)
}

// meterLoop samples until the context ends and reconciles the core whenever the limit changes: into
// it to write the probe-only client set, out of it to hand the mesh its node back.
func (l *Loop) meterLoop(ctx context.Context) {
	ticker := time.NewTicker(meterTick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		reconcile, err := l.MeterStep(ctx)
		if err != nil {
			l.logger().Debug("agent: traffic meter", "err", err)
			continue
		}
		if !reconcile {
			continue
		}
		if _, err := l.onceLocked(ctx); err != nil && ctx.Err() == nil {
			l.logger().Warn("agent: reconcile after a traffic change", "err", err)
		}
	}
}

// runMetered is the loop with the meter beside it. The cycle keeps its own schedule; the meter only
// samples, and asks for a cycle when the verdict changes.
func (l *Loop) runMetered(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// The first tick reconciles, so a core config written before the budget existed picks up the
	// per-user counters without waiting for the next sync.
	l.meterFirst = true
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		l.meterLoop(ctx)
	}()
	err := l.runCycles(ctx)
	cancel()
	wg.Wait()
	return err
}
