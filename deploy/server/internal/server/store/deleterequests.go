// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// DeleteRequest is a delete that waits for other people's approval (ADR 0069).
type DeleteRequest struct {
	ID           int64
	Kind         string // the audit target type of the object: project, pipeline, pool, ...
	TargetID     int64
	Name         string
	Project      string // "" for an object that belongs to no project
	Force        bool
	Body         string // the body of the DELETE call, "" for none
	Details      map[string]any
	MinApprovals int
	Status       string // pending, deleted, rejected, canceled or expired
	RequesterID  int64
	Requester    string
	CreatedAt    time.Time
	ExpiresAt    time.Time
	ClosedAt     *time.Time
	Decisions    []DeleteDecision // oldest first
}

// DeleteDecision is one user's decision on a delete request.
type DeleteDecision struct {
	UserID   int64     `json:"userId"`
	User     string    `json:"user"`
	Decision string    `json:"decision"` // approve or reject
	Comment  string    `json:"comment"`
	At       time.Time `json:"at"`
}

// Approvals counts the approve decisions.
func (d DeleteRequest) Approvals() (n int) {
	for _, x := range d.Decisions {
		if x.Decision == "approve" {
			n++
		}
	}
	return n
}

// DecidedBy reports whether user decided d.
func (d DeleteRequest) DecidedBy(user int64) bool {
	for _, x := range d.Decisions {
		if x.UserID == user {
			return true
		}
	}
	return false
}

// A request past expires_at reads as expired, whether or not its row says so yet.
const (
	deleteRequestStatus = "CASE WHEN d.status = 'pending' AND d.expires_at <= now() THEN 'expired' ELSE d.status END"
	deleteRequestCols   = `d.id, d.kind, d.target_id, d.name, d.project, d.force, d.body, d.details, d.min_approvals, ` + deleteRequestStatus + `,
		d.requested_by_user_id, u.username, d.created_at, d.expires_at, d.closed_at,
		(SELECT coalesce(jsonb_agg(jsonb_build_object('userId', x.user_id, 'user', xu.username, 'decision', x.decision,
			'comment', x.comment, 'at', x.created_at) ORDER BY x.created_at), '[]')
			FROM delete_request_decisions x JOIN users xu ON xu.id = x.user_id WHERE x.request_id = d.id)
		FROM delete_requests d JOIN users u ON u.id = d.requested_by_user_id`
)

func scanDeleteRequest(row pgx.Row) (d DeleteRequest, err error) {
	var decisions json.RawMessage
	err = row.Scan(&d.ID, &d.Kind, &d.TargetID, &d.Name, &d.Project, &d.Force, &d.Body, &d.Details, &d.MinApprovals, &d.Status,
		&d.RequesterID, &d.Requester, &d.CreatedAt, &d.ExpiresAt, &d.ClosedAt, &decisions)
	if err != nil {
		return d, err
	}
	return d, json.Unmarshal(decisions, &d.Decisions)
}

// CreateDeleteRequest inserts a pending request and returns its id. ErrConflict: one is pending for
// the object already; the transaction is then aborted.
func CreateDeleteRequest(ctx context.Context, tx pgx.Tx, d DeleteRequest) (id int64, err error) {
	if _, err := tx.Exec(ctx, `UPDATE delete_requests SET status = 'expired', closed_at = expires_at
		WHERE status = 'pending' AND expires_at <= now() AND kind = $1 AND target_id = $2`, d.Kind, d.TargetID); err != nil {
		return 0, err
	}
	err = tx.QueryRow(ctx, `INSERT INTO delete_requests (kind, target_id, name, project, force, body, details, min_approvals, requested_by_user_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id`,
		d.Kind, d.TargetID, d.Name, d.Project, d.Force, d.Body, d.Details, d.MinApprovals, d.RequesterID).Scan(&id)
	return id, conflict(err)
}

// DeleteRequestByID returns request id, or ErrNotFound.
func DeleteRequestByID(ctx context.Context, db DB, id int64) (DeleteRequest, error) {
	d, err := scanDeleteRequest(db.QueryRow(ctx, "SELECT "+deleteRequestCols+" WHERE d.id = $1", id))
	return d, one(err)
}

