// SPDX-License-Identifier: Apache-2.0

package rbac

import (
	"slices"

	"minzo.dev/minzo/internal/server/store"
)

// Principal is a signed-in caller with their role assignments.
type Principal struct {
	User     store.User
	m        *Matrix
	global   []string            // role ids
	projects map[string][]string // project name to role ids
}

// Principal returns the caller u as judged by m.
func (m *Matrix) Principal(u store.User) *Principal {
	p := &Principal{User: u, m: m, projects: map[string][]string{}}
	for _, a := range u.Roles {
		if a.Project == "" {
			p.global = append(p.global, a.Role)
		} else {
			p.projects[a.Project] = append(p.projects[a.Project], a.Role)
		}
	}
	return p
}

// Scope returns how far the caller holds perm in project, or globally when project is "": the widest
// scope over their global roles and, for a Project-judged permission, their roles in that project. A
// Global-judged permission is judged on the global roles wherever it is asked, and an Any-judged one
// on every role the caller holds (docs/rbac.md, ADR 0072).
func (p *Principal) Scope(perm Permission, project string) Scope {
	e, ok := Lookup(perm)
	if !ok {
		return None
	}
	s := p.widest(p.global, perm)
	switch e.Judged {
	case Any:
		for _, rs := range p.projects {
			s = max(s, p.widest(rs, perm))
		}
	case Project:
		s = max(s, p.widest(p.projects[project], perm))
	}
	return s
}

// widest returns the widest scope that one of roles gives perm.
func (p *Principal) widest(roles []string, perm Permission) Scope {
	s := None
	for _, r := range roles {
		s = max(s, p.m.grants[r][perm])
	}
	return s
}

// Can reports whether the caller holds perm in project at any scope.
func (p *Principal) Can(perm Permission, project string) bool { return p.Scope(perm, project) != None }

// Holds reports whether the caller holds role in project: globally, or there.
func (p *Principal) Holds(role, project string) bool {
	return slices.Contains(p.global, role) || slices.Contains(p.projects[project], role)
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
// each project where they hold a role, their global roles counted there too.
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
func (p *Principal) HasGlobalRole() bool { return len(p.global) > 0 }

// Projects returns the names of the projects where the caller holds a role, sorted.
func (p *Principal) Projects() []string {
	names := make([]string, 0, len(p.projects))
	for n := range p.projects {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}
