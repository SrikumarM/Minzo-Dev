// SPDX-License-Identifier: Apache-2.0

package api

import (
	"cmp"
	"errors"
	"io/fs"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/pipeline/ytree"
	"minzo.dev/minzo/internal/server/gitprovider"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// maxCommitMessage bounds the message of a commit the YAML editor makes.
const maxCommitMessage = 2000

type pipelineYAMLJSON struct {
	Branch string `json:"branch"`
	// Commit is the branch head the file was read at; an edit names it so a newer push is not lost.
	Commit string `json:"commit"`
	Path   string `json:"path"`
	Exists bool   `json:"exists"`
	YAML   string `json:"yaml"`
	// Draft is the caller's own uncommitted edits, when they saved some.
	Draft *pipelineDraftJSON `json:"draft,omitempty"`
}

// pipelineMirror returns the server's mirror of pipeline p's repository.
func (s *Server) pipelineMirror(c *call, p store.Pipeline) (*gitprovider.Mirror, error) {
	if s.opts.Mirrors == nil || s.opts.Sealer == nil {
		return nil, badGateway("this server reads no git repository")
	}
	conn, err := store.ConnectionByID(c.ctx(), s.pool, p.ConnectionID)
	if err != nil {
		return nil, err
	}
	remote, err := gitprovider.RemoteOf(s.opts.Sealer, conn, p.Repo)
	if err != nil {
		return nil, err
	}
	return s.opts.Mirrors.Mirror(p.RepositoryID, remote), nil
}

// editBranch is ?branch= or the body's branch, without refs/heads/; "" is the default branch.
func editBranch(p store.Pipeline, branch string) (string, error) {
	branch = strings.TrimPrefix(branch, "refs/heads/")
	if branch == "" {
		branch = p.DefaultBranch
	}
	if gitprovider.CheckRef("refs/heads/"+branch) != nil {
		return "", badRequest("branch must be a branch name")
	}
	return branch, nil
}

// pipelineYAML returns the pipeline file at the head of ?branch= (the default branch when absent),
// fetched from the host, with the commit an edit starts from. A branch without the file is
// exists false, so the editor can create it.
func (s *Server) pipelineYAML(c *call) error {
	p, err := s.projectPipeline(c, rbac.PipelinesView)
	if err != nil {
		return err
	}
	branch, err := editBranch(p, c.r.URL.Query().Get("branch"))
	if err != nil {
		return err
	}
	m, err := s.pipelineMirror(c, p)
	if err != nil {
		return err
	}
	if err := m.Fetch(c.ctx()); err != nil {
		return hostUnreachable("%s could not be fetched: %v", p.Repo, err)
	}
	head, err := m.RevParse(c.ctx(), "refs/heads/"+branch)
	if err != nil {
		return notFound("branch " + branch)
	}
	body, err := m.ReadFile(c.ctx(), head, p.YAMLPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return unprocessable(nil, "%v", err)
	}
	draft, derr := s.pipelineDraft(c, p, m, body, err)
	if derr != nil {
		return derr
	}
	writeJSON(c.w, http.StatusOK, pipelineYAMLJSON{branch, head, p.YAMLPath, err == nil, string(body), draft})
	return nil
}

// commitPipelineYAML commits the pipeline file to a branch of the repository as the caller, with
// the connection's credentials, on top of the commit the editor read (409 when the branch moved
// since). The host runs its branch policies on the push, and its webhook starts runs as for any
// push. A commit to the default branch also queues a rules refresh. The caller's draft is removed.
// shortcut: the server pushes straight to the branch, so a branch that only takes pull requests refuses it; add "commit to a new branch and open a pull request" when teams protect their branches (TD-144).
func (s *Server) commitPipelineYAML(c *call) error {
	var b struct{ Branch, Commit, YAML, Message string }
	if err := decodeYAML(c, &b); err != nil {
		return err
	}
	p, err := s.projectPipeline(c, rbac.PipelinesEdit)
	if err != nil {
		return err
	}
	branch, err := editBranch(p, b.Branch)
	if err != nil {
		return err
	}
	if !gitprovider.ValidSHA(b.Commit) {
		return badRequest("commit must be the full SHA the file was read at")
	}
	if len(b.YAML) > ytree.MaxBytes {
		return badRequest("yaml is over the %d MB limit", ytree.MaxBytes>>20)
	}
	msg := strings.TrimSpace(b.Message)
	if msg == "" {
		msg = "Update " + p.YAMLPath
	}
	if len(msg) > maxCommitMessage {
		return badRequest("message must be at most %d bytes", maxCommitMessage)
	}
	m, err := s.pipelineMirror(c, p)
	if err != nil {
		return err
	}
	u := c.p.User
	author := gitprovider.Author{Name: cmp.Or(u.DisplayName, u.Username), Email: cmp.Or(u.Email, u.Username+"@ci.invalid")}
	sha, err := m.CommitFile(c.ctx(), branch, b.Commit, p.YAMLPath, []byte(b.YAML), msg+"\n", author)
	switch {
	case errors.Is(err, gitprovider.ErrMoved):
		return conflictErr("%s has new commits since the file was read; reload it and make the change again", branch)
	case errors.Is(err, gitprovider.ErrUnchanged):
		return badRequest("the YAML is unchanged")
	case err != nil:
		return badGateway("the git host did not take the commit: %v", err)
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := c.audit(tx, "pipeline.yaml.commit", "pipeline", itoa(p.ID), map[string]any{"project": p.Project, "name": p.Name,
			"repo": p.Repo, "branch": branch, "path": p.YAMLPath, "commit": sha}); err != nil {
			return err
		}
		if err := store.DeletePipelineDraft(c.ctx(), tx, u.ID, p.ID); err != nil {
			return err
		}
		if branch != p.DefaultBranch {
			return nil
		}
		_, err := store.QueueEvent(c.ctx(), tx, store.NewEvent{Kind: "refresh", RepositoryID: p.RepositoryID, PipelineID: p.ID})
		return err
	})
	if err != nil {
		return err
	}
	s.opts.Wake()
	writeJSON(c.w, http.StatusOK, map[string]string{"branch": branch, "commit": sha})
	return nil
}
