// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// roleRule is the immutable role id: lower-case letters, digits and '_', like the built-in ids. An
// id typed in capitals is folded to lower case first (ADR 0025).
var roleRule = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// roleRoutes declares the role routes (plan R23, R26-R28, R31); table appends them (plan KTD3).
// Disable and enable have their own routes, so one route has one permission (ADR 0022).
func (s *Server) roleRoutes() []route {
	r := func(method, pattern string, perm rbac.Permission, h func(*call) error) route {
		return route{Route: rbac.Route{Method: method, Pattern: pattern, Perm: perm}, h: h}
	}
	return []route{
		critical("role.save", r("POST", "/api/roles", rbac.RolesCreate, s.createRole)),
		critical("role.save", r("PATCH", "/api/roles/{id}", rbac.RolesEdit, s.updateRole)),
		critical("role.delete", r("DELETE", "/api/roles/{id}", rbac.RolesDelete, s.deleteRole)),
		critical("user.disable", r("POST", "/api/users/{id}/disable", rbac.UsersDisable, s.setDisabled(true))),
		critical("user.enable", r("POST", "/api/users/{id}/enable", rbac.UsersDisable, s.setDisabled(false))),
	}
}

type holderJSON struct {
	UserID   int64   `json:"userId"`
	Username string  `json:"username"`
	Project  *string `json:"project"`
}

type roleDefJSON struct {
	ID          string                         `json:"id"`
	Name        string                         `json:"name"`
	Description string                         `json:"description"`
	Assignable  string                         `json:"assignable"` // "global", "project" or "both"
	Grants      map[rbac.Permission]rbac.Scope `json:"grants,omitzero"`
	Holders     []holderJSON                   `json:"holders,omitzero"`
}

// roles lists every role to any signed-in caller, with its grants and holders only for a caller
// holding roles.view (ADR 0022, Permission catalogue).
func (s *Server) roles(c *call) error {
	full := c.p.Can(rbac.RolesView, "")
	var holders map[string][]store.Holder
	if full {
		var err error
		if holders, err = store.Holders(c.ctx(), s.pool); err != nil {
			return err
		}
	}
	items := []roleDefJSON{}
	for _, r := range s.rbac.Matrix().Roles() {
		out := roleDefJSON{ID: r.ID, Name: r.Name, Description: r.Description, Assignable: r.Assignable}
		if full {
			out.Grants, out.Holders = r.Grants, []holderJSON{}
			for _, h := range holders[r.ID] {
				hj := holderJSON{UserID: h.UserID, Username: h.Username}
				if h.Project != "" {
					hj.Project = &h.Project
				}
				out.Holders = append(out.Holders, hj)
			}
		}
		items = append(items, out)
	}
	writeJSON(c.w, http.StatusOK, list{Items: items})
	return nil
}

// roleBody is the body of a role create or update; an update leaves absent fields as they are.
type roleBody struct {
	ID          *string
	Name        *string
	Description *string
	Assignable  *string
	Grants      *map[rbac.Permission]string
}

// apply checks b's fields and sets them on r.
func (b roleBody) apply(r *store.Role) error {
	if b.Name != nil {
		if strings.TrimSpace(*b.Name) == "" || utf8.RuneCountInString(*b.Name) > 100 {
			return badRequest("name must be 1 to 100 characters")
		}
		r.Name = *b.Name
	}
	if b.Description != nil {
		if utf8.RuneCountInString(*b.Description) > 500 {
			return badRequest("description must be at most 500 characters")
		}
		r.Description = *b.Description
	}
	if b.Assignable != nil {
		if !slices.Contains([]string{"global", "project", "both"}, *b.Assignable) {
			return badRequest("assignable must be global, project or both")
		}
		r.Assignable = *b.Assignable
	}
	if b.Grants != nil {
		r.Grants = map[string]string{}
		for p, scope := range *b.Grants {
			e, ok := rbac.Lookup(p)
			switch {
			case !ok:
				return badRequest("unknown permission %q", p)
			case scope != "all" && scope != "own":
				return badRequest("the scope of %s must be all or own", p)
			case scope == "own" && !e.Ownable:
				return badRequest("%s cannot be granted at own; grant it at all", p)
			}
			r.Grants[string(p)] = scope
		}
	}
	if r.Assignable == "project" {
		var idle []string
		for p := range r.Grants {
			if e, ok := rbac.Lookup(rbac.Permission(p)); ok && e.Judged == rbac.Global {
				idle = append(idle, p)
			}
		}
		if len(idle) > 0 {
			slices.Sort(idle)
			return badRequest("a role that can only be given in a project cannot hold %s, which only counts in a global role", strings.Join(idle, ", "))
		}
	}
	return nil
}

