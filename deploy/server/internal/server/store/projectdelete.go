// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// ProjectUse is what a project holds, for its delete preview and for the decision itself. Every
// count is what a force delete destroys; the three Active* fields block it even with force.
type ProjectUse struct {
	Pipelines, Runs, Environments, Connections     int
	VariableGroups, SecureFiles, Folders, Channels int
	ArtifactBytes, CacheBytes                      int64
	RoleUsers                                      int      // users holding a role in this project
	OnlyHereUsers                                  []string // of those, the ones left with no role at all
	Resources                                      []ProjectResource
	Libraries                                      int      // template libraries applied to it (CASCADE; listed so the preview says so)
	SyncConnections                                []string // libraries whose git sync reads a connection of this project
	SSOMappings                                    int      // oidc_providers.group_roles entries naming it
	ActiveRuns, DownstreamActive, Finishing        int
}

// ProjectResource is an environment resource of a project: an agent, or a pool (Agent empty),
// attached to one of its environments, which the delete detaches. It is the mirror of PoolResource, which names the
// project environments a pool delete empties.
type ProjectResource struct{ Environment, Agent, Pool, Name string }

// InUse reports whether the project holds anything a plain delete would destroy.
func (u ProjectUse) InUse() bool {
	return u.Pipelines > 0 || u.Runs > 0 || u.Environments > 0 || u.Connections > 0 || u.VariableGroups > 0 ||
		u.SecureFiles > 0 || u.Folders > 0 || u.Channels > 0 || u.RoleUsers > 0 || u.Libraries > 0 ||
		len(u.Resources) > 0 || len(u.SyncConnections) > 0 || u.SSOMappings > 0
}

// Blocked reports whether the delete is refused however it is asked: a run has not finished, a run
// elsewhere still reads the project's artifacts, or a run_finished event of it is not handled yet.
func (u ProjectUse) Blocked() bool {
	return u.ActiveRuns > 0 || u.DownstreamActive > 0 || u.Finishing > 0
}

// ProjectNameByID returns the stored spelling of project id. ErrNotFound: no such project.
func ProjectNameByID(ctx context.Context, db DB, id int64) (string, error) {
	var name string
	err := db.QueryRow(ctx, "SELECT name FROM projects WHERE id = $1", id).Scan(&name)
	return name, one(err)
}

// LockProject returns the name of project id and locks its row until tx ends, so nothing new is
// created in it meanwhile: a connection, environment, pipeline, folder, channel, variable group,
// secure file or role assignment all take a share lock on the project row through their foreign
// key. ErrNotFound: no such project.
func LockProject(ctx context.Context, tx pgx.Tx, id int64) (string, error) {
	var name string
	err := tx.QueryRow(ctx, "SELECT name FROM projects WHERE id = $1 FOR UPDATE", id).Scan(&name)
	return name, one(err)
}

// LockProjectRuns locks the rows of the project's pipelines and of their runs until tx ends. The
// project row's own lock does not reach runs, which name a pipeline and not the project, so without
// this a run queued after ProjectUseOf read ActiveRuns = 0 would be deleted while it is executing.
// Take it after LockProject and before ProjectUseOf, as the pipeline delete takes LockPipelineRuns.
func LockProjectRuns(ctx context.Context, tx pgx.Tx, id int64) error {
	if _, err := tx.Exec(ctx, "SELECT id FROM pipelines WHERE project_id = $1 ORDER BY id FOR UPDATE", id); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `SELECT r.id FROM runs r JOIN pipelines p ON p.id = r.pipeline_id
		WHERE p.project_id = $1 ORDER BY r.id FOR UPDATE OF r`, id)
	return err
}

// projectRuns is the SQL set of the ids of every run of project $1, for downstreamActive and
// finishing: a run of the project is not downstream of itself, so only other projects' runs block.
const projectRuns = `(SELECT r.id FROM runs r JOIN pipelines p ON p.id = r.pipeline_id WHERE p.project_id = $1)`

