// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// likeContains turns a user filter value into a case-insensitive ILIKE "contains" pattern, escaping
// the LIKE metacharacters so % and _ match literally. An empty value returns "" so the caller's
// empty-string guard (the $n = empty test) skips the filter. The pattern is served by the trigram
// GIN indexes (migration 0054).
func likeContains(s string) string {
	if s == "" {
		return ""
	}
	return "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s) + "%"
}

// Event is one audit_log row. Actor is the acting user's username, or "" for the system, and
// ActorName their display name now, "" when they set none.
type Event struct {
	ID         int64
	At         time.Time
	ActorID    int64
	Actor      string
	ActorName  string
	Action     string
	TargetType string
	TargetID   string
	Data       map[string]any
}

// secretKeys are the data keys whose values Audit replaces with "***", whole: an object under
// one such as a connection's auth is not kept either. Later milestones add the keys of the
// secrets they handle.
var secretKeys = map[string]bool{
	"password": true, "currentPassword": true, "newPassword": true, "oneTimePassword": true,
	"token": true, "secret": true, "registrationToken": true, "agentSecret": true, "jobToken": true,
	"auth": true, "webhookSecret": true,
}

type originKey struct{}

// WithOrigin returns ctx with where its request came from; Audit adds those fields to every row
// written under it. A ctx that has an origin keeps it: an MCP tool calls the API again in-process,
// and both calls come from the same client.
func WithOrigin(ctx context.Context, origin map[string]any) context.Context {
	if ctx.Value(originKey{}) != nil {
		return ctx
	}
	return context.WithValue(ctx, originKey{}, origin)
}

// Audit writes one audit row, with the fields of WithOrigin that e.Data does not set itself. Run it
// on the transaction of the action it records, so the row commits with the action or not at all.
// e.ActorID 0 records a system action; e.Actor, e.ActorName and e.At are ignored.
func Audit(ctx context.Context, db DB, e Event) error {
	data := redact(e.Data).(map[string]any) // never nil: a nil map comes back empty
	origin, _ := ctx.Value(originKey{}).(map[string]any)
	for k, v := range origin {
		if _, set := data[k]; !set {
			data[k] = v
		}
	}
	var actor *int64
	if e.ActorID != 0 {
		actor = &e.ActorID
	}
	_, err := db.Exec(ctx, `INSERT INTO audit_log (actor_user_id, action, target_type, target_id, data)
		VALUES ($1, $2, $3, $4, $5)`, actor, e.Action, e.TargetType, e.TargetID, data)
	return err
}

// redact returns v with the value of every secret key replaced, at any depth.
func redact(v any) any {
	switch v := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, x := range v {
			if secretKeys[k] {
				out[k] = "***"
			} else {
				out[k] = redact(x)
			}
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, x := range v {
			out[i] = redact(x)
		}
		return out
	}
	return v
}

// AuditFilter selects audit rows. Zero fields do not filter; Actor (username or display name),
// Action, TargetType and TargetID each match a case-insensitive substring (likeContains), and Query
// matches every one of its words against any of those columns (the free-text search). Since is
// inclusive and Until exclusive.
// Before is the id cursor and the page-stability anchor: only rows with a smaller id are returned.
// After, when not 0, keeps only rows with a larger id (used to count rows newer than an anchor).
// Owner, when not 0, keeps only the rows that user owns: a caller with audit.view at Own (plan R18).
// Address, when not "", keeps the rows that came from exactly that client address. Only keeps one
// kind of row: "changes" (those with values before and after) or "failed" (FailedActions).
// Limit and Offset page the result (Offset only with Limit).
type AuditFilter struct {
	Actor      string
	Action     string
	TargetType string
	TargetID   string
	Query      string
	Since      time.Time
	Until      time.Time
	Before     int64
	After      int64
	Owner      int64
	Address    string
	Only       string
	Limit      int
	Offset     int
}

// FailedActions are the events that record something that did not work or was refused.
var FailedActions = []string{"access.denied", "auth.login_failed", "auth.mfa_failed", "auth.rate_limited", "backup.restore_failed"}

