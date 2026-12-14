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
	ID      int64
	Project string
	Name    string
	// Position is its place in the project's delivery path, from 1 (migration 0039). Two
	// environments of a project may share one, so a reader breaks the tie on ID.
	Position int
	// Production reports that a deploy here is a production deploy. A project may have several,
	// for regional production environments.
	Production bool
	Resources  int
	CreatedBy  *int64 // its owner by plan R18; nil: none
	CreatedAt  time.Time
	// KeepReleases is how many of the newest passing releases to this environment are kept, history
	// and artifacts, past the time and count limits (ADR 0061). nil inherits (the production default
	// or the built-in 1); 0 keeps nothing beyond the other leases.
	KeepReleases *int
}

const environmentCols = `e.id, p.name, e.name, e.position, e.production,
	(SELECT count(*) FROM environment_resources r WHERE r.environment_id = e.id),
	e.created_by_user_id, e.created_at, e.keep_releases FROM environments e JOIN projects p ON p.id = e.project_id`

func scanEnvironment(row pgx.Row) (Environment, error) {
	var e Environment
	err := row.Scan(&e.ID, &e.Project, &e.Name, &e.Position, &e.Production, &e.Resources, &e.CreatedBy, &e.CreatedAt, &e.KeepReleases)
	return e, err
}

// CreateEnvironment is CreateEnvironmentBy with no creator, not production.
func CreateEnvironment(ctx context.Context, db DB, project, name string) (Environment, error) {
	return CreateEnvironmentBy(ctx, db, project, name, nil, false)
}

// CreateEnvironmentBy inserts environment name in project, created by user by (nil: no one), as a
// production environment or not. It goes last in the project's delivery path. A missing project
// returns ErrNotFound and an existing name in it ErrConflict.
func CreateEnvironmentBy(ctx context.Context, db DB, project, name string, by *int64, production bool) (Environment, error) {
	e := Environment{Project: project, Name: name, Production: production, CreatedBy: by}
	err := db.QueryRow(ctx, `INSERT INTO environments (project_id, name, created_by_user_id, production, position)
		SELECT id, $2, $3, $4, coalesce((SELECT max(position) FROM environments WHERE project_id = projects.id), 0) + 1
		FROM projects WHERE name = $1 RETURNING id, position, created_at`,
		project, name, by, production).Scan(&e.ID, &e.Position, &e.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return e, ErrNotFound
	}
	return e, conflict(err)
}

// ListEnvironments returns up to limit environments that v shows, of project ("": any), with an
// id above after, in id order. The order stays id order because the page's cursor is the id; a
// client that draws the delivery path sorts the items it got by (Position, ID).
func ListEnvironments(ctx context.Context, db DB, v Visibility, project string, after int64, limit int) ([]Environment, error) {
	where, args := v.Where("p.name", "e", OwnedEnvironmentSQL, 4)
	rows, err := db.Query(ctx, "SELECT "+environmentCols+` WHERE e.id > $1 AND ($2 = '' OR p.name = $2) AND `+where+`
		ORDER BY e.id LIMIT $3`, append([]any{after, project, limit}, args...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Environment, error) { return scanEnvironment(row) })
}

// SetEnvironmentProduction sets whether a deploy to environment id is a production deploy, and
// returns the environment as it now stands. A project may flag several, for regional production
// environments, so this never clears the flag on the project's other rows.
func SetEnvironmentProduction(ctx context.Context, db DB, id int64, production bool) (Environment, error) {
	if err := affected(db.Exec(ctx, "UPDATE environments SET production = $2 WHERE id = $1", id, production)); err != nil {
		return Environment{}, err
	}
	return EnvironmentByID(ctx, db, id)
}

// SetEnvironmentKeepReleases sets how many of the newest passing releases to environment id are
// kept (ADR 0061); nil clears the override so the environment inherits again. ErrNotFound: no such
// environment.
func SetEnvironmentKeepReleases(ctx context.Context, db DB, id int64, keep *int) error {
	return affected(db.Exec(ctx, "UPDATE environments SET keep_releases = $2 WHERE id = $1", id, keep))
}

