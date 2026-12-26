// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/pipeline/diag"
)

// NewRun is a run to create. The JSON fields are stored as JSON; nil stores {} for Resources,
// Parameters and Variables, [] for Diagnostics, and NULL for Plan and PullRequest.
type NewRun struct {
	PipelineID        int64
	BuildNumber       string
	Name              string
	Result            string // "": queued; otherwise completed with this result, for a run that could not compile
	Reason            string // Build.Reason
	SourceBranch      string
	SourceSHA         string
	Resources         any // the pinned repositories and pipeline runs
	Parameters        any
	Variables         any // queue-time variables
	Plan              any
	Diagnostics       any
	PullRequest       any   // its number field is the pull request number UnfinishedPullRuns reads
	AutoCancel        bool  // pr.autoCancel: a newer run, a close or a merge of the pull request cancels this run
	TriggerEventID    int64 // 0: none
	RequestedByUserID int64 // 0: none
	RequestedFor      string
	RedeployOfRunID   int64 // 0: not a redeploy; Reason must then not be Redeploy
}

// Run is a run row.
type Run struct {
	ID                 int64
	PipelineID         int64
	Project            string
	Pipeline           string
	Number             int64
	BuildNumber        string
	Name               string
	Status             string // queued, running or completed
	Result             *string
	Reason             string
	SourceBranch       string
	SourceSHA          string
	Resources          json.RawMessage
	Parameters         json.RawMessage
	Variables          json.RawMessage
	Plan               json.RawMessage // nil for a run that could not compile
	Diagnostics        json.RawMessage
	PullRequest        json.RawMessage // nil unless a pull request run
	TriggerEventID     *int64
	RequestedByUserID  *int64
	RequestedFor       string
	CreatedAt          time.Time
	StartedAt          *time.Time
	FinishedAt         *time.Time
	CancelRequestedAt  *time.Time
	CanceledByUserID   *int64 // nil for an auto-cancel
	AuthorizedAt       *time.Time
	AuthorizedByUserID *int64
	AutoCancel         bool
	ReconcileFailures  int        // reconciles that failed in a row
	WaitingReason      string     // "": none; fork, manual or approval: all the run waits for is a person
	StatusStale        bool       // its git status must be recomputed
	RedeployOfRunID    *int64     // the source run of a redeploy run
	SourceMessage      string     // the commit subject its name carries; "": none (plan R66)
	Attempt            int        // 1, then one more per rerun that reopened the run (ADR 0026)
	FirstFinishedAt    *time.Time // when the run first completed; a rerun keeps it
	// PipelineCreatedByUserID is the creator of its pipeline, who owns the run with its requester
	// (plan R18); nil: none.
	PipelineCreatedByUserID *int64
}

// IsFork reports whether r is a pull request run from a fork.
func (r Run) IsFork() bool {
	var p struct {
		IsFork bool `json:"isFork"`
	}
	return r.PullRequest != nil && json.Unmarshal(r.PullRequest, &p) == nil && p.IsFork
}

const runCols = `r.id, r.pipeline_id, pj.name, p.name, r.number, r.build_number, r.name, r.status, r.result, r.reason,
	r.source_branch, r.source_sha, r.resources, r.parameters, r.variables, r.plan, r.diagnostics, r.pull_request,
	r.trigger_event_id, r.requested_by_user_id, r.requested_for, r.created_at, r.started_at, r.finished_at,
	r.cancel_requested_at, r.canceled_by_user_id, r.authorized_at, r.authorized_by_user_id, r.auto_cancel,
	r.reconcile_failures, coalesce(r.waiting_reason, ''), r.status_stale, r.redeploy_of_run_id, r.source_message,
	r.attempt, r.first_finished_at, p.created_by_user_id` + runFrom

const runFrom = ` FROM runs r JOIN pipelines p ON p.id = r.pipeline_id JOIN projects pj ON pj.id = p.project_id`

