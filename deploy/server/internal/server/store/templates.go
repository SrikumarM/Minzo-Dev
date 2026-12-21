// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// TemplateLibrary is a library of template files (ADR 0027). It belongs to no project (ADR 0031):
// it applies to every project when AllProjects, else to the projects named in Projects. Head is
// its newest version number, 0 before the first save; HeadID is that version's id.
type TemplateLibrary struct {
	ID          int64
	Name        string
	Description string
	AllProjects bool
	Projects    []string // stored spellings, by name without regard to case
	CreatedBy   *int64   // its owner by plan R18
	CreatedAt   time.Time
	Head        int
	HeadID      string
	HeadAt      *time.Time
	Sync        TemplateSync
}

// TemplateSync is the git repository a library's last push or pull used. Project and Connection
// name the git connection; ConnectionID is nil when none was set or the connection was deleted.
type TemplateSync struct {
	ConnectionID *int64
	Project      string
	Connection   string
	Repo         string
	Branch       string
	Folder       string
	At           *time.Time
	Commit       string
}

// TemplateVersion is one version of a library: every file after one change.
type TemplateVersion struct {
	Number    int
	ID        string
	Parent    string
	Message   string
	Files     map[string]string // nil in a history listing
	AuthorID  *int64
	Author    string
	CreatedAt time.Time
}

// TemplateTag names one version of a library.
type TemplateTag struct {
	Name   string
	Number int
	ID     string
}

// TemplateVersionID is the id of a version with these files on top of parent: SHA-256 over the
// parent id and each path and text in path order, cut to 40 hex digits, so it has the shape of a
// commit SHA wherever a Plan carries a pin.
func TemplateVersionID(parent string, files map[string]string) string {
	h := sha256.New()
	fmt.Fprintf(h, "parent %s\n", parent)
	for _, p := range slices.Sorted(maps.Keys(files)) {
		fmt.Fprintf(h, "file %d %s\n%d\n%s\n", len(p), p, len(files[p]), files[p])
	}
	return hex.EncodeToString(h.Sum(nil))[:40]
}

const libraryCols = `l.id, l.name, l.description, l.all_projects,
	coalesce((SELECT array_agg(p.name ORDER BY lower(p.name)) FROM template_library_projects lp JOIN projects p ON p.id = lp.project_id
		WHERE lp.library_id = l.id), '{}'),
	l.created_by_user_id, l.created_at, coalesce(h.number, 0), coalesce(h.id, ''), h.created_at,
	l.sync_connection_id, coalesce(cp.name, ''), coalesce(c.name, ''), l.sync_repo, l.sync_branch, l.sync_folder, l.synced_at, l.synced_commit
	FROM template_libraries l
	LEFT JOIN connections c ON c.id = l.sync_connection_id LEFT JOIN projects cp ON cp.id = c.project_id
	LEFT JOIN LATERAL (SELECT v.number, v.id, v.created_at FROM template_versions v WHERE v.library_id = l.id
		ORDER BY v.number DESC LIMIT 1) h ON true`

func scanLibrary(row pgx.Row) (TemplateLibrary, error) {
	var l TemplateLibrary
	s := &l.Sync
	err := row.Scan(&l.ID, &l.Name, &l.Description, &l.AllProjects, &l.Projects, &l.CreatedBy, &l.CreatedAt, &l.Head, &l.HeadID, &l.HeadAt,
		&s.ConnectionID, &s.Project, &s.Connection, &s.Repo, &s.Branch, &s.Folder, &s.At, &s.Commit)
	return l, err
}

// CreateTemplateLibrary inserts l with its applicability. A name taken, in any case, returns
// ErrConflict and a project that does not exist ErrNotFound; call it in a transaction.
func CreateTemplateLibrary(ctx context.Context, db DB, l TemplateLibrary) (TemplateLibrary, error) {
	err := db.QueryRow(ctx, `INSERT INTO template_libraries (name, description, created_by_user_id)
		VALUES ($1, $2, $3) RETURNING id, created_at`, l.Name, l.Description, l.CreatedBy).Scan(&l.ID, &l.CreatedAt)
	if err != nil {
		return l, conflict(err)
	}
	l.Projects, err = SetTemplateProjects(ctx, db, l.ID, l.AllProjects, l.Projects)
	return l, err
}

