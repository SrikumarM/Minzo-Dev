// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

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
