// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"
)

// FilePipeline is a pipeline a secure file permits.
type FilePipeline struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Folder string `json:"folder"`
}

// SecureFileInfo is a secure file with its properties and pipeline permissions (ADR 0076).
type SecureFileInfo struct {
	SecureFile
	Properties   map[string]string
	AllPipelines bool
	Pipelines    []FilePipeline // when not AllPipelines, by name
}

// SecureFileDetail returns secure file id with its properties and permitted pipelines.
func SecureFileDetail(ctx context.Context, db DB, id int64) (SecureFileInfo, error) {
	var i SecureFileInfo
	err := db.QueryRow(ctx, `SELECT f.id, p.name, f.name, f.size, coalesce(u.username, ''), f.uploaded_by_user_id, f.uploaded_at,
			f.properties, f.all_pipelines, coalesce((SELECT json_agg(json_build_object('id', pl.id, 'name', pl.name, 'folder', pl.folder)
				ORDER BY lower(pl.name)) FROM secure_file_pipelines sp JOIN pipelines pl ON pl.id = sp.pipeline_id
				WHERE sp.secure_file_id = f.id), '[]')
		FROM secure_files f JOIN projects p ON p.id = f.project_id LEFT JOIN users u ON u.id = f.uploaded_by_user_id
		WHERE f.id = $1`, id).Scan(&i.ID, &i.Project, &i.Name, &i.Size, &i.UploadedBy, &i.UploaderID, &i.UploadedAt,
		&i.Properties, &i.AllPipelines, &i.Pipelines)
	return i, one(err)
}

// RenameSecureFile gives secure file id a new name. ErrConflict: another file of its project has
// that name in any case.
func RenameSecureFile(ctx context.Context, db DB, id int64, name string) error {
	return conflict(affected(db.Exec(ctx, "UPDATE secure_files SET name = $2 WHERE id = $1", id, name)))
}

// SetSecureFileProperties replaces the properties of secure file id.
func SetSecureFileProperties(ctx context.Context, db DB, id int64, props map[string]string) error {
	if props == nil {
		props = map[string]string{}
	}
	return affected(db.Exec(ctx, "UPDATE secure_files SET properties = $2 WHERE id = $1", id, props))
}

// ReplaceSecureFileContent stores new sealed content of size bytes for secure file id, uploaded by
// user now; the file keeps its name, checks and permissions.
func ReplaceSecureFileContent(ctx context.Context, db DB, id, size int64, content []byte, user int64) error {
	return affected(db.Exec(ctx, `UPDATE secure_files SET size = $2, content = $3, uploaded_by_user_id = $4, uploaded_at = now()
		WHERE id = $1`, id, size, content, user))
}

// SetSecureFilePipelines makes secure file id open to every pipeline of its project, or only to
// pipelines (ids). ErrNotFound: an id is not a pipeline of the file's project.
func SetSecureFilePipelines(ctx context.Context, db DB, id int64, all bool, pipelines []int64) error {
	if all {
		pipelines = nil
	}
	pipelines = slices.Compact(slices.Sorted(slices.Values(pipelines)))
	if err := affected(db.Exec(ctx, "UPDATE secure_files SET all_pipelines = $2 WHERE id = $1", id, all)); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, "DELETE FROM secure_file_pipelines WHERE secure_file_id = $1", id); err != nil {
		return err
	}
	tag, err := db.Exec(ctx, `INSERT INTO secure_file_pipelines (secure_file_id, pipeline_id)
		SELECT f.id, pl.id FROM secure_files f JOIN pipelines pl ON pl.project_id = f.project_id
		WHERE f.id = $1 AND pl.id = ANY($2)`, id, pipelines)
	if err != nil {
		return err
	}
	if int(tag.RowsAffected()) != len(pipelines) {
		return ErrNotFound
	}
	return nil
}

// FileRules is what decides whether a run may use a secure file: its pipeline permission and its
// checks.
type FileRules struct {
	ID      int64
	Name    string
	Allowed bool // the file permits the pipeline
	Checks  []Check
}

// fileRulesCols reads FileRules of secure file f for pipeline $1.
const fileRulesCols = `f.id, f.name, f.all_pipelines OR EXISTS (SELECT 1 FROM secure_file_pipelines sp
	WHERE sp.secure_file_id = f.id AND sp.pipeline_id = $1), ` + fileChecksJSON

func scanFileRules(row pgx.Row) (FileRules, error) {
	var r FileRules
	err := row.Scan(&r.ID, &r.Name, &r.Allowed, &r.Checks)
	return r, err
}

// FileRulesOf returns the rules for pipeline of the secure files of project that refs name, each
// once, in first-named order. A ref matches a file by name in any case first, and a ref of digits
// by id when no file has that name, as JobSecureFile matches. A ref with no file is left out.
func FileRulesOf(ctx context.Context, db DB, pipeline int64, project string, refs []string) ([]FileRules, error) {
	var out []FileRules
	for _, ref := range refs {
		r, err := scanFileRules(db.QueryRow(ctx, `SELECT `+fileRulesCols+` FROM secure_files f JOIN projects p ON p.id = f.project_id
			WHERE p.name = $2 AND (lower(f.name) = lower($3) OR f.id::text = $3) ORDER BY lower(f.name) = lower($3) DESC LIMIT 1`,
			pipeline, project, ref))
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(out, func(o FileRules) bool { return o.ID == r.ID }) {
			out = append(out, r)
		}
	}
	return out, nil
}

// FileRulesByID returns the rules for pipeline of secure file id.
func FileRulesByID(ctx context.Context, db DB, pipeline, id int64) (FileRules, error) {
	r, err := scanFileRules(db.QueryRow(ctx, `SELECT `+fileRulesCols+` FROM secure_files f WHERE f.id = $2`, pipeline, id))
	return r, one(err)
}

// FileWaiters returns the runs with a stage that waits on secure file id, in id order. It locks
// the file's row first, so no stage gate starts to wait on it until db's transaction ends: a
// delete or rename that finds no waiter cannot meet one.
func FileWaiters(ctx context.Context, db DB, id int64) ([]string, error) {
	rows, err := db.Query(ctx, `WITH f AS (SELECT id FROM secure_files WHERE id = $1 FOR UPDATE)
		SELECT DISTINCT s.run_id FROM run_stages s, f WHERE s.waiting_secure_file_id = f.id ORDER BY s.run_id`, id)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = strconv.FormatInt(id, 10)
	}
	return out, err
}