// SetTemplateProjects makes library id apply to every project when all, else to projects, named
// in any case, and returns their stored spellings by name. A project that does not exist returns
// ErrNotFound; call it in a transaction.
func SetTemplateProjects(ctx context.Context, db DB, id int64, all bool, projects []string) ([]string, error) {
	return setProjects(ctx, db, "template_libraries", "template_library_projects", "library_id", id, all, projects)
}

// setProjects does what SetTemplateProjects says for row id of table, whose projects are the rows of
// links with id in column key.
func setProjects(ctx context.Context, db DB, table, links, key string, id int64, all bool, projects []string) ([]string, error) {
	if all {
		projects = nil
	}
	if _, err := db.Exec(ctx, "UPDATE "+table+" SET all_projects = $2 WHERE id = $1", id, all); err != nil {
		return nil, err
	}
	if _, err := db.Exec(ctx, "DELETE FROM "+links+" WHERE "+key+" = $1", id); err != nil {
		return nil, err
	}
	rows, err := db.Query(ctx, `WITH ins AS (INSERT INTO `+links+` (`+key+`, project_id)
		SELECT $1, id FROM projects WHERE lower(name) IN (SELECT lower(n) FROM unnest($2::text[]) n) RETURNING project_id)
		SELECT p.name FROM ins JOIN projects p ON p.id = ins.project_id ORDER BY lower(p.name)`, id, projects)
	if err != nil {
		return nil, err
	}
	stored, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	asked := map[string]bool{}
	for _, p := range projects {
		asked[strings.ToLower(p)] = true
	}
	if len(stored) != len(asked) {
		return nil, ErrNotFound
	}
	return stored, nil
}

// UpdateTemplateDescription sets the description of library id.
func UpdateTemplateDescription(ctx context.Context, db DB, id int64, description string) error {
	_, err := db.Exec(ctx, "UPDATE template_libraries SET description = $2 WHERE id = $1", id, description)
	return err
}

// TemplateLibraryByID returns library id.
func TemplateLibraryByID(ctx context.Context, db DB, id int64) (TemplateLibrary, error) {
	l, err := scanLibrary(db.QueryRow(ctx, "SELECT "+libraryCols+" WHERE l.id = $1", id))
	return l, one(err)
}

// TemplateLibraryByName returns the library named name, without regard to case.
func TemplateLibraryByName(ctx context.Context, db DB, name string) (TemplateLibrary, error) {
	l, err := scanLibrary(db.QueryRow(ctx, "SELECT "+libraryCols+" WHERE lower(l.name) = lower($1)", name))
	return l, one(err)
}

// AppliesTo reports whether l applies to project, given in its stored spelling.
func (l TemplateLibrary) AppliesTo(project string) bool {
	return l.AllProjects || slices.Contains(l.Projects, project)
}

// LockTemplateLibrary locks library id until tx ends, so two saves cannot both take the next
// version number on top of the same head.
func LockTemplateLibrary(ctx context.Context, tx pgx.Tx, id int64) error {
	_, err := tx.Exec(ctx, "SELECT FROM template_libraries WHERE id = $1 FOR UPDATE", id)
	return err
}

// ListTemplateLibraries returns, by name, the libraries a caller sees at scope ("all", or "own":
// those user created); project, when not "", keeps the ones that apply to it (stored spelling).
func ListTemplateLibraries(ctx context.Context, db DB, scope string, user int64, project string) ([]TemplateLibrary, error) {
	rows, err := db.Query(ctx, "SELECT "+libraryCols+` WHERE ($1 = 'all' OR $1 = 'own' AND `+OwnedTemplateLibrarySQL("l", "$2::bigint")+`)
		AND ($3 = '' OR l.all_projects OR EXISTS (SELECT FROM template_library_projects lp JOIN projects p ON p.id = lp.project_id
			WHERE lp.library_id = l.id AND p.name = $3))
		ORDER BY lower(l.name), l.id`, scope, user, project)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (TemplateLibrary, error) { return scanLibrary(r) })
}

