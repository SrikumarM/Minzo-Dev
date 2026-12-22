// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// StatusKey names one status in the git status outbox: one pipeline's check on one commit, for
// the commit or for one pull request (docs/git-hosts.md section 5.4).
type StatusKey struct {
	ConnectionID int64
	RepositoryID int64
	PipelineID   int64
	SHA          string
	StatusName   string
	PullNumber   int // 0: the commit target; else the pull request an ms-git-repos pull request status goes to
}

// StatusValue is the computed status of a StatusKey.
type StatusValue struct {
	RunID       *int64 // the run that owns the status; nil for a neutral pass
	State       string // pending, running, succeeded, failed, canceled or neutral
	Description string
	Link        string
	Ref         string // GitLab's ref: the source branch
}

// StatusRow is an outbox row. It is undelivered while DeliveredVersion < StateVersion.
type StatusRow struct {
	ID int64
	StatusKey
	StatusValue
	StateVersion         int64
	DeliveredVersion     int64
	DeliveredState       string // the host state the host last accepted
	DeliveredDescription string
	Attempts             int // claims of the current version
	DueAt                time.Time
	ClaimedUntil         *time.Time
	FirstFailedAt        *time.Time // the first failed post of the current version
	StoppedAt            *time.Time
	LastError            string // the row's newest failure; "": none
	LastErrorAt          *time.Time
	UpdatedAt            time.Time
	ConnectionKind       string
	ConnectionURL        string
	RepositoryPath       string
}

const statusCols = `o.id, o.connection_id, o.repository_id, o.pipeline_id, o.sha, o.status_name, o.pull_number, o.run_id,
	o.state, o.description, o.link, o.ref, o.state_version, o.delivered_version, o.delivered_state,
	o.delivered_description, o.attempts, o.due_at, o.claimed_until, o.first_failed_at, o.stopped_at, o.last_error,
	o.last_error_at, o.updated_at, c.kind, c.url, r.path`

func scanStatus(row pgx.Row) (StatusRow, error) {
	var s StatusRow
	err := row.Scan(&s.ID, &s.ConnectionID, &s.RepositoryID, &s.PipelineID, &s.SHA, &s.StatusName, &s.PullNumber,
		&s.RunID, &s.State, &s.Description, &s.Link, &s.Ref, &s.StateVersion, &s.DeliveredVersion, &s.DeliveredState,
		&s.DeliveredDescription, &s.Attempts, &s.DueAt, &s.ClaimedUntil, &s.FirstFailedAt, &s.StoppedAt, &s.LastError,
		&s.LastErrorAt, &s.UpdatedAt, &s.ConnectionKind, &s.ConnectionURL, &s.RepositoryPath)
	return s, one(err)
}

// UpsertStatus stores v as the status of k and reports whether it changed. Only a new state or
// description is a change: it raises state_version, makes the row due now and clears a stop, the
// attempts and the first failure; a lease a worker holds stays. A new owner run, link or ref alone
// is written without a new version, so the owner's gitStatus shows the row. Hold the status lock
// (LockStatus).
func UpsertStatus(ctx context.Context, db DB, k StatusKey, v StatusValue) (bool, error) {
	tag, err := db.Exec(ctx, `INSERT INTO git_status_outbox (connection_id, repository_id, pipeline_id, sha, status_name,
			pull_number, run_id, state, description, link, ref)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT (connection_id, repository_id, sha, status_name, pull_number) DO UPDATE SET
			pipeline_id = EXCLUDED.pipeline_id, run_id = EXCLUDED.run_id, state = EXCLUDED.state,
			description = EXCLUDED.description, link = EXCLUDED.link, ref = EXCLUDED.ref,
			state_version = git_status_outbox.state_version + 1, due_at = now(), stopped_at = NULL, attempts = 0,
			first_failed_at = NULL, updated_at = now()
		WHERE (git_status_outbox.state, git_status_outbox.description) <> (EXCLUDED.state, EXCLUDED.description)`,
		k.ConnectionID, k.RepositoryID, k.PipelineID, k.SHA, k.StatusName, k.PullNumber, v.RunID, v.State, v.Description,
		v.Link, v.Ref)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 1 {
		return true, nil
	}
	_, err = db.Exec(ctx, `UPDATE git_status_outbox SET run_id = $6, link = $7, ref = $8, updated_at = now()
		WHERE connection_id = $1 AND repository_id = $2 AND sha = $3 AND status_name = $4 AND pull_number = $5
			AND (run_id, link, ref) IS DISTINCT FROM ($6, $7, $8)`,
		k.ConnectionID, k.RepositoryID, k.SHA, k.StatusName, k.PullNumber, v.RunID, v.Link, v.Ref)
	return false, err
}