// auditWhere builds the WHERE conditions and their args from only the filters that are set, so each
// ILIKE predicate is unconditional and the trigram GIN indexes (migration 0054) can serve it; an
// `($n = ” OR col ILIKE $n)` guard would force a sequential scan under a generic plan. It never
// appends LIMIT or OFFSET, so ListAudit and CountAudit share the same filtered set.
func auditWhere(f AuditFilter) ([]string, []any) {
	var where []string
	var args []any
	add := func(cond string, arg any) {
		args = append(args, arg)
		where = append(where, fmt.Sprintf(cond, len(args)))
	}
	if p := likeContains(f.Actor); p != "" {
		add("(u.username ILIKE $%[1]d OR u.display_name ILIKE $%[1]d)", p)
	}
	if p := likeContains(f.Action); p != "" {
		add("a.action ILIKE $%d", p)
	}
	if p := likeContains(f.TargetType); p != "" {
		add("a.target_type ILIKE $%d", p)
	}
	if p := likeContains(f.TargetID); p != "" {
		add("a.target_id ILIKE $%d", p)
	}
	// Each search word must appear in at least one of the text columns (an AND of ORs). The same
	// pattern placeholder is reused across the columns, so a word costs one bind.
	for _, w := range strings.Fields(f.Query) {
		args = append(args, likeContains(w))
		n := len(args)
		where = append(where, fmt.Sprintf("(u.username ILIKE $%[1]d OR u.display_name ILIKE $%[1]d OR a.action ILIKE $%[1]d OR a.target_type ILIKE $%[1]d OR a.target_id ILIKE $%[1]d OR a.data->>'address' ILIKE $%[1]d)", n))
	}
	if !f.Since.IsZero() {
		add("a.at >= $%d", f.Since)
	}
	if !f.Until.IsZero() {
		add("a.at < $%d", f.Until)
	}
	if f.Before != 0 {
		add("a.id < $%d", f.Before)
	}
	if f.After != 0 {
		add("a.id > $%d", f.After)
	}
	// shortcut: the address and the "changes" rows have no index, so a filter few rows match reads the
	// whole log; add an index on data->>'address' and a partial one on data ? 'old' when it gets slow.
	if f.Address != "" {
		add("a.data->>'address' = $%d", f.Address)
	}
	switch f.Only {
	case "changes":
		where = append(where, "a.data ?& ARRAY['old', 'new']")
	case "failed":
		add("a.action = ANY($%d)", FailedActions)
	}
	if f.Owner != 0 {
		args = append(args, f.Owner)
		where = append(where, OwnedAuditSQL("a", fmt.Sprintf("$%d", len(args))))
	}
	return where, args
}

func whereClause(where []string) string {
	if len(where) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(where, " AND ")
}

// ListAudit returns audit rows newest first, one page of Limit rows from Offset.
func ListAudit(ctx context.Context, db DB, f AuditFilter) ([]Event, error) {
	where, args := auditWhere(f)
	q := `SELECT a.id, a.at, coalesce(a.actor_user_id, 0), coalesce(u.username, ''), coalesce(u.display_name, ''),
			a.action, a.target_type, a.target_id, a.data
		FROM audit_log a LEFT JOIN users u ON u.id = a.actor_user_id` + whereClause(where) + "\n\t\tORDER BY a.id DESC"
	args = append(args, f.Limit)
	q += fmt.Sprintf(" LIMIT $%d", len(args))
	if f.Offset > 0 {
		args = append(args, f.Offset)
		q += fmt.Sprintf(" OFFSET $%d", len(args))
	}
	rows, err := db.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var es []Event
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.At, &e.ActorID, &e.Actor, &e.ActorName, &e.Action, &e.TargetType, &e.TargetID, &e.Data); err != nil {
			return nil, err
		}
		es = append(es, e)
	}
	return es, rows.Err()
}

// AuditMaxID returns the largest id matching f, ignoring Before, After, Offset and Limit; 0 when
// none match. It is the page-stability anchor the server pins when the caller sends none, so later
// pages of the same view do not shift as new events arrive.
func AuditMaxID(ctx context.Context, db DB, f AuditFilter) (int64, error) {
	f.Before, f.After = 0, 0
	where, args := auditWhere(f)
	var id int64
	err := db.QueryRow(ctx, "SELECT coalesce(max(a.id), 0) FROM audit_log a LEFT JOIN users u ON u.id = a.actor_user_id"+whereClause(where), args...).Scan(&id)
	return id, err
}

