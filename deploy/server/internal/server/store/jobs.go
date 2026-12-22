// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/pipeline/plan"
	"minzo.dev/minzo/internal/protocol"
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
	// The next three are the rerun fields of ADR 0026.
	Attempt          int        // the attempt of the job's stage row
	SupersededAt     *time.Time // set when a rerun replaced this row; nil: current
	CarriedFromJobID *int64     // a rerun that carried over a passed job points at the original row
}

// PlanJobs returns a row for every instance of the stages of p whose row id is in ids (R1, R10):
// one per plain job, one per matrix leg and one per parallel slot. ids are the stage row ids by
// name; a run start passes every stage, a rerun the stages it re-attempts.
func PlanJobs(p *plan.Plan, ids map[string]int64) []NewJob {
	var out []NewJob
	for _, ps := range p.Stages {
		if _, ok := ids[ps.Name]; !ok {
			continue
		}
		for _, j := range ps.Jobs {
			kind, env := "job", ""
			switch {
			case j.Kind == plan.KindDeployment:
				kind, env = "deployment", j.Environment.Name
			case j.Pool != nil && j.Pool.Server:
				kind = "server"
			}
			add := func(instance string, position, total int) {
				out = append(out, NewJob{StageID: ids[ps.Name], Name: j.Name, Instance: instance, Position: position,
					Total: total, Kind: kind, Environment: env})
			}
			switch st := j.Strategy; {
			case st != nil && len(st.Matrix) > 0:
				for i, leg := range st.Matrix {
					add(leg.Name, i+1, len(st.Matrix))
				}
			case st != nil && st.Parallel > 0:
				for i := 1; i <= st.Parallel; i++ {
					add(strconv.Itoa(i), i, st.Parallel)
				}
			default:
				add("", 1, 1)
			}
		}
	}
	return out
}

// CreateJobs inserts a pending row for each instance in jobs, of run, with the attempt of its
// stage row. ErrConflict: one of them exists already; the transaction is then aborted.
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
	_, err := db.Exec(ctx, `INSERT INTO run_jobs (run_id, stage_id, name, instance, position, total, kind, environment, attempt)
		SELECT $1, s, n, i, p, t, k, nullif(e, ''), (SELECT attempt FROM run_stages WHERE id = s)
		FROM unnest($2::bigint[], $3::text[], $4::text[], $5::integer[], $6::integer[], $7::text[], $8::text[])
			AS u(s, n, i, p, t, k, e)`,
		run, stages, names, instances, positions, totals, kinds, envs)
	return conflict(err)
}

// JobsOfRun returns the current job instances of run in creation order: a rerun's superseded rows
// are left out (ADR 0026).
func JobsOfRun(ctx context.Context, db DB, run int64) ([]RunJob, error) {
	return jobsOfRun(ctx, db, run, "AND superseded_at IS NULL")
}

// JobsOfRunAll returns every attempt's job rows of run in creation order; the timeline uses it for
// ?attempts=all.
func JobsOfRunAll(ctx context.Context, db DB, run int64) ([]RunJob, error) {
	return jobsOfRun(ctx, db, run, "")
}

func jobsOfRun(ctx context.Context, db DB, run int64, filter string) ([]RunJob, error) {
	rows, err := db.Query(ctx, `SELECT id, run_id, stage_id, name, instance, position, total, kind, status, result,
		deadline_at, issues, targets, batch_size, halted_batch, server_state, started_at, finished_at,
		attempt, superseded_at, carried_from_job_id
		FROM run_jobs WHERE run_id = $1 `+filter+` ORDER BY id`, run)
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
		WHERE run_id = $1 AND superseded_at IS NULL AND status <> 'completed'`, run, msg); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `UPDATE run_stages SET status = 'completed', waiting_reason = NULL, waiting_environment_id = NULL,
			waiting_secure_file_id = NULL,
			finished_at = now(),
			result = CASE status WHEN 'running' THEN 'Failed' ELSE 'Skipped' END
		WHERE run_id = $1 AND superseded_at IS NULL AND status <> 'completed'`, run)
	return err
}