// lockStatusClass is the first key of status locks, in PostgreSQL's two-key advisory lock space,
// which never meets the one-key locks of store.go.
const lockStatusClass = 4

// LockStatus takes the status lock of pipeline statusName's check on commit sha of repository repo
// of connection conn until tx ends, before the status inputs are read (KTD15). Lock order: the
// pipeline row (run creation only), run rows, then this lock.
func LockStatus(ctx context.Context, tx pgx.Tx, conn, repo int64, sha, statusName string) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1, hashtext($2::bigint || '/' || $3::bigint || '/' || $4 || '/' || $5))",
		lockStatusClass, conn, repo, sha, statusName)
	return err
}

// StatusRun is what status ownership reads of one run (KTD15).
type StatusRun struct {
	ID            int64
	Status        string // queued, running or completed
	Result        string // "" until completed
	WaitingReason string // "", fork, manual or approval
	SourceBranch  string
	Pull          int    // the pull request number; 0: not a pull request run
	PullSource    string // the pull request's source branch
	Fork          bool   // a pull request from a fork
	Authorized    bool   // a user authorized the fork run
	Compiled      bool   // the run has a Plan
	Started       bool   // one of its job instances started
	FailedStage   string // its first Failed stage by position; "": none
	CreatedAt     time.Time
	// Wait and WaitEnvironment are the reason and environment of its first stage that waits for an
	// approval, else for a lock, in plan order, while none of its job instances runs (R37).
	Wait            string // "", approval or lock
	WaitEnvironment string
	ApprovalExpired bool // an environment approval of its current attempt expired (R38)
}

// StatusRuns returns the runs of pipeline on commit sha, newest first. A redeploy run is not a
// build of its commit, so it takes no part in the commit's status (R29).
func StatusRuns(ctx context.Context, db DB, pipeline int64, sha string) ([]StatusRun, error) {
	rows, err := db.Query(ctx, `SELECT r.id, r.status, coalesce(r.result, ''), coalesce(r.waiting_reason, ''), r.source_branch,
			coalesce((r.pull_request ->> 'number')::integer, 0), coalesce(r.pull_request ->> 'source', ''),
			coalesce((r.pull_request ->> 'isFork')::boolean, false), r.authorized_at IS NOT NULL, r.plan IS NOT NULL,
			EXISTS (SELECT 1 FROM run_jobs j WHERE j.run_id = r.id AND j.superseded_at IS NULL AND j.status <> 'pending'),
			coalesce((SELECT s.name FROM run_stages s WHERE s.run_id = r.id AND s.superseded_at IS NULL AND s.result = 'Failed' ORDER BY s.position LIMIT 1), ''),
			r.created_at, coalesce(w.waiting_reason, ''), coalesce(w.name, ''),
			EXISTS (SELECT 1 FROM approvals a JOIN run_stages s ON s.id = a.stage_id
				WHERE a.run_id = r.id AND a.kind IN ('environment', 'secureFile') AND a.status = 'expired' AND s.superseded_at IS NULL)
		FROM runs r LEFT JOIN LATERAL (SELECT s.waiting_reason, coalesce(e.name, 'secure file ' || f.name) AS name FROM run_stages s
			LEFT JOIN environments e ON e.id = s.waiting_environment_id LEFT JOIN secure_files f ON f.id = s.waiting_secure_file_id
			WHERE s.run_id = r.id AND s.superseded_at IS NULL AND s.status = 'waiting'
				AND NOT EXISTS (SELECT 1 FROM run_jobs j WHERE j.run_id = r.id AND j.superseded_at IS NULL AND j.status = 'running')
			ORDER BY s.waiting_reason = 'lock', s.position LIMIT 1) w ON true
		WHERE r.pipeline_id = $1 AND r.source_sha = $2 AND r.redeploy_of_run_id IS NULL ORDER BY r.id DESC`, pipeline, sha)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[StatusRun])
}