// AuditCountCap bounds CountAudit: audit_log is unbounded (docs/security.md), so a count stops here
// and reports that the real total is higher, rather than scanning the whole table for a page number.
const AuditCountCap = 10000

// CountAudit returns how many rows match f, ignoring its Limit and Offset, capped at AuditCountCap;
// capped is true when the real total is higher. It is used for the page count and the newer-rows
// badge, so it shares auditWhere with ListAudit.
func CountAudit(ctx context.Context, db DB, f AuditFilter) (n int64, capped bool, err error) {
	where, args := auditWhere(f)
	args = append(args, AuditCountCap+1)
	q := "SELECT count(*) FROM (SELECT 1 FROM audit_log a LEFT JOIN users u ON u.id = a.actor_user_id" +
		whereClause(where) + fmt.Sprintf(" LIMIT $%d) t", len(args))
	if err = db.QueryRow(ctx, q, args...).Scan(&n); err != nil {
		return 0, false, err
	}
	return min(n, AuditCountCap), n > AuditCountCap, nil
}

// ChainRow is one audit_log row as the hash chain covers it (plan R41): ActorID 0 is no actor,
// Data the stored JSON text. Seq, PrevHash and Hash are zero on an unsealed row.
type ChainRow struct {
	ID         int64
	At         time.Time
	ActorID    int64
	Action     string
	TargetType string
	TargetID   string
	Data       []byte
	Seq        int64
	PrevHash   []byte
	Hash       []byte
}

// ChainLink is the sequence, hash and time of one sealed row, such as the head; Seq 0 is none.
type ChainLink struct {
	Seq  int64
	Hash []byte
	At   time.Time
}

const chainCols = `id, at, coalesce(actor_user_id, 0), action, target_type, target_id, data::text,
	coalesce(seq, 0), coalesce(prev_hash, ''), coalesce(hash, '')`

func scanChainRow(rows pgx.CollectableRow) (ChainRow, error) {
	var r ChainRow
	err := rows.Scan(&r.ID, &r.At, &r.ActorID, &r.Action, &r.TargetType, &r.TargetID, &r.Data, &r.Seq, &r.PrevHash, &r.Hash)
	return r, err
}

// AuditHead returns the sealed row with the highest sequence, or Seq 0 when none is sealed.
func AuditHead(ctx context.Context, db DB) (ChainLink, error) {
	var h ChainLink
	err := db.QueryRow(ctx, "SELECT seq, hash, at FROM audit_log WHERE seq IS NOT NULL ORDER BY seq DESC LIMIT 1").Scan(&h.Seq, &h.Hash, &h.At)
	if errors.Is(err, pgx.ErrNoRows) {
		return ChainLink{}, nil
	}
	return h, err
}

// UnsealedAudit locks and returns up to limit committed unsealed rows, in id order.
func UnsealedAudit(ctx context.Context, tx pgx.Tx, limit int) ([]ChainRow, error) {
	rows, err := tx.Query(ctx, "SELECT "+chainCols+" FROM audit_log WHERE seq IS NULL ORDER BY id LIMIT $1 FOR UPDATE", limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanChainRow)
}

// SealAudit writes the chain fields of rows in one statement, the one update the audit_log
// trigger allows (plan R44).
func SealAudit(ctx context.Context, tx pgx.Tx, rows []ChainRow) error {
	if len(rows) == 0 {
		return nil
	}
	ids, seqs, prevs, hashes := make([]int64, len(rows)), make([]int64, len(rows)), make([][]byte, len(rows)), make([][]byte, len(rows))
	for i, r := range rows {
		ids[i], seqs[i], prevs[i], hashes[i] = r.ID, r.Seq, r.PrevHash, r.Hash
	}
	_, err := tx.Exec(ctx, `UPDATE audit_log a SET seq = v.seq, prev_hash = v.prev_hash, hash = v.hash
		FROM unnest($1::bigint[], $2::bigint[], $3::bytea[], $4::bytea[]) AS v(id, seq, prev_hash, hash)
		WHERE a.id = v.id`, ids, seqs, prevs, hashes)
	return err
}

// AuditChain calls fn with each sealed row in sequence order, on one snapshot, until fn returns
// false.
func AuditChain(ctx context.Context, db DB, fn func(ChainRow) bool) error {
	rows, err := db.Query(ctx, "SELECT "+chainCols+" FROM audit_log WHERE seq IS NOT NULL ORDER BY seq")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		r, err := scanChainRow(rows)
		if err != nil {
			return err
		}
		if !fn(r) {
			return nil
		}
	}
	return rows.Err()
}

