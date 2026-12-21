// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Pool is a named group of agents.
type Pool struct {
	ID          int64
	Name        string
	Description string
	AutoCreated bool
	// AllowPlainJobs lets its agents that belong to an environment take the jobs of stages that do not
	// deploy to it (ADR 0074).
	AllowPlainJobs bool
	// AllProjects: the jobs of every project may use it, else those of Projects only (ADR 0075).
	AllProjects bool
	Projects    []string
	CreatedAt   time.Time
	Agents      AgentCounts
}

// AgentCounts counts a pool's agents by state.
type AgentCounts struct {
	Idle, Busy, Offline, Disabled int
}

// agentState is the SQL for an agent's state as users see it (agent alias a): offline, disabled,
// busy or idle, in that order of precedence.
const agentState = `CASE WHEN NOT a.online THEN 'offline' WHEN NOT a.enabled THEN 'disabled'
	WHEN EXISTS (SELECT 1 FROM dispatches d WHERE d.agent_id = a.id AND d.status = 'running') THEN 'busy'
	ELSE 'idle' END`

// CreatePool inserts a pool; an existing name returns ErrConflict.
func CreatePool(ctx context.Context, db DB, name, description string, autoCreated bool) (Pool, error) {
	p := Pool{Name: name, Description: description, AutoCreated: autoCreated, AllProjects: true, Projects: []string{}}
	err := db.QueryRow(ctx, `INSERT INTO pools (name, description, auto_created) VALUES ($1, $2, $3)
		RETURNING id, created_at`, name, description, autoCreated).Scan(&p.ID, &p.CreatedAt)
	return p, conflict(err)
}

// PoolExists reports whether pool name exists, ignoring case.
func PoolExists(ctx context.Context, db DB, name string) (bool, error) {
	var ok bool
	err := db.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pools WHERE lower(name) = lower($1))", name).Scan(&ok)
	return ok, err
}

// PoolIDByName returns the id of pool name, ignoring case. ErrNotFound: no such pool.
func PoolIDByName(ctx context.Context, db DB, name string) (int64, error) {
	var id int64
	err := db.QueryRow(ctx, "SELECT id FROM pools WHERE lower(name) = lower($1)", name).Scan(&id)
	return id, one(err)
}

