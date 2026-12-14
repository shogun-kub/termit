package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// State is a node's lifecycle state on the server. The transitions live in the scheduler; the store
// only records what it is told.
type State string

const (
	StatePending     State = "pending"
	StateActive      State = "active"
	StateUnavailable State = "unavailable"
	StateBlocked     State = "blocked"
	StateRemoved     State = "removed"
)

// Valid reports whether s is one of the states this build knows.
func (s State) Valid() bool {
	switch s {
	case StatePending, StateActive, StateUnavailable, StateBlocked, StateRemoved:
		return true
	}
	return false
}

// UV is one registered node.
type UV struct {
	ID       string
	Label    string
	Domain   string
	SelfUUID string
	// ProbeUUID is the credential the prober uses; it is never given to a client.
	ProbeUUID   string
	ProfileJSON string
	State       State
	StateReason string

	CreatedAt     time.Time
	ApprovedAt    *time.Time
	LastSeenAt    *time.Time
	LastRequestIP string
	AgentVersion  string

	AgentKeyHash string
	// AgentKeySealed is the agent key again under the master key, so an operator can read it back
	// without rotating it and breaking a node that is working.
	AgentKeySealed string
	// NextCheckAt is when the scheduler wants to look again; zero until it is first scheduled.
	NextCheckAt *time.Time
	// LastCheckAt is when it last looked.
	LastCheckAt *time.Time
	// CertSHA256 is the leaf certificate the node presented when it enrolled. The prober pins it,
	// because xray verifies against its own embedded roots: a private CA or a self-signed leaf would
	// otherwise fail a check the node itself has nothing to do with (see SPIKES S15).
	CertSHA256   string
	SubTokenHash string
	// SubTokenSealed is the token again, encrypted under the master key: the digest finds a node by the
	// token, and this is what lets MN put the token back into a URL at sync.
	SubTokenSealed string

	FailedCycles int
	// CredentialEpoch is sealed into every pair credential (docs/DESCRIPTION.md §6.2): changing it re-keys the
	// whole mesh, so a bump must be acknowledged by every configured management server before it takes effect
	// (docs/IMPLEMENTATION_PLAN.md §5.2.1). No command moves it in this build — it is 1 at enrollment and a
	// handoff or an adoption leaves it alone, because the ids and the master key survive both.
	CredentialEpoch int
	InviteID        string
	Notes           string
	// HomeMN is the management server that owns this row. Empty means "this one": every node enrolled
	// by a single-server mesh, and every row written before the mesh existed. A replica stores the
	// origin's id here and never writes a row it does not home (docs/IMPLEMENTATION_PLAN.md §5.2.1).
	HomeMN string
	// HomeTerm counts home roles, and a handoff increments it. It is what orders a merge: a write that
	// still claims an older term loses to the row that has already moved, so a server returning from a
	// partition cannot undo a handoff it missed.
	HomeTerm int64
	// Egress is where this server last saw the node's proxy traffic leave from, measured through the
	// node's own profile: "warp", "direct", or empty for a node it never measured. It is a fact about
	// the path a client takes, not the mode the node was asked for.
	Egress string
	// EgressIP is the address the internet saw the request come from.
	EgressIP string
	// EgressWant is what the node said its configuration asks for ("warp" or "direct"). Empty means
	// it never reported one: a node from before the field, or one that has no WARP at all.
	EgressWant string
	// EgressAt is when the measurement was made.
	EgressAt *time.Time
}

// Invite is a registration code. Only its hash is stored.
type Invite struct {
	ID        string
	CodeHash  string
	CreatedAt time.Time
	CreatedBy string
	ExpiresAt *time.Time
	MaxUses   int
	UsedCount int
	Note      string
	RevokedAt *time.Time
}

