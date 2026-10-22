// SPDX-License-Identifier: Apache-2.0

// Package rbac holds the permission names, the role matrix loaded from the database, the
// Principal that answers "may this caller do that here", and the route type every /api route is
// declared with (docs/rbac.md).
package rbac

import (
	"context"
	"fmt"

	"github.com/batikair/pipelines/internal/server/store"
)

// Permission is a permission name from docs/rbac.md.
type Permission string

// The permissions in docs/rbac.md, plus projects.manage.
const (
	UsersManage        Permission = "users.manage"
	ProjectsManage     Permission = "projects.manage"
	ConnectionsManage  Permission = "connections.manage"
	SecretsManage      Permission = "secrets.manage"
	TasksImport        Permission = "tasks.import"
	PoolsManage        Permission = "pools.manage"
	AgentsManage       Permission = "agents.manage"
	RegtokensManage    Permission = "regtokens.manage"
	EnvironmentsManage Permission = "environments.manage"
	PipelinesManage    Permission = "pipelines.manage"
	RunsQueue          Permission = "runs.queue"
	RunsCancel         Permission = "runs.cancel"
	ReleasesApprove    Permission = "releases.approve"
	RunsRedeploy       Permission = "runs.redeploy"
	Read               Permission = "*.read"
)

// Route markers that are not permissions: Authenticated needs only a signed-in caller, Public
// needs no credential at all.
const (
	Authenticated Permission = "(authenticated)"
	Public        Permission = "(public)"
)

// Role is a seeded role.
type Role struct {
	ID          string
	Name        string
	Permissions []Permission
}

// Matrix is the seeded role matrix. It never changes while the server runs: the API cannot edit
// roles, and only a migration can.
type Matrix struct {
	roles      []Role
	grants     map[string]map[Permission]bool
	globalOnly map[Permission]bool
}

// LoadMatrix reads the role matrix from the database.
func LoadMatrix(ctx context.Context, db store.DB) (*Matrix, error) {
	roles, globalOnly, err := store.Matrix(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("load roles: %w", err)
	}
	m := &Matrix{grants: map[string]map[Permission]bool{}, globalOnly: map[Permission]bool{}}
	for _, r := range roles {
		role := Role{ID: r.ID, Name: r.Name}
		m.grants[r.ID] = map[Permission]bool{}
		for _, p := range r.Permissions {
			role.Permissions = append(role.Permissions, Permission(p))
			m.grants[r.ID][Permission(p)] = true
		}
		m.roles = append(m.roles, role)
	}
	for _, p := range globalOnly {
		m.globalOnly[Permission(p)] = true
	}
	return m, nil
}

// Roles returns the roles, Admin first.
func (m *Matrix) Roles() []Role { return m.roles }

// Known reports whether id names a role.
func (m *Matrix) Known(id string) bool { return m.grants[id] != nil }

// GlobalOnly reports whether p is judged on the global role only, because the objects it guards
// have no project.
func (m *Matrix) GlobalOnly(p Permission) bool { return m.globalOnly[p] }
