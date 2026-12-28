// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/pipeline/plan"
)

// The modes of a rerun (ADR 0026): stage and all give the stage a full new attempt; failed carries
// over the job instances that passed.
const (
	RerunStageMode  = "stage"
	RerunFailedMode = "failed"
	RerunAllMode    = "all"
)

// RerunError is a refused rerun, with the API error code that names the rule.
type RerunError struct {
	Code string // run_not_finished, stage_not_rerunnable, no_failed_jobs, fork_not_authorized, rerun_in_progress, plan_unavailable or inputs_gone
	Msg  string
}

func (e *RerunError) Error() string { return e.Msg }

func refuseRerun(code, msg string) error { return &RerunError{Code: code, Msg: msg} }

// RerunResult is what a rerun wrote.
type RerunResult struct {
	RunAttempt   int      // the run's attempt, one more than before
	StageAttempt int      // the new attempt of the stage that was rerun
	Cascaded     []string // the Skipped dependents that were re-attempted with it, in Plan order
}

// RunAttempt returns the attempt of run id: 1 plus the number of reopenings. ErrNotFound: no such run.
func RunAttempt(ctx context.Context, db DB, id int64) (int, error) {
	var n int
	err := db.QueryRow(ctx, "SELECT attempt FROM runs WHERE id = $1", id).Scan(&n)
	return n, one(err)
}

// AttemptStartedAt returns when the current attempt of run id began: the last time a rerun
// superseded a stage. nil: the run is on its first attempt, which began when it started.
func AttemptStartedAt(ctx context.Context, db DB, id int64) (*time.Time, error) {
	var t *time.Time
	err := db.QueryRow(ctx, "SELECT max(superseded_at) FROM run_stages WHERE run_id = $1", id).Scan(&t)
	return t, err
}

// redoSet is the stage and, behind it, every transitive dependent that was Skipped: what a rerun of
// the stage re-attempts.
func redoSet(p *plan.Plan, stages []RunStage, name string) map[string]bool {
	redo := map[string]bool{name: true}
	for grew := true; grew; {
		grew = false
		for _, ps := range p.Stages {
			if !redo[ps.Name] && slices.ContainsFunc(ps.DependsOn, func(d string) bool { return redo[d] }) {
				i := slices.IndexFunc(stages, func(s RunStage) bool { return s.Name == ps.Name })
				if i >= 0 && stages[i].Result != nil && *stages[i].Result == "Skipped" {
					redo[ps.Name], grew = true, true
				}
			}
		}
	}
	return redo
}