// ProjectUseOf returns what project id, named name, holds. It takes a DB so the preview reads it
// outside a transaction and the delete reads it again inside one, under the locks, as PoolUseOf
// does.
func ProjectUseOf(ctx context.Context, db DB, id int64, name string) (ProjectUse, error) {
	u := ProjectUse{}
	err := db.QueryRow(ctx, `SELECT (SELECT count(*) FROM pipelines WHERE project_id = $1),
			(SELECT count(*) FROM environments WHERE project_id = $1),
			(SELECT count(*) FROM connections WHERE project_id = $1),
			(SELECT count(*) FROM variable_groups WHERE project_id = $1),
			(SELECT count(*) FROM secure_files WHERE project_id = $1),
			(SELECT count(*) FROM pipeline_folders WHERE project_id = $1),
			(SELECT count(*) FROM notification_channels WHERE project_id = $1),
			(SELECT count(DISTINCT user_id) FROM user_roles WHERE project_id = $1),
			(SELECT count(*) FROM template_library_projects WHERE project_id = $1),
			(SELECT count(*) FROM oidc_providers p, jsonb_array_elements(p.group_roles) g
				WHERE lower(coalesce(g ->> 'project', '')) = lower($2))`, id, name).
		Scan(&u.Pipelines, &u.Environments, &u.Connections, &u.VariableGroups, &u.SecureFiles, &u.Folders, &u.Channels,
			&u.RoleUsers, &u.Libraries, &u.SSOMappings)
	if err != nil {
		return u, err
	}
	err = db.QueryRow(ctx, `SELECT (SELECT count(*) FROM runs r JOIN pipelines p ON p.id = r.pipeline_id
				WHERE p.project_id = $1 AND r.status <> 'completed'),
			`+downstreamActive(projectRuns)+`, `+finishing(projectRuns), id).
		Scan(&u.ActiveRuns, &u.DownstreamActive, &u.Finishing)
	if err != nil {
		return u, err
	}
	// The run count and the byte totals come from the retention screen's reader, at All, so the
	// preview and that screen never disagree about what a project stores.
	storage, err := ProjectStorage(ctx, db, id, Visibility{Global: "all"})
	if err != nil {
		return u, err
	}
	for _, p := range storage {
		u.Runs += int(p.Runs)
		u.ArtifactBytes += p.ArtifactBytes
		u.CacheBytes += p.CacheBytes
	}
	// A global role is a user_roles row with no project, so the "has another role" test must treat
	// NULL as another role: project_id <> $1 is NULL there, which would hide the global holder.
	rows, err := db.Query(ctx, `SELECT DISTINCT u.username FROM user_roles ur JOIN users u ON u.id = ur.user_id
		WHERE ur.project_id = $1 AND NOT EXISTS (SELECT 1 FROM user_roles o
			WHERE o.user_id = ur.user_id AND o.project_id IS DISTINCT FROM $1::bigint)
		ORDER BY u.username`, id)
	if err != nil {
		return u, err
	}
	if u.OnlyHereUsers, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
		return u, err
	}
	rows, err = db.Query(ctx, `SELECT l.name FROM template_libraries l JOIN connections c ON c.id = l.sync_connection_id
		WHERE c.project_id = $1 ORDER BY l.name`, id)
	if err != nil {
		return u, err
	}
	if u.SyncConnections, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
		return u, err
	}
	rows, err = db.Query(ctx, `SELECT e.name, coalesce(a.name, ''), coalesce(po.name, ''), er.name FROM environment_resources er
		LEFT JOIN agents a ON a.id = er.agent_id LEFT JOIN pools po ON po.id = er.pool_id JOIN environments e ON e.id = er.environment_id
		WHERE e.project_id = $1 ORDER BY e.name, a.name, er.name`, id)
	if err != nil {
		return u, err
	}
	u.Resources, err = pgx.CollectRows(rows, pgx.RowToStructByPos[ProjectResource])
	return u, err
}