// EnvironmentIDs returns the ids of every environment of project, in id order, whatever any
// caller's visibility shows: a reorder names the whole delivery path, so it is checked against
// all of it.
func EnvironmentIDs(ctx context.Context, db DB, project string) ([]int64, error) {
	rows, err := db.Query(ctx, `SELECT e.id FROM environments e JOIN projects p ON p.id = e.project_id
		WHERE p.name = $1 ORDER BY e.id`, project)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// SetEnvironmentOrder renumbers the environments of project from 1 in the order of ids, which the
// caller has already checked names each of them exactly once. It is one UPDATE, so no reader ever
// sees half a reorder, and since positions carry no unique constraint (migration 0039) the rows
// need no particular update order. An id of another project matches no row and is ignored, which
// is why the API refuses a list that is not the project's own.
func SetEnvironmentOrder(ctx context.Context, db DB, project string, ids []int64) error {
	return affected(db.Exec(ctx, `UPDATE environments e SET position = n.position
		FROM (SELECT id, ordinality AS position FROM unnest($2::bigint[]) WITH ORDINALITY AS t(id, ordinality)) n
		WHERE e.id = n.id AND e.project_id = (SELECT id FROM projects WHERE name = $1)`, project, ids))
}

// Deployment is one deployment job: the instances of a deployment job of one run's stage that
// targeted an environment.
type Deployment struct {
	Environment int64
	ID          int64 // the lowest id of its instances' run_jobs rows; deployments page by it
	RunID       int64
	BuildNumber string
	Message     string // the run's source_message
	Pipeline    string
	Stage       string
	Job         string
	Status      string  // completed once every instance is, else running
	Result      *string // the worst result of its instances once completed
	RequestedBy string  // the run requester's username; "": none
	StartedAt   *time.Time
	FinishedAt  *time.Time // set once completed
	Attempt     int        // the attempt of its stage; a rerun is a new deployment, the earlier one stays in the history
	// SourceBranch and SourceSHA are the run's commit; RedeployOfRunID is set for a redeploy run, whose
	// artifacts and commit are its source's.
	SourceBranch    string
	SourceSHA       string
	RedeployOfRunID *int64
	Approvers       []string // who approved the environment's approval check of the stage, by name
	Artifacts       []string // the names of the artifacts the deployment deployed: its run's, or its source's for a redeploy
}

// approversSQL and artifactsSQL are the correlated subqueries of a deployment row over run r,
// stage s and environment e.
const approversSQL = `ARRAY(SELECT u.username FROM approvals a JOIN approval_decisions ad ON ad.approval_id = a.id AND ad.decision = 'approve'
		JOIN users u ON u.id = ad.user_id WHERE a.stage_id = s.id AND a.environment_id = e.id AND a.kind = 'environment'
		AND a.status = 'approved' ORDER BY ad.created_at, u.username)`
const artifactsSQL = `ARRAY(SELECT DISTINCT x.name FROM artifacts x WHERE x.run_id = coalesce(r.redeploy_of_run_id, r.id) ORDER BY 1)`

// Deployments returns, for each environment of envs in id order, up to limit of its started
// deployments, newest (highest ID) first, with an ID below before (0: from the newest), of the
// runs that runs, the caller's runs.view visibility, shows (plan R87, R89).
// shortcut: lastDeployment and the deployments tab group run_jobs at read time, write a deployment row on job completion when the environments list p95 passes 100 ms (TD-95)
func Deployments(ctx context.Context, db DB, envs []int64, runs Visibility, before int64, limit int) ([]Deployment, error) {
	where, args := runs.Where("p.name", "r", OwnedRunSQL, 4)
	rows, err := db.Query(ctx, `SELECT e.id, d.* FROM environments e JOIN projects p ON p.id = e.project_id CROSS JOIN LATERAL (
			SELECT min(j.id) AS id, r.id AS run_id, r.build_number, r.source_message, pl.name AS pipeline, s.name AS stage,
				j.name AS job, CASE WHEN bool_and(j.status = 'completed') THEN 'completed' ELSE 'running' END AS status,
				CASE WHEN bool_and(j.status = 'completed') THEN (array_agg(j.result ORDER BY array_position(
					ARRAY['Canceled', 'Failed', 'SucceededWithIssues', 'Succeeded'], j.result) NULLS LAST))[1] END AS result,
				coalesce(u.username, '') AS requested_by, min(j.started_at) AS started_at,
				CASE WHEN bool_and(j.status = 'completed') THEN max(j.finished_at) END AS finished_at, s.attempt,
				r.source_branch, r.source_sha, r.redeploy_of_run_id, `+approversSQL+`, `+artifactsSQL+`
			FROM run_jobs j JOIN runs r ON r.id = j.run_id JOIN pipelines pl ON pl.id = r.pipeline_id AND pl.project_id = e.project_id
				JOIN run_stages s ON s.id = j.stage_id LEFT JOIN users u ON u.id = r.requested_by_user_id
			WHERE j.environment = e.name AND j.kind = 'deployment' AND j.carried_from_job_id IS NULL AND `+where+`
			GROUP BY r.id, pl.id, s.id, u.id, j.name
			HAVING bool_or(j.started_at IS NOT NULL) AND ($2::bigint = 0 OR min(j.id) < $2)
			ORDER BY 1 DESC LIMIT $3) d
		WHERE e.id = ANY($1) ORDER BY e.id, d.id DESC`, append([]any{envs, before, limit}, args...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Deployment])
}

// EnvironmentByID returns environment id.
func EnvironmentByID(ctx context.Context, db DB, id int64) (Environment, error) {
	e, err := scanEnvironment(db.QueryRow(ctx, "SELECT "+environmentCols+" WHERE e.id = $1", id))
	return e, one(err)
}

// EnvironmentExists reports whether environment name exists in project, ignoring the case of name.
func EnvironmentExists(ctx context.Context, db DB, project, name string) (bool, error) {
	var ok bool
	err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM environments e JOIN projects p ON p.id = e.project_id
		WHERE p.name = $1 AND lower(e.name) = lower($2))`, project, name).Scan(&ok)
	return ok, err
}

// LockEnvironment locks environment id until tx ends and returns it, so its resources, checks and
// in-flight deployments do not change while a delete decides whether it may proceed. ErrNotFound:
// no such environment.
func LockEnvironment(ctx context.Context, tx pgx.Tx, id int64) (Environment, error) {
	var one int
	if err := tx.QueryRow(ctx, "SELECT 1 FROM environments WHERE id = $1 FOR UPDATE", id).Scan(&one); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Environment{}, ErrNotFound
		}
		return Environment{}, err
	}
	return EnvironmentByID(ctx, tx, id)
}

// EnvironmentUse is what refers to an environment and so bears on deleting it. Resources and Checks
// are the environment's own rows, which a force delete removes (the resources' agents stay in their
// pools). The rest are references a delete may not remove: ActiveDeployments, Locked and
// WaitingStages are live deployments, and Approvals is the approval history its past deployments
// keep.
type EnvironmentUse struct {
	Resources         int
	Checks            int
	ActiveDeployments int
	Approvals         int
	WaitingStages     int
	Locked            bool
}

// EnvironmentUseOf counts what refers to environment id, named name in its project. A deployment job
// records its environment by name as text, so the active-deployment count matches on name within
// the environment's project, as the deployment history does.
func EnvironmentUseOf(ctx context.Context, db DB, id int64, name string) (EnvironmentUse, error) {
	var u EnvironmentUse
	err := db.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM environment_resources WHERE environment_id = $1),
		(SELECT count(*) FROM environment_checks WHERE environment_id = $1),
		(SELECT count(*) FROM approvals WHERE environment_id = $1),
		(SELECT count(*) FROM run_stages WHERE waiting_environment_id = $1),
		EXISTS (SELECT 1 FROM environment_locks WHERE environment_id = $1),
		(SELECT count(*) FROM run_jobs j JOIN runs r ON r.id = j.run_id JOIN pipelines pl ON pl.id = r.pipeline_id
			WHERE pl.project_id = (SELECT project_id FROM environments WHERE id = $1)
			AND j.environment = $2 AND j.kind = 'deployment' AND j.status IN ('pending', 'running'))`,
		id, name).Scan(&u.Resources, &u.Checks, &u.Approvals, &u.WaitingStages, &u.Locked, &u.ActiveDeployments)
	return u, err
}

