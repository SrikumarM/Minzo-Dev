// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Role is one role with its grants, permission id to scope ("all" or "own"). Assignable is where it can
// be given: "global", "project" or "both" (ADR 0073).
type Role struct {
	ID          string
	Name        string
	Description string
	Assignable  string
	Grants      map[string]string
}

// AllowedIn reports whether a role with assignable can be given in project, or globally when that is "".
func AllowedIn(assignable, project string) bool {
	return assignable == "both" || (assignable == "project") == (project != "")
}

// ErrRolePlace reports a role given in a place it does not allow.
type ErrRolePlace struct{ Role, Assignable string }

func (e *ErrRolePlace) Error() string {
	where := "globally"
	if e.Assignable == "project" {
		where = "in a project"
	}
	return fmt.Sprintf("role %q can only be given %s", e.Role, where)
}

// CheckPlace returns an ErrRolePlace when a's role cannot be given in its place, and an error wrapping
// ErrNotFound when there is no such role. It locks the role's row until tx ends: LockRole waits for tx and
// then sees what it gave, and a role that was changed first is read as it is now.
func CheckPlace(ctx context.Context, tx pgx.Tx, a Assignment) error {
	var assignable string
	if err := tx.QueryRow(ctx, "SELECT assignable FROM roles WHERE id = $1 FOR KEY SHARE", a.Role).Scan(&assignable); err != nil {
		return fmt.Errorf("role %q: %w", a.Role, one(err))
	}
	if !AllowedIn(assignable, a.Project) {
		return &ErrRolePlace{a.Role, assignable}
	}
	return nil
}

// Matrix returns the roles, the built-in ones first, and the rbac_state version they belong to,
// read in one statement so the two agree.
func Matrix(ctx context.Context, db DB) (roles []Role, version int64, err error) {
	rows, err := db.Query(ctx, `SELECT (SELECT version FROM rbac_state), r.id, r.name, r.description, r.assignable,
			coalesce((SELECT json_object_agg(g.permission, g.scope) FROM role_grants g WHERE g.role_id = r.id), '{}')
		FROM roles r
		ORDER BY array_position(ARRAY['admin', 'user', 'viewer', 'own'], r.id), r.name, r.id`)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var r Role
		if err := rows.Scan(&version, &r.ID, &r.Name, &r.Description, &r.Assignable, &r.Grants); err != nil {
			return nil, 0, err
		}
		roles = append(roles, r)
	}
	return roles, version, rows.Err()
}

// Holder is one assignment of a role: the user and the project, "" for a global one.
type Holder struct {
	UserID   int64
	Username string
	Project  string
}

// bumpRBAC increments rbac_state.version, so every replica reloads its role matrix on the next
// request (plan R25). Every role write calls it in its transaction.
func bumpRBAC(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, "UPDATE rbac_state SET version = version + 1")
	return err
}

func insertGrants(ctx context.Context, tx pgx.Tx, id string, grants map[string]string) error {
	for p, s := range grants {
		if _, err := tx.Exec(ctx, "INSERT INTO role_grants (role_id, permission, scope) VALUES ($1, $2, $3)", id, p, s); err != nil {
			return err
		}
	}
	return nil
}

// CreateRole inserts r with its grants; an empty Assignable is both. A taken id returns ErrConflict.
func CreateRole(ctx context.Context, tx pgx.Tx, r Role) error {
	if _, err := tx.Exec(ctx, "INSERT INTO roles (id, name, description, assignable) VALUES ($1, $2, $3, coalesce(nullif($4, ''), 'both'))",
		r.ID, r.Name, r.Description, r.Assignable); err != nil {
		return conflict(err)
	}
	if err := insertGrants(ctx, tx, r.ID, r.Grants); err != nil {
		return err
	}
	return bumpRBAC(ctx, tx)
}

// RoleNameTaken reports whether a role other than except has name, ignoring case.
func RoleNameTaken(ctx context.Context, db DB, name, except string) (bool, error) {
	var taken bool
	err := db.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM roles WHERE lower(name) = lower($1) AND id <> $2)", name, except).Scan(&taken)
	return taken, err
}

// LockRole locks the role id until tx ends and returns it, or ErrNotFound.
func LockRole(ctx context.Context, tx pgx.Tx, id string) (Role, error) {
	r := Role{ID: id}
	err := tx.QueryRow(ctx, `SELECT name, description, assignable,
			coalesce((SELECT json_object_agg(g.permission, g.scope) FROM role_grants g WHERE g.role_id = r.id), '{}')
		FROM roles r WHERE id = $1 FOR UPDATE`, id).Scan(&r.Name, &r.Description, &r.Assignable, &r.Grants)
	return r, one(err)
}

// UpdateRole replaces everything but the id of the role r.ID, which the caller locked with LockRole.
func UpdateRole(ctx context.Context, tx pgx.Tx, r Role) error {
	if _, err := tx.Exec(ctx, "UPDATE roles SET name = $2, description = $3, assignable = $4 WHERE id = $1", r.ID, r.Name, r.Description, r.Assignable); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM role_grants WHERE role_id = $1", r.ID); err != nil {
		return err
	}
	if err := insertGrants(ctx, tx, r.ID, r.Grants); err != nil {
		return err
	}
	return bumpRBAC(ctx, tx)
}

// DeleteRole deletes the role id and its grants, or returns ErrNotFound. The caller checks
// RoleUses first; user_roles still refuses a role someone holds.
func DeleteRole(ctx context.Context, tx pgx.Tx, id string) error {
	if err := affected(tx.Exec(ctx, "DELETE FROM roles WHERE id = $1", id)); err != nil {
		return err
	}
	return bumpRBAC(ctx, tx)
}

// Holders returns every role assignment by role id, in username order.
func Holders(ctx context.Context, db DB) (map[string][]Holder, error) {
	rows, err := db.Query(ctx, `SELECT ur.role_id, u.id, u.username, coalesce(p.name, '')
		FROM user_roles ur JOIN users u ON u.id = ur.user_id LEFT JOIN projects p ON p.id = ur.project_id
		ORDER BY lower(u.username), p.name NULLS FIRST`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]Holder{}
	for rows.Next() {
		var role string
		var h Holder
		if err := rows.Scan(&role, &h.UserID, &h.Username, &h.Project); err != nil {
			return nil, err
		}
		out[role] = append(out[role], h)
	}
	return out, rows.Err()
}

// ApprovalChecksNaming returns the environments, as project/name, and the secure files, as
// project/secure file name, whose approval check names role in approverRoles (plan R26).
func ApprovalChecksNaming(ctx context.Context, db DB, role string) ([]string, error) {
	rows, err := db.Query(ctx, `SELECT p.name || '/' || e.name FROM environment_checks c
		JOIN environments e ON e.id = c.environment_id JOIN projects p ON p.id = e.project_id
		WHERE c.kind = 'approval' AND c.config->'approverRoles' ? $1
		UNION ALL SELECT p.name || '/secure file ' || f.name FROM secure_file_checks c
		JOIN secure_files f ON f.id = c.secure_file_id JOIN projects p ON p.id = f.project_id
		WHERE c.kind = 'approval' AND c.config->'approverRoles' ? $1 ORDER BY 1`, role)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
