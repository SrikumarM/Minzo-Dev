// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// MaxFolders is how many folder records a project holds (ADR 0025).
const MaxFolders = 1000

// ErrFolderLimit is returned when a project already holds MaxFolders folder records.
var ErrFolderLimit = errors.New("folder limit reached")

// Folder is a record that lets an empty folder exist. A folder is a path: it also exists while a
// pipeline (pipelines.folder) uses it, with no record.
type Folder struct {
	ID        int64
	Path      string
	CreatedBy *int64
	CreatedAt time.Time
}

const folderCols = "f.id, f.path, f.created_by_user_id, f.created_at FROM pipeline_folders f JOIN projects pj ON pj.id = f.project_id"

func scanFolder(row pgx.CollectableRow) (Folder, error) {
	var f Folder
	err := row.Scan(&f.ID, &f.Path, &f.CreatedBy, &f.CreatedAt)
	return f, err
}

// ListFolders returns up to limit folder records of project that vis sees, with an id above
// after, in id order.
func ListFolders(ctx context.Context, db DB, project string, vis Visibility, after int64, limit int) ([]Folder, error) {
	where, args := vis.Where("pj.name", "f", OwnedFolderSQL, 4)
	rows, err := db.Query(ctx, "SELECT "+folderCols+" WHERE pj.name = $1 AND f.id > $2 AND "+where+" ORDER BY f.id LIMIT $3",
		append([]any{project, after, limit}, args...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanFolder)
}

// FolderByPath returns the record of project at path, in any case. ErrNotFound: none.
func FolderByPath(ctx context.Context, db DB, project, path string) (Folder, error) {
	rows, err := db.Query(ctx, "SELECT "+folderCols+" WHERE pj.name = $1 AND lower(f.path) = lower($2)", project, path)
	if err != nil {
		return Folder{}, err
	}
	f, err := pgx.CollectOneRow(rows, scanFolder)
	return f, one(err)
}

// CreateFolder stores path, in the spelling CanonicalFolder gives, for project and user by (0: none). It
// locks the project row, so folder creates run one after another and the count holds.
// ErrNotFound: no such project. ErrConflict: the path exists in any case. ErrFolderLimit.
func CreateFolder(ctx context.Context, tx pgx.Tx, project, path string, by int64) (Folder, error) {
	var pid int64
	if err := tx.QueryRow(ctx, "SELECT id FROM projects WHERE name = $1 FOR NO KEY UPDATE", project).Scan(&pid); err != nil {
		return Folder{}, one(err)
	}
	var n int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM pipeline_folders WHERE project_id = $1", pid).Scan(&n); err != nil {
		return Folder{}, err
	}
	if n >= MaxFolders {
		return Folder{}, ErrFolderLimit
	}
	path, err := CanonicalFolder(ctx, tx, project, path)
	if err != nil {
		return Folder{}, err
	}
	f := Folder{Path: path}
	err = tx.QueryRow(ctx, `INSERT INTO pipeline_folders (project_id, path, created_by_user_id) VALUES ($1, $2, nullif($3::bigint, 0))
		RETURNING id, created_by_user_id, created_at`, pid, path, by).Scan(&f.ID, &f.CreatedBy, &f.CreatedAt)
	return f, conflict(err)
}