// runListCols is runCols without the JSON documents, which a run list does not show: Resources,
// Parameters, Variables, Plan, Diagnostics and PullRequest scan as nil.
var runListCols = strings.Replace(runCols, "r.resources, r.parameters, r.variables, r.plan, r.diagnostics, r.pull_request",
	"NULL::jsonb, NULL::jsonb, NULL::jsonb, NULL::jsonb, NULL::jsonb, NULL::jsonb", 1)

// scanRun scans a row of runCols or runListCols, after the columns extra scans into.
func scanRun(row pgx.Row, extra ...any) (Run, error) {
	var r Run
	err := row.Scan(append(extra, &r.ID, &r.PipelineID, &r.Project, &r.Pipeline, &r.Number, &r.BuildNumber, &r.Name, &r.Status,
		&r.Result, &r.Reason, &r.SourceBranch, &r.SourceSHA, &r.Resources, &r.Parameters, &r.Variables, &r.Plan,
		&r.Diagnostics, &r.PullRequest, &r.TriggerEventID, &r.RequestedByUserID, &r.RequestedFor, &r.CreatedAt,
		&r.StartedAt, &r.FinishedAt, &r.CancelRequestedAt, &r.CanceledByUserID, &r.AuthorizedAt, &r.AuthorizedByUserID,
		&r.AutoCancel, &r.ReconcileFailures, &r.WaitingReason, &r.StatusStale, &r.RedeployOfRunID, &r.SourceMessage,
		&r.Attempt, &r.FirstFinishedAt, &r.PipelineCreatedByUserID)...)
	return r, err
}

// NextRev counts one more run of pipeline id whose build number, without its Rev token, is name,
// and returns the count for $(Rev). Take LockPipeline first: every run creation locks the pipeline
// before this counter, so two creations cannot wait on each other.
func NextRev(ctx context.Context, tx pgx.Tx, id int64, name string) (int64, error) {
	var n int64
	err := tx.QueryRow(ctx, `INSERT INTO run_name_counters (pipeline_id, name, counter) VALUES ($1, $2, 1)
		ON CONFLICT (pipeline_id, name) DO UPDATE SET counter = run_name_counters.counter + 1 RETURNING counter`,
		id, name).Scan(&n)
	return n, err
}

// BuildIDMark stands for $(Build.BuildId) in a build number until the run's insert knows its id;
// CreateRun writes the id in its place. It is a private-use character, which no name can type.
const BuildIDMark = "\uE000"

