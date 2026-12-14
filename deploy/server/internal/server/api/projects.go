// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

type projectJSON struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	CreatedAt string `json:"createdAt"`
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
	if !nameRule.MatchString(b.Name) {
		return badName("name")
	}
	var p store.Project
	err := s.tx(c, func(tx pgx.Tx) (err error) {
		p, err = store.CreateProject(c.ctx(), tx, b.Name)
		if errors.Is(err, store.ErrConflict) {
			return conflictErr("project %q exists; names ignore case", b.Name)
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

// projectUseJSON is what a project holds, for its delete dialog.
type projectUseJSON struct {
	Pipelines        int                   `json:"pipelines"`
	Runs             int                   `json:"runs"`
	Environments     int                   `json:"environments"`
	Resources        []projectResourceJSON `json:"resources"` // agents detached from its environments
	Connections      int                   `json:"connections"`
	VariableGroups   int                   `json:"variableGroups"`
	SecureFiles      int                   `json:"secureFiles"`
	Folders          int                   `json:"folders"`
	Channels         int                   `json:"channels"`
	ArtifactBytes    int64                 `json:"artifactBytes"`
	CacheBytes       int64                 `json:"cacheBytes"`
	RoleUsers        int                   `json:"roleUsers"`
	OnlyHereUsers    []string              `json:"onlyHereUsers"` // they lose every role they hold
	Libraries        int                   `json:"libraries"`
	SyncConnections  []string              `json:"syncConnections"` // libraries that lose their git sync
	SSOMappings      int                   `json:"ssoMappings"`
	ActiveRuns       int                   `json:"activeRuns"`
	DownstreamActive int                   `json:"downstreamActive"`
	Finishing        int                   `json:"finishing"`
}

type projectResourceJSON struct {
	Environment string `json:"environment"`
	Agent       string `json:"agent"`
	Pool        string `json:"pool,omitempty"` // a pool resource's pool; Agent is empty then
	Name        string `json:"name"`
}

func toProjectUse(u store.ProjectUse) projectUseJSON {
	out := projectUseJSON{Pipelines: u.Pipelines, Runs: u.Runs, Environments: u.Environments, Resources: []projectResourceJSON{},
		Connections: u.Connections, VariableGroups: u.VariableGroups, SecureFiles: u.SecureFiles, Folders: u.Folders,
		Channels: u.Channels, ArtifactBytes: u.ArtifactBytes, CacheBytes: u.CacheBytes, RoleUsers: u.RoleUsers,
		OnlyHereUsers: u.OnlyHereUsers, Libraries: u.Libraries, SyncConnections: u.SyncConnections, SSOMappings: u.SSOMappings,
		ActiveRuns: u.ActiveRuns, DownstreamActive: u.DownstreamActive, Finishing: u.Finishing}
	if out.OnlyHereUsers == nil {
		out.OnlyHereUsers = []string{}
	}
	if out.SyncConnections == nil {
		out.SyncConnections = []string{}
	}
	for _, r := range u.Resources {
		out.Resources = append(out.Resources, projectResourceJSON(r))
	}
	return out
}

// projectDeleteAllowed refuses a project delete that would destroy what the caller may not delete
// everywhere, one permission per kind of child the project actually holds. Unlike a pool's
// children, most of these permissions are judged in the project, and a project role replaces the
// global one even when it is lower (rbac/principal.go), so the project's name is what they are
// asked at: a global Admin who is only a Viewer here holds none of them.
func projectDeleteAllowed(c *call, u store.ProjectUse, project string) error {
	for _, need := range []struct {
		perm rbac.Permission
		in   string // the project for a Project-judged permission, "" for a Global-judged one
		n    int
	}{
		{rbac.PipelinesDelete, project, u.Pipelines},
		{rbac.RunsDelete, project, u.Runs},
		{rbac.ConnectionsDelete, project, u.Connections},
		{rbac.EnvironmentsEdit, project, u.Environments},
		{rbac.EnvironmentsResourcesEdit, project, len(u.Resources)},
		{rbac.VariableGroupsDelete, project, u.VariableGroups},
		{rbac.SecureFilesDelete, project, u.SecureFiles},
		{rbac.PipelinesFoldersDelete, project, u.Folders},
		{rbac.NotificationsEdit, project, u.Channels},
		{rbac.UsersEdit, "", u.RoleUsers},
		{rbac.TemplatesEdit, "", u.Libraries + len(u.SyncConnections)},
	} {
		if need.n > 0 && c.p.Scope(need.perm, need.in) != rbac.All {
			return &apiError{status: http.StatusForbidden, code: "forbidden", reason: "permission", perm: string(need.perm),
				msg: "deleting this project deletes what " + string(need.perm) + " guards; it needs that permission for all of them"}
		}
	}
	return nil
}

// projectDeletePreview answers what a project holds, so the dialog can say what a delete destroys.
func (s *Server) projectDeletePreview(c *call) error {
	id, err := pathID(c, "id")
	if err != nil {
		return notFound("project")
	}
	name, err := store.ProjectNameByID(c.ctx(), s.pool, id)
	if errors.Is(err, store.ErrNotFound) {
		return notFound("project")
	}
	if err != nil {
		return err
	}
	u, err := store.ProjectUseOf(c.ctx(), s.pool, id, name)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, toProjectUse(u))
	return nil
}

// deleteProject deletes an empty project. With ?force=true and the project's exact name in the
// body's confirm, it also deletes everything inside it: every pipeline with its runs, logs,
// artifacts and deployment history, every environment, connection with its sealed secrets,
// variable group, secure file, notification channel, pipeline folder and per-project role, and the
// group mappings of an SSO provider and the environment targets of a registration token that name
// it. An unfinished run, a run elsewhere that still
// reads its artifacts, or a run_finished event not handled yet blocks it even with force, and the
// caller needs the permissions that guard each kind of child. The audit log keeps its history.
func (s *Server) deleteProject(c *call) error {
	id, err := pathID(c, "id")
	if err != nil {
		return notFound("project")
	}
	force := c.r.URL.Query().Get("force") == "true"
	var b struct{ Confirm string }
	if force {
		if err := decode(c, &b); err != nil {
			return err
		}
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		name, err := store.LockProject(c.ctx(), tx, id)
		if err != nil {
			return err
		}
		if force && b.Confirm != name {
			return refused(http.StatusBadRequest, "confirm_mismatch", "confirm must be the project name %q exactly", name)
		}
		if err := store.LockProjectRuns(c.ctx(), tx, id); err != nil {
			return err
		}
		u, err := store.ProjectUseOf(c.ctx(), tx, id, name)
		if err != nil {
			return err
		}
		// The three run blockers are reported only once force is asked: without it, "the project is
		// not empty" is the reason the caller has to act on, and a project with a run is never empty.
		if !force && u.InUse() {
			return refused(http.StatusConflict, "project_in_use", "project %q is not empty: %s", name, projectUses(u))
		}
		switch {
		case u.ActiveRuns > 0:
			return refused(http.StatusConflict, "active_runs",
				"project %q has %d unfinished runs; cancel them or wait until they finish, then delete it", name, u.ActiveRuns)
		case u.DownstreamActive > 0:
			return refused(http.StatusConflict, "downstream_active",
				"%d runs of other projects still read the artifacts of project %q (unfinished, or redeploy sources); wait until they finish, or delete their redeploy runs first",
				u.DownstreamActive, name)
		case u.Finishing > 0:
			return refused(http.StatusConflict, "run_finishing",
				"a run of project %q has just finished and its triggers are being handled; try again in a moment", name)
		}
		if err := projectDeleteAllowed(c, u, name); err != nil {
			return err
		}
		if err := store.DeleteProject(c.ctx(), tx, id, name); err != nil {
			return err
		}
		return c.audit(tx, "project.delete", "project", strconv.FormatInt(id, 10), map[string]any{"name": name, "force": force,
			"pipelines": u.Pipelines, "runs": u.Runs, "artifactBytes": u.ArtifactBytes, "cacheBytes": u.CacheBytes,
			"environments": u.Environments, "connections": u.Connections, "variableGroups": u.VariableGroups,
			"secureFiles": u.SecureFiles, "folders": u.Folders, "channels": u.Channels, "roleUsers": u.RoleUsers,
			"onlyHereUsers": u.OnlyHereUsers, "resources": len(u.Resources), "ssoMappings": u.SSOMappings})
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("project")
	}
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// projectUses lists what a project holds, for the project_in_use message.
func projectUses(u store.ProjectUse) string {
	var parts []string
	for _, p := range []struct {
		n    int
		what string
	}{{u.Pipelines, "pipelines"}, {u.Runs, "runs"}, {u.Environments, "environments"}, {u.Connections, "connections"},
		{u.VariableGroups, "variable groups"}, {u.SecureFiles, "secure files"}, {u.Folders, "pipeline folders"},
		{u.Channels, "notification channels"}, {u.RoleUsers, "users with a role here"}, {u.Libraries, "template libraries"},
		{u.SSOMappings, "SSO group mappings"}} {
		if p.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", p.n, p.what))
		}
	}
	return strings.Join(parts, "; ") + "; delete it with force=true to delete all of it, which cannot be undone"
}