// FolderInUse reports whether a pipeline or another folder record is in the folder path or below
// it. It compares without case and treats path as text, not as a pattern.
func FolderInUse(ctx context.Context, db DB, project, path string) (bool, error) {
	var in bool
	err := db.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pipelines p JOIN projects pj ON pj.id = p.project_id
			WHERE pj.name = $1 AND (lower(p.folder) = lower($2) OR starts_with(lower(p.folder), lower($2) || '/')))
		OR EXISTS (SELECT FROM pipeline_folders f JOIN projects pj ON pj.id = f.project_id
			WHERE pj.name = $1 AND starts_with(lower(f.path), lower($2) || '/'))`, project, path).Scan(&in)
	return in, err
}

// DeleteFolder removes record id. ErrNotFound: none.
func DeleteFolder(ctx context.Context, db DB, id int64) error {
	return affected(db.Exec(ctx, "DELETE FROM pipeline_folders WHERE id = $1", id))
}

// RenameFolder changes the last segment of folder path to name, so the new path is its parent plus
// name: a rename, never a move into another folder, which rules out moving a folder into its own
// subtree. It cascades to the records and the pipelines at or below the path, in the project row's
// lock so a concurrent create cannot race it (TD-122). Matching ignores case and treats the path as
// text, not a pattern, like FolderInUse. ErrNotFound: no record, pipeline or descendant record at
// path. ErrConflict: a record or pipeline already sits at or below the new path, unless the rename
// only respells the same path in another case. Returns the new path.
func RenameFolder(ctx context.Context, tx pgx.Tx, project, path, name string) (string, error) {
	var pid int64
	if err := tx.QueryRow(ctx, "SELECT id FROM projects WHERE name = $1 FOR NO KEY UPDATE", project).Scan(&pid); err != nil {
		return "", one(err)
	}
	newPath := name
	if i := strings.LastIndex(path, "/"); i >= 0 {
		newPath = path[:i+1] + name
	}
	// The folder must exist: a record at the path, or a pipeline or a descendant record at or below it.
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT
			EXISTS (SELECT FROM pipeline_folders WHERE project_id = $1 AND lower(path) = lower($2))
			OR EXISTS (SELECT FROM pipelines WHERE project_id = $1 AND (lower(folder) = lower($2) OR starts_with(lower(folder), lower($2) || '/')))
			OR EXISTS (SELECT FROM pipeline_folders WHERE project_id = $1 AND starts_with(lower(path), lower($2) || '/'))`,
		pid, path).Scan(&exists); err != nil {
		return "", err
	}
	if !exists {
		return "", ErrNotFound
	}
	// Unless this only respells the path (same path ignoring case), nothing may already sit at or
	// below the new path. The '/' guard keeps a sibling with a shared prefix (web vs webapp) clear.
	if !strings.EqualFold(path, newPath) {
		var clash bool
		if err := tx.QueryRow(ctx, `SELECT
				EXISTS (SELECT FROM pipeline_folders WHERE project_id = $1 AND (lower(path) = lower($2) OR starts_with(lower(path), lower($2) || '/')))
				OR EXISTS (SELECT FROM pipelines WHERE project_id = $1 AND (lower(folder) = lower($2) OR starts_with(lower(folder), lower($2) || '/')))`,
			pid, newPath).Scan(&clash); err != nil {
			return "", err
		}
		if clash {
			return "", ErrConflict
		}
	}
	// Cascade. length(path) is the byte length; nameRule allows ASCII only, so it is the character
	// count too, and substr(col, length(path)+1) keeps the '/' and the rest after the renamed prefix.
	for _, q := range []string{
		`UPDATE pipeline_folders SET path = $2 WHERE project_id = $1 AND lower(path) = lower($3)`,
		`UPDATE pipeline_folders SET path = $2 || substr(path, length($3) + 1) WHERE project_id = $1 AND starts_with(lower(path), lower($3) || '/')`,
		`UPDATE pipelines SET folder = $2 WHERE project_id = $1 AND lower(folder) = lower($3)`,
		`UPDATE pipelines SET folder = $2 || substr(folder, length($3) + 1) WHERE project_id = $1 AND starts_with(lower(folder), lower($3) || '/')`,
	} {
		if _, err := tx.Exec(ctx, q, pid, newPath, path); err != nil {
			return "", err
		}
	}
	return newPath, nil
}

// CanonicalFolder returns folder with each segment in the first spelling the project uses for
// that path without case: its folder records first, then the folders of its pipelines. A segment
// with no such path stays as typed (ADR 0025).
// shortcut: only folder creates are serialized, so two requests that race in different cases, such as a
// pipeline create and a folder create, can store both spellings; add a project-wide advisory lock when
// seen (TD-122).
func CanonicalFolder(ctx context.Context, db DB, project, folder string) (string, error) {
	if folder == "" {
		return "", nil
	}
	rows, err := db.Query(ctx, `SELECT path FROM (
			SELECT f.path, 0 AS k, f.id FROM pipeline_folders f JOIN projects pj ON pj.id = f.project_id WHERE pj.name = $1
			UNION ALL
			SELECT p.folder, 1, min(p.id) FROM pipelines p JOIN projects pj ON pj.id = p.project_id
			WHERE pj.name = $1 AND p.folder <> '' GROUP BY p.folder) x ORDER BY k, id`, project)
	if err != nil {
		return "", err
	}
	known, err := pgx.CollectRows(rows, pgx.RowTo[string])
	return canonicalPath(known, folder), err
}

// canonicalPath spells each segment of folder as its first match without case in known, by path
// prefix, so Web/Frontend and web/other share the node Web.
func canonicalPath(known []string, folder string) string {
	first := map[string]string{}
	for _, k := range known {
		segs := strings.Split(k, "/")
		for i, s := range segs {
			if key := strings.ToLower(strings.Join(segs[:i+1], "/")); first[key] == "" {
				first[key] = s
			}
		}
	}
	segs := strings.Split(folder, "/")
	for i := range segs {
		if s := first[strings.ToLower(strings.Join(segs[:i+1], "/"))]; s != "" {
			segs[i] = s
		}
	}
	return strings.Join(segs, "/")
}