// ListPools returns up to limit pools with an id above after, in id order, with their agent counts.
func ListPools(ctx context.Context, db DB, after int64, limit int) ([]Pool, error) {
	rows, err := db.Query(ctx, `SELECT p.id, p.name, p.description, p.auto_created, p.allow_plain_jobs, p.all_projects,
			coalesce((SELECT array_agg(pj.name ORDER BY lower(pj.name)) FROM pool_projects pp JOIN projects pj ON pj.id = pp.project_id
				WHERE pp.pool_id = p.id), '{}'), p.created_at,
			count(*) FILTER (WHERE s.state = 'idle'), count(*) FILTER (WHERE s.state = 'busy'),
			count(*) FILTER (WHERE s.state = 'offline'), count(*) FILTER (WHERE s.state = 'disabled')
		FROM pools p LEFT JOIN (SELECT a.pool_id, `+agentState+` AS state FROM agents a) s ON s.pool_id = p.id
		WHERE p.id > $1 GROUP BY p.id ORDER BY p.id LIMIT $2`, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ps []Pool
	for rows.Next() {
		var p Pool
		c := &p.Agents
		if err := rows.Scan(&p.ID, &p.Name, &p.Description, &p.AutoCreated, &p.AllowPlainJobs, &p.AllProjects, &p.Projects, &p.CreatedAt, &c.Idle, &c.Busy, &c.Offline, &c.Disabled); err != nil {
			return nil, err
		}
		ps = append(ps, p)
	}
	return ps, rows.Err()
}

// PoolByID returns pool id as ListPools does. ErrNotFound: no such pool.
func PoolByID(ctx context.Context, db DB, id int64) (Pool, error) {
	ps, err := ListPools(ctx, db, id-1, 1)
	if err != nil {
		return Pool{}, err
	}
	if len(ps) == 0 || ps[0].ID != id {
		return Pool{}, ErrNotFound
	}
	return ps[0], nil
}

// SetPoolPlainJobs sets whether pool id allows plain jobs on the agents of an environment.
func SetPoolPlainJobs(ctx context.Context, db DB, id int64, allow bool) error {
	return affected(db.Exec(ctx, "UPDATE pools SET allow_plain_jobs = $2 WHERE id = $1", id, allow))
}

// SetPoolProjects makes pool id serve every project when all, else projects, as SetTemplateProjects
// does for a library.
func SetPoolProjects(ctx context.Context, db DB, id int64, all bool, projects []string) error {
	_, err := setProjects(ctx, db, "pools", "pool_projects", "pool_id", id, all, projects)
	return err
}

// PoolServes reports whether the jobs of project may use pool id, and returns the pool's name.
func PoolServes(ctx context.Context, db DB, id int64, project string) (name string, ok bool, err error) {
	err = db.QueryRow(ctx, `SELECT name, all_projects OR EXISTS (SELECT 1 FROM pool_projects pp JOIN projects pj ON pj.id = pp.project_id
		WHERE pp.pool_id = pools.id AND pj.name = $2) FROM pools WHERE id = $1`, id, project).Scan(&name, &ok)
	return name, ok, one(err)
}

// PoolUse is what refers to a pool: its agents with their environment resources, the live
// registration tokens whose pools name it, the tokens a delete removes, and the queued or running
// dispatches that target it.
type PoolUse struct {
	Agents    int
	Resources []PoolResource // its agents' environment resources, which go with the agents
	// Environments are its own environment resources (ADR 0067): they block every delete, forced
	// or not, until they are removed from their environments.
	Environments []PoolResource
	// Tokens are the live ones (not revoked, not expired) whose pools name it, in id order: they
	// block a plain delete.
	Tokens []string
	// DeletedTokens is every token, live or not, whose only pool it is: a delete removes them (or
	// revokes one an agent of another pool still names).
	DeletedTokens    []string
	ActiveDispatches int
}

// PoolResource is an environment resource of an agent of a pool, or of the pool itself.
type PoolResource struct {
	Project, Environment, Name string
}

// InUse reports whether anything that blocks a plain delete refers to the pool.
func (u PoolUse) InUse() bool {
	return u.Agents > 0 || len(u.Tokens) > 0 || u.ActiveDispatches > 0 || len(u.Environments) > 0
}

// LockPool returns the id and name of pool id and locks its row until tx ends, so no agent
// registers into it and no dispatch targets it meanwhile. ErrNotFound: no such pool.
func LockPool(ctx context.Context, tx pgx.Tx, id int64) (string, error) {
	var name string
	err := tx.QueryRow(ctx, "SELECT name FROM pools WHERE id = $1 FOR UPDATE", id).Scan(&name)
	return name, one(err)
}

// PoolUseOf returns what refers to pool id, named name. Tokens name pools without case.
func PoolUseOf(ctx context.Context, db DB, id int64, name string) (PoolUse, error) {
	const names = `coalesce((SELECT array_agg(name ORDER BY id) FROM registration_tokens t
		WHERE EXISTS (SELECT 1 FROM unnest(t.allowed_pools) n WHERE lower(n) = lower($1)) AND %s), '{}')`
	live := fmt.Sprintf(names, "revoked_at IS NULL AND expires_at > now()")
	only := fmt.Sprintf(names, "NOT EXISTS (SELECT 1 FROM unnest(t.allowed_pools) n WHERE lower(n) <> lower($1))")
	u := PoolUse{}
	if err := db.QueryRow(ctx, "SELECT "+live+", "+only, name).Scan(&u.Tokens, &u.DeletedTokens); err != nil {
		return u, err
	}
	err := db.QueryRow(ctx, `SELECT (SELECT count(*) FROM agents WHERE pool_id = $1),
			(SELECT count(*) FROM dispatches WHERE pool_id = $1 AND status IN ('queued', 'running'))`, id).
		Scan(&u.Agents, &u.ActiveDispatches)
	if err != nil {
		return u, err
	}
	rows, err := db.Query(ctx, `SELECT pj.name, e.name, er.name FROM environment_resources er JOIN agents a ON a.id = er.agent_id
		JOIN environments e ON e.id = er.environment_id JOIN projects pj ON pj.id = e.project_id
		WHERE a.pool_id = $1 ORDER BY pj.name, e.name, er.name`, id)
	if err != nil {
		return u, err
	}
	if u.Resources, err = pgx.CollectRows(rows, pgx.RowToStructByPos[PoolResource]); err != nil {
		return u, err
	}
	rows, err = db.Query(ctx, `SELECT pj.name, e.name, er.name FROM environment_resources er
		JOIN environments e ON e.id = er.environment_id JOIN projects pj ON pj.id = e.project_id
		WHERE er.pool_id = $1 ORDER BY pj.name, e.name`, id)
	if err != nil {
		return u, err
	}
	u.Environments, err = pgx.CollectRows(rows, pgx.RowToStructByPos[PoolResource])
	return u, err
}

// DeletePool deletes pool id, named name, which the caller locked (LockPool) and found without
// queued or running dispatches. Its agents go as DeleteAgent deletes each, so their credentials
// stop working; the pool leaves the pools of every token, and a token left with no pool is
// deleted, or revoked while an agent of another pool still names it. Finished
// dispatches keep their history without a pool (migration 0021).
func DeletePool(ctx context.Context, tx pgx.Tx, id int64, name string) error {
	rows, err := tx.Query(ctx, "SELECT id FROM agents WHERE pool_id = $1 ORDER BY id", id)
	if err != nil {
		return err
	}
	agents, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	for _, a := range agents {
		if err := DeleteAgent(ctx, tx, a); err != nil {
			return err
		}
	}
	rows, err = tx.Query(ctx, `UPDATE registration_tokens t
		SET allowed_pools = array(SELECT n FROM unnest(t.allowed_pools) n WHERE lower(n) <> lower($1))
		WHERE EXISTS (SELECT 1 FROM unnest(t.allowed_pools) n WHERE lower(n) = lower($1))
		RETURNING CASE WHEN cardinality(allowed_pools) = 0 THEN id END`, name)
	if err != nil {
		return err
	}
	emptied, err := pgx.CollectRows(rows, pgx.RowTo[*int64])
	if err != nil {
		return err
	}
	for _, t := range emptied {
		if t == nil {
			continue
		}
		// An agent of another pool that the token last registered keeps it as its owner (R18), so
		// that token is revoked instead.
		tag, err := tx.Exec(ctx, `DELETE FROM registration_tokens WHERE id = $1
			AND NOT EXISTS (SELECT 1 FROM agents WHERE registration_token_id = $1)`, *t)
		if err == nil && tag.RowsAffected() == 0 {
			_, err = tx.Exec(ctx, "UPDATE registration_tokens SET revoked_at = coalesce(revoked_at, now()) WHERE id = $1", *t)
		}
		if err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, "DELETE FROM pools WHERE id = $1", id)
	return err
}
