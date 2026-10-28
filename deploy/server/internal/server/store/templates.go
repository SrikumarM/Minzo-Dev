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

// TemplateLibrary is a project's library of template files (ADR 0027). Head is its newest version
// number, 0 before the first save; HeadID is that version's id.
type TemplateLibrary struct {
	ID          int64
	Project     string
	Name        string
	Description string
	CreatedBy   *int64 // its owner by plan R18
	CreatedAt   time.Time
	Head        int
	HeadID      string
	HeadAt      *time.Time
	Sync        TemplateSync
}

// TemplateSync is the git repository a library's last push or pull used. Connection is the
// connection's name; ConnectionID is nil when none was set or the connection was deleted.
type TemplateSync struct {
	ConnectionID *int64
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

const libraryCols = `l.id, p.name, l.name, l.description, l.created_by_user_id, l.created_at,
	coalesce(h.number, 0), coalesce(h.id, ''), h.created_at,
	l.sync_connection_id, coalesce(c.name, ''), l.sync_repo, l.sync_branch, l.sync_folder, l.synced_at, l.synced_commit
	FROM template_libraries l JOIN projects p ON p.id = l.project_id
	LEFT JOIN connections c ON c.id = l.sync_connection_id
	LEFT JOIN LATERAL (SELECT v.number, v.id, v.created_at FROM template_versions v WHERE v.library_id = l.id
		ORDER BY v.number DESC LIMIT 1) h ON true`

func scanLibrary(row pgx.Row) (TemplateLibrary, error) {
	var l TemplateLibrary
	s := &l.Sync
	err := row.Scan(&l.ID, &l.Project, &l.Name, &l.Description, &l.CreatedBy, &l.CreatedAt, &l.Head, &l.HeadID, &l.HeadAt,
		&s.ConnectionID, &s.Connection, &s.Repo, &s.Branch, &s.Folder, &s.At, &s.Commit)
	return l, err
}

// CreateTemplateLibrary inserts l in project l.Project. A missing project returns ErrNotFound and a
// name taken in it, in any case, ErrConflict.
func CreateTemplateLibrary(ctx context.Context, db DB, l TemplateLibrary) (TemplateLibrary, error) {
	err := db.QueryRow(ctx, `INSERT INTO template_libraries (project_id, name, description, created_by_user_id)
		SELECT id, $2, $3, $4 FROM projects WHERE name = $1 RETURNING id, created_at`,
		l.Project, l.Name, l.Description, l.CreatedBy).Scan(&l.ID, &l.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return l, ErrNotFound
	}
	return l, conflict(err)
}

// TemplateLibraryByID returns library id.
func TemplateLibraryByID(ctx context.Context, db DB, id int64) (TemplateLibrary, error) {
	l, err := scanLibrary(db.QueryRow(ctx, "SELECT "+libraryCols+" WHERE l.id = $1", id))
	return l, one(err)
}

// TemplateLibraryByName returns the library of project named name, without regard to case.
func TemplateLibraryByName(ctx context.Context, db DB, project, name string) (TemplateLibrary, error) {
	l, err := scanLibrary(db.QueryRow(ctx, "SELECT "+libraryCols+" WHERE p.name = $1 AND lower(l.name) = lower($2)", project, name))
	return l, one(err)
}

// LockTemplateLibrary locks library id until tx ends, so two saves cannot both take the next
// version number on top of the same head.
func LockTemplateLibrary(ctx context.Context, tx pgx.Tx, id int64) error {
	_, err := tx.Exec(ctx, "SELECT FROM template_libraries WHERE id = $1 FOR UPDATE", id)
	return err
}

// ListTemplateLibraries returns the libraries of project that v shows, by name.
func ListTemplateLibraries(ctx context.Context, db DB, project string, v Visibility) ([]TemplateLibrary, error) {
	where, args := v.Where("p.name", "l", OwnedTemplateLibrarySQL, 2)
	rows, err := db.Query(ctx, "SELECT "+libraryCols+" WHERE p.name = $1 AND "+where+" ORDER BY lower(l.name), l.id",
		append([]any{project}, args...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (TemplateLibrary, error) { return scanLibrary(r) })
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

// PinTemplateLibrary resolves a repository resource of type library: name is a library of project,
// and ref is main, latest or refs/heads/main for the newest version, a tag as refs/tags/<tag> or
// its bare name, or a version id. It returns the version with its files and the full ref it was
// pinned from ("" for a version id). An unknown library, tag or id is an error that says so.
func PinTemplateLibrary(ctx context.Context, db DB, project, name, ref string) (TemplateVersion, string, error) {
	l, err := TemplateLibraryByName(ctx, db, project, name)
	if errors.Is(err, ErrNotFound) {
		return TemplateVersion{}, "", fmt.Errorf("project '%s' has no template library '%s'", project, name)
	}
	if err != nil {
		return TemplateVersion{}, "", err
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
