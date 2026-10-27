// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"
)

// Project is a named group of pipelines; roles can be granted per project.
type Project struct {
	ID        int64
	Name      string
	CreatedAt time.Time
}

// CreateProject inserts a project; an existing name returns ErrConflict.
func CreateProject(ctx context.Context, db DB, name string) (Project, error) {
	p := Project{Name: name}
	err := db.QueryRow(ctx, "INSERT INTO projects (name) VALUES ($1) RETURNING id, created_at", name).Scan(&p.ID, &p.CreatedAt)
	return p, conflict(err)
}

// ListProjects returns up to limit projects with an id above after, in id order. A non-nil only
// limits the list to those names.
func ListProjects(ctx context.Context, db DB, only []string, after int64, limit int) ([]Project, error) {
	if only != nil && len(only) == 0 {
		return nil, nil
	}
	rows, err := db.Query(ctx, `SELECT id, name, created_at FROM projects
		WHERE id > $1 AND ($2::text[] IS NULL OR name = ANY($2)) ORDER BY id LIMIT $3`, after, only, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ps []Project
	for rows.Next() {
		var p Project
		if err := rows.Scan(&p.ID, &p.Name, &p.CreatedAt); err != nil {
			return nil, err
		}
		ps = append(ps, p)
	}
	return ps, rows.Err()
}