// AuditSegment calls fn with each sealed row whose sequence is from..to, in sequence order, on one
// snapshot, with the actor's current username ("" for none or a deleted user) for display. The
// sealer commits each batch of sequences at once, so every sequence up to the head is present.
func AuditSegment(ctx context.Context, db DB, from, to int64, fn func(ChainRow, string) error) error {
	rows, err := db.Query(ctx, `SELECT a.id, a.at, coalesce(a.actor_user_id, 0), a.action, a.target_type, a.target_id, a.data::text,
		a.seq, a.prev_hash, a.hash, coalesce(u.username, '')
		FROM audit_log a LEFT JOIN users u ON u.id = a.actor_user_id
		WHERE a.seq BETWEEN $1 AND $2 ORDER BY a.seq`, from, to)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r ChainRow
		var actor string
		if err := rows.Scan(&r.ID, &r.At, &r.ActorID, &r.Action, &r.TargetType, &r.TargetID, &r.Data, &r.Seq, &r.PrevHash, &r.Hash, &actor); err != nil {
			return err
		}
		if err := fn(r, actor); err != nil {
			return err
		}
	}
	return rows.Err()
}

// UnsealedAuditStats returns how many rows are not yet sealed and the time of the oldest, nil
// when none (plan R45).
func UnsealedAuditStats(ctx context.Context, db DB) (n int64, oldest *time.Time, err error) {
	err = db.QueryRow(ctx, "SELECT count(*), min(at) FROM audit_log WHERE seq IS NULL").Scan(&n, &oldest)
	return n, oldest, err
}

// ChainState is the result of a chain verify, kept in audit_chain_state (plan R45). Count is the
// sealed rows verified. A pass sets Head; a break sets BreakKind and, where known, BreakSeq and
// BreakRowID (0: not known).
type ChainState struct {
	CheckedAt  time.Time
	Count      int64
	Head       ChainLink
	BreakKind  string
	BreakSeq   int64
	BreakRowID int64
}

// OK reports whether the chain verified.
func (s ChainState) OK() bool { return s.BreakKind == "" }

// SaveChainState replaces the stored verify result with s.
func SaveChainState(ctx context.Context, db DB, s ChainState) error {
	var headAt *time.Time
	if s.Head.Seq != 0 {
		headAt = &s.Head.At
	}
	_, err := db.Exec(ctx, `INSERT INTO audit_chain_state (checked_at, ok, count, head_seq, head_hash, head_at, break_kind, break_seq, break_row_id)
		VALUES ($1, $2, $3, NULLIF($4::bigint, 0), $5, $6, NULLIF($7, ''), NULLIF($8::bigint, 0), NULLIF($9::bigint, 0))
		ON CONFLICT (one) DO UPDATE SET checked_at = EXCLUDED.checked_at, ok = EXCLUDED.ok, count = EXCLUDED.count,
			head_seq = EXCLUDED.head_seq, head_hash = EXCLUDED.head_hash, head_at = EXCLUDED.head_at,
			break_kind = EXCLUDED.break_kind, break_seq = EXCLUDED.break_seq, break_row_id = EXCLUDED.break_row_id`,
		s.CheckedAt, s.OK(), s.Count, s.Head.Seq, s.Head.Hash, headAt, s.BreakKind, s.BreakSeq, s.BreakRowID)
	return err
}

// LoadChainState returns the stored verify result, or ErrNotFound before the first verify.
func LoadChainState(ctx context.Context, db DB) (ChainState, error) {
	var s ChainState
	var headAt *time.Time
	err := db.QueryRow(ctx, `SELECT checked_at, count, coalesce(head_seq, 0), head_hash, head_at, coalesce(break_kind, ''),
			coalesce(break_seq, 0), coalesce(break_row_id, 0)
		FROM audit_chain_state`).Scan(&s.CheckedAt, &s.Count, &s.Head.Seq, &s.Head.Hash, &headAt, &s.BreakKind, &s.BreakSeq, &s.BreakRowID)
	err = one(err)
	if headAt != nil {
		s.Head.At = *headAt
	}
	return s, err
}
