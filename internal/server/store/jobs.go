// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/jackc/pgx/v5"
)

// NewJob is a job instance to create: a plain job, a matrix leg or a parallel slot.
type NewJob struct {
	StageID     int64
	Name        string
	Instance    string // "": a plain job; a matrix leg name or a parallel slot number
	Position    int    // System.JobPositionInPhase
	Total       int    // System.TotalJobsInPhase
	Kind        string // job, deployment or server
	Environment string // a deployment's environment name; "": not a deployment
}

// RunJob is the scheduler's row of one job instance of a run.
type RunJob struct {
	ID          int64
	RunID       int64
	StageID     int64
	Name        string
	Instance    string
	Position    int
	Total       int
	Kind        string
	Status      string // pending, running or completed
	Result      *string
	DeadlineAt  *time.Time
	Issues      []protocol.Issue
	Targets     json.RawMessage // a VM deployment's target snapshot; nil: none
	BatchSize   int
	HaltedBatch int // the batch that failed; 0: none
	ServerState json.RawMessage
	StartedAt   *time.Time
	FinishedAt  *time.Time
}

// CreateJobs inserts a pending row for each instance in jobs, of run. ErrConflict: one of them
// exists already; the transaction is then aborted.
func CreateJobs(ctx context.Context, db DB, run int64, jobs []NewJob) error {
	var (
		stages                        []int64
		names, instances, kinds, envs []string
		positions, totals             []int
	)
	for _, j := range jobs {
		stages = append(stages, j.StageID)
		names = append(names, j.Name)
		instances = append(instances, j.Instance)
		positions = append(positions, j.Position)
		totals = append(totals, j.Total)
		kinds = append(kinds, j.Kind)
		envs = append(envs, j.Environment)
	}
	_, err := db.Exec(ctx, `INSERT INTO run_jobs (run_id, stage_id, name, instance, position, total, kind, environment)
		SELECT $1, s, n, i, p, t, k, nullif(e, '')
		FROM unnest($2::bigint[], $3::text[], $4::text[], $5::integer[], $6::integer[], $7::text[], $8::text[])
			AS u(s, n, i, p, t, k, e)`,
		run, stages, names, instances, positions, totals, kinds, envs)
	return conflict(err)
}

// JobsOfRun returns the job instances of run in creation order.
func JobsOfRun(ctx context.Context, db DB, run int64) ([]RunJob, error) {
	rows, err := db.Query(ctx, `SELECT id, run_id, stage_id, name, instance, position, total, kind, status, result,
		deadline_at, issues, targets, batch_size, halted_batch, server_state, started_at, finished_at
		FROM run_jobs WHERE run_id = $1 ORDER BY id`, run)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[RunJob])
}

// SetJob writes the status, result, deadline, issues, targets, batch size, halted batch, server
// state and times of job instance j.ID. ErrNotFound: no such instance.
func SetJob(ctx context.Context, db DB, j RunJob) error {
	if j.Issues == nil {
		j.Issues = []protocol.Issue{}
	}
	return affected(db.Exec(ctx, `UPDATE run_jobs SET status = $2, result = $3, deadline_at = $4, issues = $5,
			targets = $6, batch_size = $7, halted_batch = $8, server_state = coalesce($9::jsonb, '{}'), started_at = $10,
			finished_at = $11
		WHERE id = $1`, j.ID, j.Status, j.Result, j.DeadlineAt, j.Issues, j.Targets, j.BatchSize, j.HaltedBatch,
		j.ServerState, j.StartedAt, j.FinishedAt))
}

// EndUnfinished completes the stages and job instances of run that are not final, for a run that
// fails without them: running ones Failed, the others Skipped, and each such instance gets the
// error issue msg.
func EndUnfinished(ctx context.Context, db DB, run int64, msg string) error {
	if _, err := db.Exec(ctx, `UPDATE run_jobs SET status = 'completed', finished_at = now(),
			result = CASE status WHEN 'running' THEN 'Failed' ELSE 'Skipped' END,
			issues = issues || jsonb_build_array(jsonb_build_object('type', 'error', 'message', $2::text))
		WHERE run_id = $1 AND status <> 'completed'`, run, msg); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `UPDATE run_stages SET status = 'completed', waiting_reason = NULL, waiting_environment_id = NULL,
			finished_at = now(),
			result = CASE status WHEN 'running' THEN 'Failed' ELSE 'Skipped' END
		WHERE run_id = $1 AND status <> 'completed'`, run)
	return err
}
