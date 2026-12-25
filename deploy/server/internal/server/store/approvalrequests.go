// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// ApprovalRequest is a change that waits for other people's approval (ADR 0071): an API call, kept
// until it is made again on the last approval.
type ApprovalRequest struct {
	ID           int64
	Kind         string // what it does, such as user.create
	Name         string // of the object, "" for one without a name, such as the sign-in rules
	Project      string // "" for an object that belongs to no project
	Method, Path string // the call, its path with the query
	ContentType  string // of the body, "" for JSON
	Body         []byte // sealed; nil once the request is closed
	Events       []RequestEvent
	MinApprovals int
	Status       string // pending, done, rejected, canceled or expired
	RequesterID  int64
	Requester    string
	CreatedAt    time.Time
	ExpiresAt    time.Time
	ClosedAt     *time.Time
	HasResult    bool              // a one-time secret waits for the requester
	Decisions    []RequestDecision // oldest first
}

// RequestEvent is an audit event a change writes, as found when it was tried.
type RequestEvent struct {
	Action     string         `json:"action"`
	TargetType string         `json:"targetType"`
	TargetID   string         `json:"targetId"`
	Data       map[string]any `json:"data"`
}

// RequestDecision is one user's decision on a request.
type RequestDecision struct {
	UserID   int64     `json:"userId"`
	User     string    `json:"user"`
	Decision string    `json:"decision"` // approve or reject
	Comment  string    `json:"comment"`
	At       time.Time `json:"at"`
}

// Approvals counts the approve decisions.
func (d ApprovalRequest) Approvals() (n int) {
	for _, x := range d.Decisions {
		if x.Decision == "approve" {
			n++
		}
	}
	return n
}

// DecidedBy reports whether user decided d.
func (d ApprovalRequest) DecidedBy(user int64) bool {
	for _, x := range d.Decisions {
		if x.UserID == user {
			return true
		}
	}
	return false
}

// A request past expires_at reads as expired, whether or not its row says so yet.
const (
	requestStatus = "CASE WHEN d.status = 'pending' AND d.expires_at <= now() THEN 'expired' ELSE d.status END"
	requestCols   = `d.id, d.kind, d.name, d.project, d.method, d.path, d.content_type, d.body, d.events, d.min_approvals, ` + requestStatus + `,
		d.requested_by_user_id, u.username, d.created_at, d.expires_at, d.closed_at, ` + resultWaits + `,
		(SELECT coalesce(jsonb_agg(jsonb_build_object('userId', x.user_id, 'user', xu.username, 'decision', x.decision,
			'comment', x.comment, 'at', x.created_at) ORDER BY x.created_at), '[]')
			FROM approval_request_decisions x JOIN users xu ON xu.id = x.user_id WHERE x.request_id = d.id)
		FROM approval_requests d JOIN users u ON u.id = d.requested_by_user_id`
	resultWaits = "(d.result IS NOT NULL AND d.closed_at > now() - interval '7 days')"
)

func scanRequest(row pgx.Row) (d ApprovalRequest, err error) {
	var decisions json.RawMessage
	err = row.Scan(&d.ID, &d.Kind, &d.Name, &d.Project, &d.Method, &d.Path, &d.ContentType, &d.Body, &d.Events, &d.MinApprovals, &d.Status,
		&d.RequesterID, &d.Requester, &d.CreatedAt, &d.ExpiresAt, &d.ClosedAt, &d.HasResult, &decisions)
	if err != nil {
		return d, err
	}
	return d, json.Unmarshal(decisions, &d.Decisions)
}

// expireApprovalRequests closes the requests past expires_at and forgets what is sealed in them, and
// the one-time secrets nobody read for 7 days.
func expireApprovalRequests(ctx context.Context, db DB) error {
	_, err := db.Exec(ctx, `WITH r AS (UPDATE approval_requests SET result = NULL WHERE result IS NOT NULL AND closed_at <= now() - interval '7 days')
		UPDATE approval_requests SET status = 'expired', closed_at = expires_at, body = NULL WHERE status = 'pending' AND expires_at <= now()`)
	return err
}

// CreateApprovalRequest inserts a pending request and returns its id. ErrConflict: the same change
// waits already; the transaction is then aborted.
func CreateApprovalRequest(ctx context.Context, tx pgx.Tx, d ApprovalRequest) (id int64, err error) {
	if err := expireApprovalRequests(ctx, tx); err != nil {
		return 0, err
	}
	err = tx.QueryRow(ctx, `INSERT INTO approval_requests (kind, name, project, method, path, content_type, body, events, min_approvals, requested_by_user_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`,
		d.Kind, d.Name, d.Project, d.Method, d.Path, d.ContentType, d.Body, d.Events, d.MinApprovals, d.RequesterID).Scan(&id)
	return id, conflict(err)
}

