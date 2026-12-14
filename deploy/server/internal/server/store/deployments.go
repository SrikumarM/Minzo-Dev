// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// DeploymentCell is one pipeline and environment of a project with a started deployment job. Its
// newest such job (by started_at, then id) decides the kind: one with a target snapshot makes a
// VM cell, any other a pool cell (KTD14).
type DeploymentCell struct {
	PipelineID  int64
	Pipeline    string
	Environment string
	// LiveRunID is a pool cell's newest run whose started deployment jobs to the environment all
	// passed; 0: none, or a VM cell.
	LiveRunID int64
	// TargetRuns is a VM cell's: for each target of the newest job's instances in its run, in
	// resource id order (then agent name, for the agents of a pool resource), the run of the
	// target's newest passed lifecycle dispatch of the pipeline; 0: none, or the resource was
	// deleted. nil: a pool cell.
	TargetRuns []int64
}

// CurrentDeployments returns the environments of project in delivery-path order, its deployment cells by
// pipeline and environment id, and by id every run the cells name and the source run of each
// redeploy among them. A deployment to an environment name the project has no row for is left out.
// shortcut: groups the project's whole deployment history on each call, write a current-deployment
// row on completion when p95 passes 100 ms (TD-88).
func CurrentDeployments(ctx context.Context, db DB, project string) ([]Environment, []DeploymentCell, map[int64]Run, error) {
	// (position, id): the client draws one column per environment in the order it gets them, and
	// that is the project's delivery path (migration 0039). Two environments may share a position,
	// so the id breaks the tie and the order is total.
	rows, err := db.Query(ctx, "SELECT "+environmentCols+" WHERE p.name = $1 ORDER BY e.position, e.id", project)
	if err != nil {
		return nil, nil, nil, err
	}
	envs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Environment, error) { return scanEnvironment(row) })
	if err != nil {
		return nil, nil, nil, err
	}
	rows, err = db.Query(ctx, `WITH env AS (
			SELECT e.id, e.name, e.project_id FROM environments e JOIN projects p ON p.id = e.project_id WHERE p.name = $1),
		jobs AS (
			SELECT j.id, j.run_id, j.stage_id, j.name, j.result, j.targets, j.started_at, r.pipeline_id, pl.name AS pipeline,
				env.id AS env_id, env.name AS env
			FROM env JOIN pipelines pl ON pl.project_id = env.project_id JOIN runs r ON r.pipeline_id = pl.id
				JOIN run_jobs j ON j.run_id = r.id AND j.kind = 'deployment' AND j.environment = env.name
			-- a superseded attempt that passed still names what was deployed while its rerun waits
			WHERE j.started_at IS NOT NULL AND (j.superseded_at IS NULL OR j.result IN ('Succeeded', 'SucceededWithIssues'))),
		newest AS (SELECT DISTINCT ON (pipeline_id, env_id) * FROM jobs ORDER BY pipeline_id, env_id, started_at DESC, id DESC)
		SELECT n.pipeline_id, n.pipeline, n.env,
			CASE WHEN n.targets IS NULL THEN coalesce((SELECT j.run_id FROM jobs j WHERE j.pipeline_id = n.pipeline_id
				AND j.env_id = n.env_id GROUP BY j.run_id
				HAVING bool_and(coalesce(j.result IN ('Succeeded', 'SucceededWithIssues'), false))
				ORDER BY j.run_id DESC LIMIT 1), 0) ELSE 0 END,
			CASE WHEN n.targets IS NOT NULL THEN ARRAY(
				SELECT coalesce((SELECT d.run_id FROM dispatches d JOIN runs r ON r.id = d.run_id
					WHERE d.environment_resource_id = ts.er AND (ts.name IS NULL OR d.target_name = ts.name) AND d.hook = 'lifecycle'
						AND d.result IN ('Succeeded', 'SucceededWithIssues') AND r.pipeline_id = n.pipeline_id
					ORDER BY d.id DESC LIMIT 1), 0)
				-- a pool resource is one target per agent, so its targets are keyed and matched by name too (ADR 0067)
				FROM (SELECT DISTINCT (t->>'resourceId')::bigint AS id, er.id AS er,
						CASE WHEN er.pool_id IS NOT NULL THEN t->>'name' END AS name
					FROM jobs i CROSS JOIN jsonb_array_elements(i.targets) t
					LEFT JOIN environment_resources er ON er.id = (t->>'resourceId')::bigint AND er.environment_id = n.env_id
					WHERE i.run_id = n.run_id AND i.stage_id = n.stage_id AND i.name = n.name) ts
				ORDER BY ts.id, ts.name) END
		FROM newest n ORDER BY n.pipeline_id, n.env_id`, project)
	if err != nil {
		return nil, nil, nil, err
	}
	cells, err := pgx.CollectRows(rows, pgx.RowToStructByPos[DeploymentCell])
	if err != nil {
		return nil, nil, nil, err
	}
	var ids []int64
	for _, c := range cells {
		ids = append(append(ids, c.LiveRunID), c.TargetRuns...)
	}
	rows, err = db.Query(ctx, "SELECT "+runCols+` WHERE r.id = ANY($1)
		OR r.id IN (SELECT redeploy_of_run_id FROM runs WHERE id = ANY($1))`, ids)
	if err != nil {
		return nil, nil, nil, err
	}
	rs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Run, error) { return scanRun(row) })
	runs := make(map[int64]Run, len(rs))
	for _, r := range rs {
		runs[r.ID] = r
	}
	return envs, cells, runs, err
}