// DeleteEnvironment deletes environment id, which the caller locked (LockEnvironment) and found
// without a live deployment or approval history (EnvironmentUseOf). Its resources are detached, so
// their agents stay in their pools, and its checks go with it. Deployment history, which run_jobs
// keep by the environment's name as text, is untouched.
func DeleteEnvironment(ctx context.Context, tx pgx.Tx, id int64) error {
	if _, err := tx.Exec(ctx, "DELETE FROM environment_resources WHERE environment_id = $1", id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM environment_checks WHERE environment_id = $1", id); err != nil {
		return err
	}
	return affected(tx.Exec(ctx, "DELETE FROM environments WHERE id = $1", id))
}

// Resource is an agent's or a pool's membership in an environment (ADR 0067). A pool resource has
// no agent: AgentID is 0, AgentState empty and Enabled false.
type Resource struct {
	ID          int64
	AgentID     int64
	Name        string
	AgentState  string
	Enabled     bool
	Tags        []string
	Environment int64
	Kind        string // "agent" or "pool"
	// A pool resource's pool, and how many agents it has and how many of them are online.
	PoolID       int64
	Pool         string
	Agents       int
	OnlineAgents int
}

const resourceCols = `r.id, coalesce(r.agent_id, 0), r.name, CASE WHEN r.agent_id IS NULL THEN '' ELSE ` + agentState + ` END,
	coalesce(a.enabled, false), r.tags, r.environment_id, CASE WHEN r.agent_id IS NULL THEN 'pool' ELSE 'agent' END,
	coalesce(r.pool_id, 0), coalesce(po.name, ''), pa.n, pa.online
	FROM environment_resources r LEFT JOIN agents a ON a.id = r.agent_id LEFT JOIN pools po ON po.id = r.pool_id
	LEFT JOIN LATERAL (SELECT count(*) AS n, count(*) FILTER (WHERE online) AS online FROM agents WHERE pool_id = r.pool_id) pa ON true`