// Usable reports whether the invite can still be redeemed at now.
func (i Invite) Usable(now time.Time) bool {
	switch {
	case i.RevokedAt != nil:
		return false
	case i.ExpiresAt != nil && !now.Before(*i.ExpiresAt):
		return false
	case i.MaxUses > 0 && i.UsedCount >= i.MaxUses:
		return false
	}
	return true
}

// Admin is an operator token. Only its hash is stored.
type Admin struct {
	ID         string
	Name       string
	TokenHash  string
	CreatedAt  time.Time
	LastUsedAt *time.Time
}

// Check is one probe result.
type Check struct {
	ID         int64     `json:"id"`
	UVID       string    `json:"uv_id"`
	At         time.Time `json:"at"`
	Kind       string    `json:"kind"`
	OK         bool      `json:"ok"`
	LatencyMS  int       `json:"latency_ms"`
	ErrorClass string    `json:"error_class,omitempty"`
	DetailJSON string    `json:"detail,omitempty"`
}

// Event is one state transition.
type Event struct {
	ID        int64
	UVID      string
	At        time.Time
	FromState State
	ToState   State
	Reason    string
	Actor     string
}

var (
	// ErrNotFound reports a missing row.
	ErrNotFound = errors.New("store: not found")
	// ErrDuplicate reports a uniqueness violation, which the API turns into a problem code.
	ErrDuplicate = errors.New("store: duplicate")
)

// timeLayout keeps timestamps readable in the file and sortable as text.
const timeLayout = time.RFC3339Nano

func formatTime(t time.Time) string { return t.UTC().Format(timeLayout) }

func parseTime(text string) (time.Time, error) { return time.Parse(timeLayout, text) }

func nullableTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return formatTime(*t)
}

func scanNullTime(value sql.NullString) (*time.Time, error) {
	if !value.Valid || value.String == "" {
		return nil, nil
	}
	parsed, err := parseTime(value.String)
	if err != nil {
		return nil, err
	}
	return &parsed, nil
}

// --- nodes -------------------------------------------------------------------

const uvColumns = `id, label, domain, self_uuid, probe_uuid, profile_json, state, state_reason,
	created_at, approved_at, last_seen_at, last_request_ip, agent_version,
	agent_key_hash, agent_key_sealed, sub_token_hash, sub_token_sealed, failed_cycles, credential_epoch, invite_id, notes,
next_check_at, last_check_at, cert_sha256, home_mn, home_term,
	egress, egress_ip, egress_want, egress_at`

// uvPlaceholders is one "?" per column of uvColumns. It is written out rather than built from a count,
// because a column added without its placeholder must fail loudly at the first insert, not shift values.
const uvPlaceholders = `?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?,
	?, ?, ?, ?`

// uvArgs is the argument order of uvColumns. Three statements write a whole node row — enrollment with
// an invite, enrollment without one, and a snapshot applied from a peer — so the order lives here once.
func uvArgs(uv UV) []any {
	return []any{
		uv.ID, uv.Label, uv.Domain, uv.SelfUUID, uv.ProbeUUID, uv.ProfileJSON, string(uv.State),
		uv.StateReason, formatTime(uv.CreatedAt), nullableTime(uv.ApprovedAt), nullableTime(uv.LastSeenAt),
		uv.LastRequestIP, uv.AgentVersion, uv.AgentKeyHash, uv.AgentKeySealed, uv.SubTokenHash,
		uv.SubTokenSealed, uv.FailedCycles, uv.CredentialEpoch, uv.InviteID, uv.Notes,
		nullableTime(uv.NextCheckAt), nullableTime(uv.LastCheckAt), uv.CertSHA256, uv.HomeMN, uv.HomeTerm,
		uv.Egress, uv.EgressIP, uv.EgressWant, nullableTime(uv.EgressAt),
	}
}

