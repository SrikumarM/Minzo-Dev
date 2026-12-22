// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// GroupVariable is one variable of a variable group as the API shows it: a secret has no Value
// here, its value is in the group's sealed Secrets (ADR 0019).
type GroupVariable struct {
	Value    *string `json:"value,omitempty"`
	IsSecret bool    `json:"isSecret"`
}

// VariableGroup is a variable group of a project. Secrets is the sealed JSON object {name: value}
// of its secret variables, nil when it has none; the store never sees them in plain text.
type VariableGroup struct {
	ID        int64
	Project   string
	Name      string
	Variables map[string]GroupVariable
	Secrets   []byte
	CreatedBy *int64 // its owner by plan R18; nil: none
	CreatedAt time.Time
}

const groupCols = `g.id, p.name, g.name, g.variables, g.secrets, g.created_by_user_id, g.created_at
	FROM variable_groups g JOIN projects p ON p.id = g.project_id`

func scanGroup(row pgx.Row) (VariableGroup, error) {
	var g VariableGroup
	err := row.Scan(&g.ID, &g.Project, &g.Name, &g.Variables, &g.Secrets, &g.CreatedBy, &g.CreatedAt)
	return g, err
}

// CreateVariableGroup inserts g in project g.Project, created by g.CreatedBy. A missing project returns ErrNotFound and a
// name taken in it, in any case, ErrConflict.
func CreateVariableGroup(ctx context.Context, db DB, g VariableGroup) (VariableGroup, error) {
	err := db.QueryRow(ctx, `INSERT INTO variable_groups (project_id, name, variables, secrets, created_by_user_id)
		SELECT id, $2, $3, $4, $5 FROM projects WHERE name = $1 RETURNING id, created_at`,
		g.Project, g.Name, g.Variables, g.Secrets, g.CreatedBy).Scan(&g.ID, &g.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return g, ErrNotFound
	}
	return g, conflict(err)
}

// VariableGroupByID returns variable group id.
func VariableGroupByID(ctx context.Context, db DB, id int64) (VariableGroup, error) {
	g, err := scanGroup(db.QueryRow(ctx, "SELECT "+groupCols+" WHERE g.id = $1", id))
	return g, one(err)
}

// LockVariableGroup returns variable group id and locks its row until tx ends, so an update made
// from its stored secrets cannot undo another update that committed meanwhile.
func LockVariableGroup(ctx context.Context, tx pgx.Tx, id int64) (VariableGroup, error) {
	g, err := scanGroup(tx.QueryRow(ctx, "SELECT "+groupCols+" WHERE g.id = $1 FOR UPDATE OF g", id))
	return g, one(err)
}

// ListVariableGroups returns up to limit variable groups that v shows with an id above after, in
// id order.
func ListVariableGroups(ctx context.Context, db DB, v Visibility, after int64, limit int) ([]VariableGroup, error) {
	where, args := v.Where("p.name", "g", OwnedVariableGroupSQL, 3)
	rows, err := db.Query(ctx, "SELECT "+groupCols+` WHERE g.id > $1 AND `+where+` ORDER BY g.id LIMIT $2`,
		append([]any{after, limit}, args...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (VariableGroup, error) { return scanGroup(r) })
}

// GroupVariables returns the variables of the groups of project that names names, by lower-case
// group name; a missing group has no entry. It never reads a group's secrets (KTD4).
func GroupVariables(ctx context.Context, db DB, project string, names []string) (map[string]map[string]GroupVariable, error) {
	out := map[string]map[string]GroupVariable{}
	if len(names) == 0 {
		return out, nil
	}
	rows, err := db.Query(ctx, `SELECT lower(g.name), g.variables FROM variable_groups g JOIN projects p ON p.id = g.project_id
		WHERE p.name = $1 AND lower(g.name) IN (SELECT lower(n) FROM unnest($2::text[]) n)`, project, names)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var vars map[string]GroupVariable
		if err := rows.Scan(&name, &vars); err != nil {
			return nil, err
		}
		out[name] = vars
	}
	return out, rows.Err()
}

// SealedSources are the sealed secrets of the groups of a dispatch's project, by lower-case group
// name (nil: the group has no secret), and the sealed variables of its run, by dispatch, step
// name and lower-case name.
type SealedSources struct {
	Groups map[string][]byte
	Vars   map[SecretRef][]byte
}

