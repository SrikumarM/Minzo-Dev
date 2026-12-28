// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/pipeline/plan"
)

// PluginTask is one imported version of a plugin task (ADR 0029). Manifest is its task.yaml as
// JSON; ObjectKey names its bundle zip in the object store.
type PluginTask struct {
	ID         string
	Name       string
	Version    string
	Major      int
	Manifest   []byte
	ObjectKey  string
	SHA256     string
	Size       int64
	ImportedBy *int64
	ImportedAt time.Time
}

// ErrPluginName is returned by InsertPluginTask when the name belongs to another task id, or the
// id to another name.
var ErrPluginName = errors.New("plugin task name taken")

const pluginCols = `t.task_id::text, n.name, t.version, t.major, t.manifest, t.object_key, t.sha256, t.size,
	t.imported_by_user_id, t.imported_at FROM plugin_tasks t JOIN plugin_task_names n ON n.task_id = t.task_id`

func scanPluginTask(row pgx.Row) (PluginTask, error) {
	var p PluginTask
	err := row.Scan(&p.ID, &p.Name, &p.Version, &p.Major, &p.Manifest, &p.ObjectKey, &p.SHA256, &p.Size, &p.ImportedBy, &p.ImportedAt)
	return p, err
}

// PluginTaskExists reports whether version of task id is imported.
func PluginTaskExists(ctx context.Context, db DB, id, version string) (bool, error) {
	var ok bool
	err := db.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM plugin_tasks WHERE task_id = $1::uuid AND version = $2)", id, version).Scan(&ok)
	return ok, err
}

