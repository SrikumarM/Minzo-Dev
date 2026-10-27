// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/rbac"
	"github.com/batikair/pipelines/internal/server/store"
)

// changeRoutes declares the run change and run facets routes (ADR 0026); table appends them.
func (s *Server) changeRoutes() []route {
	r := func(pattern string, h func(*call) error) route {
		return route{Route: rbac.Route{Method: "GET", Pattern: pattern, Perm: rbac.RunsView, Judged: rbac.Project}, h: h}
	}
	return []route{r("/api/runs/{id}/change", s.runChange), r("/api/runs/facets", s.runFacets)}
}

// maxChangedPaths is how many changed paths the change route lists.
const maxChangedPaths = 200

// emptyTree is the SHA-1 of the empty tree, which a root commit's changes are measured from.
const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

var errCommitUnavailable = &apiError{status: http.StatusNotFound, code: "commit_unavailable",
	msg: "the server no longer holds this run's commit"}

// runChange returns the commit run {id} builds and the paths it changed against its first parent,
// up to maxChangedPaths. It reads only the server's mirror, so a commit the mirror has dropped is
// 404 commit_unavailable (TD-41).
func (s *Server) runChange(c *call) error {
	r, err := s.pathRun(c, rbac.RunsView)
	if err != nil {
		return err
	}
	if r.SourceSHA == "" || s.opts.Mirrors == nil || s.opts.Sealer == nil {
		return errCommitUnavailable
	}
	pl, err := store.PipelineByID(c.ctx(), s.pool, r.PipelineID)
	if err != nil {
		return err
	}
	conn, err := store.ConnectionByID(c.ctx(), s.pool, pl.ConnectionID)
	if err != nil {
		return err
	}
	remote, err := gitprovider.RemoteOf(s.opts.Sealer, conn, pl.Repo)
	if err != nil {
		return err
	}
	m := s.opts.Mirrors.Mirror(pl.RepositoryID, remote)
	if ok, err := m.HasCommit(c.ctx(), r.SourceSHA); err != nil || !ok {
		return errCommitUnavailable
	}
	commit, err := m.Commit(c.ctx(), r.SourceSHA)
	if err != nil {
		return errCommitUnavailable
	}
	paths := []string{}
	from := commit.Parent
	if from == "" {
		from = emptyTree
	}
	if all, err := m.ChangedPaths(c.ctx(), from, r.SourceSHA); err == nil { // a parent the mirror lacks lists none
		paths = all
	}
	total := len(paths)
	paths = paths[:min(total, maxChangedPaths)]
	writeJSON(c.w, http.StatusOK, struct {
		SHA        string   `json:"sha"`
		ShortSHA   string   `json:"shortSha"`
		Subject    string   `json:"subject"`
		Body       string   `json:"body"`
		Author     string   `json:"author"`
		Parent     string   `json:"parent"` // "": a root commit
		Paths      []string `json:"paths"`
		TotalPaths int      `json:"totalPaths"` // the number the commit changed, which paths may not all list
	}{r.SourceSHA, r.SourceSHA[:min(len(r.SourceSHA), 8)], commit.Subject, commit.Body, commit.AuthorName, commit.Parent, paths, total})
	return nil
}

// runFacets returns the values the Runs filters of ?project= offer: the repositories, requesters
// and branches of its newest 1,000 runs the caller sees, each at most 100.
func (s *Server) runFacets(c *call) error {
	project := c.r.URL.Query().Get("project")
	if project == "" {
		return badRequest("project is required")
	}
	if err := c.project(&project); err != nil {
		return err
	}
	if !c.p.Can(rbac.RunsView, project) {
		return notFound("project")
	}
	f, err := store.RunFacetsOf(c.ctx(), s.pool, project, c.p.Visibility(rbac.RunsView))
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, struct {
		Repositories []string `json:"repositories"`
		Requesters   []string `json:"requesters"`
		Branches     []string `json:"branches"`
	}{f.Repositories, f.Requesters, f.Branches})
	return nil
}
