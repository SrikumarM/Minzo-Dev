// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// RollbackCandidate is a run that deployed to an environment and passed: RunID is the run to
// redeploy, the source run when the deployment was a redeploy (ADR 0039).
type RollbackCandidate struct {
	PipelineID int64
	RunID      int64
}

// RollbackCandidates returns, newest deployment first, the runs of environment env's project that
// deployed to it with every started deployment job passed, of the runs that runs shows. A run that
// is a redeploy names its source, and a source appears once per pipeline (ADR 0039). A pull request
// run or a run that did not end Succeeded is no candidate: a redeploy of it would be refused.
// shortcut: reads the environment's whole deployment history on each call, write a deployment row on
// completion when p95 passes 100 ms (TD-255)
func RollbackCandidates(ctx context.Context, db DB, env int64, runs Visibility) ([]RollbackCandidate, error) {
	where, args := runs.Where("p.name", "r", OwnedRunSQL, 2)
	rows, err := db.Query(ctx, `SELECT r.pipeline_id, coalesce(r.redeploy_of_run_id, r.id)
		FROM environments e JOIN projects p ON p.id = e.project_id JOIN pipelines pl ON pl.project_id = e.project_id
			JOIN runs r ON r.pipeline_id = pl.id
			JOIN run_jobs j ON j.run_id = r.id AND j.kind = 'deployment' AND j.environment = e.name AND j.started_at IS NOT NULL
		WHERE e.id = $1 AND r.result = 'Succeeded' AND r.pull_request IS NULL AND `+where+`
			AND (j.superseded_at IS NULL OR j.result IN ('Succeeded', 'SucceededWithIssues'))
		GROUP BY r.id
		HAVING bool_and(coalesce(j.result IN ('Succeeded', 'SucceededWithIssues'), false))
		ORDER BY max(j.id) DESC`, append([]any{env}, args...)...)
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[RollbackCandidate])
	if err != nil {
		return nil, err
	}
	seen := map[RollbackCandidate]bool{}
	out := all[:0]
	for _, c := range all {
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out, nil
}

// RunApprovers returns the names of the users who approved the environment check of run's stages
// that deploy to environment env, in the order they approved.
func RunApprovers(ctx context.Context, db DB, run, env int64) ([]string, error) {
	rows, err := db.Query(ctx, `SELECT u.username FROM approvals a JOIN approval_decisions ad ON ad.approval_id = a.id AND ad.decision = 'approve'
		JOIN users u ON u.id = ad.user_id WHERE a.run_id = $1 AND a.environment_id = $2 AND a.kind = 'environment' AND a.status = 'approved'
		GROUP BY u.username ORDER BY min(ad.created_at), u.username`, run, env)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// ResourceDeployments returns up to limit of the started lifecycle dispatches that deployed to
// resource res of environment env, newest (highest ID) first, with an ID below before (0: from the
// newest), of the runs that runs shows: one Deployment per dispatch, whose ID is the dispatch's.
// A resource that does not belong to env has none.
// shortcut: a deleted resource's dispatches keep no resource id, so its history is gone with it, keep a target_name lookup when operators ask for it (TD-258)
func ResourceDeployments(ctx context.Context, db DB, env, res int64, runs Visibility, before int64, limit int) ([]Deployment, error) {
	where, args := runs.Where("p.name", "r", OwnedRunSQL, 5)
	rows, err := db.Query(ctx, `SELECT e.id, d.id, r.id, r.build_number, r.source_message, pl.name, s.name, j.name,
			CASE WHEN d.status = 'finished' THEN 'completed' ELSE 'running' END, d.result, coalesce(u.username, ''), d.started_at,
			d.finished_at, s.attempt, r.source_branch, r.source_sha, r.redeploy_of_run_id, `+approversSQL+`, `+artifactsSQL+`
		FROM dispatches d JOIN environment_resources er ON er.id = d.environment_resource_id
			JOIN environments e ON e.id = er.environment_id JOIN projects p ON p.id = e.project_id
			JOIN run_jobs j ON j.id = d.job_id JOIN runs r ON r.id = j.run_id JOIN pipelines pl ON pl.id = r.pipeline_id
			JOIN run_stages s ON s.id = j.stage_id LEFT JOIN users u ON u.id = r.requested_by_user_id
		WHERE e.id = $1 AND er.id = $2 AND d.hook = 'lifecycle' AND d.started_at IS NOT NULL AND ($3::bigint = 0 OR d.id < $3)
			AND `+where+` ORDER BY d.id DESC LIMIT $4`, append([]any{env, res, before, limit}, args...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Deployment])
}