func scanUV(row interface{ Scan(...any) error }) (UV, error) {
	var (
		uv                                                         UV
		createdAt                                                  string
		approvedAt, lastSeenAt, nextCheckAt, lastCheckAt, egressAt sql.NullString
	)
	err := row.Scan(&uv.ID, &uv.Label, &uv.Domain, &uv.SelfUUID, &uv.ProbeUUID, &uv.ProfileJSON,
		&uv.State, &uv.StateReason, &createdAt, &approvedAt, &lastSeenAt, &uv.LastRequestIP,
		&uv.AgentVersion, &uv.AgentKeyHash, &uv.AgentKeySealed, &uv.SubTokenHash, &uv.SubTokenSealed, &uv.FailedCycles,
		&uv.CredentialEpoch, &uv.InviteID, &uv.Notes, &nextCheckAt, &lastCheckAt, &uv.CertSHA256, &uv.HomeMN,
		&uv.HomeTerm, &uv.Egress, &uv.EgressIP, &uv.EgressWant, &egressAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return UV{}, ErrNotFound
		}
		return UV{}, err
	}
	if uv.CreatedAt, err = parseTime(createdAt); err != nil {
		return UV{}, fmt.Errorf("store: parse created_at: %w", err)
	}
	if uv.ApprovedAt, err = scanNullTime(approvedAt); err != nil {
		return UV{}, fmt.Errorf("store: parse approved_at: %w", err)
	}
	if uv.NextCheckAt, err = scanNullTime(nextCheckAt); err != nil {
		return UV{}, fmt.Errorf("store: parse next_check_at: %w", err)
	}
	if uv.LastCheckAt, err = scanNullTime(lastCheckAt); err != nil {
		return UV{}, fmt.Errorf("store: parse last_check_at: %w", err)
	}
	if uv.LastSeenAt, err = scanNullTime(lastSeenAt); err != nil {
		return UV{}, fmt.Errorf("store: parse last_seen_at: %w", err)
	}
	if uv.EgressAt, err = scanNullTime(egressAt); err != nil {
		return UV{}, fmt.Errorf("store: parse egress_at: %w", err)
	}
	return uv, nil
}

// CreateUV inserts a node. A duplicate domain or id is reported as ErrDuplicate.
func (s *Store) CreateUV(ctx context.Context, uv UV) error {
	if uv.ID == "" || uv.Domain == "" {
		return errors.New("store: a node needs an id and a domain")
	}
	if !uv.State.Valid() {
		return fmt.Errorf("store: %q is not a state", uv.State)
	}
	mnID, err := s.MeshID(ctx)
	if err != nil {
		return err
	}
	// A node is homed where it was enrolled: an empty home means "this server" to every ownership check, so
	// a replica that pulled such a row would treat it as its own and write it.
	if uv.HomeMN == "" {
		uv.HomeMN = mnID
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin create: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `INSERT INTO uv (`+uvColumns+`) VALUES (`+uvPlaceholders+`)`, uvArgs(uv)...); err != nil {
		return wrapDuplicate(err, "store: create node "+uv.ID)
	}
	if err := recordNode(ctx, tx, mnID, s.now().UTC(), uv.ID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit create: %w", err)
	}
	return nil
}