// CreateRun numbers r with its pipeline's next number, under the pipeline's row lock, and inserts
// it, writing its id in place of BuildIDMark. Its source_message is what follows the build number in its name, as migration 0011 took it
// for earlier runs (plan R66). ErrNotFound: no such pipeline. ErrPipelineDisabled: the pipeline is
// disabled; every way a run starts ends here, so this is the one gate. ErrConflict: r's trigger
// event already made a run of the pipeline on that branch; the transaction is then aborted. A Plan
// with more than MaxPlanText of text is not stored: the run is created failed, with a diagnostic.
func CreateRun(ctx context.Context, tx pgx.Tx, r NewRun) (Run, error) {
	if r.Plan != nil && textOver(r.Plan, MaxPlanText) {
		// Encoding such a plan could take all the server's memory: the run fails instead, and says why.
		ds, _ := r.Diagnostics.([]diag.Diagnostic)
		r.Plan, r.Result = nil, "Failed"
		r.Diagnostics = append(slices.Clone(ds), diag.Diagnostic{Severity: diag.Error, Pos: diag.Pos{Line: 1, Col: 1},
			Message: fmt.Sprintf("the run's plan holds more than %d MB of text, such as a long pool name that every job repeats", MaxPlanText>>20)})
	}
	var id int64
	err := tx.QueryRow(ctx, `WITH n AS (UPDATE pipelines SET run_counter = run_counter + 1 WHERE id = $1 AND enabled RETURNING run_counter)
		INSERT INTO runs (pipeline_id, number, build_number, name, status, result, finished_at, reason, source_branch,
			source_sha, resources, parameters, variables, plan, diagnostics, pull_request, trigger_event_id,
			requested_by_user_id, requested_for, auto_cancel, redeploy_of_run_id, source_message)
		SELECT $1, n.run_counter, $2, $3, CASE WHEN $4 = '' THEN 'queued' ELSE 'completed' END, nullif($4, ''),
			CASE WHEN $4 <> '' THEN now() END, $5, $6, $7, coalesce($8::jsonb, '{}'), coalesce($9::jsonb, '{}'),
			coalesce($10::jsonb, '{}'), $11::jsonb, coalesce($12::jsonb, '[]'), $13::jsonb, nullif($14::bigint, 0),
			nullif($15::bigint, 0), $16, $17, nullif($18::bigint, 0),
			CASE WHEN starts_with($3, $2 || ' ') THEN substr($3, length($2) + 2) ELSE '' END
		FROM n RETURNING id`,
		r.PipelineID, r.BuildNumber, r.Name, r.Result, r.Reason, r.SourceBranch, r.SourceSHA, r.Resources, r.Parameters,
		r.Variables, r.Plan, r.Diagnostics, r.PullRequest, r.TriggerEventID, r.RequestedByUserID, r.RequestedFor,
		r.AutoCancel, r.RedeployOfRunID).Scan(&id)
	if err = conflict(one(err)); errors.Is(err, ErrNotFound) {
		var enabled bool
		if tx.QueryRow(ctx, "SELECT enabled FROM pipelines WHERE id = $1", r.PipelineID).Scan(&enabled) == nil && !enabled {
			return Run{}, ErrPipelineDisabled
		}
	}
	if err != nil {
		return Run{}, err
	}
	if strings.Contains(r.BuildNumber, BuildIDMark) || strings.Contains(r.Name, BuildIDMark) {
		if _, err := tx.Exec(ctx, `UPDATE runs SET build_number = replace(build_number, $2, id::text), name = replace(name, $2, id::text),
			source_message = replace(source_message, $2, id::text) WHERE id = $1`, id, BuildIDMark); err != nil {
			return Run{}, err
		}
	}
	return RunByID(ctx, tx, id)
}

// MaxPlanText is the most text a run's plan may hold. The compile counts its text once, but the plan
// repeats what jobs inherit, such as the pool, in every job.
const MaxPlanText = 32 << 20

// textOver reports whether the strings, bytes and elements reachable from v add up to more than
// limit. It stops counting there, so measuring a plan that would encode to gigabytes costs little.
func textOver(v any, limit int) bool {
	left := limit
	var walk func(reflect.Value)
	walk = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.String:
			left -= v.Len()
		case reflect.Pointer, reflect.Interface:
			if !v.IsNil() {
				walk(v.Elem())
			}
		case reflect.Struct:
			for i := 0; i < v.NumField() && left >= 0; i++ {
				walk(v.Field(i))
			}
		case reflect.Slice, reflect.Array:
			if v.Type().Elem().Kind() == reflect.Uint8 {
				left -= v.Len()
				return
			}
			for i := 0; i < v.Len() && left >= 0; i++ {
				left--
				walk(v.Index(i))
			}
		case reflect.Map:
			for it := v.MapRange(); left >= 0 && it.Next(); {
				left--
				walk(it.Key())
				walk(it.Value())
			}
		}
	}
	walk(reflect.ValueOf(v))
	return left < 0
}

// RunByID returns run id.
func RunByID(ctx context.Context, db DB, id int64) (Run, error) {
	r, err := scanRun(db.QueryRow(ctx, "SELECT "+runCols+" WHERE r.id = $1", id))
	return r, one(err)
}

// RunFilter narrows ListRuns; a zero field keeps every run.
type RunFilter struct {
	Pipeline     int64
	Q            string // substring of the pipeline or run name, or a whole build number; a whole number is a run number too
	State        string // queued, running, waiting, succeeded (with issues too), failed or canceled
	Repository   string // the repository path, in any case
	RequestedFor string // substring of the requester's user name or display name, or of requested_for
	Branch       string // the short branch name
	Pinned       bool   // only runs that hold a pin
}

// MaxRunScan is how many runs a text filter looks at in one page.
const MaxRunScan = 5000

