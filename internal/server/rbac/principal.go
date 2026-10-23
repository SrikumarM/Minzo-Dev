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

// Scope returns how far the caller holds perm in project, or globally when project is "". Inside
// a project the caller's role there replaces their global role, even when it is lower; a
// Global-judged permission is judged on the global role wherever it is asked, and an Any-judged
// one takes the widest scope over every role the caller holds (docs/rbac.md).
func (p *Principal) Scope(perm Permission, project string) Scope {
	e, ok := Lookup(perm)
	if !ok {
		return None
	}
	s := p.m.grants[p.global][perm]
	switch {
	case e.Judged == Any:
		for _, r := range p.projects {
			s = max(s, p.m.grants[r][perm])
		}
	case e.Judged == Project && p.projects[project] != "":
		s = p.m.grants[p.projects[project]][perm]
	}
	return s
}

// Can reports whether the caller holds perm in project at any scope.
func (p *Principal) Can(perm Permission, project string) bool { return p.Scope(perm, project) != None }

// RoleIn returns the caller's effective role in project, by the rule Scope uses: their role
// there, else their global role, else "".
func (p *Principal) RoleIn(project string) string {
	if r, ok := p.projects[project]; ok {
		return r
	}
	return p.global
}

// CanSomewhere reports whether the caller holds perm globally or in at least one project. Routes
// keyed by an object id use it before the object is loaded; the handler then checks the object's
// project with access.
func (p *Principal) CanSomewhere(perm Permission) bool {
	if p.Can(perm, "") {
		return true
	}
	for project := range p.projects {
		if p.Can(perm, project) {
			return true
		}
	}
	return false
}

// Visibility returns how far the caller sees the items of perm's area in each project, for a
// list query (store.Visibility.Where).
func (p *Principal) Visibility(perm Permission) store.Visibility {
	v := store.Visibility{Global: p.Scope(perm, "").String(), Projects: map[string]string{}, User: p.User.ID}
	for project := range p.projects {
		v.Projects[project] = p.Scope(perm, project).String()
	}
	return v
}

// Effective returns the caller's scope for each catalogue permission they hold, globally and in
// each project where they hold a role.
func (p *Principal) Effective() (global map[Permission]Scope, projects map[string]map[Permission]Scope) {
	held := func(project string) map[Permission]Scope {
		out := map[Permission]Scope{}
		for _, e := range Catalogue {
			if s := p.Scope(e.ID, project); s != None {
				out[e.ID] = s
			}
		}
		return out
	}
	projects = map[string]map[Permission]Scope{}
	for project := range p.projects {
		projects[project] = held(project)
	}
	return held(""), projects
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
