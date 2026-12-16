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
	requestCols   = `d.id, d.kind, d.name, d.project, d.method, d.path, d.body, d.events, d.min_approvals, ` + requestStatus + `,
		d.requested_by_user_id, u.username, d.created_at, d.expires_at, d.closed_at, ` + resultWaits + `,
		(SELECT coalesce(jsonb_agg(jsonb_build_object('userId', x.user_id, 'user', xu.username, 'decision', x.decision,
			'comment', x.comment, 'at', x.created_at) ORDER BY x.created_at), '[]')
			FROM approval_request_decisions x JOIN users xu ON xu.id = x.user_id WHERE x.request_id = d.id)
		FROM approval_requests d JOIN users u ON u.id = d.requested_by_user_id`
	resultWaits = "(d.result IS NOT NULL AND d.closed_at > now() - interval '7 days')"
)

func scanRequest(row pgx.Row) (d ApprovalRequest, err error) {
	var decisions json.RawMessage
	err = row.Scan(&d.ID, &d.Kind, &d.Name, &d.Project, &d.Method, &d.Path, &d.Body, &d.Events, &d.MinApprovals, &d.Status,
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
	err = tx.QueryRow(ctx, `INSERT INTO approval_requests (kind, name, project, method, path, body, events, min_approvals, requested_by_user_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id`,
		d.Kind, d.Name, d.Project, d.Method, d.Path, d.Body, d.Events, d.MinApprovals, d.RequesterID).Scan(&id)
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

// ListApprovalRequests lists the requests v shows, newest first: at All every one, else the caller's
// own. status is pending, closed (everything else) or "" for both.
func ListApprovalRequests(ctx context.Context, db DB, v Visibility, status string, cursor int64, limit int) ([]ApprovalRequest, error) {
	rows, err := db.Query(ctx, "SELECT "+requestCols+` WHERE (coalesce($1::jsonb ->> d.project, $2::text) = 'all' OR d.requested_by_user_id = $3)
		AND ($4 = '' OR (`+requestStatus+` = 'pending') = ($4 = 'pending')) AND ($5::bigint = 0 OR d.id < $5) ORDER BY d.id DESC LIMIT $6`,
		v.Projects, v.Global, v.User, status, cursor, limit)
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

// OtherRequestApprovers counts the enabled users beside user who may approve a change to an object of
// project, "" for one that belongs to no project, by the rule rbac.Principal.Scope uses: the role in
// the project, else the global one. With anywhere it counts those who may approve in any project.
func OtherRequestApprovers(ctx context.Context, db DB, user int64, project string, anywhere bool) (n int, err error) {
	err = db.QueryRow(ctx, `SELECT count(DISTINCT u.id) FROM users u JOIN user_roles ur ON ur.user_id = u.id
		LEFT JOIN projects p ON p.id = ur.project_id
		WHERE u.id <> $1 AND NOT u.disabled AND u.deleted_at IS NULL
		AND (ur.role_id = 'admin' OR EXISTS (SELECT 1 FROM role_grants g WHERE g.role_id = ur.role_id AND g.permission = 'requests.approve'))
		AND ($3 OR p.name = $2 OR (ur.project_id IS NULL AND NOT EXISTS (
			SELECT 1 FROM user_roles o JOIN projects op ON op.id = o.project_id WHERE o.user_id = u.id AND op.name = $2)))`,
		user, project, anywhere).Scan(&n)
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