// CreateUVRedeemingInvite inserts a node and consumes one use of its invite in one transaction. A node
// must never exist without the invite that admitted it, and an invite must never be spent on a node
// that was not written.
func (s *Store) CreateUVRedeemingInvite(ctx context.Context, uv UV, invite Invite, now time.Time) error {
	if uv.ID == "" || uv.Domain == "" {
		return errors.New("store: a node needs an id and a domain")
	}
	if !uv.State.Valid() {
		return fmt.Errorf("store: %q is not a state", uv.State)
	}
	mnID, err := s.MeshID(ctx)
	if err != nil {
		return err
	}
	if uv.HomeMN == "" {
		uv.HomeMN = mnID
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin enrollment: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if invite.ID != "" {
		res, err := tx.ExecContext(ctx,
			`UPDATE invite SET used_count = used_count + 1
			 WHERE id = ? AND revoked_at IS NULL
			   AND (expires_at IS NULL OR expires_at > ?)
			   AND (max_uses = 0 OR used_count < max_uses)`,
			invite.ID, formatTime(now))
		if err != nil {
			return fmt.Errorf("store: redeem invite: %w", err)
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("store: rows affected: %w", err)
		}
		if affected == 0 {
			// The invite was used up between the validation and this moment.
			return fmt.Errorf("store: invite %s: %w", invite.ID, ErrNotFound)
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO uv (`+uvColumns+`) VALUES (`+uvPlaceholders+`)`, uvArgs(uv)...); err != nil {
		return wrapDuplicate(err, "store: create node "+uv.ID)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO uv_event (uv_id, at, from_state, to_state, reason, actor)
		VALUES (?, ?, ?, ?, ?, ?)`,
		uv.ID, formatTime(uv.CreatedAt), "", string(uv.State), "enrolled", "agent"); err != nil {
		return fmt.Errorf("store: append enrollment event: %w", err)
	}
	if err := recordNode(ctx, tx, mnID, now, uv.ID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit enrollment: %w", err)
	}
	return nil
}

// UVByID returns one node.
func (s *Store) UVByID(ctx context.Context, id string) (UV, error) {
	return scanUV(s.db.QueryRowContext(ctx, `SELECT `+uvColumns+` FROM uv WHERE id = ?`, id))
}

// UVByDomain returns one node by its domain; a domain is unique across the mesh.
func (s *Store) UVByDomain(ctx context.Context, domain string) (UV, error) {
	return scanUV(s.db.QueryRowContext(ctx, `SELECT `+uvColumns+` FROM uv WHERE domain = ?`, domain))
}

// UVByAgentKeyHash resolves the agent key an incoming request presented.
func (s *Store) UVByAgentKeyHash(ctx context.Context, hash string) (UV, error) {
	return scanUV(s.db.QueryRowContext(ctx, `SELECT `+uvColumns+` FROM uv WHERE agent_key_hash = ? AND agent_key_hash <> ''`, hash))
}

// UVBySubTokenHash resolves a subscription token.
func (s *Store) UVBySubTokenHash(ctx context.Context, hash string) (UV, error) {
	return scanUV(s.db.QueryRowContext(ctx, `SELECT `+uvColumns+` FROM uv WHERE sub_token_hash = ? AND sub_token_hash <> ''`, hash))
}

// UVFilter narrows ListUVs. The zero value lists every node that is not removed.
type UVFilter struct {
	States         []State
	IncludeRemoved bool
}

// ListUVs returns the registry, newest last.
func (s *Store) ListUVs(ctx context.Context, filter UVFilter) ([]UV, error) {
	query := `SELECT ` + uvColumns + ` FROM uv`
	var (
		conditions []string
		args       []any
	)
	if len(filter.States) > 0 {
		placeholders := ""
		for i, state := range filter.States {
			if i > 0 {
				placeholders += ", "
			}
			placeholders += "?"
			args = append(args, string(state))
		}
		conditions = append(conditions, "state IN ("+placeholders+")")
	} else if !filter.IncludeRemoved {
		conditions = append(conditions, "state <> ?")
		args = append(args, string(StateRemoved))
	}
	if len(conditions) > 0 {
		query += " WHERE " + conditions[0]
		for _, condition := range conditions[1:] {
			query += " AND " + condition
		}
	}
	query += " ORDER BY created_at ASC, id ASC"

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list nodes: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []UV
	for rows.Next() {
		uv, err := scanUV(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan node: %w", err)
		}
		out = append(out, uv)
	}
	return out, rows.Err()
}

// SetUVState records a transition and appends the event in one transaction. from_state is read inside
// the transaction, so two writers cannot interleave and produce a state nobody wrote.
func (s *Store) SetUVState(ctx context.Context, id string, to State, reason, actor string, now time.Time) (Event, error) {
	if !to.Valid() {
		return Event{}, fmt.Errorf("store: %q is not a state", to)
	}
	mnID, err := s.MeshID(ctx)
	if err != nil {
		return Event{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Event{}, fmt.Errorf("store: begin state change: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := ownedHere(ctx, tx, id, mnID); err != nil {
		return Event{}, err
	}
	var from State
	if err := tx.QueryRowContext(ctx, `SELECT state FROM uv WHERE id = ?`, id).Scan(&from); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Event{}, ErrNotFound
		}
		return Event{}, fmt.Errorf("store: read state: %w", err)
	}
	at := formatTime(now)
	if _, err := tx.ExecContext(ctx, `UPDATE uv SET state = ?, state_reason = ? WHERE id = ?`, string(to), reason, id); err != nil {
		return Event{}, fmt.Errorf("store: update state: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO uv_event (uv_id, at, from_state, to_state, reason, actor)
		VALUES (?, ?, ?, ?, ?, ?)`, id, at, string(from), string(to), reason, actor); err != nil {
		return Event{}, fmt.Errorf("store: append event: %w", err)
	}
	if err := recordNode(ctx, tx, mnID, now, id); err != nil {
		return Event{}, err
	}
	if err := tx.Commit(); err != nil {
		return Event{}, fmt.Errorf("store: commit state change: %w", err)
	}
	return Event{UVID: id, At: now, FromState: from, ToState: to, Reason: reason, Actor: actor}, nil
}

// SetSubTokenHash replaces a node's subscription token digest and its sealed copy together. The old
// token stops working at once, which is the point of rotating it.
func (s *Store) SetSubTokenHash(ctx context.Context, id, hash, sealed string) error {
	if hash == "" {
		return errors.New("store: refusing an empty subscription token digest")
	}
	return s.updateNode(ctx, id, "store: set subscription token for "+id,
		`UPDATE uv SET sub_token_hash = ?, sub_token_sealed = ? WHERE id = ?`, hash, sealed, id)
}

// SetAgentKeyHash replaces a node's agent key digest and its sealed copy. The old key stops working at
// once.
func (s *Store) SetAgentKeyHash(ctx context.Context, id, hash, sealed string) error {
	if hash == "" {
		return errors.New("store: refusing an empty agent key digest")
	}
	return s.updateNode(ctx, id, "store: set agent key for "+id,
		`UPDATE uv SET agent_key_hash = ?, agent_key_sealed = ? WHERE id = ?`, hash, sealed, id)
}

// ApproveUV stamps the approval of a node that an operator let into the mesh.
func (s *Store) ApproveUV(ctx context.Context, id string, now time.Time) error {
	return s.updateNodeAt(ctx, id, now, "store: approve node "+id,
		`UPDATE uv SET approved_at = COALESCE(approved_at, ?) WHERE id = ?`, formatTime(now), id)
}

// TouchUV records a successful agent request. It is deliberately not journaled: it fires on every sync
// and would fill the log with a field the mesh does not decide anything from.
func (s *Store) TouchUV(ctx context.Context, id, ip, agentVersion string, now time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE uv SET last_seen_at = ?, last_request_ip = ?, agent_version = ? WHERE id = ?`,
		formatTime(now), ip, agentVersion, id)
	if err != nil {
		return fmt.Errorf("store: touch node %s: %w", id, err)
	}
	return nil
}

// UpdateUV writes the mutable half of a node record: label, notes, profile and secrets hashes are
// changed by admin actions and credential issuance, never by an agent request.
func (s *Store) UpdateUV(ctx context.Context, uv UV) error {
	return s.updateNode(ctx, uv.ID, "store: update node "+uv.ID,
		`UPDATE uv SET label = ?, profile_json = ?, probe_uuid = ?, agent_key_hash = ?, agent_key_sealed = ?, sub_token_hash = ?, sub_token_sealed = ?,
		 failed_cycles = ?, credential_epoch = ?, notes = ? WHERE id = ?`,
		uv.Label, uv.ProfileJSON, uv.ProbeUUID, uv.AgentKeyHash, uv.AgentKeySealed, uv.SubTokenHash, uv.SubTokenSealed,
		uv.FailedCycles, uv.CredentialEpoch, uv.Notes, uv.ID)
}

// SetUVEndpoint records a rebuilt node's new identity: the same node id and credentials, but the
// self UUID, profile and certificate the new box presents. It is what an unblock with a new URL
// writes; the pair credentials are keyed by the node id and stay valid.
func (s *Store) SetUVEndpoint(ctx context.Context, id, selfUUID, profileJSON, certPin string) error {
	return s.updateNode(ctx, id, "store: update the endpoint of "+id,
		`UPDATE uv SET self_uuid = ?, profile_json = ?, cert_sha256 = ? WHERE id = ?`,
		selfUUID, profileJSON, certPin, id)
}

// RelocateUV moves a node to a new host. The domain, the self UUID, the profile and the certificate
// pin change together, because a half-moved record would describe an endpoint neither box serves; the
// id, the probe credential and every pair credential are untouched, which is what lets peers keep
// their access and only see the endpoint change. A domain already owned by another node is reported as
// ErrDuplicate.
func (s *Store) RelocateUV(ctx context.Context, id, domain, selfUUID, profileJSON, certPin string) error {
	if id == "" || domain == "" {
		return errors.New("store: a node needs an id and a domain")
	}
	return s.updateNode(ctx, id, "store: move "+id,
		`UPDATE uv SET domain = ?, self_uuid = ?, profile_json = ?, cert_sha256 = ? WHERE id = ?`,
		domain, selfUUID, profileJSON, certPin, id)
}

// updateNode runs one statement that changes a node and journals the row it produced, in one
// transaction: a change the mesh is never told about is a replica that quietly diverges, and a journal
// entry for a change that rolled back is a peer applying something that never happened.
func (s *Store) updateNode(ctx context.Context, id, context, query string, args ...any) error {
	return s.updateNodeAt(ctx, id, s.now().UTC(), context, query, args...)
}

func (s *Store) updateNodeAt(ctx context.Context, id string, at time.Time, context, query string, args ...any) error {
	mnID, err := s.MeshID(ctx)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin %s: %w", context, err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := ownedHere(ctx, tx, id, mnID); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return wrapDuplicate(err, context)
	}
	if err := expectOne(res, id); err != nil {
		return err
	}
	if err := recordNode(ctx, tx, mnID, at, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit %s: %w", context, err)
	}
	return nil
}

// UVEvents returns the transition log of one node, newest first.
func (s *Store) UVEvents(ctx context.Context, uvID string, limit int) ([]Event, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, uv_id, at, from_state, to_state, reason, actor FROM uv_event
		 WHERE uv_id = ? ORDER BY at DESC, id DESC LIMIT ?`, uvID, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list events: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Event
	for rows.Next() {
		var (
			event              Event
			at                 string
			fromState, toState string
		)
		if err := rows.Scan(&event.ID, &event.UVID, &at, &fromState, &toState, &event.Reason, &event.Actor); err != nil {
			return nil, fmt.Errorf("store: scan event: %w", err)
		}
		if event.At, err = parseTime(at); err != nil {
			return nil, fmt.Errorf("store: parse event time: %w", err)
		}
		event.FromState, event.ToState = State(fromState), State(toState)
		out = append(out, event)
	}
	return out, rows.Err()
}

func wrapDuplicate(err error, context string) error {
	if err == nil {
		return nil
	}
	if isUniqueViolation(err) {
		return fmt.Errorf("%w: %s", ErrDuplicate, context)
	}
	return fmt.Errorf("%s: %w", context, err)
}

func expectOne(res sql.Result, id string) error {
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: rows affected: %w", err)
	}
	if affected == 0 {
		return fmt.Errorf("store: %s: %w", id, ErrNotFound)
	}
	return nil
}

// ForgetUV deletes a removed node and everything hanging off it, freeing its domain for a fresh
// enrollment. It refuses anything that is not removed: deleting a live node by mistake would take its
// history with it.
func (s *Store) ForgetUV(ctx context.Context, id string) error {
	// The mesh id is read before the transaction opens: the pool holds one connection, so a query on it
	// while a transaction is open would wait for itself.
	mnID, err := s.MeshID(ctx)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin forget: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := ownedHere(ctx, tx, id, mnID); err != nil {
		return err
	}
	var state State
	if err := tx.QueryRowContext(ctx, `SELECT state FROM uv WHERE id = ?`, id).Scan(&state); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return fmt.Errorf("store: read state: %w", err)
	}
	if state != StateRemoved {
		return fmt.Errorf("store: node %s is %s, not removed", id, state)
	}
	if err := deleteUVRows(ctx, tx, id); err != nil {
		return fmt.Errorf("store: forget node %s: %w", id, err)
	}
	if err := recordNodeRemoved(ctx, tx, mnID, s.now().UTC(), id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit forget: %w", err)
	}
	return nil
}

// DropUV deletes this server's copy of a node another server homes — the record a replica kept for a node
// its peer re-enrolled elsewhere, or one it no longer recognises. Nothing is journaled: this server never
// announced the row, and the peer keeps its own. After the drop the peer's next entry for that node is
// applied instead of colliding with what was left behind.
//
// A row this server homes is refused, because that is `uv rm` then `uv forget`: the two mean different
// things, and a command that quietly erased a live node of this server would be the one mistake the design
// refuses everywhere else.
func (s *Store) DropUV(ctx context.Context, id string) (UV, error) {
	mnID, err := s.MeshID(ctx)
	if err != nil {
		return UV{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return UV{}, fmt.Errorf("store: begin drop: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	node, err := scanUV(tx.QueryRowContext(ctx, `SELECT `+uvColumns+` FROM uv WHERE id = ?`, id))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return UV{}, ErrNotFound
	case err != nil:
		return UV{}, fmt.Errorf("store: read %s for the drop: %w", id, err)
	}
	if node.HomeMN == "" || node.HomeMN == mnID {
		return UV{}, fmt.Errorf("store: %s is homed here; remove it with uv rm and forget it, "+
			"or hand it to the server that now homes it", id)
	}
	if err := deleteUVRows(ctx, tx, id); err != nil {
		return UV{}, fmt.Errorf("store: drop node %s: %w", id, err)
	}
	if err := tx.Commit(); err != nil {
		return UV{}, fmt.Errorf("store: commit drop: %w", err)
	}
	return node, nil
}

// deleteUVRows takes a node's own rows with it. A row left behind outlives the node and shows up in every
// later snapshot of this server.
func deleteUVRows(ctx context.Context, tx *sql.Tx, id string) error {
	for _, statement := range []string{
		`DELETE FROM uv_event WHERE uv_id = ?`,
		`DELETE FROM "check" WHERE uv_id = ?`,
		`DELETE FROM uv_transport WHERE uv_id = ?`,
		`DELETE FROM uv_traffic WHERE uv_id = ?`,
		`DELETE FROM mesh_report WHERE uv_id = ?`,
		`DELETE FROM uv WHERE id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, statement, id); err != nil {
			return err
		}
	}
	return nil
}