// DeleteProject empties project id, named name, and deletes it. The caller holds its row lock and
// its runs' (LockProject, LockProjectRuns) and has seen nothing that blocks the delete
// (ProjectUse.Blocked). Order matters: every child is deleted before its parent, because only two
// of the ten foreign keys into projects cascade (retention_policies and template_library_projects,
// which go with the row at the end).
//
// shortcut: one transaction deletes every run of every pipeline in the project, which multiplies
// TD-229 by the pipeline count; delete pipeline by pipeline in its own transaction if a real
// project ever times out here.
func DeleteProject(ctx context.Context, tx pgx.Tx, id int64, name string) error {
	rows, err := tx.Query(ctx, "SELECT id FROM pipelines WHERE project_id = $1 ORDER BY id", id)
	if err != nil {
		return err
	}
	pipelines, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	// Each pipeline goes as a forced pipeline delete: its runs with their logs, artifacts, test
	// results and deployment history, then its cache entries, rules, counters and schedule state,
	// with every stored object queued for the retention sweeper. Nothing here is project-specific.
	for _, p := range pipelines {
		if err := ForceDeletePipeline(ctx, tx, p); err != nil {
			return err
		}
	}
	// Folders only after the pipelines: a folder with a pipeline in it is in use.
	if _, err := tx.Exec(ctx, "DELETE FROM pipeline_folders WHERE project_id = $1", id); err != nil {
		return err
	}
	rows, err = tx.Query(ctx, "SELECT id FROM connections WHERE project_id = $1 ORDER BY id", id)
	if err != nil {
		return err
	}
	connections, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	// Connections take their repositories, webhook deliveries and git status outbox with them, and
	// a template library that syncs from one loses its sync (SET NULL). DeleteConnection refuses a
	// connection whose repositories a pipeline or a repository trigger still names; that cannot
	// happen here, because both only ever reach a connection of their own project and every
	// pipeline of this one is already gone, so an ErrConflict is a bug and not a user error.
	for _, c := range connections {
		if err := DeleteConnection(ctx, tx, c); err != nil {
			return err
		}
	}
	if err := SyncPollSet(ctx, tx); err != nil {
		return err
	}
	const envs = "(SELECT id FROM environments WHERE project_id = $1)"
	for _, q := range []string{
		// Environment children: the approvals and waiting stages that name an environment went with
		// the runs above, and a run only ever reaches an environment of its own project.
		"DELETE FROM environment_checks WHERE environment_id IN " + envs,
		"DELETE FROM environment_resources WHERE environment_id IN " + envs,
		"DELETE FROM environment_locks WHERE environment_id IN " + envs,
		"DELETE FROM environments WHERE project_id = $1",
		"DELETE FROM variable_groups WHERE project_id = $1",
		"DELETE FROM secure_files WHERE project_id = $1",
		// Only the project's channels: a channel with no project is someone's personal one.
		"DELETE FROM notification_channels WHERE project_id = $1",
		"DELETE FROM user_roles WHERE project_id = $1",
	} {
		if _, err := tx.Exec(ctx, q, id); err != nil {
			return err
		}
	}
	// A registration token's environment targets are "project/environment" text with no foreign
	// key, so they survive the project. They are not harmless: a project of the same name can be
	// created again (names are only unique while they exist), and the token would then register
	// agents into the new project's environments. DeletePool strips allowed_pools for the same
	// reason, but it revokes a token it empties of pools, and this does not need to: an empty
	// environment list joins no environment (resolveEnvironment refuses every name, agents.go), so
	// emptying the list grants nothing, and the token's pools still decide where its agents land.
	if _, err := tx.Exec(ctx, `UPDATE registration_tokens
		SET allowed_environments = array(SELECT x FROM unnest(allowed_environments) x WHERE lower(split_part(x, '/', 1)) <> lower($1))
		WHERE EXISTS (SELECT 1 FROM unnest(allowed_environments) x WHERE lower(split_part(x, '/', 1)) = lower($1))`, name); err != nil {
		return err
	}
	// A group mapping naming the project would otherwise sit in the provider for good, granting a
	// role in a project that no longer exists; nothing else ever cleans it. Names are unique
	// ignoring case, so matching without case can only reach this project, and it also catches a
	// mapping stored before the save canonicalised its spelling. jsonb_agg of no rows is NULL and
	// the column is NOT NULL, hence the coalesce.
	const named = `(SELECT 1 FROM jsonb_array_elements(group_roles) g WHERE lower(coalesce(g ->> 'project', '')) = lower($1))`
	if _, err := tx.Exec(ctx, `UPDATE oidc_providers SET group_roles = coalesce((SELECT jsonb_agg(g)
			FROM jsonb_array_elements(group_roles) g WHERE lower(coalesce(g ->> 'project', '')) <> lower($1)), '[]'::jsonb)
		WHERE EXISTS `+named, name); err != nil {
		return err
	}
	// retention_policies and template_library_projects cascade from here.
	_, err = tx.Exec(ctx, "DELETE FROM projects WHERE id = $1", id)
	return err
}