// ApprovalRequestByID returns request id, or ErrNotFound.
func ApprovalRequestByID(ctx context.Context, db DB, id int64) (ApprovalRequest, error) {
	d, err := scanRequest(db.QueryRow(ctx, "SELECT "+requestCols+" WHERE d.id = $1", id))
	return d, one(err)
}

// LockApprovalRequest locks request id until tx ends, then reads it. ErrNotFound: no such request.
func LockApprovalRequest(ctx context.Context, tx pgx.Tx, id int64) (ApprovalRequest, error) {
	if err := tx.QueryRow(ctx, "SELECT id FROM approval_requests WHERE id = $1 FOR UPDATE", id).Scan(&id); err != nil {
		return ApprovalRequest{}, one(err)
	}
	return ApprovalRequestByID(ctx, tx, id)
}

// ListApprovalRequests lists approval requests, newest first: at scope all every one, else those user
// made. status is pending, closed (everything else) or "" for both.
func ListApprovalRequests(ctx context.Context, db DB, scope string, user int64, status string, cursor int64, limit int) ([]ApprovalRequest, error) {
	rows, err := db.Query(ctx, "SELECT "+requestCols+` WHERE ($1 = 'all' OR d.requested_by_user_id = $2)
		AND ($3 = '' OR (`+requestStatus+` = 'pending') = ($3 = 'pending')) AND ($4::bigint = 0 OR d.id < $4) ORDER BY d.id DESC LIMIT $5`,
		scope, user, status, cursor, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ApprovalRequest, error) { return scanRequest(row) })
}

// DecideApprovalRequest records user's decision on request id, which the caller has locked.
func DecideApprovalRequest(ctx context.Context, tx pgx.Tx, id, user int64, decision, comment string) error {
	_, err := tx.Exec(ctx, "INSERT INTO approval_request_decisions (request_id, user_id, decision, comment) VALUES ($1, $2, $3, $4)", id, user, decision, comment)
	return err
}

// CloseApprovalRequest ends request id, which the caller has locked, with status, and drops its body.
// result is the sealed one-time secret the change answered, nil for none.
func CloseApprovalRequest(ctx context.Context, tx pgx.Tx, id int64, status string, result []byte) error {
	return affected(tx.Exec(ctx, "UPDATE approval_requests SET status = $2, closed_at = now(), body = NULL, result = $3 WHERE id = $1 AND status = 'pending'",
		id, status, result))
}

// TakeRequestResult returns the sealed one-time secret of request id, which the caller has locked,
// and forgets it. ErrNotFound: there is none, or it was read.
func TakeRequestResult(ctx context.Context, tx pgx.Tx, id int64) (sealed []byte, err error) {
	if err := tx.QueryRow(ctx, "SELECT d.result FROM approval_requests d WHERE d.id = $1 AND "+resultWaits, id).Scan(&sealed); err != nil {
		return nil, one(err)
	}
	_, err = tx.Exec(ctx, "UPDATE approval_requests SET result = NULL WHERE id = $1", id)
	return sealed, err
}

// OtherRequestApprovers counts the enabled users beside user who may approve a change, by the rule
// rbac.Principal.Scope uses for a Global-judged permission: only global roles count.
func OtherRequestApprovers(ctx context.Context, db DB, user int64) (n int, err error) {
	err = db.QueryRow(ctx, `SELECT count(DISTINCT u.id) FROM users u JOIN user_roles ur ON ur.user_id = u.id
		WHERE u.id <> $1 AND NOT u.disabled AND u.deleted_at IS NULL AND ur.project_id IS NULL
		AND (ur.role_id = 'admin' OR EXISTS (SELECT 1 FROM role_grants g WHERE g.role_id = ur.role_id AND g.permission = 'requests.approve'))`,
		user).Scan(&n)
	return n, err
}

// ApprovalSettings returns how many approvals a change needs, 0 for none, and the kinds that need them.
func ApprovalSettings(ctx context.Context, db DB) (approvals int, kinds []string, err error) {
	err = db.QueryRow(ctx, "SELECT approvals_needed, approval_kinds FROM org_settings WHERE id").Scan(&approvals, &kinds)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return approvals, kinds, err
}

// SetApprovalSettings stores what ApprovalSettings returns.
func SetApprovalSettings(ctx context.Context, db DB, approvals int, kinds []string, byUser int64) error {
	return affected(db.Exec(ctx, `UPDATE org_settings SET approvals_needed = $1, approval_kinds = $2, updated_at = now(),
		updated_by_user_id = $3 WHERE id`, approvals, kinds, byUser))
}
