// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// PipelineDeletion counts what a force delete of a pipeline destroys (the delete preview).
type PipelineDeletion struct {
	Runs          int
	ActiveRuns    int   // runs not completed; any of them blocks the delete
	Artifacts     int   // artifacts whose objects are still stored
	ArtifactBytes int64 // their size
	RetainedRuns  int   // runs a person pinned
	// DownstreamActive counts the runs of other pipelines that pinned one of its runs and are
	// unfinished or a redeploy source: they still read its artifacts, so they block the delete.
	DownstreamActive int
	// Finishing counts its runs whose run_finished event is not handled yet: deleting them would
	// drop the downstream runs that event starts, so they block the delete for a moment.
	Finishing   int
	Deployments []EnvironmentDeployments
	Downstream  []DownstreamPipeline
}

// downstreamActive is the SQL count of runs outside runs (an SQL set of run ids) that pinned one
// of them as a pipeline resource and are unfinished or a redeploy source, the rule PruneRun
// guards with.
func downstreamActive(runs string) string {
	return `(SELECT count(DISTINCT p.id) FROM runs p, jsonb_each(p.resources) e WHERE jsonb_typeof(e.value -> 'run') = 'number'
		AND (e.value ->> 'run')::bigint IN ` + runs + ` AND p.id NOT IN ` + runs + `
		AND (p.status <> 'completed' OR EXISTS (SELECT 1 FROM runs s WHERE s.redeploy_of_run_id = p.id)))`
}

// finishing is the SQL count of runs among runs whose run_finished or run_waiting event is not
// handled yet.
func finishing(runs string) string {
	return `(SELECT count(DISTINCT run_id) FROM trigger_events WHERE run_id IN ` + runs + ` AND processed_at IS NULL
		AND kind IN ('run_finished', 'run_waiting'))`
}

// EnvironmentDeployments is an environment the pipeline's runs deployed to, by name.
type EnvironmentDeployments struct {
	Environment string
	Runs        int
}

// DownstreamPipeline is another pipeline whose runs pinned a run of the pipeline through a
// pipeline resource: they can no longer redeploy those runs once it is gone.
type DownstreamPipeline struct {
	Project, Name string
	Runs          int
}

