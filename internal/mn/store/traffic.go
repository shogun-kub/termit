package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// TrafficRecord is what the registry knows of a node's byte budget: the last report the node sent.
// The numbers are the node's own; the server stores them and reads only Limited to keep the node out
// of peer sets.
type TrafficRecord struct {
	Used      uint64
	Cap       uint64
	MeshUsed  uint64
	MeshCap   uint64
	PeriodEnd time.Time
	Limited   bool
	Scope     string
	Reason    string
	// At is when the node reported this.
	At time.Time
}

// SaveTraffic stores the node's latest report, replacing the previous one, and journals it so a
// replica filters its peer sets the same way. The two writes share a transaction: a report the
// mesh will never hear about is a limit that half the servers would ignore.
func (s *Store) SaveTraffic(ctx context.Context, uvID string, record TrafficRecord) error {
	if uvID == "" {
		return errors.New("store: a traffic report needs a node")
	}
	mnID, err := s.MeshID(ctx)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin traffic save: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	limited := 0
	if record.Limited {
		limited = 1
	}
	var periodEnd *time.Time
	if !record.PeriodEnd.IsZero() {
		periodEnd = &record.PeriodEnd
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO uv_traffic (uv_id, used, cap, mesh_used, mesh_cap, period_end, limited, scope, reason, at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(uv_id) DO UPDATE SET used = excluded.used, cap = excluded.cap,
		   mesh_used = excluded.mesh_used, mesh_cap = excluded.mesh_cap,
		   period_end = excluded.period_end, limited = excluded.limited,
		   scope = excluded.scope, reason = excluded.reason, at = excluded.at`,
		uvID, record.Used, record.Cap, record.MeshUsed, record.MeshCap,
		nullableTime(periodEnd), limited, record.Scope, record.Reason, formatTime(record.At))
	if err != nil {
		return fmt.Errorf("store: save traffic for %s: %w", uvID, err)
	}
	body, err := json.Marshal(trafficEvent{ID: uvID, Record: record})
	if err != nil {
		return fmt.Errorf("store: encode the traffic report: %w", err)
	}
	if _, err := appendEventTx(ctx, tx, s.now().UTC(), mnID, EventTraffic, body); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit the traffic report: %w", err)
	}
	return nil
}

// Traffic reads one node's last report; a node that never sent one returns ErrNotFound.
func (s *Store) Traffic(ctx context.Context, uvID string) (TrafficRecord, error) {
	var (
		record    TrafficRecord
		periodEnd sql.NullString
		limited   int
		at        string
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT used, cap, mesh_used, mesh_cap, period_end, limited, scope, reason, at
		 FROM uv_traffic WHERE uv_id = ?`, uvID).
		Scan(&record.Used, &record.Cap, &record.MeshUsed, &record.MeshCap, &periodEnd, &limited,
			&record.Scope, &record.Reason, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return TrafficRecord{}, ErrNotFound
	}
	if err != nil {
		return TrafficRecord{}, fmt.Errorf("store: read traffic for %s: %w", uvID, err)
	}
	record.Limited = limited != 0
	if when, err := scanNullTime(periodEnd); err != nil {
		return TrafficRecord{}, fmt.Errorf("store: parse traffic period_end: %w", err)
	} else if when != nil {
		record.PeriodEnd = *when
	}
	if record.At, err = parseTime(at); err != nil {
		return TrafficRecord{}, fmt.Errorf("store: parse traffic at: %w", err)
	}
	return record, nil
}

// trafficOfHomed is the traffic half of a snapshot: only the nodes this server homes, because a
// copy of somebody else's node is not this server's to export.
func (s *Store) trafficOfHomed(ctx context.Context, mnID string) (map[string]TrafficRecord, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT t.uv_id, t.used, t.cap, t.mesh_used, t.mesh_cap, t.period_end, t.limited,
			t.scope, t.reason, t.at FROM uv_traffic t JOIN uv ON uv.id = t.uv_id WHERE uv.home_mn = ?`, mnID)
	if err != nil {
		return nil, fmt.Errorf("store: read the origin's traffic reports: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]TrafficRecord{}
	for rows.Next() {
		var (
			id        string
			record    TrafficRecord
			periodEnd sql.NullString
			limited   int
			at        string
		)
		if err := rows.Scan(&id, &record.Used, &record.Cap, &record.MeshUsed, &record.MeshCap,
			&periodEnd, &limited, &record.Scope, &record.Reason, &at); err != nil {
			return nil, fmt.Errorf("store: read a traffic report: %w", err)
		}
		record.Limited = limited != 0
		if record.At, err = parseTime(at); err != nil {
			return nil, fmt.Errorf("store: parse traffic at: %w", err)
		}
		if when, err := scanNullTime(periodEnd); err != nil {
			return nil, fmt.Errorf("store: parse traffic period_end: %w", err)
		} else if when != nil {
			record.PeriodEnd = *when
		}
		out[id] = record
	}
	return out, rows.Err()
}

// writeReplicatedTraffic upserts a report the caller has already vouched for.
func writeReplicatedTraffic(ctx context.Context, tx *sql.Tx, uvID string, record TrafficRecord) error {
	limited := 0
	if record.Limited {
		limited = 1
	}
	var periodEnd *time.Time
	if !record.PeriodEnd.IsZero() {
		periodEnd = &record.PeriodEnd
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO uv_traffic (uv_id, used, cap, mesh_used, mesh_cap, period_end, limited, scope, reason, at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(uv_id) DO UPDATE SET used = excluded.used, cap = excluded.cap,
		   mesh_used = excluded.mesh_used, mesh_cap = excluded.mesh_cap,
		   period_end = excluded.period_end, limited = excluded.limited,
		   scope = excluded.scope, reason = excluded.reason, at = excluded.at`,
		uvID, record.Used, record.Cap, record.MeshUsed, record.MeshCap,
		nullableTime(periodEnd), limited, record.Scope, record.Reason, formatTime(record.At)); err != nil {
		return fmt.Errorf("store: replicate the traffic report of %s: %w", uvID, err)
	}
	return nil
}

// applyReplicatedTraffic keeps a report only for a node the origin homes here: a row that has moved
// on, or a node this server homes itself, is not the peer's to describe.
func applyReplicatedTraffic(ctx context.Context, tx *sql.Tx, body trafficEvent, origin string) error {
	if body.ID == "" {
		return errors.New("store: a traffic report needs a node")
	}
	var home string
	err := tx.QueryRowContext(ctx, `SELECT home_mn FROM uv WHERE id = ?`, body.ID).Scan(&home)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil
	case err != nil:
		return fmt.Errorf("store: read the home of %s: %w", body.ID, err)
	case home != origin:
		return nil
	}
	return writeReplicatedTraffic(ctx, tx, body.ID, body.Record)
}

// TrafficLimited is the set of nodes that reported a spent budget. It is one query because every
// peer set and every subscription render needs it.
func (s *Store) TrafficLimited(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT uv_id FROM uv_traffic WHERE limited = 1`)
	if err != nil {
		return nil, fmt.Errorf("store: read limited nodes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	limited := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("store: read limited node: %w", err)
		}
		limited[id] = true
	}
	return limited, rows.Err()
}