// TemplateRename is a library that migration 0022 renamed because an older library of another
// project had its name.
type TemplateRename struct {
	LibraryID int64
	Project   string
	OldName   string
	NewName   string
}

// TemplateRenames returns the renames migration 0022 recorded, by library id.
func TemplateRenames(ctx context.Context, db DB) ([]TemplateRename, error) {
	rows, err := db.Query(ctx, "SELECT library_id, project, old_name, new_name FROM template_library_renames ORDER BY library_id")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[TemplateRename])
}

// DeleteTemplateLibrary deletes library id with its versions and tags.
func DeleteTemplateLibrary(ctx context.Context, db DB, id int64) error {
	_, err := db.Exec(ctx, "DELETE FROM template_libraries WHERE id = $1", id)
	return err
}

// SetTemplateSync records the git repository a push or pull of library id used.
func SetTemplateSync(ctx context.Context, db DB, id int64, s TemplateSync) error {
	_, err := db.Exec(ctx, `UPDATE template_libraries SET sync_connection_id = $2, sync_repo = $3, sync_branch = $4,
		sync_folder = $5, synced_at = now(), synced_commit = $6 WHERE id = $1`, id, s.ConnectionID, s.Repo, s.Branch, s.Folder, s.Commit)
	return err
}

const versionCols = "number, id, parent, message, author_user_id, author, created_at"