// --- transports --------------------------------------------------------------

// SetUVTransports records what a node says it serves, replacing the previous answer. A node that reported
// nothing this server can serve is stored as no rows: the subscription then renders the TLS profile, which
// is what a node predating the field served anyway. renderings are the renderings of the TLS profile, and
// they belong to that kind: a node that reports none is read the way a node that never sent the field is.
func (s *Store) SetUVTransports(ctx context.Context, uvID string, kinds, renderings []string) error {
	mnID, err := s.MeshID(ctx)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := ownedHere(ctx, tx, uvID, mnID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM uv_transport WHERE uv_id = ?`, uvID); err != nil {
		return err
	}
	joined := strings.Join(renderings, ",")
	for _, kind := range kinds {
		attached := ""
		if kind == kindVLESS {
			attached = joined
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO uv_transport (uv_id, kind, renderings) VALUES (?, ?, ?)`, uvID, kind, attached); err != nil {
			return err
		}
	}
	if err := recordNode(ctx, tx, mnID, s.now().UTC(), uvID); err != nil {
		return err
	}
	return tx.Commit()
}

// kindVLESS is the one kind that carries renderings. It is spelled here rather than imported so the
// store keeps knowing nothing about the protocol beyond the names it stores.
const kindVLESS = "vless"

