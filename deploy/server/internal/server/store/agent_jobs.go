// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Job is one dispatch of a job instance as the Jobs tab of an agent or a pool lists it.
type Job struct {
	DispatchID  int64
	RunID       int64
	BuildNumber string
	Pipeline    string
	Project     string
	Job         string
	Instance    string
	Hook        string
	Status      string
	Result      *string
	QueuedAt    time.Time
	ClaimedAt   *time.Time
	StartedAt   *time.Time
	FinishedAt  *time.Time
	AgentID     *int64
	Agent       *string
}

// JobsOf returns the dispatches of an agent (byPool false) or of a pool, newest first, before the
// dispatch id before when it is above 0, of the runs vis lets the caller see.
func JobsOf(ctx context.Context, db DB, byPool bool, id int64, vis Visibility, before int64, limit int) ([]Job, error) {
	col := "d.agent_id"
	if byPool {
		col = "d.pool_id"
	}
	where, args := vis.Where("pj.name", "r", OwnedRunSQL, 4)
	rows, err := db.Query(ctx, `SELECT d.id, r.id, r.build_number, p.name, pj.name, j.name, j.instance, d.hook, d.status, d.result,
			d.created_at, d.claimed_at, d.started_at, d.finished_at, d.agent_id, a.name
		FROM dispatches d JOIN run_jobs j ON j.id = d.job_id JOIN runs r ON r.id = j.run_id`+
		` JOIN pipelines p ON p.id = r.pipeline_id JOIN projects pj ON pj.id = p.project_id LEFT JOIN agents a ON a.id = d.agent_id
		WHERE `+col+` = $1 AND ($2::bigint = 0 OR d.id < $2) AND `+where+` ORDER BY d.id DESC LIMIT $3`,
		append([]any{id, before, limit}, args...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (j Job, err error) {
		err = row.Scan(&j.DispatchID, &j.RunID, &j.BuildNumber, &j.Pipeline, &j.Project, &j.Job, &j.Instance, &j.Hook, &j.Status, &j.Result,
			&j.QueuedAt, &j.ClaimedAt, &j.StartedAt, &j.FinishedAt, &j.AgentID, &j.Agent)
		return j, err
	})
}
