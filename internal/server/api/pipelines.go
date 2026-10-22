// SPDX-License-Identifier: Apache-2.0

package api

import (
	"cmp"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

type pipelineJSON struct {
	ID            int64   `json:"id"`
	Name          string  `json:"name"`
	Connection    string  `json:"connection"`
	Repo          string  `json:"repo"`
	DefaultBranch string  `json:"defaultBranch"`
	YAMLPath      string  `json:"yamlPath"`
	StatusName    string  `json:"statusName"`
	RulesError    *string `json:"rulesError"` // why the last read of the default-branch file failed (R8)
	CreatedAt     string  `json:"createdAt"`
}

func toPipeline(p store.Pipeline) pipelineJSON {
	out := pipelineJSON{ID: p.ID, Name: p.Name, Connection: p.Connection, Repo: p.Repo, DefaultBranch: p.DefaultBranch,
		YAMLPath: p.YAMLPath, StatusName: p.StatusName, CreatedAt: ts(p.CreatedAt)}
	if p.RulesError != "" {
		out.RulesError = &p.RulesError
	}
	return out
}

func (s *Server) pipelines(c *call) error {
	limit, after, err := page(c)
	if err != nil {
		return err
	}
	ps, err := store.ListPipelines(c.ctx(), s.pool, c.r.PathValue("p"), after, limit)
	if err != nil {
		return err
	}
	items := make([]pipelineJSON, len(ps))
	for i, p := range ps {
		items[i] = toPipeline(p)
	}
	writeJSON(c.w, http.StatusOK, paged(items, limit, func(p pipelineJSON) int64 { return p.ID }))
	return nil
}

// createPipeline registers a pipeline on a repository of a git connection of the project. The
// repository and default branch are checked with the host; the file itself is read by the refresh
// the registration queues, so a missing or broken file still registers (AS3).
func (s *Server) createPipeline(c *call) error {
	var b struct {
		Name, Connection, Repo, DefaultBranch, YAMLPath, StatusName string
		Settings                                                    struct{ Variables map[string]string }
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	b.StatusName = cmp.Or(b.StatusName, b.Name)
	for _, f := range [][2]string{{"name", b.Name}, {"statusName", b.StatusName}} {
		if n := utf8.RuneCountInString(f[1]); n < 1 || n > 100 {
			return badRequest("%s must be 1 to 100 characters", f[0])
		}
	}
	if b.YAMLPath == "" {
		return badRequest("send yamlPath")
	}
	b.DefaultBranch = strings.TrimPrefix(b.DefaultBranch, "refs/heads/")
	branch := "refs/heads/" + b.DefaultBranch
	if gitprovider.CheckRef(branch) != nil {
		return badRequest("defaultBranch must be a branch name")
	}
	project := c.r.PathValue("p")
	conn, err := store.ConnectionByName(c.ctx(), s.pool, project, b.Connection)
	if errors.Is(err, store.ErrNotFound) {
		return unprocessable(nil, "project %q has no connection %q", project, b.Connection)
	}
	if err != nil {
		return err
	}
	if !gitprovider.IsGit(conn.Kind) {
		return unprocessable(nil, "connection %q is a %s connection, not a git one", conn.Name, conn.Kind)
	}
	auth, err := gitprovider.OpenAuth(s.opts.Sealer, conn)
	if err != nil {
		return err
	}
	remote, err := gitprovider.NewRemote(conn.Kind, conn.URL, b.Repo, auth)
	if err != nil {
		return badRequest("repo: %v", err)
	}
	// ls-remote needs no mirror folder, so the repository may not exist yet: 0 names none.
	refs, err := s.opts.Mirrors.Mirror(0, remote).LsRemote(c.ctx(), branch)
	if err != nil {
		return unprocessable(nil, "cannot read repository %s: %v", b.Repo, err)
	}
	if refs[branch] == "" {
		return unprocessable(nil, "repository %s has no branch %s", b.Repo, b.DefaultBranch)
	}
	var p store.Pipeline
	err = s.tx(c, func(tx pgx.Tx) error {
		repo, err := store.UpsertRepository(c.ctx(), tx, conn.ID, b.Repo)
		if err != nil {
			return err
		}
		p, err = store.CreatePipeline(c.ctx(), tx, store.NewPipeline{Project: project, Name: b.Name, RepositoryID: repo.ID,
			DefaultBranch: b.DefaultBranch, YAMLPath: b.YAMLPath, StatusName: b.StatusName, Variables: b.Settings.Variables})
		if errors.Is(err, store.ErrConflict) {
			return conflictErr("pipeline %q exists in project %q, or another pipeline on that repository uses statusName %q",
				b.Name, project, b.StatusName)
		}
		if err != nil {
			return err
		}
		if err := c.audit(tx, "pipeline.create", "pipeline", itoa(p.ID), map[string]any{"project": p.Project, "name": p.Name,
			"connection": p.Connection, "repo": p.Repo, "defaultBranch": p.DefaultBranch, "yamlPath": p.YAMLPath,
			"statusName": p.StatusName, "variables": slices.Sorted(maps.Keys(p.Variables))}); err != nil {
			return err
		}
		if _, err := store.QueueEvent(c.ctx(), tx, store.NewEvent{Kind: "refresh", RepositoryID: repo.ID, PipelineID: p.ID}); err != nil {
			return err
		}
		return store.SyncPollSet(c.ctx(), tx)
	})
	if err != nil {
		return err
	}
	s.opts.Wake()
	writeJSON(c.w, http.StatusCreated, toPipeline(p))
	return nil
}
