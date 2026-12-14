package store

import (
	"context"
	"database/sql"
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

// SaveTraffic stores the node's latest report, replacing the previous one.
func (s *Store) SaveTraffic(ctx context.Context, uvID string, record TrafficRecord) error {
	if uvID == "" {
		return errors.New("store: a traffic report needs a node")
	}
	limited := 0
	if record.Limited {
		limited = 1
	}
	var periodEnd *time.Time
	if !record.PeriodEnd.IsZero() {
		periodEnd = &record.PeriodEnd
	}
	_, err := s.db.ExecContext(ctx,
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