// ListRuns returns up to limit runs of project that vis sees and f keeps, newest first, with an id
// below before (0: from the newest). A Q filter matches a pipeline or run name as a substring and a
// build number or run number exactly; it looks at the newest MaxRunScan runs the other conditions
// leave, from before, then keeps the matches.
// shortcut: without a pipeline the query walks runs across projects, add a project column when the
// runs list nears 100 ms (TD-89).
// shortcut: q is a substring scan of the visible runs with no index, add a trigram index when a
// pipeline passes 10,000 runs (TD-127).
func ListRuns(ctx context.Context, db DB, project string, vis Visibility, f RunFilter, before int64, limit int) ([]Run, error) {
	q := strings.TrimPrefix(strings.TrimSpace(f.Q), "#")
	number, _ := strconv.ParseInt(q, 10, 64)
	scan := limit
	if q != "" {
		scan = MaxRunScan
	}
	where, args := vis.Where("pj.name", "r", OwnedRunSQL, 13)
	return collectRuns(db.Query(ctx, `WITH base AS (SELECT r.id`+runFrom+` WHERE pj.name = $1 AND ($2::bigint = 0 OR r.pipeline_id = $2)
			AND ($3::bigint = 0 OR r.id < $3)
			AND ($5 = '' OR CASE $5 WHEN 'queued' THEN r.status = 'queued' AND r.waiting_reason IS NULL
				WHEN 'running' THEN r.status = 'running' AND r.waiting_reason IS NULL
				WHEN 'waiting' THEN r.status <> 'completed' AND r.waiting_reason IS NOT NULL
				WHEN 'succeeded' THEN r.result IN ('Succeeded', 'SucceededWithIssues')
				WHEN 'failed' THEN r.result = 'Failed' WHEN 'canceled' THEN r.result = 'Canceled' ELSE false END)
			AND ($6 = '' OR EXISTS (SELECT 1 FROM repositories rp WHERE rp.id = p.repository_id AND lower(rp.path) = lower($6)))
			AND ($7 = '' OR strpos(lower(r.requested_for), lower($7)) > 0 OR EXISTS (SELECT 1 FROM users u
				WHERE u.id = r.requested_by_user_id AND (strpos(lower(u.username), lower($7)) > 0 OR strpos(lower(u.display_name), lower($7)) > 0)))
			AND ($8 = '' OR regexp_replace(r.source_branch, '^refs/heads/', '') = $8)
			AND (NOT $9 OR EXISTS (SELECT 1 FROM run_leases l WHERE l.run_id = r.id))
			AND `+where+` ORDER BY r.id DESC LIMIT $10)
		SELECT `+runListCols+` WHERE r.id IN (SELECT id FROM base)
			AND ($11 = '' OR strpos(lower(p.name), lower($11)) > 0 OR strpos(lower(r.name), lower($11)) > 0
				OR lower(r.build_number) = lower($11) OR r.number = $12)
		ORDER BY r.id DESC LIMIT $4`,
		append([]any{project, f.Pipeline, before, limit, f.State, f.Repository, f.RequestedFor, f.Branch, f.Pinned, scan, q, number}, args...)...))
}

func collectRuns(rows pgx.Rows, err error) ([]Run, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Run, error) { return scanRun(row) })
}

// StagesOfRuns returns the stages of each run of ids by run id, in Plan order: the runs list's
// stage strips (plan R67).
func StagesOfRuns(ctx context.Context, db DB, ids []int64) (map[int64][]RunStage, error) {
	rows, err := db.Query(ctx, "SELECT "+stageCols+" FROM run_stages WHERE run_id = ANY($1) AND superseded_at IS NULL ORDER BY run_id, position", ids)
	if err != nil {
		return nil, err
	}
	out := map[int64][]RunStage{}
	_, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (RunStage, error) {
		s, err := scanStage(row)
		out[s.RunID] = append(out[s.RunID], s)
		return s, err
	})
	return out, err
}

// StageRun is a stage of a pipeline in the newest run that ran it, without the run's JSON
// documents.
type StageRun struct {
	Name       string
	Status     string
	Result     *string
	StartedAt  *time.Time
	FinishedAt *time.Time
	Run        Run
}

