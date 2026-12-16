// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/secrets"
	"minzo.dev/minzo/internal/server/store"
)

// variableGroupJSON is a variable group as the API shows it: each secret as {"isSecret": true}
// with no value (R4). The variables column already holds that shape (KTD1).
type variableGroupJSON struct {
	ID        int64                          `json:"id"`
	Project   string                         `json:"project"`
	Name      string                         `json:"name"`
	Variables map[string]store.GroupVariable `json:"variables"`
	CreatedAt string                         `json:"createdAt"`
}

func toGroup(g store.VariableGroup) variableGroupJSON {
	return variableGroupJSON{ID: g.ID, Project: g.Project, Name: g.Name, Variables: g.Variables, CreatedAt: ts(g.CreatedAt)}
}

// sealGroup checks vars (KTD2) and writes them over g: plain values into Variables, secret values
// sealed into Secrets. A secret sent without a value keeps its value in old; a new one is refused
// (R5). It returns the audit data of the variables, each secret as *** (R6).
func (s *Server) sealGroup(g *store.VariableGroup, vars map[string]store.GroupVariable, old map[string]string) (map[string]any, error) {
	if vars == nil {
		return nil, badRequest("variables is required")
	}
	seen := map[string]bool{}
	g.Variables = map[string]store.GroupVariable{}
	plain := map[string]string{}
	data := map[string]any{}
	for name, v := range vars {
		if name == "" || seen[strings.ToLower(name)] {
			return nil, unprocessable(nil, "variable names must not be empty and must differ in more than letter case")
		}
		seen[strings.ToLower(name)] = true
		if !v.IsSecret {
			if v.Value == nil {
				v.Value = new(string)
			}
			g.Variables[name], data[name] = v, *v.Value
			continue
		}
		if v.Value != nil {
			plain[name] = *v.Value
		} else if value, ok := old[name]; ok {
			plain[name] = value
		} else {
			return nil, unprocessable(nil, "secret variable %q needs a value", name)
		}
		g.Variables[name], data[name] = store.GroupVariable{IsSecret: true}, "***"
	}
	g.Secrets = nil
	if len(plain) > 0 {
		b, _ := json.Marshal(plain)
		g.Secrets = s.opts.Sealer.Seal(secrets.VariableGroupPurpose, b)
	}
	return data, nil
}

// variableGroups lists the variable groups the caller can see (plan R18).
func (s *Server) variableGroups(c *call) error {
	limit, after, err := page(c)
	if err != nil {
		return err
	}
	gs, err := store.ListVariableGroups(c.ctx(), s.pool, c.p.Visibility(rbac.VariableGroupsView), after, limit)
	if err != nil {
		return err
	}
	items := make([]variableGroupJSON, len(gs))
	for i, g := range gs {
		items[i] = toGroup(g)
	}
	writeJSON(c.w, http.StatusOK, paged(items, limit, func(g variableGroupJSON) int64 { return g.ID }))
	return nil
}

func (s *Server) createVariableGroup(c *call) error {
	var b struct {
		Project, Name string
		Variables     map[string]store.GroupVariable
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	if n := utf8.RuneCountInString(b.Name); n < 1 || n > 100 {
		return badRequest("name must be 1 to 100 characters")
	}
	if err := c.project(&b.Project); err != nil {
		return err
	}
	// The caller will own what they create (plan R18).
	if err := access(c, rbac.VariableGroupsCreate, b.Project, true, "project"); err != nil {
		return err
	}
	g := store.VariableGroup{Project: b.Project, Name: b.Name, CreatedBy: &c.p.User.ID}
	data, err := s.sealGroup(&g, b.Variables, nil)
	if err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) (err error) {
		g, err = store.CreateVariableGroup(c.ctx(), tx, g)
		switch {
		case errors.Is(err, store.ErrNotFound):
			return notFound("project")
		case errors.Is(err, store.ErrConflict):
			return conflictErr("variable group %q exists in project %q", g.Name, g.Project)
		case err != nil:
			return err
		}
		return c.audit(tx, "variablegroup.create", "variablegroup", itoa(g.ID), map[string]any{"project": g.Project,
			"name": g.Name, "variables": data})
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusCreated, toGroup(g))
	return nil
}

// pathGroup loads the {id} variable group and checks perm in its project.
func (s *Server) pathGroup(c *call, perm rbac.Permission) (store.VariableGroup, error) {
	id, err := pathID(c, "id")
	if err != nil {
		return store.VariableGroup{}, notFound("variable group")
	}
	g, err := store.VariableGroupByID(c.ctx(), s.pool, id)
	if errors.Is(err, store.ErrNotFound) {
		return g, notFound("variable group")
	}
	if err != nil {
		return g, err
	}
	return g, access(c, perm, g.Project, store.Owns(g.CreatedBy, c.p.User.ID), "variable group")
}

// groupChange is changed for a group's variables. A secret never shows its value, before or after:
// only that it was there, and whether the new one differs.
func groupChange(data map[string]any, was map[string]store.GroupVariable, secrets map[string]string, now map[string]store.GroupVariable) map[string]any {
	a, b := map[string]any{}, map[string]any{}
	for name, v := range was {
		if a[name] = "***"; !v.IsSecret && v.Value != nil && !now[name].IsSecret {
			a[name] = *v.Value
		}
	}
	for name, v := range now {
		switch {
		case !v.IsSecret && v.Value != nil:
			b[name] = *v.Value
		case !v.IsSecret:
			b[name] = ""
		case v.Value == nil || was[name].IsSecret && *v.Value == secrets[name]:
			b[name] = "***"
		default:
			b[name] = "*** (new value)"
		}
	}
	return changed(data, a, b)
}

// updateVariableGroup replaces a group's variables (R5); its name and project never change.
func (s *Server) updateVariableGroup(c *call) error {
	var b struct {
		Variables map[string]store.GroupVariable
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	g, err := s.pathGroup(c, rbac.VariableGroupsEdit)
	if err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) (err error) {
		if g, err = store.LockVariableGroup(c.ctx(), tx, g.ID); err != nil {
			return err
		}
		old, err := s.opts.Sealer.OpenGroup(g.Secrets)
		if err != nil {
			return err
		}
		was := g.Variables
		data, err := s.sealGroup(&g, b.Variables, old)
		if err != nil {
			return err
		}
		if err := store.UpdateVariableGroup(c.ctx(), tx, g); err != nil {
			return err
		}
		return c.audit(tx, "variablegroup.update", "variablegroup", itoa(g.ID), groupChange(map[string]any{"project": g.Project,
			"name": g.Name, "variables": data}, was, old, b.Variables))
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("variable group")
	}
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, toGroup(g))
	return nil
}

// deleteVariableGroup deletes a group, even one that pipelines name (R7).
func (s *Server) deleteVariableGroup(c *call) error {
	g, err := s.pathGroup(c, rbac.VariableGroupsDelete)
	if err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := store.DeleteVariableGroup(c.ctx(), tx, g.ID); err != nil {
			return err
		}
		return c.audit(tx, "variablegroup.delete", "variablegroup", itoa(g.ID), map[string]any{"project": g.Project, "name": g.Name})
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("variable group")
	}
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}