// SecretSources reads, in one statement, the sealed secrets of the groups of the project of
// dispatch's run and the sealed variables of that run. A non-nil refs limits them to the groups
// and secret outputs refs names (the claim, KTD8); nil reads them all (the pass-2 masker, KTD9).
func SecretSources(ctx context.Context, db DB, dispatch int64, refs map[string]SecretRef) (SealedSources, error) {
	var groups, steps, names []string
	var ids []int64
	if refs != nil {
		groups, steps, names, ids = []string{}, []string{}, []string{}, []int64{}
		for _, r := range refs {
			if r.Group != "" {
				groups = append(groups, strings.ToLower(r.Group))
			} else {
				ids, steps, names = append(ids, r.Dispatch), append(steps, r.Step), append(names, r.Name)
			}
		}
	}
	rows, err := db.Query(ctx, `SELECT lower(g.name), 0, '', '', g.secrets FROM dispatches d JOIN runs r ON r.id = d.run_id
			JOIN pipelines p ON p.id = r.pipeline_id JOIN variable_groups g ON g.project_id = p.project_id
			WHERE d.id = $1 AND ($2::text[] IS NULL OR lower(g.name) = ANY($2))
		UNION ALL
		SELECT NULL, v.dispatch_id, v.step_name, v.name, v.sealed FROM dispatches d JOIN run_variables v ON v.run_id = d.run_id
			WHERE d.id = $1 AND ($3::bigint[] IS NULL OR v.is_output
				AND (v.dispatch_id, v.step_name, v.name) IN (SELECT * FROM unnest($3::bigint[], $4::text[], $5::text[])))`,
		dispatch, groups, ids, steps, names)
	if err != nil {
		return SealedSources{}, err
	}
	defer rows.Close()
	out := SealedSources{Groups: map[string][]byte{}, Vars: map[SecretRef][]byte{}}
	for rows.Next() {
		var group *string
		var v SecretRef
		var sealed []byte
		if err := rows.Scan(&group, &v.Dispatch, &v.Step, &v.Name, &sealed); err != nil {
			return out, err
		}
		if group != nil {
			out.Groups[*group] = sealed
		} else {
			out.Vars[v] = sealed
		}
	}
	return out, rows.Err()
}

// UpdateVariableGroup writes the variables and sealed secrets of variable group g.ID.
func UpdateVariableGroup(ctx context.Context, db DB, g VariableGroup) error {
	return affected(db.Exec(ctx, "UPDATE variable_groups SET variables = $2, secrets = $3 WHERE id = $1", g.ID, g.Variables, g.Secrets))
}

// DeleteVariableGroup deletes variable group id, even while pipelines name it (R7).
func DeleteVariableGroup(ctx context.Context, db DB, id int64) error {
	return affected(db.Exec(ctx, "DELETE FROM variable_groups WHERE id = $1", id))
}

// SecureFile is the metadata of a secure file of a project. Content is sealed and set only on
// create; no read returns it.
type SecureFile struct {
	ID         int64
	Project    string
	Name       string
	Size       int64
	Content    []byte
	UploadedBy string // the uploader's username, "" once the user is gone
	UploaderID *int64 // its owner by plan R18; nil: none
	UploadedAt time.Time
}

const secureFileCols = `f.id, p.name, f.name, f.size, coalesce(u.username, ''), f.uploaded_by_user_id, f.uploaded_at
	FROM secure_files f JOIN projects p ON p.id = f.project_id LEFT JOIN users u ON u.id = f.uploaded_by_user_id`

func scanSecureFile(row pgx.Row) (SecureFile, error) {
	var f SecureFile
	err := row.Scan(&f.ID, &f.Project, &f.Name, &f.Size, &f.UploadedBy, &f.UploaderID, &f.UploadedAt)
	return f, err
}

// CreateSecureFile inserts f in project f.Project, uploaded by user. A missing project returns
// ErrNotFound and a name taken in it, in any case, ErrConflict.
func CreateSecureFile(ctx context.Context, db DB, f SecureFile, user int64) (SecureFile, error) {
	err := db.QueryRow(ctx, `INSERT INTO secure_files (project_id, name, size, content, uploaded_by_user_id)
		SELECT id, $2, $3, $4, $5 FROM projects WHERE name = $1 RETURNING id, uploaded_at`,
		f.Project, f.Name, f.Size, f.Content, user).Scan(&f.ID, &f.UploadedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return f, ErrNotFound
	}
	return f, conflict(err)
}

// SecureFileByID returns the metadata of secure file id.
func SecureFileByID(ctx context.Context, db DB, id int64) (SecureFile, error) {
	f, err := scanSecureFile(db.QueryRow(ctx, "SELECT "+secureFileCols+" WHERE f.id = $1", id))
	return f, one(err)
}