// PipelineStages returns, for each stage name of the runs of pipeline that vis sees, the stage in
// the newest of the latest 50 of those runs that ran it, in stage order, and the names none of the
// 50 ran, in name order (plan R68, AE18). A stage still pending has not run.
// shortcut: the names not run read every stage row of the pipeline's runs, keep a per-pipeline
// stage name table when the Stages read nears 100 ms (TD-97).
func PipelineStages(ctx context.Context, db DB, pipeline int64, vis Visibility) ([]StageRun, []string, error) {
	where, args := vis.Where("pj.name", "r", OwnedRunSQL, 2)
	args = append([]any{pipeline}, args...)
	rows, err := db.Query(ctx, `WITH recent AS (SELECT r.id`+runFrom+` WHERE r.pipeline_id = $1 AND `+where+`
			ORDER BY r.id DESC LIMIT 50),
		newest AS (SELECT DISTINCT ON (name) id FROM run_stages WHERE run_id IN (SELECT id FROM recent) AND status <> 'pending' AND superseded_at IS NULL
			ORDER BY name, run_id DESC)
		SELECT s.name, s.status, s.result, s.started_at, s.finished_at, `+runListCols+` JOIN run_stages s ON s.run_id = r.id
		WHERE s.id IN (SELECT id FROM newest) ORDER BY s.position, s.name`, args...)
	if err != nil {
		return nil, nil, err
	}
	ran, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (StageRun, error) {
		var s StageRun
		var err error
		s.Run, err = scanRun(row, &s.Name, &s.Status, &s.Result, &s.StartedAt, &s.FinishedAt)
		return s, err
	})
	if err != nil {
		return nil, nil, err
	}
	names := []string{}
	for _, s := range ran {
		names = append(names, s.Name)
	}
	rows, err = db.Query(ctx, `SELECT DISTINCT s.name FROM run_stages s JOIN runs r ON r.id = s.run_id
		JOIN pipelines p ON p.id = r.pipeline_id JOIN projects pj ON pj.id = p.project_id
		WHERE r.pipeline_id = $1 AND `+where+` AND s.superseded_at IS NULL AND s.name <> ALL($5) ORDER BY s.name`, append(args, names)...)
	if err != nil {
		return nil, nil, err
	}
	notRun, err := pgx.CollectRows(rows, pgx.RowTo[string])
	return ran, notRun, err
}

// NewestRunPerBranch returns the newest run of each branch of pipeline among the runs vis sees,
// newest first, without their JSON documents (plan R69).
func NewestRunPerBranch(ctx context.Context, db DB, pipeline int64, vis Visibility) ([]Run, error) {
	where, args := vis.Where("pj.name", "r", OwnedRunSQL, 2)
	return collectRuns(db.Query(ctx, `WITH b AS (SELECT DISTINCT ON (r.source_branch) r.id`+runFrom+`
			WHERE r.pipeline_id = $1 AND `+where+` ORDER BY r.source_branch, r.id DESC)
		SELECT `+runListCols+` WHERE r.id IN (SELECT id FROM b) ORDER BY r.id DESC`, append([]any{pipeline}, args...)...))
}

// LockRun returns run id and locks its row until tx ends. The reconcile and every API write that
// changes a run take this lock first, so they see each other's changes.
func LockRun(ctx context.Context, tx pgx.Tx, id int64) (Run, error) {
	r, err := scanRun(tx.QueryRow(ctx, "SELECT "+runCols+" WHERE r.id = $1 FOR UPDATE OF r", id))
	return r, one(err)
}

// StartRun marks queued run id running from now and clears its waiting reason. ErrNotFound: no
// queued run id.
func StartRun(ctx context.Context, db DB, id int64) error {
	return affected(db.Exec(ctx, `UPDATE runs SET status = 'running', started_at = now(), waiting_reason = NULL
		WHERE id = $1 AND status = 'queued'`, id))
}