// scopes returns stored grants as the checker reads them.
func scopes(grants map[string]string) map[rbac.Permission]rbac.Scope {
	out := map[rbac.Permission]rbac.Scope{}
	for p, s := range grants {
		out[rbac.Permission(p)] = rbac.ParseScope(s)
	}
	return out
}

func toRoleDef(r store.Role) roleDefJSON {
	return roleDefJSON{ID: r.ID, Name: r.Name, Description: r.Description, Assignable: r.Assignable, Grants: scopes(r.Grants)}
}

// refusal is a refused request whose code also names the rule in the access.denied row.
func refusal(status int, code, format string, args ...any) *apiError {
	return &apiError{status: status, code: code, msg: fmt.Sprintf(format, args...), reason: code}
}

var errLocked = refusal(http.StatusConflict, "locked", "the admin role holds every permission and cannot be edited or deleted")

// covers returns the permissions of grants that the caller does not hold in project at the same
// or wider scope (plan R27, ADR 0022 Guards). Admin holds everything at All, so it covers all.
func (c *call) covers(grants map[rbac.Permission]rbac.Scope, project string) []string {
	var missing []string
	for p, s := range grants {
		if c.p.Scope(p, project) < s {
			missing = append(missing, string(p))
		}
	}
	return missing
}

// coversRoles refuses with 403 escalation unless the caller covers, in each assignment's
// project, every grant of its role.
func (s *Server) coversRoles(c *call, as []store.Assignment) error {
	var missing []string
	m := s.rbac.Matrix()
	for _, a := range as {
		missing = append(missing, c.covers(m.Grants(a.Role), a.Project)...)
	}
	return escalation(missing)
}

// escalation refuses a change that would give away permissions the caller does not hold.
func escalation(missing []string) error {
	if len(missing) == 0 {
		return nil
	}
	slices.Sort(missing)
	missing = slices.Compact(missing)
	e := refusal(http.StatusForbidden, "escalation", "you do not hold %s", strings.Join(missing, ", "))
	e.perm = strings.Join(missing, ",")
	return e
}

// roleNameFree refuses with 409 a name another role than except has, ignoring case.
// shortcut: uniqueness is checked here and no index backs it, so two concurrent creates can both
// pass and roles that already share a name stay, add a unique index on lower(name) once the
// duplicates are renamed (TD-115).
func roleNameFree(c *call, tx pgx.Tx, name, except string) error {
	taken, err := store.RoleNameTaken(c.ctx(), tx, name, except)
	if err == nil && taken {
		return conflictErr("a role named %q exists; names ignore case", name)
	}
	return err
}