// ListSecureFiles returns the metadata of up to limit secure files that v shows with an id above
// after, in id order.
func ListSecureFiles(ctx context.Context, db DB, v Visibility, after int64, limit int) ([]SecureFile, error) {
	where, args := v.Where("p.name", "f", OwnedSecureFileSQL, 3)
	rows, err := db.Query(ctx, "SELECT "+secureFileCols+` WHERE f.id > $1 AND `+where+` ORDER BY f.id LIMIT $2`,
		append([]any{after, limit}, args...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (SecureFile, error) { return scanSecureFile(r) })
}

// JobSecureFile returns the secure file ref names, with its sealed content, behind the job
// gate of k (R18, KTD10). ref matches a file by name in any case first; a ref of digits matches
// by id only when no file has that name (R27, KTD14). The file must belong to the project of the
// dispatch's run, the run must not be a fork's, and the secureFile input of a SecureFileDownload
// step, the sshKeySecureFile input of an SshKeySetup step, the apksignerKeystoreFile input of an
// ApkSign step, the certSecureFile input of an InstallSigningCertificate step or the
// provProfileSecureFile input of an InstallProvisioningProfile step, or an input a plugin task step
// types secureFile (ADR 0029), of the stored message must equal ref in any case; otherwise
// content is nil. ErrNotFound:
// the gate refused k.
func JobSecureFile(ctx context.Context, db DB, k JobKey, ref string) (file JobFile, err error) {
	var id *int64
	var n *string
	err = db.QueryRow(ctx, `WITH `+jobGate+`
		SELECT f.id, f.name, f.content, coalesce(p.id, 0), coalesce(j.stage_id, 0), coalesce(r.source_branch, '')
			FROM auth JOIN dispatches d ON d.id = auth.id LEFT JOIN run_jobs j ON j.id = d.job_id
			LEFT JOIN (runs r JOIN pipelines p ON p.id = r.pipeline_id)
			ON r.id = auth.run_id AND d.fork_environments IS NULL AND EXISTS (
				SELECT 1 FROM jsonb_array_elements(CASE jsonb_typeof(d.message -> 'steps') WHEN 'array' THEN d.message -> 'steps' END) s
				WHERE s #>> '{task,name}' = 'SecureFileDownload' AND lower(s #>> '{inputs,secureFile}') = lower($4)
					OR s #>> '{task,name}' = 'SshKeySetup' AND lower(s #>> '{inputs,sshKeySecureFile}') = lower($4)
					OR s #>> '{task,name}' = 'ApkSign' AND lower(s #>> '{inputs,apksignerKeystoreFile}') = lower($4)
					OR s #>> '{task,name}' = 'InstallSigningCertificate' AND lower(s #>> '{inputs,certSecureFile}') = lower($4)
					OR s #>> '{task,name}' = 'InstallProvisioningProfile' AND lower(s #>> '{inputs,provProfileSecureFile}') = lower($4)
					OR EXISTS (SELECT 1 FROM jsonb_each_text(CASE jsonb_typeof(s #> '{task,inputTypes}') WHEN 'object' THEN s #> '{task,inputTypes}' END) t
						WHERE t.value = 'secureFile' AND lower(s -> 'inputs' ->> t.key) = lower($4)))
			LEFT JOIN LATERAL (SELECT f.id, f.name, f.content FROM secure_files f
				WHERE f.project_id = p.project_id AND (lower(f.name) = lower($4) OR f.id::text = $4)
				ORDER BY lower(f.name) = lower($4) DESC LIMIT 1) f ON true`,
		k.Dispatch, k.Agent, k.TokenHash, ref).Scan(&id, &n, &file.Content, &file.Pipeline, &file.Stage, &file.Branch)
	if id != nil {
		file.ID, file.Name = *id, *n
	}
	return file, one(err)
}

// JobFile is what JobSecureFile found: the file (ID 0 and Content nil: none the job may ask for),
// and the pipeline, stage and source branch of the job's run, which its checks judge.
type JobFile struct {
	ID       int64
	Name     string
	Content  []byte
	Pipeline int64
	Stage    int64
	Branch   string
}

// DeleteSecureFile deletes secure file id, which no stage waits on (FileWaiters), with its checks and
// pipeline permissions. Its pending approvals are canceled; its approval history keeps its name.
func DeleteSecureFile(ctx context.Context, db DB, id int64) error {
	if _, err := db.Exec(ctx, "UPDATE approvals SET status = 'canceled' WHERE secure_file_id = $1 AND status = 'pending'", id); err != nil {
		return err
	}
	return affected(db.Exec(ctx, "DELETE FROM secure_files WHERE id = $1", id))
}
