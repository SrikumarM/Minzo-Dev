// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"

	"github.com/batikair/pipelines/internal/server/rbac"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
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
		r("DELETE", rbac.PipelinesFoldersDelete, s.deleteFolder),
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

// deleteFolder removes the record at ?path= when no pipeline and no other record is in or below
// it. shortcut: only an empty folder is deleted, and a folder is neither renamed nor moved; add a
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
