// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/batikair/pipelines/internal/server/rbac"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

type projectJSON struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	CreatedAt string `json:"createdAt"`
}

func (s *Server) roles(c *call) error {
	type roleOut struct {
		ID          string            `json:"id"`
		Name        string            `json:"name"`
		Permissions []rbac.Permission `json:"permissions"`
	}
	items := []roleOut{}
	for _, r := range s.m.Roles() {
		items = append(items, roleOut{r.ID, r.Name, r.Permissions})
	}
	writeJSON(c.w, http.StatusOK, list{Items: items})
	return nil
}

// projects lists every project to a caller with a global role, and otherwise the projects where
// the caller holds a role.
func (s *Server) projects(c *call) error {
	limit, after, err := page(c)
	if err != nil {
		return err
	}
	var only []string
	if !c.p.HasGlobalRole() {
		only = c.p.Projects()
	}
	ps, err := store.ListProjects(c.ctx(), s.pool, only, after, limit)
	if err != nil {
		return err
	}
	items := make([]projectJSON, len(ps))
	for i, p := range ps {
		items[i] = projectJSON{p.ID, p.Name, ts(p.CreatedAt)}
	}
	writeJSON(c.w, http.StatusOK, paged(items, limit, func(p projectJSON) int64 { return p.ID }))
	return nil
}

func (s *Server) createProject(c *call) error {
	var b struct{ Name string }
	if err := decode(c, &b); err != nil {
		return err
	}
	if !projectRule.MatchString(b.Name) {
		return badRequest("name must be 1 to 64 characters from a-z, 0-9, '.', '_' and '-', starting with a letter or digit")
	}
	var p store.Project
	err := s.tx(c, func(tx pgx.Tx) (err error) {
		p, err = store.CreateProject(c.ctx(), tx, b.Name)
		if errors.Is(err, store.ErrConflict) {
			return conflictErr("project %q exists", b.Name)
		}
		if err != nil {
			return err
		}
		return c.audit(tx, "project.create", "project", strconv.FormatInt(p.ID, 10), map[string]any{"name": p.Name})
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusCreated, projectJSON{p.ID, p.Name, ts(p.CreatedAt)})
	return nil
}