// RerunBlocks says, for each stage of run, why a rerun of it would run on inputs that are gone: a
// stage it reads from, one it does not re-attempt itself, has a dispatch whose logs and variables
// retention purged, or an artifact retention pruned. The map holds the stages with a reason only
// (ADR 0026, TD-118). A reason names the stages that lost their inputs.
func RerunBlocks(ctx context.Context, db DB, run int64, p *plan.Plan, stages []RunStage) (map[string]string, error) {
	// A current stage whose dispatches (its own, or those a carried job kept) were purged, or whose
	// newest artifact of a name is pruned. Purging a dispatch deletes its run variables with it.
	rows, err := db.Query(ctx, `SELECT DISTINCT s.name FROM run_stages s JOIN run_jobs j ON j.stage_id = s.id AND j.superseded_at IS NULL
			JOIN dispatches d ON d.job_id IN (j.id, j.carried_from_job_id)
		WHERE s.run_id = $1 AND s.superseded_at IS NULL AND d.logs_purged_at IS NOT NULL
		UNION
		SELECT DISTINCT s.name FROM artifacts a JOIN dispatches d ON d.id = a.dispatch_id JOIN run_jobs j ON j.id = d.job_id
			JOIN run_stages s ON s.id = j.stage_id
		WHERE a.run_id = $1 AND a.pruned_at IS NOT NULL
			AND a.attempt = (SELECT max(b.attempt) FROM artifacts b WHERE b.run_id = a.run_id AND lower(b.name) = lower(a.name))`, run)
	if err != nil {
		return nil, err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(names) == 0 {
		return nil, err
	}
	gone := map[string]bool{}
	for _, n := range names {
		gone[n] = true
	}
	deps := map[string][]string{}
	for _, ps := range p.Stages {
		deps[ps.Name] = ps.DependsOn
	}
	out := map[string]string{}
	for _, s := range stages {
		redo := redoSet(p, stages, s.Name)
		seen := map[string]bool{}
		var lost []string
		var walk func(string)
		walk = func(n string) {
			for _, d := range deps[n] {
				if !seen[d] {
					seen[d] = true
					if !redo[d] && gone[d] {
						lost = append(lost, d)
					}
					walk(d)
				}
			}
		}
		for n := range redo {
			walk(n)
		}
		if len(lost) > 0 {
			slices.Sort(lost)
			out[s.Name] = "Retention removed the logs, variables or artifacts of " + strings.Join(lost, ", ") +
				", which stage '" + s.Name + "' reads from, so it cannot be rerun. Run the pipeline again."
		}
	}
	return out, nil
}

// RerunStage gives stage name of completed run id a new attempt and reopens the run, in the caller's
// transaction, under the run's row lock (ADR 0026, design 6.2). Mode is RerunStageMode,
// RerunFailedMode or RerunAllMode. The old stage row and its job rows are superseded; the new rows
// are made as a run start makes them (PlanJobs, CreateJobs); every Skipped dependent of the stage
// is re-attempted too. *RerunError: a rule refuses it and nothing is written. ErrNotFound: no such
// run, or the run has no such stage.
func RerunStage(ctx context.Context, tx pgx.Tx, id int64, name, mode string) (RerunResult, error) {
	var res RerunResult
	run, err := LockRun(ctx, tx, id)
	if err != nil {
		return res, err
	}
	attempt, err := RunAttempt(ctx, tx, id)
	if err != nil {
		return res, err
	}
	switch {
	case run.IsFork() && run.AuthorizedAt == nil:
		return res, refuseRerun("fork_not_authorized", "a fork pull request run cannot be rerun before it is authorized")
	case run.Status != "completed" && attempt > 1:
		return res, refuseRerun("rerun_in_progress", "another rerun of the run is in progress")
	case run.Status != "completed":
		return res, refuseRerun("run_not_finished", "only a completed run can be rerun")
	}
	var p *plan.Plan
	if json.Unmarshal(run.Plan, &p) != nil || p == nil {
		return res, refuseRerun("plan_unavailable", "the run's plan cannot be read, so it cannot be rerun")
	}
	stages, err := StagesOfRun(ctx, tx, id)
	if err != nil {
		return res, err
	}
	at := slices.IndexFunc(stages, func(s RunStage) bool { return s.Name == name })
	if at < 0 {
		return res, ErrNotFound
	}
	if s := stages[at]; s.Status != "completed" || s.Result == nil || *s.Result == "Skipped" {
		return res, refuseRerun("stage_not_rerunnable", "stage '"+name+"' did not run to a result that can be rerun")
	}
	jobs, err := JobsOfRun(ctx, tx, id)
	if err != nil {
		return res, err
	}
	if mode == RerunFailedMode && !slices.ContainsFunc(jobs, func(j RunJob) bool {
		return j.StageID == stages[at].ID && j.Result != nil && (*j.Result == "Failed" || *j.Result == "Canceled")
	}) {
		return res, refuseRerun("no_failed_jobs", "stage '"+name+"' has no failed or canceled job to rerun")
	}

	blocks, err := RerunBlocks(ctx, tx, id, p, stages)
	if err != nil {
		return res, err
	}
	if msg := blocks[name]; msg != "" {
		return res, refuseRerun("inputs_gone", msg)
	}
	redo := redoSet(p, stages, name)
	// Locked as a new run locks them, so a task delete waits for this rerun and then sees the
	// reopened run, or this rerun sees the delete.
	if err := LockPluginTasks(ctx, tx, PluginPins(p, redo)); errors.Is(err, ErrPluginTaskGone) {
		return res, refuseRerun("task_deleted", err.Error()+" after the run, so stage '"+name+"' cannot be rerun. Run the pipeline again.")
	} else if err != nil {
		return res, err
	}
	ids := map[string]int64{}    // the new stage row ids by name
	old := map[string]RunStage{} // the superseded rows by name
	for _, s := range stages {
		if !redo[s.Name] {
			continue
		}
		old[s.Name] = s
		if _, err := tx.Exec(ctx, "UPDATE run_stages SET superseded_at = now() WHERE id = $1", s.ID); err != nil {
			return res, err
		}
		if _, err := tx.Exec(ctx, "UPDATE run_jobs SET superseded_at = now() WHERE stage_id = $1 AND superseded_at IS NULL", s.ID); err != nil {
			return res, err
		}
		var nid int64
		if err := tx.QueryRow(ctx, "INSERT INTO run_stages (run_id, name, position, attempt) VALUES ($1, $2, $3, $4) RETURNING id",
			id, s.Name, s.Position, s.Attempt+1).Scan(&nid); err != nil {
			return res, conflict(err)
		}
		ids[s.Name] = nid
		if s.Name != name {
			res.Cascaded = append(res.Cascaded, s.Name)
		}
	}
	res.StageAttempt = old[name].Attempt + 1
	if err := CreateJobs(ctx, tx, id, PlanJobs(p, ids)); err != nil {
		return res, err
	}
	if mode == RerunFailedMode {
		// A passed instance is carried over, completed, from the row that really ran it.
		if _, err := tx.Exec(ctx, `UPDATE run_jobs n SET status = 'completed', result = o.result, issues = o.issues,
				deadline_at = o.deadline_at, targets = o.targets, batch_size = o.batch_size, halted_batch = o.halted_batch,
				server_state = o.server_state, started_at = o.started_at, finished_at = o.finished_at,
				carried_from_job_id = coalesce(o.carried_from_job_id, o.id)
			FROM run_jobs o WHERE n.stage_id = $1 AND o.stage_id = $2 AND o.name = n.name AND o.instance = n.instance
				AND o.result IN ('Succeeded', 'SucceededWithIssues')`, ids[name], old[name].ID); err != nil {
			return res, err
		}
	}
	// Reopen the run. The stale mark makes the next reconcile post the running state to the host.
	if _, err := tx.Exec(ctx, `UPDATE runs SET status = 'running', result = NULL, finished_at = NULL, cancel_requested_at = NULL,
			canceled_by_user_id = NULL, waiting_reason = NULL, reconcile_failures = 0, status_stale = true, attempt = attempt + 1,
			first_finished_at = coalesce(first_finished_at, finished_at) WHERE id = $1`, id); err != nil {
		return res, err
	}
	res.RunAttempt = attempt + 1
	return res, nil
}
