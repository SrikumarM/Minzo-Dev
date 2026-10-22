// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"

	"github.com/batikair/pipelines/internal/server/checks"
	"github.com/batikair/pipelines/internal/server/rbac"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

type environmentJSON struct {
	ID        int64  `json:"id"`
	Project   string `json:"project"`
	Name      string `json:"name"`
	Resources int    `json:"resources"`
	CreatedAt string `json:"createdAt"`
}

func toEnvironment(e store.Environment) environmentJSON {
	return environmentJSON{ID: e.ID, Project: e.Project, Name: e.Name, Resources: e.Resources, CreatedAt: ts(e.CreatedAt)}
}

type resourceJSON struct {
	ID          int64    `json:"id"`
	Name        string   `json:"name"`
	AgentID     int64    `json:"agentId"`
	AgentStatus string   `json:"agentStatus"`
	Enabled     bool     `json:"enabled"`
	Tags        []string `json:"tags"`
}

func toResource(r store.Resource) resourceJSON {
	return resourceJSON{ID: r.ID, Name: r.Name, AgentID: r.AgentID, AgentStatus: r.AgentState, Enabled: r.Enabled, Tags: r.Tags}
}

// environments lists every environment to a caller with a global role, and otherwise the
// environments of the projects where the caller holds a role.
func (s *Server) environments(c *call) error {
	limit, after, err := page(c)
	if err != nil {
		return err
	}
	var only []string
	if !c.p.HasGlobalRole() {
		only = c.p.Projects()
	}
	es, err := store.ListEnvironments(c.ctx(), s.pool, only, after, limit)
	if err != nil {
		return err
	}
	items := make([]environmentJSON, len(es))
	for i, e := range es {
		items[i] = toEnvironment(e)
	}
	writeJSON(c.w, http.StatusOK, paged(items, limit, func(e environmentJSON) int64 { return e.ID }))
	return nil
}

// inProject checks perm in project. A caller who cannot read the project gets 404 for what, as if
// it did not exist (docs/rbac.md).
func inProject(c *call, perm rbac.Permission, project, what string) error {
	if !c.p.Can(rbac.Read, project) {
		return notFound(what)
	}
	if !c.p.Can(perm, project) {
		return missing(perm)
	}
	return nil
}

