// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
)

// NewApproval is an approval to create: kind environment names EnvironmentID, kind secureFile
// SecureFileID and FileName, kind manual JobID and Step (the step's index in its Plan job). Config is the snapshot of the check's config or the
// step's inputs.
type NewApproval struct {
	RunID         int64
	StageID       int64
	Kind          string // environment, secureFile or manual
	EnvironmentID int64
	SecureFileID  int64
	FileName      string
	JobID         int64
	Step          int
	Config        any
	ExpiresAt     time.Time
}

// CreateApproval inserts a pending approval and returns its id. ErrConflict: the stage already has
// one for the environment that is not canceled, or the step already has one; the transaction is
// then aborted.
func CreateApproval(ctx context.Context, db DB, a NewApproval) (int64, error) {
	var id int64
	var env, job, file *int64
	var step *int
	var name *string
	switch a.Kind {
	case "manual":
		job, step = &a.JobID, &a.Step
	case "secureFile":
		file, name = &a.SecureFileID, &a.FileName
	default:
		env = &a.EnvironmentID
	}
	err := db.QueryRow(ctx, `INSERT INTO approvals (run_id, stage_id, kind, environment_id, job_id, step, config, expires_at,
			secure_file_id, resource_name)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`,
		a.RunID, a.StageID, a.Kind, env, job, step, a.Config, a.ExpiresAt, file, name).Scan(&id)
	return id, conflict(err)
}

// Approval is an approval with the names the inbox shows. Environment is "" for kind manual, Job
// "" for kind environment.
type Approval struct {
	ID           int64
	Kind         string // environment or manual
	Status       string // pending, approved, rejected, expired or canceled
	RunID        int64
	Project      string
	Pipeline     string
	BuildNumber  string
	SourceBranch string
	Redeploy     bool
	Stage        string
	StageAttempt int // the attempt of the stage row the approval was asked for
	Environment  string
	SecureFile   string // kind secureFile: the file's name, or its name when asked once it is deleted
	Job          string
	Config       json.RawMessage // the snapshot taken at creation
	RequestedBy  string          // the run requester's username; "": none
	RequesterID  *int64          // the run requester's user id; nil: none
	Canceling    bool            // the run was asked to cancel
	Approvals    int             // approve decisions so far
	CreatedAt    time.Time
	ExpiresAt    time.Time
	Due          bool // expires_at has passed on the database clock
}

const approvalCols = `a.id, a.kind, a.status, a.run_id, pj.name, p.name, r.build_number, r.source_branch,
	r.redeploy_of_run_id IS NOT NULL, s.name, s.attempt, coalesce(e.name, ''), coalesce(sf.name, a.resource_name, ''), coalesce(j.name, ''), a.config,
	coalesce(u.username, ''), r.requested_by_user_id, r.cancel_requested_at IS NOT NULL,
	(SELECT count(*) FROM approval_decisions d WHERE d.approval_id = a.id AND d.decision = 'approve'),
	a.created_at, a.expires_at, a.expires_at <= now()
	FROM approvals a JOIN runs r ON r.id = a.run_id JOIN pipelines p ON p.id = r.pipeline_id
	JOIN projects pj ON pj.id = p.project_id JOIN run_stages s ON s.id = a.stage_id
	LEFT JOIN environments e ON e.id = a.environment_id LEFT JOIN run_jobs j ON j.id = a.job_id
	LEFT JOIN secure_files sf ON sf.id = a.secure_file_id
	LEFT JOIN users u ON u.id = r.requested_by_user_id`

func scanApproval(row pgx.Row) (Approval, error) {
	var a Approval
	err := row.Scan(&a.ID, &a.Kind, &a.Status, &a.RunID, &a.Project, &a.Pipeline, &a.BuildNumber, &a.SourceBranch,
		&a.Redeploy, &a.Stage, &a.StageAttempt, &a.Environment, &a.SecureFile, &a.Job, &a.Config, &a.RequestedBy, &a.RequesterID, &a.Canceling, &a.Approvals, &a.CreatedAt,
		&a.ExpiresAt, &a.Due)
	return a, err
}

// ApprovalByID returns approval id.
func ApprovalByID(ctx context.Context, db DB, id int64) (Approval, error) {
	a, err := scanApproval(db.QueryRow(ctx, "SELECT "+approvalCols+" WHERE a.id = $1", id))
	return a, one(err)
}

// LockApproval returns approval id and locks its row until tx ends. Lock its run first (LockRun):
// the reconcile takes the two in that order.
func LockApproval(ctx context.Context, tx pgx.Tx, id int64) (Approval, error) {
	a, err := scanApproval(tx.QueryRow(ctx, "SELECT "+approvalCols+" WHERE a.id = $1 FOR UPDATE OF a", id))
	return a, one(err)
}

// ApprovalFilter picks the approvals ListApprovals returns.
type ApprovalFilter struct {
	// Visible leaves out the approvals of projects where it gives the caller no scope; the
	// caller judges Own over each approval (TD-92). The zero value leaves out none.
	Visible Visibility
	Status  string // "": any
	RunID   int64  // 0: any run
	Oldest  bool   // oldest first, from after the cursor; else newest first, from before it
}