// OpenPull is an open pull request whose recorded head is a commit.
type OpenPull struct {
	Number    int
	NeutralAt *time.Time // the pipeline's neutral pass of the pull request on the commit; nil: none
}

// OpenPullsAt returns, by number, the open pull requests of repository repo whose recorded head is
// sha, with pipeline's neutral pass of each on sha.
func OpenPullsAt(ctx context.Context, db DB, pipeline, repo int64, sha string) ([]OpenPull, error) {
	rows, err := db.Query(ctx, `SELECT f.name::integer, n.created_at FROM repo_refs f
		LEFT JOIN pull_neutral_passes n ON n.pipeline_id = $1 AND n.pull_number = f.name::integer AND n.sha = f.sha
		WHERE f.repository_id = $2 AND f.kind = 'pr' AND f.sha = $3 AND f.deleted IS NOT TRUE ORDER BY 1`, pipeline, repo, sha)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[OpenPull])
}

// ClaimStatus claims the row due longest that is undelivered, not stopped and held by no worker,
// of a connection that is not rate limited, until lease, and counts the attempt. ErrNotFound: none.
func ClaimStatus(ctx context.Context, db DB, lease time.Duration) (StatusRow, error) {
	return scanStatus(db.QueryRow(ctx, `WITH next AS (
			SELECT o.id FROM git_status_outbox o JOIN connections c ON c.id = o.connection_id
			WHERE o.delivered_version < o.state_version AND o.stopped_at IS NULL AND o.due_at <= now()
				AND (o.claimed_until IS NULL OR o.claimed_until < now())
				AND (c.rate_limited_until IS NULL OR c.rate_limited_until <= now())
			ORDER BY o.due_at, o.id LIMIT 1 FOR UPDATE OF o SKIP LOCKED)
		UPDATE git_status_outbox o SET claimed_until = now() + make_interval(secs => $1), attempts = o.attempts + 1
		FROM next, connections c, repositories r
		WHERE o.id = next.id AND c.id = o.connection_id AND r.id = o.repository_id
		RETURNING `+statusCols, lease.Seconds()))
}

// DeliveredStatus records that the host accepted version of row id with its host state and
// description, and releases the row. The row counts as delivered only while it is still at
// version; a newer state stays due. ErrNotFound: no such row.
func DeliveredStatus(ctx context.Context, db DB, id, version int64, state, description string) error {
	return affected(db.Exec(ctx, `UPDATE git_status_outbox SET claimed_until = NULL,
			delivered_version = CASE WHEN state_version = $2 THEN $2 ELSE delivered_version END,
			delivered_state = $3, delivered_description = $4, updated_at = now()
		WHERE id = $1`, id, version, state, description))
}

// RetryStatus releases row id after a failed post of version with error msg; it is due again
// after after. The first failure of the version is kept, for the 24-hour stop. A newer state, set
// while the post ran, stays due as it is. ErrNotFound: no such row.
func RetryStatus(ctx context.Context, db DB, id, version int64, after time.Duration, msg string) error {
	return affected(db.Exec(ctx, `UPDATE git_status_outbox SET claimed_until = NULL,
			due_at = CASE WHEN state_version = $2 THEN now() + make_interval(secs => $3) ELSE due_at END,
			first_failed_at = CASE WHEN state_version = $2 THEN coalesce(first_failed_at, now()) ELSE first_failed_at END,
			last_error = $4, last_error_at = now(), updated_at = now()
		WHERE id = $1`, id, version, after.Seconds(), msg))
}