func scanResource(row pgx.Row) (Resource, error) {
	var r Resource
	err := row.Scan(&r.ID, &r.AgentID, &r.Name, &r.AgentState, &r.Enabled, &r.Tags, &r.Environment, &r.Kind,
		&r.PoolID, &r.Pool, &r.Agents, &r.OnlineAgents)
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
// state or pool counts; the agent, or the pool's agents, stay in their pool. A pool resource's
// per-agent tags go with it.
func DeleteResource(ctx context.Context, db DB, env, id int64) (Resource, error) {
	var r Resource
	err := db.QueryRow(ctx, `DELETE FROM environment_resources WHERE environment_id = $1 AND id = $2
		RETURNING id, coalesce(agent_id, 0), name, tags, environment_id, CASE WHEN agent_id IS NULL THEN 'pool' ELSE 'agent' END,
			coalesce(pool_id, 0)`, env, id).Scan(&r.ID, &r.AgentID, &r.Name, &r.Tags, &r.Environment, &r.Kind, &r.PoolID)
	return r, one(err)
}

// Target is one agent a deployment may reach through a resource of an environment, with the
// agent's pool and flags, as a deployment snapshots its targets. An agent resource is one target;
// a pool resource is one target per agent of the pool, named after the agent, whose tags are the
// pool resource's plus that agent's own there.
type Target struct {
	ResourceID   int64
	Name         string
	Tags         []string
	AgentID      int64
	PoolID       int64
	Enabled      bool
	Online       bool
	Kind         string // "agent" or "pool": the kind of the resource
	ResourceName string // the resource's name: Name for an agent resource, the pool's for a pool resource
}

// EnvironmentTargets returns the targets of environment env in project, enabled agents or not, in
// resource id order and by agent name within a pool resource. An environment that does not exist
// has none.
func EnvironmentTargets(ctx context.Context, db DB, project, env string) ([]Target, error) {
	rows, err := db.Query(ctx, `WITH r AS (SELECT r.* FROM environment_resources r JOIN environments e ON e.id = r.environment_id
			JOIN projects p ON p.id = e.project_id WHERE p.name = $1 AND e.name = $2)
		SELECT r.id, r.name, r.tags, a.id, a.pool_id, a.enabled, a.online, 'agent', r.name
			FROM r JOIN agents a ON a.id = r.agent_id
		UNION ALL
		SELECT r.id, a.name, r.tags || coalesce(t.tags, '{}'), a.id, a.pool_id, a.enabled, a.online, 'pool', r.name
			FROM r JOIN agents a ON a.pool_id = r.pool_id
			LEFT JOIN environment_resource_agent_tags t ON t.resource_id = r.id AND t.agent_id = a.id
		ORDER BY 1, 2`, project, env)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Target])
}