// FinishRun completes unfinished run id with result, clears its waiting reason and releases what
// it holds (Release, KTD6). The caller then queues its run_finished event (runs.Finished) in the
// same transaction. ErrNotFound: no unfinished run id.
func FinishRun(ctx context.Context, db DB, id int64, result string) error {
	if err := affected(db.Exec(ctx, `UPDATE runs SET status = 'completed', result = $2, finished_at = now(),
		waiting_reason = NULL WHERE id = $1 AND status <> 'completed'`, id, result)); err != nil {
		return err
	}
	return Release(ctx, db, id, 0)
}

// AddRunDiagnostic appends an error diagnostic without a position to run id, for a failure the
// server found after compiling (a Plan it cannot read, an internal scheduler error).
func AddRunDiagnostic(ctx context.Context, db DB, id int64, msg string) error {
	return affected(db.Exec(ctx, `UPDATE runs SET diagnostics = diagnostics || jsonb_build_array(jsonb_build_object(
		'severity', 'error', 'file', '', 'line', 0, 'col', 0, 'message', $2::text)) WHERE id = $1`, id, msg))
}

// RequestRunCancel records a cancel request of unfinished run id by user (nil: an auto-cancel), and
// reports whether it did: a run already asked to cancel, or completed, changes nothing. The write
// wakes the scheduler.
func RequestRunCancel(ctx context.Context, db DB, id int64, user *int64) (bool, error) {
	tag, err := db.Exec(ctx, `UPDATE runs SET cancel_requested_at = now(), canceled_by_user_id = $2
		WHERE id = $1 AND cancel_requested_at IS NULL AND status <> 'completed'`, id, user)
	return tag.RowsAffected() == 1, err
}

// AuthorizeRun records that user authorized run id, a fork run. The write wakes the scheduler.
// ErrNotFound: no run id that is not authorized yet.
func AuthorizeRun(ctx context.Context, db DB, id, user int64) error {
	return affected(db.Exec(ctx, `UPDATE runs SET authorized_at = now(), authorized_by_user_id = $2
		WHERE id = $1 AND authorized_at IS NULL`, id, user))
}

// SetRunWaiting sets the waiting reason of run id: fork, manual, approval, or "" for none. An unchanged
// reason is not written.
func SetRunWaiting(ctx context.Context, db DB, id int64, reason string) error {
	_, err := db.Exec(ctx, `UPDATE runs SET waiting_reason = nullif($2, '')
		WHERE id = $1 AND waiting_reason IS DISTINCT FROM nullif($2, '')`, id, reason)
	return err
}

// SetStatusStale marks run id's git status as needing a recompute, or as recomputed. An unchanged
// mark is not written.
func SetStatusStale(ctx context.Context, db DB, id int64, stale bool) error {
	_, err := db.Exec(ctx, "UPDATE runs SET status_stale = $2 WHERE id = $1 AND status_stale <> $2", id, stale)
	return err
}

// CountReconcileFailure counts one more failed reconcile of run id and returns the count. Run it
// outside the failed transaction.
func CountReconcileFailure(ctx context.Context, db DB, id int64) (int, error) {
	var n int
	err := db.QueryRow(ctx, `UPDATE runs SET reconcile_failures = reconcile_failures + 1 WHERE id = $1
		RETURNING reconcile_failures`, id).Scan(&n)
	return n, one(err)
}

// ResetReconcileFailures sets the failed reconcile count of run id back to 0 when it is not.
func ResetReconcileFailures(ctx context.Context, db DB, id int64) error {
	_, err := db.Exec(ctx, "UPDATE runs SET reconcile_failures = 0 WHERE id = $1 AND reconcile_failures <> 0", id)
	return err
}