// AddTemplateVersion stores v as version v.Number of library id. The caller holds the library's
// lock and has checked that v.Parent is the head.
func AddTemplateVersion(ctx context.Context, db DB, id int64, v TemplateVersion) error {
	_, err := db.Exec(ctx, `INSERT INTO template_versions (library_id, number, id, parent, message, files, author_user_id, author)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, id, v.Number, v.ID, v.Parent, v.Message, v.Files, v.AuthorID, v.Author)
	return err
}

// TemplateVersionByNumber returns version number of library id with its files; 0 is the head. A
// library without versions, or a number it lacks, returns ErrNotFound.
func TemplateVersionByNumber(ctx context.Context, db DB, id int64, number int) (TemplateVersion, error) {
	return scanVersion(db.QueryRow(ctx, "SELECT "+versionCols+`, files FROM template_versions WHERE library_id = $1
		AND ($2 = 0 OR number = $2) ORDER BY number DESC LIMIT 1`, id, number))
}

// TemplateVersionByID returns the version of library id whose id is vid, with its files.
func TemplateVersionByID(ctx context.Context, db DB, id int64, vid string) (TemplateVersion, error) {
	return scanVersion(db.QueryRow(ctx, "SELECT "+versionCols+", files FROM template_versions WHERE library_id = $1 AND id = $2", id, vid))
}

func scanVersion(row pgx.Row) (TemplateVersion, error) {
	var v TemplateVersion
	err := row.Scan(&v.Number, &v.ID, &v.Parent, &v.Message, &v.AuthorID, &v.Author, &v.CreatedAt, &v.Files)
	return v, one(err)
}

// TemplateVersions returns up to limit versions of library id below number before (0: from the
// head), newest first, without their files.
func TemplateVersions(ctx context.Context, db DB, id int64, before, limit int) ([]TemplateVersion, error) {
	rows, err := db.Query(ctx, "SELECT "+versionCols+` FROM template_versions WHERE library_id = $1
		AND ($2 = 0 OR number < $2) ORDER BY number DESC LIMIT $3`, id, before, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (TemplateVersion, error) {
		var v TemplateVersion
		err := r.Scan(&v.Number, &v.ID, &v.Parent, &v.Message, &v.AuthorID, &v.Author, &v.CreatedAt)
		return v, err
	})
}

// TemplateTags returns the tags of library id by name.
func TemplateTags(ctx context.Context, db DB, id int64) ([]TemplateTag, error) {
	rows, err := db.Query(ctx, `SELECT t.name, t.number, v.id FROM template_tags t
		JOIN template_versions v ON v.library_id = t.library_id AND v.number = t.number
		WHERE t.library_id = $1 ORDER BY t.name`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[TemplateTag])
}

// SetTemplateTag points tag name of library id at version number, moving it when it exists.
func SetTemplateTag(ctx context.Context, db DB, id int64, name string, number int) error {
	_, err := db.Exec(ctx, `INSERT INTO template_tags (library_id, name, number) VALUES ($1, $2, $3)
		ON CONFLICT (library_id, name) DO UPDATE SET number = excluded.number, created_at = now()`, id, name, number)
	return err
}

// DeleteTemplateTag deletes tag name of library id; a missing tag returns ErrNotFound.
func DeleteTemplateTag(ctx context.Context, db DB, id int64, name string) error {
	tag, err := db.Exec(ctx, "DELETE FROM template_tags WHERE library_id = $1 AND name = $2", id, name)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

var hexID = regexp.MustCompile(`^[0-9a-f]{40}$`)

// PinTemplateLibrary resolves a repository resource of type library of a pipeline in project: name
// is a library that applies to project (ADR 0031), and ref is main, latest or refs/heads/main for the newest version, a tag as refs/tags/<tag> or
// its bare name, or a version id. It returns the version with its files and the full ref it was
// pinned from ("" for a version id). An unknown library, tag or id is an error that says so.
func PinTemplateLibrary(ctx context.Context, db DB, project, name, ref string) (TemplateVersion, string, error) {
	l, err := TemplateLibraryByName(ctx, db, name)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return TemplateVersion{}, "", err
	}
	// A name migration 0022 took from this project's library means that library, even after
	// another library of that name comes to apply here, so the pipeline never reads the other's files.
	var renamed string
	rerr := db.QueryRow(ctx, `SELECT new_name FROM template_library_renames WHERE lower(project) = lower($1)
		AND lower(old_name) = lower($2) AND library_id <> $3`, project, name, l.ID).Scan(&renamed)
	if rerr == nil {
		return TemplateVersion{}, "", fmt.Errorf("template library '%s' was renamed to '%s' for project %s in the upgrade; change the YAML", name, renamed, project)
	} else if !errors.Is(rerr, pgx.ErrNoRows) {
		return TemplateVersion{}, "", rerr
	}
	if errors.Is(err, ErrNotFound) {
		return TemplateVersion{}, "", fmt.Errorf("there is no template library '%s'", name)
	}
	if !l.AppliesTo(project) {
		return TemplateVersion{}, "", fmt.Errorf("template library '%s' does not apply to project '%s'", l.Name, project)
	}
	var v TemplateVersion
	full := ref
	switch tag, isTag := strings.CutPrefix(ref, "refs/tags/"); {
	case ref == "" || ref == "main" || ref == "latest" || ref == "refs/heads/main":
		full = "refs/heads/main"
		v, err = TemplateVersionByNumber(ctx, db, l.ID, 0)
		if errors.Is(err, ErrNotFound) {
			return v, "", fmt.Errorf("template library '%s' has no version yet", l.Name)
		}
	case hexID.MatchString(ref):
		full = ""
		v, err = TemplateVersionByID(ctx, db, l.ID, ref)
		if errors.Is(err, ErrNotFound) {
			return v, "", fmt.Errorf("template library '%s' has no version %s", l.Name, ref)
		}
	case strings.HasPrefix(ref, "refs/") && !isTag:
		return v, "", fmt.Errorf("a template library has no branches but main: use main, a tag or a version id, not '%s'", ref)
	default:
		full = "refs/tags/" + tag
		err = db.QueryRow(ctx, "SELECT "+versionCols+`, files FROM template_versions v WHERE library_id = $1
			AND number = (SELECT number FROM template_tags WHERE library_id = $1 AND name = $2)`, l.ID, tag).
			Scan(&v.Number, &v.ID, &v.Parent, &v.Message, &v.AuthorID, &v.Author, &v.CreatedAt, &v.Files)
		if errors.Is(err, pgx.ErrNoRows) {
			return v, "", fmt.Errorf("template library '%s' has no tag '%s'", l.Name, tag)
		}
	}
	return v, full, err
}
