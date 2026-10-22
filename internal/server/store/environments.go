// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Environment is a deployment target group inside a project.
type Environment struct {
	ID        int64
	Project   string
	Name      string
	Resources int
	CreatedAt time.Time
}

const environmentCols = `e.id, p.name, e.name, (SELECT count(*) FROM environment_resources r WHERE r.environment_id = e.id),
	e.created_at FROM environments e JOIN projects p ON p.id = e.project_id`

func scanEnvironment(row pgx.Row) (Environment, error) {
	var e Environment
	err := row.Scan(&e.ID, &e.Project, &e.Name, &e.Resources, &e.CreatedAt)
	return e, err
}

// CreateEnvironment inserts environment name in project. A missing project returns ErrNotFound
// and an existing name in it ErrConflict.
func CreateEnvironment(ctx context.Context, db DB, project, name string) (Environment, error) {
	e := Environment{Project: project, Name: name}
	err := db.QueryRow(ctx, `INSERT INTO environments (project_id, name) SELECT id, $2 FROM projects WHERE name = $1
		RETURNING id, created_at`, project, name).Scan(&e.ID, &e.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return e, ErrNotFound
	}
	return e, conflict(err)
}

// ListEnvironments returns up to limit environments with an id above after, in id order. A
// non-nil only limits the list to those projects.
func ListEnvironments(ctx context.Context, db DB, only []string, after int64, limit int) ([]Environment, error) {
	if only != nil && len(only) == 0 {
		return nil, nil
	}
	rows, err := db.Query(ctx, "SELECT "+environmentCols+` WHERE e.id > $1 AND ($2::text[] IS NULL OR p.name = ANY($2))
		ORDER BY e.id LIMIT $3`, after, only, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var es []Environment
	for rows.Next() {
		e, err := scanEnvironment(rows)
		if err != nil {
			return nil, err
		}
		es = append(es, e)
	}
	return es, rows.Err()
}

// EnvironmentByID returns environment id.
func EnvironmentByID(ctx context.Context, db DB, id int64) (Environment, error) {
	e, err := scanEnvironment(db.QueryRow(ctx, "SELECT "+environmentCols+" WHERE e.id = $1", id))
	return e, one(err)
}

// EnvironmentExists reports whether environment name exists in project.
func EnvironmentExists(ctx context.Context, db DB, project, name string) (bool, error) {
	var ok bool
	err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM environments e JOIN projects p ON p.id = e.project_id
		WHERE p.name = $1 AND e.name = $2)`, project, name).Scan(&ok)
	return ok, err
}

// Resource is an agent's membership in an environment.
type Resource struct {
	ID          int64
	AgentID     int64
	Name        string
	AgentState  string
	Enabled     bool
	Tags        []string
	Environment int64
}

const resourceCols = `r.id, r.agent_id, r.name, ` + agentState + `, a.enabled, r.tags, r.environment_id
	FROM environment_resources r JOIN agents a ON a.id = r.agent_id`

func scanResource(row pgx.Row) (Resource, error) {
	var r Resource
	err := row.Scan(&r.ID, &r.AgentID, &r.Name, &r.AgentState, &r.Enabled, &r.Tags, &r.Environment)
	return r, err
}

// ListResources returns up to limit resources of environment env with an id above after.
func ListResources(ctx context.Context, db DB, env, after int64, limit int) ([]Resource, error) {
	rows, err := db.Query(ctx, "SELECT "+resourceCols+" WHERE r.environment_id = $1 AND r.id > $2 ORDER BY r.id LIMIT $3", env, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var rs []Resource
	for rows.Next() {
		r, err := scanResource(rows)
		if err != nil {
			return nil, err
		}
		rs = append(rs, r)
	}
	return rs, rows.Err()
}

// SetResourceTags replaces the tags of resource id in environment env.
func SetResourceTags(ctx context.Context, db DB, env, id int64, tags []string) (Resource, error) {
	if err := affected(db.Exec(ctx, "UPDATE environment_resources SET tags = $3 WHERE environment_id = $1 AND id = $2",
		env, id, nonNil(tags))); err != nil {
		return Resource{}, err
	}
	r, err := scanResource(db.QueryRow(ctx, "SELECT "+resourceCols+" WHERE r.id = $1", id))
	return r, one(err)
}

// DeleteResource removes resource id from environment env and returns it without its agent
// state; the agent stays in its pool.
func DeleteResource(ctx context.Context, db DB, env, id int64) (Resource, error) {
	var r Resource
	err := db.QueryRow(ctx, `DELETE FROM environment_resources WHERE environment_id = $1 AND id = $2
		RETURNING id, agent_id, name, tags, environment_id`, env, id).Scan(&r.ID, &r.AgentID, &r.Name, &r.Tags, &r.Environment)
	return r, one(err)
}

// Target is a resource of an environment with its agent's pool and flags, as a VM deployment
// snapshots its targets.
type Target struct {
	ResourceID int64
	Name       string
	Tags       []string
	AgentID    int64
	PoolID     int64
	Enabled    bool
	Online     bool
}

// EnvironmentTargets returns the resources of environment env in project, with their agent's pool,
// enabled and online flags, in id order. An environment that does not exist has none.
func EnvironmentTargets(ctx context.Context, db DB, project, env string) ([]Target, error) {
	rows, err := db.Query(ctx, `SELECT r.id, r.name, r.tags, a.id, a.pool_id, a.enabled, a.online
		FROM environment_resources r JOIN agents a ON a.id = r.agent_id JOIN environments e ON e.id = r.environment_id
		JOIN projects p ON p.id = e.project_id WHERE p.name = $1 AND e.name = $2 ORDER BY r.id`, project, env)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Target])
}

// PoolHasForkAgent reports whether pool has an agent that the claim's fork rule allows for a fork
// run's dispatch whose stage deploys to envs: one that is a resource of no other environment (R36).
// An empty pool reports true, so the dispatch waits for an agent as any other does.
func PoolHasForkAgent(ctx context.Context, db DB, pool int64, envs []int64) (bool, error) {
	var ok bool
	err := db.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM agents WHERE pool_id = $1)
		OR EXISTS (SELECT 1 FROM agents a WHERE a.pool_id = $1 AND `+forkAllows("a.id", "coalesce($2::bigint[], '{}')")+`)`,
		pool, envs).Scan(&ok)
	return ok, err
}