// TickRunIDs returns, in id order, the runs the scheduler's tick reconciles: every unfinished run
// that does not wait for a fork authorization or a manual stage, and every run whose git status is
// stale, finished or not. A run that waits for an approval stays, so a decision or an expiry takes
// effect on the next tick (KTD7).
// shortcut: every active run is swept, not only those with a due timer, switch to a due-timer
// sweep when one tick nears 2 s (TD-47).
// shortcut: approval and lock waits poll on this tick, add an approval status trigger and a lock
// release notification when the sweep nears 2 s or a hand-off under 1 s matters (TD-60).
func TickRunIDs(ctx context.Context, db DB) ([]int64, error) {
	return runIDs(db.Query(ctx, `SELECT id FROM runs WHERE (status <> 'completed'
		AND (waiting_reason IS NULL OR waiting_reason = 'approval')) OR status_stale ORDER BY id`))
}

// ActiveRunIDs returns, in id order, every unfinished run, those waiting for a person included,
// and every run whose git status is stale: the sweep at a leader's start and after a reconnect.
func ActiveRunIDs(ctx context.Context, db DB) ([]int64, error) {
	return runIDs(db.Query(ctx, "SELECT id FROM runs WHERE status <> 'completed' OR status_stale ORDER BY id"))
}

func runIDs(rows pgx.Rows, err error) ([]int64, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// UnfinishedPullRuns locks and returns, in id order, the unfinished runs of pipeline for pull
// request number pull, with an id below before (0: all), for an auto-cancel.
func UnfinishedPullRuns(ctx context.Context, tx pgx.Tx, pipeline int64, pull int, before int64) ([]Run, error) {
	rows, err := tx.Query(ctx, "SELECT "+runCols+` WHERE r.pipeline_id = $1 AND (r.pull_request ->> 'number')::integer = $2
		AND r.status <> 'completed' AND ($3::bigint = 0 OR r.id < $3) ORDER BY r.id FOR UPDATE OF r`, pipeline, pull, before)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Run, error) { return scanRun(row) })
}

// HasUnfinishedCIRun reports whether pipeline id has an unfinished IndividualCI or BatchedCI run on
// branch, which makes a batched push wait. A run whose only unfinished work is a manual stage or an
// approval counts as finished (AS1, KTD7).
func HasUnfinishedCIRun(ctx context.Context, db DB, id int64, branch string) (bool, error) {
	var ok bool
	err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM runs WHERE pipeline_id = $1 AND source_branch = $2
		AND status <> 'completed' AND coalesce(waiting_reason NOT IN ('manual', 'approval'), true) AND reason IN ('IndividualCI', 'BatchedCI'))`,
		id, branch).Scan(&ok)
	return ok, err
}

// HasRunAt reports whether pipeline id has a run of sha on branch.
func HasRunAt(ctx context.Context, db DB, id int64, branch, sha string) (bool, error) {
	var ok bool
	err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM runs WHERE pipeline_id = $1 AND source_branch = $2
		AND source_sha = $3)`, id, branch, sha).Scan(&ok)
	return ok, err
}

// selectable is the rule every pick of a run by rule applies (R43): a completed run that is
// neither a pull request run nor a redeploy run. An explicit run id may still name any run.
const selectable = `r.status = 'completed' AND r.pull_request IS NULL AND r.redeploy_of_run_id IS NULL`

// NewestSucceededRun returns the newest selectable Succeeded run of pipeline name, in any case, of
// project, on branch, or on any branch when branch is "". ErrNotFound: none.
func NewestSucceededRun(ctx context.Context, db DB, project, name, branch string) (Run, error) {
	r, err := scanRun(db.QueryRow(ctx, "SELECT "+runCols+` WHERE pj.name = $1 AND lower(p.name) = lower($2)
		AND ($3 = '' OR r.source_branch = $3) AND r.result = 'Succeeded' AND `+selectable+` ORDER BY r.id DESC LIMIT 1`,
		project, name, branch))
	return r, one(err)
}

// NewestRun returns the newest selectable run of pipeline id on branch ("": any) whose result is one
// of results. ErrNotFound: none.
func NewestRun(ctx context.Context, db DB, id int64, branch string, results []string) (Run, error) {
	r, err := scanRun(db.QueryRow(ctx, "SELECT "+runCols+` WHERE r.pipeline_id = $1 AND ($2 = '' OR r.source_branch = $2)
		AND r.result = ANY ($3) AND `+selectable+` ORDER BY r.id DESC LIMIT 1`, id, branch, results))
	return r, one(err)
}