// ListApprovals returns up to limit approvals that f picks, from cursor (0: from the start).
func ListApprovals(ctx context.Context, db DB, f ApprovalFilter, cursor int64, limit int) ([]Approval, error) {
	order := "a.id DESC"
	if f.Oldest {
		order = "a.id"
	}
	rows, err := db.Query(ctx, "SELECT "+approvalCols+` WHERE coalesce($1::jsonb ->> pj.name, $2::text) <> 'none'
		AND ($3 = '' OR a.status = $3) AND ($4::bigint = 0 OR a.run_id = $4)
		AND ($5::bigint = 0 OR CASE WHEN $6 THEN a.id > $5 ELSE a.id < $5 END) ORDER BY `+order+` LIMIT $7`,
		f.Visible.Projects, f.Visible.Global, f.Status, f.RunID, cursor, f.Oldest, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Approval, error) { return scanApproval(row) })
}

// RunOwners returns the project of run id, who requested it and who created its pipeline, which
// plan R18 makes its owners (OwnsRun). ErrNotFound: no such run.
func RunOwners(ctx context.Context, db DB, id int64) (project string, requestedBy, pipelineCreatedBy *int64, err error) {
	err = db.QueryRow(ctx, `SELECT pj.name, r.requested_by_user_id, p.created_by_user_id FROM runs r
		JOIN pipelines p ON p.id = r.pipeline_id JOIN projects pj ON pj.id = p.project_id WHERE r.id = $1`, id).
		Scan(&project, &requestedBy, &pipelineCreatedBy)
	return project, requestedBy, pipelineCreatedBy, one(err)
}

// DecideApproval records user's decision, approve or reject, with comment on pending approval id,
// which the caller has locked. A reject makes the approval rejected; approves that reach needed make
// it approved. ErrConflict: user already decided it.
func DecideApproval(ctx context.Context, tx pgx.Tx, id, user int64, decision, comment string, needed int) error {
	tag, err := tx.Exec(ctx, `INSERT INTO approval_decisions (approval_id, user_id, decision, comment) VALUES ($1, $2, $3, $4)
		ON CONFLICT DO NOTHING`, id, user, decision, comment)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}
	_, err = tx.Exec(ctx, `UPDATE approvals SET status = CASE WHEN $2 = 'reject' THEN 'rejected'
		WHEN (SELECT count(*) FROM approval_decisions WHERE approval_id = $1 AND decision = 'approve') >= $3 THEN 'approved'
		ELSE status END WHERE id = $1`, id, decision, needed)
	return err
}

// Decision is one user's decision on an approval.
type Decision struct {
	User     string
	Decision string // approve or reject
	Comment  string
	At       time.Time
}

// ApprovalDecisions returns the decisions on approval id, oldest first.
func ApprovalDecisions(ctx context.Context, db DB, id int64) ([]Decision, error) {
	rows, err := db.Query(ctx, `SELECT u.username, d.decision, d.comment, d.created_at FROM approval_decisions d
		JOIN users u ON u.id = d.user_id WHERE d.approval_id = $1 ORDER BY d.created_at, u.username`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Decision])
}

// DecidedBy returns which of approvals ids user has decided.
func DecidedBy(ctx context.Context, db DB, user int64, ids []int64) (map[int64]bool, error) {
	rows, err := db.Query(ctx, "SELECT approval_id FROM approval_decisions WHERE user_id = $1 AND approval_id = ANY($2)", user, ids)
	if err != nil {
		return nil, err
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	decided := make(map[int64]bool, len(got))
	for _, id := range got {
		decided[id] = true
	}
	return decided, err
}

// StageApproval returns the newest approval of stage for environment env that is not canceled.
// ErrNotFound: none.
func StageApproval(ctx context.Context, db DB, stage, env int64) (Approval, error) {
	a, err := scanApproval(db.QueryRow(ctx, "SELECT "+approvalCols+` WHERE a.stage_id = $1 AND a.environment_id = $2
		AND a.status <> 'canceled' ORDER BY a.id DESC LIMIT 1`, stage, env))
	return a, one(err)
}

// StageFileApproval returns the newest approval of stage for secure file file that is not
// canceled. ErrNotFound: none.
func StageFileApproval(ctx context.Context, db DB, stage, file int64) (Approval, error) {
	a, err := scanApproval(db.QueryRow(ctx, "SELECT "+approvalCols+` WHERE a.stage_id = $1 AND a.secure_file_id = $2
		AND a.status <> 'canceled' ORDER BY a.id DESC LIMIT 1`, stage, file))
	return a, one(err)
}

// ExpireApproval marks pending approval id expired and writes its approval.expire audit row, with
// no actor, in one statement (KTD4). Only the leader's reconcile calls it.
func ExpireApproval(ctx context.Context, db DB, id int64) error {
	_, err := db.Exec(ctx, `WITH x AS (UPDATE approvals SET status = 'expired' WHERE id = $1 AND status = 'pending' RETURNING *)
		INSERT INTO audit_log (action, target_type, target_id, data)
		SELECT 'approval.expire', 'approval', x.id::text, jsonb_strip_nulls(jsonb_build_object('runId', x.run_id,
			'project', pj.name, 'pipeline', p.name, 'stage', s.name, 'environment', e.name, 'secureFile', x.resource_name, 'job', j.name))
		FROM x JOIN runs r ON r.id = x.run_id JOIN pipelines p ON p.id = r.pipeline_id JOIN projects pj ON pj.id = p.project_id
		JOIN run_stages s ON s.id = x.stage_id LEFT JOIN environments e ON e.id = x.environment_id
		LEFT JOIN run_jobs j ON j.id = x.job_id`, id)
	return err
}

// CancelApproval marks approval id canceled when it is pending.
func CancelApproval(ctx context.Context, db DB, id int64) error {
	_, err := db.Exec(ctx, "UPDATE approvals SET status = 'canceled' WHERE id = $1 AND status = 'pending'", id)
	return err
}