// AddPoolResource adds pool to environment env as a resource named after the pool, with tags
// (ADR 0067). A missing pool or environment is ErrNotFound; the pool already there, an agent of it
// already a resource of env, or another resource of env with its name, is a Refusal of ErrConflict
// that says which.
func AddPoolResource(ctx context.Context, tx pgx.Tx, env, pool int64, tags []string) (Resource, error) {
	var name string
	var there bool
	if err := one(tx.QueryRow(ctx, `SELECT name, EXISTS (SELECT 1 FROM environment_resources WHERE environment_id = $2 AND pool_id = $1)
		FROM pools WHERE id = $1 FOR UPDATE`, pool, env).Scan(&name, &there)); err != nil {
		return Resource{}, err
	}
	// Checked first: the pool's resource also holds its name, which the insert would report instead.
	if there {
		return Resource{}, refuse(ErrConflict, "pool %q is already a resource of this environment", name)
	}
	// The pool row's lock keeps agents from registering into it meanwhile (LockPool). The claim holds
	// its agent's row FOR SHARE, so a fork dispatch claimed by one of the pool's agents either
	// commits before this resource or sees it (forkAllows).
	if _, err := tx.Exec(ctx, "SELECT 1 FROM agents WHERE pool_id = $1 FOR NO KEY UPDATE", pool); err != nil {
		return Resource{}, err
	}
	// One resource per agent and environment: Register refuses the other direction. A statement of
	// its own, after the locks, so it sees a registration that committed while this one waited.
	var vms string
	if err := tx.QueryRow(ctx, `SELECT coalesce(string_agg(a.name, ', ' ORDER BY a.name), '') FROM environment_resources r
		JOIN agents a ON a.id = r.agent_id WHERE r.environment_id = $1 AND a.pool_id = $2`, env, pool).Scan(&vms); err != nil {
		return Resource{}, err
	}
	if vms != "" {
		return Resource{}, refuse(ErrConflict, "pool %q has agents that are already resources of this environment: %s; remove them first", name, vms)
	}
	var id int64
	err := tx.QueryRow(ctx, `INSERT INTO environment_resources (environment_id, pool_id, name, tags)
		SELECT id, $2, $3, $4 FROM environments WHERE id = $1 RETURNING id`, env, pool, name, nonNil(tags)).Scan(&id)
	switch {
	case errors.Is(conflict(err), ErrConflict):
		return Resource{}, refuse(ErrConflict, "this environment already has a resource named %q", name)
	case err != nil:
		return Resource{}, one(err)
	}
	return scanResource(tx.QueryRow(ctx, "SELECT "+resourceCols+" WHERE r.id = $1", id))
}

// PoolAgent is an agent of a pool resource, with its state and its own tags in that environment.
type PoolAgent struct {
	AgentID int64
	Name    string
	State   string
	Enabled bool
	Tags    []string
}

// PoolResourceAgents returns the agents of pool resource id of environment env, by name. A
// resource that is not a pool resource of env is ErrNotFound.
func PoolResourceAgents(ctx context.Context, db DB, env, id int64) ([]PoolAgent, error) {
	var ok bool
	err := db.QueryRow(ctx, "SELECT true FROM environment_resources WHERE environment_id = $1 AND id = $2 AND pool_id IS NOT NULL",
		env, id).Scan(&ok)
	if err != nil {
		return nil, one(err)
	}
	rows, err := db.Query(ctx, `SELECT a.id, a.name, `+agentState+`, a.enabled, coalesce(t.tags, '{}')
		FROM environment_resources r JOIN agents a ON a.pool_id = r.pool_id
		LEFT JOIN environment_resource_agent_tags t ON t.resource_id = r.id AND t.agent_id = a.id
		WHERE r.id = $1 ORDER BY a.name`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[PoolAgent])
}

// SetPoolAgentTags replaces the own tags of agent in pool resource id of environment env. An agent
// that is not in the resource's pool, or a resource that is not a pool resource of env, is
// ErrNotFound.
func SetPoolAgentTags(ctx context.Context, db DB, env, id, agent int64, tags []string) error {
	return affected(db.Exec(ctx, `INSERT INTO environment_resource_agent_tags (resource_id, agent_id, tags)
		SELECT r.id, a.id, $4 FROM environment_resources r JOIN agents a ON a.pool_id = r.pool_id
		WHERE r.environment_id = $1 AND r.id = $2 AND a.id = $3
		ON CONFLICT (resource_id, agent_id) DO UPDATE SET tags = EXCLUDED.tags`, env, id, agent, nonNil(tags)))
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