// RunByBuildNumber returns the newest selectable run of pipeline id whose build number is number
// (R36). ErrNotFound: none.
func RunByBuildNumber(ctx context.Context, db DB, id int64, number string) (Run, error) {
	r, err := scanRun(db.QueryRow(ctx, "SELECT "+runCols+` WHERE r.pipeline_id = $1 AND r.build_number = $2 AND `+selectable+`
		ORDER BY r.id DESC LIMIT 1`, id, number))
	return r, one(err)
}

// RunFacets are the values the Runs filters offer, each at most 100, in order.
type RunFacets struct {
	Repositories []string // repository paths
	Requesters   []string // requested_for texts
	Branches     []string // short branch names
}

// RunFacetsOf returns the facets of the newest 1,000 runs of project that vis sees.
func RunFacetsOf(ctx context.Context, db DB, project string, vis Visibility) (RunFacets, error) {
	where, args := vis.Where("pj.name", "r", OwnedRunSQL, 2)
	f := RunFacets{Repositories: []string{}, Requesters: []string{}, Branches: []string{}}
	err := db.QueryRow(ctx, `WITH recent AS (SELECT r.requested_for, r.source_branch, rp.path`+runFrom+`
			JOIN repositories rp ON rp.id = p.repository_id WHERE pj.name = $1 AND `+where+` ORDER BY r.id DESC LIMIT 1000)
		SELECT coalesce((SELECT array_agg(v) FROM (SELECT DISTINCT path AS v FROM recent ORDER BY 1 LIMIT 100) a), '{}'),
			coalesce((SELECT array_agg(v) FROM (SELECT DISTINCT requested_for AS v FROM recent WHERE requested_for <> '' ORDER BY 1 LIMIT 100) b), '{}'),
			coalesce((SELECT array_agg(v) FROM (SELECT DISTINCT regexp_replace(source_branch, '^refs/heads/', '') AS v FROM recent
				WHERE source_branch <> '' ORDER BY 1 LIMIT 100) c), '{}')`,
		append([]any{project}, args...)...).Scan(&f.Repositories, &f.Requesters, &f.Branches)
	return f, err
}

// RepositoryRef is a repository as a run shows it: its path and the connection it is reached by.
type RepositoryRef struct {
	Path       string
	Connection string
}

// RepositoryRefs returns the repositories of ids by id.
func RepositoryRefs(ctx context.Context, db DB, ids []int64) (map[int64]RepositoryRef, error) {
	rows, err := db.Query(ctx, `SELECT rp.id, rp.path, c.name FROM repositories rp JOIN connections c ON c.id = rp.connection_id
		WHERE rp.id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	out := map[int64]RepositoryRef{}
	var id int64
	var r RepositoryRef
	_, err = pgx.ForEachRow(rows, []any{&id, &r.Path, &r.Connection}, func() error { out[id] = r; return nil })
	return out, err
}

// StageCheckCounts returns, by stage id, how many checks the environments of the stage's started
// deployment jobs hold now; a stage with none, or none started past its gate, has no entry.
func StageCheckCounts(ctx context.Context, db DB, run int64) (map[int64]int, error) {
	rows, err := db.Query(ctx, `SELECT s.id, count(c.id)::integer FROM run_stages s JOIN runs r ON r.id = s.run_id
		JOIN pipelines p ON p.id = r.pipeline_id
		JOIN LATERAL (SELECT DISTINCT j.environment FROM run_jobs j WHERE j.stage_id = s.id AND j.kind = 'deployment'
			AND j.started_at IS NOT NULL) e ON true
		JOIN environments en ON en.project_id = p.project_id AND en.name = e.environment
		JOIN environment_checks c ON c.environment_id = en.id
		WHERE s.run_id = $1 GROUP BY s.id`, run)
	if err != nil {
		return nil, err
	}
	out := map[int64]int{}
	var id int64
	var n int
	_, err = pgx.ForEachRow(rows, []any{&id, &n}, func() error { out[id] = n; return nil })
	return out, err
}
