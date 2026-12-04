// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"minzo.dev/minzo/internal/server/objects"
	"minzo.dev/minzo/internal/server/plugins"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/tasks"
)

// taskJSON is a task as GET /api/tasks lists it (R40, KTD15). Its inputs are in the Guide
// (plan R53). A plugin task (ADR 0029) also has plugin, its version and what its task.yaml says
// of it.
type taskJSON struct {
	Name         string            `json:"name"`
	Versions     []string          `json:"versions"`
	BuiltIn      bool              `json:"builtIn"`
	Plugin       bool              `json:"plugin,omitempty"`
	Version      string            `json:"version,omitempty"`
	FriendlyName string            `json:"friendlyName,omitempty"`
	Description  string            `json:"description,omitempty"`
	Category     string            `json:"category,omitempty"`
	Inputs       []tasks.InputView `json:"inputs,omitempty"`
}

// listTasks lists the built-in tasks that ship, in catalogue order, then the highest imported
// version of each major of every plugin task, by name, on one page.
func (s *Server) listTasks(c *call) error {
	ts := s.opts.Tasks.List()
	items := make([]taskJSON, len(ts))
	for i, t := range ts {
		items[i] = taskJSON{Name: t.Name, Versions: []string{t.Version}, BuiltIn: true, Inputs: t.InputViews()}
	}
	ps, err := store.LatestPluginTasks(c.ctx(), s.pool)
	if err != nil {
		return err
	}
	for _, row := range ps {
		p, err := tasks.DecodePlugin(row.Manifest)
		if err != nil {
			return err
		}
		items = append(items, taskJSON{Name: row.Name, Versions: []string{row.Version}, Plugin: true, Version: row.Version,
			FriendlyName: p.FriendlyName, Description: p.Description, Category: p.Category, Inputs: p.Task("").InputViews()})
	}
	writeJSON(c.w, http.StatusOK, list{Items: items})
	return nil
}

// importTask imports the plugin task bundle zip in the body (ADR 0029), as minzo-server task import
// does, with an audit row.
func (s *Server) importTask(c *call) error {
	if ct, _, _ := mime.ParseMediaType(c.r.Header.Get("Content-Type")); ct != "application/zip" {
		return badRequest("send the bundle zip as the body, with Content-Type: application/zip")
	}
	// shortcut: the whole bundle (up to 100 MiB) is held in memory, spool it to a temporary file if replicas run short of memory (TD-217)
	data, err := io.ReadAll(http.MaxBytesReader(c.w, c.r.Body, tasks.MaxBundleZip))
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		return &apiError{status: http.StatusRequestEntityTooLarge, code: "too_large", msg: "a task bundle must be at most " + strconv.Itoa(tasks.MaxBundleZip>>20) + " MiB"}
	case err != nil:
		return badRequest("the body broke off: %v", err)
	}
	p, err := plugins.Import(c.ctx(), s.pool, s.opts.Objects, s.opts.Tasks, data, c.p.User.ID)
	var invalid *plugins.Invalid
	switch {
	case errors.As(err, &invalid):
		return unprocessable(nil, "%v", invalid)
	case errors.Is(err, plugins.ErrExists):
		return &apiError{status: http.StatusConflict, code: "exists", msg: err.Error()}
	case errors.Is(err, store.ErrPluginName):
		return conflictErr("%v", err)
	case errors.Is(err, plugins.ErrNoStore):
		return &apiError{status: http.StatusServiceUnavailable, code: "unavailable", msg: err.Error()}
	case err != nil:
		return err
	}
	writeJSON(c.w, http.StatusCreated, taskJSON{Name: p.Name, Versions: []string{p.Version}, Plugin: true, Version: p.Version,
		FriendlyName: p.FriendlyName, Description: p.Description, Category: p.Category})
	return nil
}

// taskBundle serves the bundle zip of a plugin task version to any agent (ADR 0029): a bundle is
// what an admin imported for every agent to run, and holds no secret of any project.
func (s *Server) taskBundle(c *agentCall) error {
	id := strings.ToLower(c.r.PathValue("id"))
	version, ok := strings.CutSuffix(c.r.PathValue("file"), ".zip")
	if _, _, _, valid := tasks.SemVer(version); !ok || !valid || !tasks.ValidPluginID(id) {
		return notFound("task bundle")
	}
	row, err := store.PluginTaskByVersion(c.r.Context(), s.pool, id, version)
	if errors.Is(err, store.ErrNotFound) {
		return notFound("task bundle")
	}
	if err != nil {
		return err
	}
	b, ok := s.opts.Objects.(objects.Bytes)
	if !ok {
		return plugins.ErrNoStore
	}
	r, err := b.Get(c.r.Context(), row.ObjectKey)
	if err != nil {
		return err
	}
	defer r.Close()
	c.w.Header().Set("Content-Type", "application/zip")
	c.w.Header().Set("Content-Length", strconv.FormatInt(row.Size, 10))
	_, err = io.Copy(c.w, r)
	if err != nil {
		s.log.Warn("task bundle download broke off", "task", row.ID, "version", row.Version, "err", err)
	}
	return nil
}