// LockDeleteRequest locks request id until tx ends, then reads it. ErrNotFound: no such request.
func LockDeleteRequest(ctx context.Context, tx pgx.Tx, id int64) (DeleteRequest, error) {
	if err := tx.QueryRow(ctx, "SELECT id FROM delete_requests WHERE id = $1 FOR UPDATE", id).Scan(&id); err != nil {
		return DeleteRequest{}, one(err)
	}
	return DeleteRequestByID(ctx, tx, id)
}

// ListDeleteRequests lists the requests v shows, newest first: at All every one, else the caller's
// own. status is pending, closed (everything else) or "" for both.
func ListDeleteRequests(ctx context.Context, db DB, v Visibility, status string, cursor int64, limit int) ([]DeleteRequest, error) {
	rows, err := db.Query(ctx, "SELECT "+deleteRequestCols+` WHERE (coalesce($1::jsonb ->> d.project, $2::text) = 'all' OR d.requested_by_user_id = $3)
		AND ($4 = '' OR (`+deleteRequestStatus+` = 'pending') = ($4 = 'pending')) AND ($5::bigint = 0 OR d.id < $5) ORDER BY d.id DESC LIMIT $6`,
		v.Projects, v.Global, v.User, status, cursor, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (DeleteRequest, error) { return scanDeleteRequest(row) })
}

// DecideDeleteRequest records user's decision on request id, which the caller has locked.
func DecideDeleteRequest(ctx context.Context, tx pgx.Tx, id, user int64, decision, comment string) error {
	_, err := tx.Exec(ctx, "INSERT INTO delete_request_decisions (request_id, user_id, decision, comment) VALUES ($1, $2, $3, $4)", id, user, decision, comment)
	return err
}

// CloseDeleteRequest ends request id, which the caller has locked, with status.
func CloseDeleteRequest(ctx context.Context, tx pgx.Tx, id int64, status string) error {
	return affected(tx.Exec(ctx, "UPDATE delete_requests SET status = $2, closed_at = now() WHERE id = $1 AND status = 'pending'", id, status))
}

// OtherDeleteApprovers counts the enabled users beside user who may approve the delete of an object
// of project, "" for one that belongs to no project, by the rule rbac.Principal.Scope uses: the role
// in the project, else the global one. With anywhere it counts those who may approve in any project.
func OtherDeleteApprovers(ctx context.Context, db DB, user int64, project string, anywhere bool) (n int, err error) {
	err = db.QueryRow(ctx, `SELECT count(DISTINCT u.id) FROM users u JOIN user_roles ur ON ur.user_id = u.id
		LEFT JOIN projects p ON p.id = ur.project_id
		WHERE u.id <> $1 AND NOT u.disabled AND u.deleted_at IS NULL
		AND (ur.role_id = 'admin' OR EXISTS (SELECT 1 FROM role_grants g WHERE g.role_id = ur.role_id AND g.permission = 'deletions.approve'))
		AND ($3 OR p.name = $2 OR (ur.project_id IS NULL AND NOT EXISTS (
			SELECT 1 FROM user_roles o JOIN projects op ON op.id = o.project_id WHERE o.user_id = u.id AND op.name = $2)))`,
		user, project, anywhere).Scan(&n)
	return n, err
}

// DeleteApproval returns how many approvals a delete needs, 0 for none, and of which kinds of object.
func DeleteApproval(ctx context.Context, db DB) (approvals int, kinds []string, err error) {
	err = db.QueryRow(ctx, "SELECT delete_approvals, delete_approval_kinds FROM org_settings WHERE id").Scan(&approvals, &kinds)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return approvals, kinds, err
}

// SetDeleteApproval stores what DeleteApproval returns.
func SetDeleteApproval(ctx context.Context, db DB, approvals int, kinds []string, byUser int64) error {
	return affected(db.Exec(ctx, `UPDATE org_settings SET delete_approvals = $1, delete_approval_kinds = $2, updated_at = now(),
		updated_by_user_id = $3 WHERE id`, approvals, kinds, byUser))
}