func (s *Server) createEnvironment(c *call) error {
	var b struct{ Project, Name string }
	if err := decode(c, &b); err != nil {
		return err
	}
	if !projectRule.MatchString(b.Name) {
		return badName("name")
	}
	if err := inProject(c, rbac.EnvironmentsManage, b.Project, "project"); err != nil {
		return err
	}
	var e store.Environment
	err := s.tx(c, func(tx pgx.Tx) (err error) {
		e, err = store.CreateEnvironment(c.ctx(), tx, b.Project, b.Name)
		switch {
		case errors.Is(err, store.ErrNotFound):
			return notFound("project")
		case errors.Is(err, store.ErrConflict):
			return conflictErr("environment %q exists in project %q", b.Name, b.Project)
		case err != nil:
			return err
		}
		return c.audit(tx, "environment.create", "environment", itoa(e.ID), map[string]any{"project": e.Project, "name": e.Name})
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusCreated, toEnvironment(e))
	return nil
}

// pathEnvironment loads the {id} environment and checks perm in its project.
func (s *Server) pathEnvironment(c *call, perm rbac.Permission) (store.Environment, error) {
	id, err := pathID(c, "id")
	if err != nil {
		return store.Environment{}, notFound("environment")
	}
	e, err := store.EnvironmentByID(c.ctx(), s.pool, id)
	if errors.Is(err, store.ErrNotFound) {
		return e, notFound("environment")
	}
	if err != nil {
		return e, err
	}
	return e, inProject(c, perm, e.Project, "environment")
}

func (s *Server) resources(c *call) error {
	e, err := s.pathEnvironment(c, rbac.Read)
	if err != nil {
		return err
	}
	limit, after, err := page(c)
	if err != nil {
		return err
	}
	rs, err := store.ListResources(c.ctx(), s.pool, e.ID, after, limit)
	if err != nil {
		return err
	}
	items := make([]resourceJSON, len(rs))
	for i, r := range rs {
		items[i] = toResource(r)
	}
	writeJSON(c.w, http.StatusOK, paged(items, limit, func(r resourceJSON) int64 { return r.ID }))
	return nil
}

// updateResource replaces a resource's tags.
func (s *Server) updateResource(c *call) error {
	var b struct{ Tags *[]string }
	if err := decode(c, &b); err != nil {
		return err
	}
	if b.Tags == nil {
		return badRequest("send tags")
	}
	e, err := s.pathEnvironment(c, rbac.EnvironmentsManage)
	if err != nil {
		return err
	}
	id, err := pathID(c, "resourceId")
	if err != nil {
		return notFound("resource")
	}
	var r store.Resource
	err = s.tx(c, func(tx pgx.Tx) (err error) {
		if r, err = store.SetResourceTags(c.ctx(), tx, e.ID, id, cleanTags(*b.Tags)); err != nil {
			return err
		}
		return c.audit(tx, "environment.resource.update", "environment_resource", itoa(r.ID), map[string]any{
			"project": e.Project, "environment": e.Name, "name": r.Name, "agentId": r.AgentID, "tags": r.Tags})
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("resource")
	}
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, toResource(r))
	return nil
}

// deleteResource removes a resource from its environment; the agent stays in its pool.
func (s *Server) deleteResource(c *call) error {
	e, err := s.pathEnvironment(c, rbac.EnvironmentsManage)
	if err != nil {
		return err
	}
	id, err := pathID(c, "resourceId")
	if err != nil {
		return notFound("resource")
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		r, err := store.DeleteResource(c.ctx(), tx, e.ID, id)
		if err != nil {
			return err
		}
		return c.audit(tx, "environment.resource.remove", "environment_resource", itoa(r.ID), map[string]any{
			"project": e.Project, "environment": e.Name, "name": r.Name, "agentId": r.AgentID})
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("resource")
	}
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// checks returns an environment's checks in order (R1).
func (s *Server) checks(c *call) error {
	e, err := s.pathEnvironment(c, rbac.Read)
	if err != nil {
		return err
	}
	cs, err := store.ChecksOfEnvironment(c.ctx(), s.pool, e.ID)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, cs)
	return nil
}

// replaceChecks replaces an environment's checks with the posted list, whose order becomes theirs
// (R1, R2, R4). A list that breaks a rule, or names an approver user who does not exist, leaves the
// stored list as it was.
func (s *Server) replaceChecks(c *call) error {
	var b []checks.Check
	if err := decode(c, &b); err != nil {
		return err
	}
	e, err := s.pathEnvironment(c, rbac.EnvironmentsManage)
	if err != nil {
		return err
	}
	list, err := checks.Validate(b, s.m.Known)
	if err != nil {
		return unprocessable(nil, "%v", err)
	}
	kinds, configs := make([]string, len(list)), make([]string, len(list))
	for i, ch := range list {
		kinds[i], configs[i] = ch.Kind, string(ch.Config)
	}
	var stored []store.Check
	err = s.tx(c, func(tx pgx.Tx) error {
		for i, ch := range list {
			if ch.Kind != checks.ApprovalKind {
				continue
			}
			a, _ := checks.DecodeApproval(ch.Config)
			for _, name := range a.ApproverUsers {
				_, err := store.UserByName(c.ctx(), tx, name)
				if errors.Is(err, store.ErrNotFound) {
					return unprocessable(nil, "check %d (approval): approverUsers: no user %q", i, name)
				}
				if err != nil {
					return err
				}
			}
		}
		old, cs, err := store.ReplaceChecks(c.ctx(), tx, e.ID, kinds, configs)
		if err != nil {
			return err
		}
		stored = cs
		return c.audit(tx, "environment.checks.update", "environment", itoa(e.ID), map[string]any{
			"project": e.Project, "environment": e.Name, "old": old, "new": cs})
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("environment")
	}
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, stored)
	return nil
}