// StopStatus releases row id after a refused post of version and stops its delivery with error
// msg, until its state changes or the connection's token is replaced. A newer state, set while the
// post ran, is not stopped. ErrNotFound: no such row.
func StopStatus(ctx context.Context, db DB, id, version int64, msg string) error {
	return affected(db.Exec(ctx, `UPDATE git_status_outbox SET claimed_until = NULL,
			stopped_at = CASE WHEN state_version = $2 THEN now() ELSE stopped_at END,
			last_error = $3, last_error_at = now(), updated_at = now()
		WHERE id = $1`, id, version, msg))
}

// RequeueStoppedStatuses makes the stopped undelivered rows of connection conn due now with fresh
// attempts, after its token was replaced, and returns how many.
func RequeueStoppedStatuses(ctx context.Context, db DB, conn int64) (int64, error) {
	tag, err := db.Exec(ctx, `UPDATE git_status_outbox SET stopped_at = NULL, due_at = now(), attempts = 0,
			first_failed_at = NULL, updated_at = now()
		WHERE connection_id = $1 AND stopped_at IS NOT NULL AND delivered_version < state_version`, conn)
	return tag.RowsAffected(), err
}

// DeleteUndeliveredStatuses deletes the undelivered rows of connection conn, when its reporting
// is switched off (docs/git-hosts.md section 5.5), and returns how many.
func DeleteUndeliveredStatuses(ctx context.Context, db DB, conn int64) (int64, error) {
	tag, err := db.Exec(ctx, "DELETE FROM git_status_outbox WHERE connection_id = $1 AND delivered_version < state_version", conn)
	return tag.RowsAffected(), err
}

// DropDuePullStatuses deletes the undelivered pull request target rows of pull request pull of
// repository repo whose commit is not keepSHA, the newly recorded head (docs/git-hosts.md section
// 5.4 rule 4), and returns how many. Commit target rows stay.
func DropDuePullStatuses(ctx context.Context, db DB, repo int64, pull int, keepSHA string) (int64, error) {
	tag, err := db.Exec(ctx, `DELETE FROM git_status_outbox WHERE repository_id = $1 AND pull_number = $2 AND $2 > 0
		AND sha <> $3 AND delivered_version < state_version`, repo, pull, keepSHA)
	return tag.RowsAffected(), err
}

// StatusesOfRun returns the outbox rows run owns, in id order, for its gitStatus.
func StatusesOfRun(ctx context.Context, db DB, run int64) ([]StatusRow, error) {
	rows, err := db.Query(ctx, "SELECT "+statusCols+` FROM git_status_outbox o JOIN connections c ON c.id = o.connection_id
		JOIN repositories r ON r.id = o.repository_id WHERE o.run_id = $1 ORDER BY o.id`, run)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (StatusRow, error) { return scanStatus(row) })
}

// StatusState is the delivery state of one connection's statuses.
type StatusState struct {
	Stopped     int    // undelivered rows whose delivery stopped
	LastError   string // the newest failure of any of its rows; "": none
	LastErrorAt *time.Time
}

// ConnectionStatusState returns the delivery state of connection conn's statuses.
func ConnectionStatusState(ctx context.Context, db DB, conn int64) (StatusState, error) {
	var s StatusState
	err := db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE stopped_at IS NOT NULL AND delivered_version < state_version),
			coalesce((array_agg(last_error ORDER BY last_error_at DESC) FILTER (WHERE last_error_at IS NOT NULL))[1], ''),
			max(last_error_at)
		FROM git_status_outbox WHERE connection_id = $1`, conn).Scan(&s.Stopped, &s.LastError, &s.LastErrorAt)
	return s, err
}

// UpsertNeutralPass records the neutral pass of pull request pull of pipeline on commit sha, or
// moves an earlier one of the same commit to now.
func UpsertNeutralPass(ctx context.Context, db DB, pipeline int64, pull int, sha string) error {
	_, err := db.Exec(ctx, `INSERT INTO pull_neutral_passes (pipeline_id, pull_number, sha) VALUES ($1, $2, $3)
		ON CONFLICT (pipeline_id, pull_number, sha) DO UPDATE SET created_at = now()`, pipeline, pull, sha)
	return err
}
