// SPDX-License-Identifier: Apache-2.0

package rbac

import (
	"slices"

	"github.com/batikair/pipelines/internal/server/store"
)

// Principal is a signed-in caller with their role assignments.
type Principal struct {
	User     store.User
	m        *Matrix
	global   string            // role id, or "" for none
	projects map[string]string // project name to role id
}

// Principal returns the caller u as judged by m.
func (m *Matrix) Principal(u store.User) *Principal {
	p := &Principal{User: u, m: m, projects: map[string]string{}}
	for _, a := range u.Roles {
		if a.Project == "" {
			p.global = a.Role
		} else {
			p.projects[a.Project] = a.Role
		}
	}
	return p
}

// Can reports whether the caller holds perm in project, or globally when project is "". Inside a
// project the caller's role there replaces their global role, even when it is lower. A
// global-only permission is judged on the global role wherever it is asked.
func (p *Principal) Can(perm Permission, project string) bool {
	role := p.global
	if r, ok := p.projects[project]; ok && !p.m.GlobalOnly(perm) {
		role = r
	}
	return p.m.grants[role][perm]
}

// RoleIn returns the caller's effective role in project, by the rule Can uses: their role there,
// else their global role, else "".
func (p *Principal) RoleIn(project string) string {
	if r, ok := p.projects[project]; ok {
		return r
	}
	return p.global
}

// CanSomewhere reports whether the caller holds perm globally or in at least one project. Routes
// keyed by an object id use it before the object is loaded; the handler then calls Can with the
// object's project.
func (p *Principal) CanSomewhere(perm Permission) bool {
	if p.Can(perm, "") {
		return true
	}
	if p.m.GlobalOnly(perm) {
		return false
	}
	for _, r := range p.projects {
		if p.m.grants[r][perm] {
			return true
		}
	}
	return false
}

// HasGlobalRole reports whether the caller holds any global role.
func (p *Principal) HasGlobalRole() bool { return p.global != "" }

// Projects returns the names of the projects where the caller holds a role, sorted.
func (p *Principal) Projects() []string {
	names := make([]string, 0, len(p.projects))
	for n := range p.projects {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}
