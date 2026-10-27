// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Ref is the last recorded state of a branch, tag or pull request of a repository
// (docs/git-hosts.md section 4).
type Ref struct {
	RepositoryID int64
	Kind         string // branch, tag or pr
	Name         string // the full ref name, or the pull request number
	SHA          string // the raw ref target, or the pull request head
	Deleted      bool   // a deleted branch or tag, or a closed pull request
	Draft        bool
	Target       string     // the pull request's target branch
	UpdatedAt    *time.Time // nil while no state is recorded; the fields above are then zero
}

const refCols = `repository_id, kind, name, coalesce(sha, ''), coalesce(deleted, false), coalesce(draft, false),
	coalesce(target, ''), updated_at FROM repo_refs`

func scanRef(row pgx.Row) (Ref, error) {
	var r Ref
	err := row.Scan(&r.RepositoryID, &r.Kind, &r.Name, &r.SHA, &r.Deleted, &r.Draft, &r.Target, &r.UpdatedAt)
	return r, err
}

// Now returns the database clock. A poll or check takes it before it asks the host; its reading
// is late when the ref's UpdatedAt is after it.
func Now(ctx context.Context, db DB) (time.Time, error) {
	var t time.Time
	err := db.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&t)
	return t, err
}

// LockRef locks the row of ref kind/name of repository repo until tx ends, inserting it without a
// state when absent, and returns it.
func LockRef(ctx context.Context, tx pgx.Tx, repo int64, kind, name string) (Ref, error) {
	if _, err := tx.Exec(ctx, `INSERT INTO repo_refs (repository_id, kind, name) VALUES ($1, $2, $3)
		ON CONFLICT DO NOTHING`, repo, kind, name); err != nil {
		return Ref{}, err
	}
	r, err := scanRef(tx.QueryRow(ctx, "SELECT "+refCols+" WHERE repository_id = $1 AND kind = $2 AND name = $3 FOR UPDATE",
		repo, kind, name))
	return r, one(err)
}

// SetRef records r's state now. Lock the row with LockRef first.
func SetRef(ctx context.Context, db DB, r Ref) error {
	return affected(db.Exec(ctx, `UPDATE repo_refs SET sha = $4, deleted = $5, draft = $6, target = $7, updated_at = now()
		WHERE repository_id = $1 AND kind = $2 AND name = $3`, r.RepositoryID, r.Kind, r.Name, r.SHA, r.Deleted, r.Draft, r.Target))
}

// RefByName returns ref kind/name of repository repo.
func RefByName(ctx context.Context, db DB, repo int64, kind, name string) (Ref, error) {
	r, err := scanRef(db.QueryRow(ctx, "SELECT "+refCols+" WHERE repository_id = $1 AND kind = $2 AND name = $3",
		repo, kind, name))
	return r, one(err)
}

// ShareRef returns ref kind/name of repository repo and keeps it from changing until tx ends, so
// a write based on its SHA commits only while the ref still holds it.
func ShareRef(ctx context.Context, tx pgx.Tx, repo int64, kind, name string) (Ref, error) {
	r, err := scanRef(tx.QueryRow(ctx, "SELECT "+refCols+" WHERE repository_id = $1 AND kind = $2 AND name = $3 FOR SHARE",
		repo, kind, name))
	return r, one(err)
}

// ListRefs returns every ref of repository repo, by kind and name.
func ListRefs(ctx context.Context, db DB, repo int64) ([]Ref, error) {
	rows, err := db.Query(ctx, "SELECT "+refCols+" WHERE repository_id = $1 ORDER BY kind, name", repo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var rs []Ref
	for rows.Next() {
		r, err := scanRef(rows)
		if err != nil {
			return nil, err
		}
		rs = append(rs, r)
	}
	return rs, rows.Err()
}