// PipelineDeletionOf counts what force-deleting pipeline id destroys. Read it after LockPipeline
// and LockPipelineRuns to judge the delete itself: no run starts, and none is rerun or pinned,
// while the locks are held.
func PipelineDeletionOf(ctx context.Context, db DB, id int64) (PipelineDeletion, error) {
	var d PipelineDeletion
	err := db.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM runs WHERE pipeline_id = $1),
			(SELECT count(*) FROM runs WHERE pipeline_id = $1 AND status <> 'completed'),
			(SELECT count(*) FROM artifacts a JOIN runs r ON r.id = a.run_id WHERE r.pipeline_id = $1 AND a.pruned_at IS NULL),
			(SELECT coalesce(sum(a.size), 0) FROM artifacts a JOIN runs r ON r.id = a.run_id WHERE r.pipeline_id = $1 AND a.pruned_at IS NULL),
			(SELECT count(DISTINCT l.run_id) FROM run_leases l JOIN runs r ON r.id = l.run_id WHERE r.pipeline_id = $1),
			`+downstreamActive(`(SELECT id FROM runs WHERE pipeline_id = $1)`)+`,
			`+finishing(`(SELECT id FROM runs WHERE pipeline_id = $1)`)+``, id).
		Scan(&d.Runs, &d.ActiveRuns, &d.Artifacts, &d.ArtifactBytes, &d.RetainedRuns, &d.DownstreamActive, &d.Finishing)
	if err != nil {
		return d, err
	}
	rows, err := db.Query(ctx, `SELECT j.environment, count(DISTINCT j.run_id) FROM run_jobs j JOIN runs r ON r.id = j.run_id
		WHERE r.pipeline_id = $1 AND j.kind = 'deployment' AND j.environment IS NOT NULL AND j.started_at IS NOT NULL
		GROUP BY j.environment ORDER BY j.environment`, id)
	if err != nil {
		return d, err
	}
	if d.Deployments, err = pgx.CollectRows(rows, pgx.RowToStructByPos[EnvironmentDeployments]); err != nil {
		return d, err
	}
	rows, err = db.Query(ctx, `SELECT pj.name, p.name, count(DISTINCT d.id) FROM runs d, jsonb_each(d.resources) e,
			pipelines p, projects pj
		WHERE p.id = d.pipeline_id AND pj.id = p.project_id AND d.pipeline_id <> $1 AND jsonb_typeof(e.value -> 'run') = 'number'
			AND (e.value ->> 'run')::bigint IN (SELECT id FROM runs WHERE pipeline_id = $1)
		GROUP BY pj.name, p.name ORDER BY pj.name, p.name`, id)
	if err != nil {
		return d, err
	}
	d.Downstream, err = pgx.CollectRows(rows, pgx.RowToStructByPos[DownstreamPipeline])
	return d, err
}

// LockPipelineRuns locks the rows of pipeline id's runs, in id order, until tx ends, so a rerun, a
// pin or a redeploy of one waits for a delete. Take it after LockPipeline.
func LockPipelineRuns(ctx context.Context, tx pgx.Tx, id int64) error {
	_, err := tx.Exec(ctx, "SELECT id FROM runs WHERE pipeline_id = $1 ORDER BY id FOR UPDATE", id)
	return err
}

// ForceDeletePipeline deletes pipeline id with all its runs (DeleteRuns), then the pipeline as
// DeletePipeline does. The caller holds the pipeline's and its runs' row locks and has seen
// nothing that blocks the delete (PipelineDeletionOf).
// shortcut: every run goes in the caller's one transaction, delete in batches under a pipeline marked as being deleted when pipelines with tens of thousands of runs are deleted (TD-229).
func ForceDeletePipeline(ctx context.Context, tx pgx.Tx, id int64) error {
	rows, err := tx.Query(ctx, "SELECT id FROM runs WHERE pipeline_id = $1", id)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	if err := DeleteRuns(ctx, tx, ids); err != nil {
		return err
	}
	return DeletePipeline(ctx, tx, id)
}

// DeleteRuns deletes runs ids with every row that hangs off them: stages, jobs, dispatches with
// their logs, timelines, variables and test results, approvals, environment locks, leases,
// counters, artifacts and handled trigger events. Schedule state that names one of them moves to
// the pipeline's newest other run, keeping its commit, so an always: false schedule does not build
// that commit again; with no other run it goes. The objects of their artifacts are marked due for
// deletion now, so the retention sweep deletes them. Pipeline run counters stay, so a number is
// never used twice. The caller has locked the runs and seen each completed, with its run_finished
// event handled; a redeploy run whose source is not among ids fails the delete (its foreign key),
// so callers refuse that first.
func DeleteRuns(ctx context.Context, tx pgx.Tx, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, "SELECT admin_delete_artifacts($1)", ids)
	if err != nil {
		return err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	if err := queueObjects(ctx, tx, keys); err != nil {
		return err
	}
	const jobs = `(SELECT id FROM run_jobs WHERE run_id = ANY($1))`
	// Children before parents: the dispatch delete cascades to logs, timelines, run variables and
	// test results; trigger events and schedule state go before the runs they name.
	for _, q := range []string{
		`DELETE FROM run_server_results WHERE run_job_id IN ` + jobs,
		`DELETE FROM approval_decisions WHERE approval_id IN (SELECT id FROM approvals WHERE run_id = ANY($1))`,
		`DELETE FROM approvals WHERE run_id = ANY($1)`,
		`DELETE FROM environment_locks WHERE run_id = ANY($1)`,
		`DELETE FROM run_leases WHERE run_id = ANY($1)`,
		`DELETE FROM run_counter_values WHERE run_id = ANY($1)`,
		`DELETE FROM run_variables WHERE run_id = ANY($1)`,
		`DELETE FROM dispatches WHERE run_id = ANY($1)`,
		`DELETE FROM run_jobs WHERE run_id = ANY($1)`,
		`DELETE FROM run_stages WHERE run_id = ANY($1)`,
		`DELETE FROM trigger_events WHERE run_id = ANY($1)`,
		`UPDATE schedule_state s SET last_run_id = (SELECT max(id) FROM runs WHERE pipeline_id = s.pipeline_id AND id <> ALL($1))
			WHERE last_run_id = ANY($1) AND EXISTS (SELECT 1 FROM runs WHERE pipeline_id = s.pipeline_id AND id <> ALL($1))`,
		`DELETE FROM schedule_state WHERE last_run_id = ANY($1)`,
		`DELETE FROM runs WHERE id = ANY($1)`,
	} {
		if _, err := tx.Exec(ctx, q, ids); err != nil {
			return err
		}
	}
	return nil
}

// RunDeletion is what deleting one run destroys or is blocked by (the run delete preview).
type RunDeletion struct {
	Active   bool // not completed: blocks the delete
	Retained bool // a person pinned it: blocks the delete until the pin is released
	// DownstreamActive: a run of another pipeline that pinned it is unfinished or a redeploy
	// source, so it still reads its artifacts; blocks the delete.
	DownstreamActive bool
	Finishing        bool // its run_finished event is not handled yet; blocks the delete for a moment
	Artifacts        int  // artifacts whose objects are still stored
	ArtifactBytes    int64
	Deployments      []RunDeployment
	Downstream       []DownstreamRun // runs of other pipelines that pinned it as a pipeline resource
	Redeploys        []int64         // the numbers of its redeploy runs: they block the delete
}

// RunDeployment is an environment the run deployed to; Current: it is the environment's current
// deployment from its pipeline, so the previous one shows once the run is gone.
type RunDeployment struct {
	Environment string
	Current     bool
}

// DownstreamRun is a run that pinned another run as a pipeline resource.
type DownstreamRun struct {
	ID                int64
	Project, Pipeline string
	Number            int64
}

// RunDeletionOf returns what deleting run id destroys. ErrNotFound: no such run.
func RunDeletionOf(ctx context.Context, db DB, id int64) (RunDeletion, error) {
	var d RunDeletion
	err := db.QueryRow(ctx, `SELECT r.status <> 'completed', EXISTS (SELECT 1 FROM run_leases WHERE run_id = r.id),
			(SELECT count(*) FROM artifacts WHERE run_id = r.id AND pruned_at IS NULL),
			(SELECT coalesce(sum(size), 0) FROM artifacts WHERE run_id = r.id AND pruned_at IS NULL),
			coalesce((SELECT array_agg(number ORDER BY number) FROM runs WHERE redeploy_of_run_id = r.id), '{}'),
			`+downstreamActive(`(SELECT $1::bigint)`)+` > 0, `+finishing(`(SELECT $1::bigint)`)+` > 0
		FROM runs r WHERE r.id = $1`, id).Scan(&d.Active, &d.Retained, &d.Artifacts, &d.ArtifactBytes, &d.Redeploys,
		&d.DownstreamActive, &d.Finishing)
	if err = one(err); err != nil {
		return d, err
	}
	// $2 is derivedLeases' keep count, which the environment lease does not read.
	rows, err := db.Query(ctx, `WITH `+derivedLeases("$1::bigint")+`
		SELECT j.environment, EXISTS (SELECT 1 FROM held h WHERE h.run_id = $1 AND h.kind = 'environment' AND h.ref = j.environment)
		FROM run_jobs j WHERE j.run_id = $1 AND j.kind = 'deployment' AND j.environment IS NOT NULL AND j.started_at IS NOT NULL
		GROUP BY j.environment ORDER BY j.environment`, id, 0)
	if err != nil {
		return d, err
	}
	if d.Deployments, err = pgx.CollectRows(rows, pgx.RowToStructByPos[RunDeployment]); err != nil {
		return d, err
	}
	rows, err = db.Query(ctx, `SELECT DISTINCT d.id, pj.name, p.name, d.number FROM runs d, jsonb_each(d.resources) e,
			pipelines p, projects pj
		WHERE p.id = d.pipeline_id AND pj.id = p.project_id AND jsonb_typeof(e.value -> 'run') = 'number'
			AND (e.value ->> 'run')::bigint = $1
		ORDER BY d.id`, id)
	if err != nil {
		return d, err
	}
	d.Downstream, err = pgx.CollectRows(rows, pgx.RowToStructByPos[DownstreamRun])
	return d, err
}

// queueObjects marks the objects of keys due for deletion now.
func queueObjects(ctx context.Context, tx pgx.Tx, keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `INSERT INTO object_deletions (object_key, due_at) SELECT k, now() FROM unnest($1::text[]) k
		ON CONFLICT (object_key) DO UPDATE SET due_at = least(object_deletions.due_at, now())`, keys)
	return err
}

// SetPipelineEnabled enables or disables pipeline id; it reports whether that changed anything.
func SetPipelineEnabled(ctx context.Context, tx pgx.Tx, id int64, enabled bool) (bool, error) {
	tag, err := tx.Exec(ctx, `UPDATE pipelines SET enabled = $2 WHERE id = $1 AND enabled <> $2`, id, enabled)
	return tag.RowsAffected() > 0, err
}

// Blocked reports whether the delete of the run is refused: it has not finished, a person pinned
// it, it is a redeploy source, a run that reads it is unfinished or a redeploy source, or its
// run_finished event is not handled. The run delete route and the retention pruner both apply it.
func (d RunDeletion) Blocked() bool {
	return d.Active || d.Retained || len(d.Redeploys) > 0 || d.DownstreamActive || d.Finishing
}

// Current reports whether the run is an environment's current deployment from its pipeline.
func (d RunDeletion) Current() bool {
	for _, e := range d.Deployments {
		if e.Current {
			return true
		}
	}
	return false
}
