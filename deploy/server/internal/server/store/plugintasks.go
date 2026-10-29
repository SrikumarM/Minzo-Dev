// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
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
	if _, err := tx.Exec(ctx, "INSERT INTO plugin_task_names (task_id, name) VALUES ($1, $2) ON CONFLICT (task_id) DO NOTHING", p.ID, p.Name); err != nil {
		if errors.Is(conflict(err), ErrConflict) {
			return ErrPluginName
		}
		return err
	}
	var name string
	if err := tx.QueryRow(ctx, "SELECT name FROM plugin_task_names WHERE task_id = $1", p.ID).Scan(&name); err != nil {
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