// InsertPluginTask records p, whose major, minor and patch are given. A version already imported
// returns ErrConflict; a name another id holds in any case, or an id imported under another name,
// returns ErrPluginName.
func InsertPluginTask(ctx context.Context, tx pgx.Tx, p PluginTask, minor, patch int) error {
	// The no-op update locks an existing name row, so an import waits for a delete that holds it;
	// should the delete remove the row, the insert retries and makes it anew.
	var name string
	if err := tx.QueryRow(ctx, `INSERT INTO plugin_task_names (task_id, name) VALUES ($1, $2)
		ON CONFLICT (task_id) DO UPDATE SET name = plugin_task_names.name RETURNING name`, p.ID, p.Name).Scan(&name); err != nil {
		if errors.Is(conflict(err), ErrConflict) {
			return ErrPluginName
		}
		return err
	}
	if name != p.Name {
		return ErrPluginName
	}
	_, err := tx.Exec(ctx, `INSERT INTO plugin_tasks (task_id, version, major, minor, patch, manifest, object_key, sha256, size, imported_by_user_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		p.ID, p.Version, p.Major, minor, patch, p.Manifest, p.ObjectKey, p.SHA256, p.Size, p.ImportedBy)
	return conflict(err)
}

// PluginTaskByVersion returns version of task id.
func PluginTaskByVersion(ctx context.Context, db DB, id, version string) (PluginTask, error) {
	p, err := scanPluginTask(db.QueryRow(ctx, "SELECT "+pluginCols+" WHERE t.task_id = $1::uuid AND t.version = $2", id, version))
	return p, one(err)
}

// LatestPluginTask returns the highest imported major.x.y of the plugin task called name, in any
// case.
func LatestPluginTask(ctx context.Context, db DB, name string, major int) (PluginTask, error) {
	p, err := scanPluginTask(db.QueryRow(ctx, "SELECT "+pluginCols+` WHERE lower(n.name) = lower($1) AND t.major = $2
		ORDER BY t.minor DESC, t.patch DESC LIMIT 1`, name, major))
	return p, one(err)
}

// PluginTaskVersions returns every imported version of every plugin task, highest first, keyed by
// "<id>@<major>".
func PluginTaskVersions(ctx context.Context, db DB) (map[string][]string, error) {
	rows, err := db.Query(ctx, "SELECT task_id::text || '@' || major, version FROM plugin_tasks ORDER BY task_id, major, minor DESC, patch DESC")
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	var key, version string
	_, err = pgx.ForEachRow(rows, []any{&key, &version}, func() error { out[key] = append(out[key], version); return nil })
	return out, err
}

// PluginTaskUse is a run that has not finished and pins a plugin task version that a delete would
// remove: the run itself, or one of its jobs that is queued or running.
type PluginTaskUse struct {
	RunID, Number     int64
	Pipeline, Project string
	Version           string
}

// ErrPluginTaskGone is returned by LockPluginTasks for a pinned version no longer imported.
var ErrPluginTaskGone = errors.New("a plugin task the run pins is no longer imported")

// PluginTaskPin is a plugin task version a new run's plan pins.
type PluginTaskPin struct{ ID, Name, Version string }

// PluginPins returns each plugin task version the task steps of p pin, in its jobs and deployment
// hooks, once; only the stages in only when it is not nil; nil for a nil p.
func PluginPins(p *plan.Plan, only map[string]bool) []PluginTaskPin {
	if p == nil {
		return nil
	}
	var out []PluginTaskPin
	add := func(steps []*plan.Step) {
		for _, s := range steps {
			pin := PluginTaskPin{ID: s.TaskID, Name: s.Task, Version: s.Version}
			if s.TaskID != "" && !slices.Contains(out, pin) {
				out = append(out, pin)
			}
		}
	}
	for _, st := range p.Stages {
		if only != nil && !only[st.Name] {
			continue
		}
		for _, j := range st.Jobs {
			add(j.Steps)
			if d := j.Deployment; d != nil {
				for _, h := range d.Hooks {
					add(h.Steps)
				}
			}
		}
	}
	return out
}

// LockPluginTasks key-share locks the name rows of the plugin tasks pins names, in the transaction
// that inserts the run, so DeletePluginTasks of one waits for the run and then sees it. A version
// deleted before the lock returns ErrPluginTaskGone, naming it.
func LockPluginTasks(ctx context.Context, tx pgx.Tx, pins []PluginTaskPin) error {
	if len(pins) == 0 {
		return nil
	}
	ids, versions := make([]string, len(pins)), make([]string, len(pins))
	for i, p := range pins {
		ids[i], versions[i] = p.ID, p.Version
	}
	if _, err := tx.Exec(ctx, "SELECT 1 FROM plugin_task_names WHERE task_id = ANY($1::uuid[]) ORDER BY task_id FOR KEY SHARE", ids); err != nil {
		return err
	}
	// A statement of its own: it sees a delete that committed while the lock above waited.
	var i int
	err := tx.QueryRow(ctx, `SELECT p.i FROM unnest($1::uuid[], $2::text[]) WITH ORDINALITY AS p(id, version, i)
		WHERE NOT EXISTS (SELECT 1 FROM plugin_tasks t WHERE t.task_id = p.id AND t.version = p.version) ORDER BY p.i LIMIT 1`,
		ids, versions).Scan(&i)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("%w: version %s of task %s was deleted",
		ErrPluginTaskGone, pins[i-1].Version, pins[i-1].Name)
}

// DeletePluginTasks deletes version of plugin task id, or with version "" every version, and the
// name once no version is left, so it can be imported again. The bundle objects are queued for the
// deletion sweep in the same transaction. It returns the deleted rows. ErrNotFound: no such id or
// version. ErrConflict, with use: a run that has not finished pins a version it deletes.
func DeletePluginTasks(ctx context.Context, tx pgx.Tx, id, version string) ([]PluginTask, PluginTaskUse, error) {
	var use PluginTaskUse
	var name string
	// The name row first: an import of the id, and a run creation that pins it (LockPluginTasks),
	// waits for this delete, or this delete for it; the queries below then see the run it made.
	if err := one(tx.QueryRow(ctx, "SELECT name FROM plugin_task_names WHERE task_id = $1::uuid FOR UPDATE", id).Scan(&name)); err != nil {
		return nil, use, err
	}
	rows, err := tx.Query(ctx, "SELECT "+pluginCols+" WHERE t.task_id = $1::uuid AND ($2 = '' OR t.version = $2) ORDER BY t.major, t.minor, t.patch", id, version)
	if err != nil {
		return nil, use, err
	}
	gone, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (PluginTask, error) { return scanPluginTask(r) })
	if err != nil {
		return nil, use, err
	}
	if len(gone) == 0 {
		return nil, use, ErrNotFound
	}
	// A run's plan pins id@version on every task step (stages and deployment hooks), and each queued
	// or running job's message names the bundle it downloads.
	vars := map[string]any{"id": gone[0].ID, "v": version} // the stored, lower-case id, as plans hold it
	err = tx.QueryRow(ctx, `SELECT r.id, r.number, p.name, pr.name, u.version FROM (
			SELECT r.id AS run_id, (SELECT min(x #>> '{}') FROM jsonb_path_query(r.plan, '$.** ? (@.taskId == $id && ($v == "" || @.version == $v)).version', $1) x) AS version
			FROM runs r WHERE r.status <> 'completed' AND jsonb_path_exists(r.plan, '$.** ? (@.taskId == $id && ($v == "" || @.version == $v))', $1)
			UNION ALL
			SELECT d.run_id, (SELECT min(x #>> '{}') FROM jsonb_path_query(d.message, '$.steps[*].task ? (@.id == $id && ($v == "" || @.version == $v)).version', $1) x)
			FROM dispatches d WHERE d.status <> 'finished' AND jsonb_path_exists(d.message, '$.steps[*].task ? (@.id == $id && ($v == "" || @.version == $v))', $1)
		) u JOIN runs r ON r.id = u.run_id JOIN pipelines p ON p.id = r.pipeline_id JOIN projects pr ON pr.id = p.project_id
		ORDER BY r.id LIMIT 1`, vars).Scan(&use.RunID, &use.Number, &use.Pipeline, &use.Project, &use.Version)
	switch {
	case err == nil:
		return nil, use, ErrConflict
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, use, err
	}
	// now(): a bundle is reachable only through the rows going away here, and no unfinished job
	// names it.
	if _, err := tx.Exec(ctx, `INSERT INTO object_deletions (object_key, due_at)
		SELECT object_key, now() FROM plugin_tasks WHERE task_id = $1::uuid AND ($2 = '' OR version = $2)
		ON CONFLICT (object_key) DO UPDATE SET due_at = least(object_deletions.due_at, now())`, id, version); err != nil {
		return nil, use, err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM plugin_tasks WHERE task_id = $1::uuid AND ($2 = '' OR version = $2)", id, version); err != nil {
		return nil, use, err
	}
	_, err = tx.Exec(ctx, "DELETE FROM plugin_task_names n WHERE task_id = $1::uuid AND NOT EXISTS (SELECT 1 FROM plugin_tasks t WHERE t.task_id = n.task_id)", id)
	return gone, use, err
}

// LatestPluginTasks returns the highest imported version of each major of every plugin task, by
// name and major.
func LatestPluginTasks(ctx context.Context, db DB) ([]PluginTask, error) {
	rows, err := db.Query(ctx, "SELECT DISTINCT ON (lower(n.name), t.major) "+pluginCols+`
		ORDER BY lower(n.name), t.major, t.minor DESC, t.patch DESC`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (PluginTask, error) { return scanPluginTask(r) })
}
