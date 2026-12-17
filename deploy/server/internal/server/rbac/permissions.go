// SPDX-License-Identifier: Apache-2.0

// Package rbac holds the permission catalogue, the role matrix loaded from the database, the
// Principal that answers "how far may this caller do that here", and the route type every /api
// route is declared with (docs/rbac.md, ADR 0022).
package rbac

import (
	"context"
	"fmt"

	"minzo.dev/minzo/internal/server/store"
)

// AdminRole is the locked built-in role that holds every catalogue permission at All, including
// permissions a later release adds; it has no role_grants rows.
const AdminRole = "admin"

// Role is a role with its grants.
type Role struct {
	ID          string
	Name        string
	Description string
	Assignable  string // "global", "project" or "both"
	Grants      map[Permission]Scope
}

// Matrix is the roles and their grants as of one rbac_state version.
type Matrix struct {
	roles   []Role
	grants  map[string]map[Permission]Scope
	version int64
}

// LoadMatrix reads the role matrix from the database.
func LoadMatrix(ctx context.Context, db store.DB) (*Matrix, error) {
	roles, version, err := store.Matrix(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("load roles: %w", err)
	}
	m := &Matrix{grants: map[string]map[Permission]Scope{}, version: version}
	for _, r := range roles {
		role := Role{ID: r.ID, Name: r.Name, Description: r.Description, Assignable: r.Assignable, Grants: map[Permission]Scope{}}
		for p, s := range r.Grants {
			role.Grants[Permission(p)] = ParseScope(s)
		}
		if r.ID == AdminRole {
			for _, e := range Catalogue {
				role.Grants[e.ID] = All
			}
		}
		m.grants[r.ID] = role.Grants
		m.roles = append(m.roles, role)
	}
	return m, nil
}

// Roles returns the roles, the built-in ones first.
func (m *Matrix) Roles() []Role { return m.roles }

// Known reports whether id names a role.
func (m *Matrix) Known(id string) bool { return m.grants[id] != nil }

// Grants returns the grants of role id, nil for an unknown role.
func (m *Matrix) Grants(id string) map[Permission]Scope { return m.grants[id] }