// UVRenderings is the renderings each node reported for the TLS profile, keyed by node id. A node
// that reported none is absent, and the caller reads it as the profile's default.
func (s *Store) UVRenderings(ctx context.Context) (map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT uv_id, renderings FROM uv_transport WHERE kind = ? AND renderings != '' ORDER BY uv_id`, kindVLESS)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string][]string{}
	for rows.Next() {
		var id, joined string
		if err := rows.Scan(&id, &joined); err != nil {
			return nil, err
		}
		out[id] = strings.Split(joined, ",")
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// SetUVEgress records what this server measured about a node's egress and what the node said it asks
// for. An empty egress is not written: a probe that could not tell must leave the previous fact in
// place, exactly as a check that could not run leaves the state alone.
func (s *Store) SetUVEgress(ctx context.Context, uvID, egress, exitIP, want string, at time.Time) error {
	if egress == "" {
		return nil
	}
	mnID, err := s.MeshID(ctx)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := ownedHere(ctx, tx, uvID, mnID); err != nil {
		return err
	}
	// The want is the node's own statement and arrives on a different schedule than the measurement,
	// so an empty one keeps what is stored rather than clearing it.
	if _, err := tx.ExecContext(ctx,
		`UPDATE uv SET egress = ?, egress_ip = ?, egress_at = ? WHERE id = ?`,
		egress, exitIP, formatTime(at), uvID); err != nil {
		return fmt.Errorf("store: record the egress of %s: %w", uvID, err)
	}
	if want != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE uv SET egress_want = ? WHERE id = ?`, want, uvID); err != nil {
			return fmt.Errorf("store: record what %s asks for: %w", uvID, err)
		}
	}
	if err := recordNode(ctx, tx, mnID, s.now().UTC(), uvID); err != nil {
		return err
	}
	return tx.Commit()
}

// SetUVEgressWant records what a node says its configuration asks the egress to be. It is kept apart
// from the measurement because the two arrive on different schedules: a probe every cycle, a report on
// every sync, and neither may erase the other.
func (s *Store) SetUVEgressWant(ctx context.Context, uvID, want string) error {
	if want == "" {
		return nil
	}
	mnID, err := s.MeshID(ctx)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := ownedHere(ctx, tx, uvID, mnID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE uv SET egress_want = ? WHERE id = ?`, want, uvID); err != nil {
		return fmt.Errorf("store: record what %s asks for: %w", uvID, err)
	}
	if err := recordNode(ctx, tx, mnID, s.now().UTC(), uvID); err != nil {
		return err
	}
	return tx.Commit()
}

// UVTransports is what every node reported, keyed by node id and ordered so a rendering is stable.
func (s *Store) UVTransports(ctx context.Context) (map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT uv_id, kind FROM uv_transport ORDER BY uv_id, kind`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string][]string{}
	for rows.Next() {
		var id, kind string
		if err := rows.Scan(&id, &kind); err != nil {
			return nil, err
		}
		out[id] = append(out[id], kind)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
