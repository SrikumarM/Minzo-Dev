// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// folderRoutes declares the pipeline folder routes (ADR 0025); table appends them. The path of a
// delete is the query ?path= because it holds '/'.
func (s *Server) folderRoutes() []route {
	r := func(method string, perm rbac.Permission, h func(*call) error) route {
		return route{Route: rbac.Route{Method: method, Pattern: "/api/projects/{p}/folders", Perm: perm, Judged: rbac.Project}, h: h}
	}
	return []route{
		r("GET", rbac.PipelinesView, s.folders),
		r("POST", rbac.PipelinesFoldersCreate, s.createFolder),
		r("PATCH", rbac.PipelinesMove, s.renameFolder),
		critical("folder.delete", r("DELETE", rbac.PipelinesFoldersDelete, s.deleteFolder)),
	}
}

// folderJSON is a folder record. A folder that only a pipeline uses has none.
type folderJSON struct {
	ID        int64  `json:"id"`
	Path      string `json:"path"`
	CreatedAt string `json:"createdAt"`
}

func toFolder(f store.Folder) folderJSON {
	return folderJSON{ID: f.ID, Path: f.Path, CreatedAt: ts(f.CreatedAt)}
}

func (s *Server) folders(c *call) error {
	limit, after, err := page(c)
	if err != nil {
		return err
	}
	fs, err := store.ListFolders(c.ctx(), s.pool, c.r.PathValue("p"), c.p.Visibility(rbac.PipelinesView), after, limit)
	if err != nil {
		return err
	}
	items := make([]folderJSON, len(fs))
	for i, f := range fs {
		items[i] = toFolder(f)
	}
	writeJSON(c.w, http.StatusOK, paged(items, limit, func(f folderJSON) int64 { return f.ID }))
	return nil
}

// createFolder stores a folder record in the spelling the project already uses for each segment.
func (s *Server) createFolder(c *call) error {
	var b struct{ Path string }
	if err := decode(c, &b); err != nil {
		return err
	}
	project := c.r.PathValue("p")
	// Without pipelines.view the caller must not write a folder or learn paths from the 409 text.
	if err := access(c, rbac.PipelinesFoldersCreate, project, true, "project"); err != nil {
		return err
	}
	if b.Path == "" {
		return badRequest("send path")
	}
	if err := checkFolder(b.Path); err != nil {
		return err
	}
	var f store.Folder
	err := s.tx(c, func(tx pgx.Tx) error {
		if err := c.hold(tx); err != nil {
			return err
		}
		var err error
		switch f, err = store.CreateFolder(c.ctx(), tx, project, b.Path, c.p.User.ID); {
		case errors.Is(err, store.ErrNotFound):
			return notFound("project")
		case errors.Is(err, store.ErrConflict):
			return conflictErr("folder %q exists in project %q; names ignore case", b.Path, project)
		case errors.Is(err, store.ErrFolderLimit):
			return badRequest("project %q holds %d folders, the most it can", project, store.MaxFolders)
		case err != nil:
			return err
		}
		return c.audit(tx, "folder.create", "folder", itoa(f.ID), map[string]any{"project": project, "path": f.Path})
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusCreated, toFolder(f))
	return nil
}

// renameFolder changes the last segment of the folder at ?path= to the body's name, cascading the
// new path to the records and the pipelines in it. It rewrites the folder of pipelines the caller may
// not own, so it needs pipelines.move for every pipeline (All scope), as the force delete of a
// pipeline needs runs.delete at All.
func (s *Server) renameFolder(c *call) error {
	path := c.r.URL.Query().Get("path")
	if path == "" {
		return badRequest("send ?path=")
	}
	var b struct{ Name string }
	if err := decode(c, &b); err != nil {
		return err
	}
	name := strings.TrimSpace(b.Name)
	project := c.r.PathValue("p")
	// Without pipelines.view the caller must not learn paths from the 404 or 409 text.
	if err := access(c, rbac.PipelinesMove, project, true, "project"); err != nil {
		return err
	}
	if c.p.Scope(rbac.PipelinesMove, project) != rbac.All {
		return forbidden("own_scope", "renaming a folder moves pipelines you may not own; it needs pipelines.move for all pipelines of the project")
	}
	if name == "" {
		return badRequest("send name")
	}
	if !nameRule.MatchString(name) {
		return badRequest("name must be 1 to 64 characters from A-Z, a-z, 0-9, '.', '_' and '-' starting with a letter or digit")
	}
	newPath := name
	if i := strings.LastIndex(path, "/"); i >= 0 {
		newPath = path[:i+1] + name
	}
	if err := checkFolder(newPath); err != nil {
		return err
	}
	var out string
	err := s.tx(c, func(tx pgx.Tx) error {
		if err := c.hold(tx); err != nil {
			return err
		}
		var err error
		switch out, err = store.RenameFolder(c.ctx(), tx, project, path, name); {
		case errors.Is(err, store.ErrNotFound):
			return notFound("folder")
		case errors.Is(err, store.ErrConflict):
			return conflictErr("folder %q exists in project %q; names ignore case", newPath, project)
		case err != nil:
			return err
		}
		return c.audit(tx, "folder.rename", "folder", path, map[string]any{"project": project, "from": path, "to": out})
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"path": out})
	return nil
}

// deleteFolder removes the record at ?path= when no pipeline and no other record is in or below
// it. shortcut: only an empty folder is deleted, and a folder is not moved into another folder; add a
// parent id and a move route when users reorganise trees (TD-113).
func (s *Server) deleteFolder(c *call) error {
	path := c.r.URL.Query().Get("path")
	if path == "" {
		return badRequest("send ?path=")
	}
	project := c.r.PathValue("p")
	err := s.tx(c, func(tx pgx.Tx) error {
		if err := c.hold(tx); err != nil {
			return err
		}
		f, err := store.FolderByPath(c.ctx(), tx, project, path)
		if errors.Is(err, store.ErrNotFound) {
			return notFound("folder")
		}
		if err != nil {
			return err
		}
		if err := access(c, rbac.PipelinesFoldersDelete, project, store.Owns(f.CreatedBy, c.p.User.ID), "folder"); err != nil {
			return err
		}
		if in, err := store.FolderInUse(c.ctx(), tx, project, f.Path); err != nil {
			return err
		} else if in {
			return &apiError{status: http.StatusConflict, code: "folder_not_empty", reason: "conflict",
				msg: "folder " + f.Path + " holds a pipeline or another folder; remove them first"}
		}
		if err := store.DeleteFolder(c.ctx(), tx, f.ID); err != nil {
			return err
		}
		return c.audit(tx, "folder.delete", "folder", itoa(f.ID), map[string]any{"project": project, "path": f.Path})
	})
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}