// createRole creates a role from scratch or as a clone, whose grants the client copied (R23).
func (s *Server) createRole(c *call) error {
	var b roleBody
	if err := decode(c, &b); err != nil {
		return err
	}
	if b.ID != nil {
		*b.ID = strings.ToLower(*b.ID)
	}
	if b.ID == nil || !roleRule.MatchString(*b.ID) {
		return badRequest("id must be 1 to 64 characters from a-z, 0-9 and '_', starting with a letter")
	}
	if b.Name == nil {
		return badRequest("name must be 1 to 100 characters")
	}
	r := store.Role{ID: *b.ID, Assignable: "both", Grants: map[string]string{}}
	if err := b.apply(&r); err != nil {
		return err
	}
	if err := escalation(c.covers(scopes(r.Grants), "")); err != nil {
		return err
	}
	err := s.tx(c, func(tx pgx.Tx) error {
		if err := roleNameFree(c, tx, r.Name, r.ID); err != nil {
			return err
		}
		err := store.CreateRole(c.ctx(), tx, r)
		if errors.Is(err, store.ErrConflict) {
			return conflictErr("role %q exists", r.ID)
		}
		if err != nil {
			return err
		}
		return c.audit(tx, "role.create", "role", r.ID, map[string]any{"name": r.Name, "description": r.Description,
			"assignable": r.Assignable, "grants": r.Grants})
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusCreated, toRoleDef(r))
	return nil
}

// heldBy says who holds a role, and where.
func heldBy(h store.Holder) string { return "held by " + h.Username + " " + inPlace(h.Project) }

func inPlace(project string) string {
	if project == "" {
		return "globally"
	}
	return "in " + project
}

// inUse refuses with 409 in_use a change of role id that its uses rule out.
func inUse(id string, uses []string) error {
	if len(uses) == 0 {
		return nil
	}
	return refusal(http.StatusConflict, "in_use", "role %s is in use: %s", id, strings.Join(uses, "; "))
}

// misplaced refuses with 409 in_use when someone holds r, which the caller locked, in a place r no longer
// allows, or when a sign-in provider's group mapping gives it there.
func misplaced(c *call, tx pgx.Tx, r store.Role) error {
	holders, err := store.Holders(c.ctx(), tx)
	if err != nil {
		return err
	}
	misplaced := func(project string) bool { return !store.AllowedIn(r.Assignable, project) }
	var uses []string
	for _, h := range holders[r.ID] {
		if misplaced(h.Project) {
			uses = append(uses, heldBy(h))
		}
	}
	mapped, err := mappedBy(c, tx, r.ID, misplaced)
	if err != nil {
		return err
	}
	return inUse(r.ID, append(uses, mapped...))
}

// mappedBy says which sign-in providers' group mappings give role id in a place counts accepts.
func mappedBy(c *call, tx pgx.Tx, id string, counts func(project string) bool) ([]string, error) {
	providers, err := store.ListOIDCProviders(c.ctx(), tx)
	if err != nil {
		return nil, err
	}
	var uses []string
	for _, p := range providers {
		for _, g := range p.GroupRoles {
			use := "given " + inPlace(g.Project) + " by a group mapping of " + p.Name
			if g.Role == id && counts(g.Project) && !slices.Contains(uses, use) {
				uses = append(uses, use)
			}
		}
	}
	return uses, nil
}

// updateRole changes a role's name, description, grants or where it can be given; its id never changes.
// The caller must cover the grants the role holds now as well as the new ones, so no one edits a role
// above them.
func (s *Server) updateRole(c *call) error {
	var b roleBody
	if err := decode(c, &b); err != nil {
		return err
	}
	if b.ID != nil {
		return badRequest("a role's id cannot change")
	}
	id := strings.ToLower(c.r.PathValue("id"))
	if id == rbac.AdminRole {
		return errLocked
	}
	var r store.Role
	err := s.tx(c, func(tx pgx.Tx) error {
		old, err := store.LockRole(c.ctx(), tx, id)
		if err != nil {
			return err
		}
		r = old
		if err := b.apply(&r); err != nil {
			return err
		}
		if r.Name != old.Name {
			if err := roleNameFree(c, tx, r.Name, id); err != nil {
				return err
			}
		}
		if err := escalation(append(c.covers(scopes(old.Grants), ""), c.covers(scopes(r.Grants), "")...)); err != nil {
			return err
		}
		if r.Assignable != old.Assignable {
			if err := misplaced(c, tx, r); err != nil {
				return err
			}
		}
		if err := store.UpdateRole(c.ctx(), tx, r); err != nil {
			return err
		}
		return c.audit(tx, "role.update", "role", id, map[string]any{"name": r.Name, "description": r.Description, "assignable": r.Assignable,
			"before": map[string]any{"name": old.Name, "description": old.Description, "assignable": old.Assignable}, "old": old.Grants, "new": r.Grants})
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("role")
	}
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, toRoleDef(r))
	return nil
}

// deleteRole deletes a role that no user holds, no approval check names and no group mapping gives (R26):
// a mapping left behind would give the next role made with that id to everyone in the group.
func (s *Server) deleteRole(c *call) error {
	id := strings.ToLower(c.r.PathValue("id"))
	if id == rbac.AdminRole {
		return errLocked
	}
	err := s.tx(c, func(tx pgx.Tx) error {
		old, err := store.LockRole(c.ctx(), tx, id)
		if err != nil {
			return err
		}
		holders, err := store.Holders(c.ctx(), tx)
		if err != nil {
			return err
		}
		envs, err := store.ApprovalChecksNaming(c.ctx(), tx, id)
		if err != nil {
			return err
		}
		var uses []string
		for _, h := range holders[id] {
			uses = append(uses, heldBy(h))
		}
		for _, e := range envs {
			uses = append(uses, "named by the approval check of "+e)
		}
		mapped, err := mappedBy(c, tx, id, func(string) bool { return true })
		if err != nil {
			return err
		}
		uses = append(uses, mapped...)
		if err := inUse(id, uses); err != nil {
			return err
		}
		if err := store.DeleteRole(c.ctx(), tx, id); err != nil {
			return err
		}
		return c.audit(tx, "role.delete", "role", id, map[string]any{"name": old.Name, "description": old.Description, "grants": old.Grants})
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("role")
	}
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}
