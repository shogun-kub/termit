package agent

import (
	"context"
	"errors"
	"sync"
	"time"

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
)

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
	used := st.Traffic.Used.Total(l.Traffic.DirectionOrDefault())
	verdict := traffic.Decide(used, uint64(l.Traffic.Cap), uint64(l.Traffic.ReserveOrDefault()))

	reconcile := false
	switch {
	case verdict.Limited && !wasLimited:
		st.Traffic.Limited = true
		st.Traffic.LimitedAt = now
		st.Traffic.Reason = verdict.Reason
		reconcile = true
		// Stop serving before the round trip, not after it: a node at its cap must not keep carrying
		// traffic while a sync is on the way.
		if err := l.dropClients(ctx); err != nil {
			l.logger().Warn("agent: stop serving at the traffic cap", "err", err)
		}
	case !verdict.Limited && wasLimited:
		st.Traffic.Limited = false
		st.Traffic.LimitedAt = time.Time{}
		st.Traffic.Reason = ""
		reconcile = true
	}
	if err := st.Save(l.StatePath); err != nil {
		return reconcile, err
	}
	return reconcile, nil
}

// read is the interface sample, with the kernel as the default.
func (l *Loop) read(iface string) (traffic.Reading, error) {
	if l.Reading != nil {
		return l.Reading(iface)
	}
	return traffic.Read(iface)
}

// dropClients takes every client but the server's probe out of the running core.
func (l *Loop) dropClients(ctx context.Context) error {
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
