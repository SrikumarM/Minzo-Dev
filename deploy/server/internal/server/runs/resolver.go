// SPDX-License-Identifier: Apache-2.0

package runs

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/batikair/pipelines/internal/pipeline/ytree"
	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/plugins"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/tasks"
)

// session is one compile's view of the server: its file source (source.go) and its resolver. It
// answers for the pipeline's project, through the pipeline's connection unless a repository
// resource names another.
type session struct {
	ctx   context.Context
	c     *Creator
	req   Request
	conn  store.Connection   // the pipeline's own connection
	repos map[string]*pinned // by alias, self included
	err   error              // the first database error; it fails the whole compile, not one pipeline
}

// pinned is a repository a run reads, and the commit it is pinned to.
type pinned struct {
	id     int64 // the repositories row, which names the mirror
	mirror *gitprovider.Mirror
	ref    string // the full ref it was pinned from; "": pinned by SHA
	sha    string
	pull   *gitprovider.PullRequest // the pull request whose head self builds
	// files is the pinned version of a template library (ADR 0027), which has no mirror; nil for git.
	files map[string]string
}

// Pin resolves a repository resource's ref, a branch, tag or SHA, to a commit on the mirror (KTD14).
// A SHA is fetched when the mirror lacks it; a branch or tag is read after fetching every branch
// and tag. An override in the request pins the alias to the triggering ref and commit instead. A
// pull request from a fork pins none: its author chose the file, and a pin fetches with the
// connection's token before any fork policy can act (M7 sets that policy).
func (s *session) Pin(repo ytree.Repo, ref string) (string, error) {
	if pr := s.req.PullRequest; pr != nil && pr.Fork {
		return "", errors.New("a pull request from a fork cannot pin repository resources")
	}
	if repo.Type == "library" {
		return s.pinLibrary(repo, ref)
	}
	conn, err := s.connection(repo.Endpoint)
	switch {
	case err != nil:
		return "", err
	case !gitprovider.IsGit(conn.Kind):
		return "", fmt.Errorf("connection '%s' is a %s connection, not a git connection", conn.Name, conn.Kind)
	case repo.Type != "git" && repo.Type != conn.Kind:
		return "", fmt.Errorf("a repository of type %s needs a %s connection, and '%s' is a %s connection", repo.Type, repo.Type, conn.Name, conn.Kind)
	}
	remote, err := gitprovider.RemoteOf(s.c.Sealer, conn, repo.Name)
	if err != nil {
		return "", err
	}
	r, err := store.UpsertRepository(s.ctx, s.c.DB, conn.ID, repo.Name)
	if err != nil {
		return "", s.dbErr(err)
	}
	p := &pinned{id: r.ID, mirror: s.c.Mirrors.Mirror(r.ID, remote)}
	switch o, ok := s.req.Repositories[repo.Alias]; {
	case ok:
		p.ref, p.sha = o.Ref, o.SHA
		err = p.mirror.EnsureCommit(s.ctx, o.SHA, nil)
	case gitprovider.ValidSHA(ref):
		p.sha = ref
		err = p.mirror.EnsureCommit(s.ctx, ref, nil)
	default:
		p.ref = fullRef(ref)
		if err = p.mirror.Fetch(s.ctx); err == nil {
			p.sha, err = p.mirror.RevParse(s.ctx, p.ref)
		}
	}
	if err != nil {
		return "", err
	}
	s.repos[repo.Alias] = p
	return p.sha, nil
}

// pinLibrary pins a repository resource of type library to a version of the project's library of
// that name; an override in the request (a rerun or redeploy) names the version by id.
func (s *session) pinLibrary(repo ytree.Repo, ref string) (string, error) {
	if o, ok := s.req.Repositories[repo.Alias]; ok {
		ref = o.SHA
	}
	v, full, err := store.PinTemplateLibrary(s.ctx, s.c.DB, s.req.Pipeline.Project, repo.Name, ref)
	if err != nil {
		return "", err
	}
	if v.Files == nil {
		v.Files = map[string]string{}
	}
	s.repos[repo.Alias] = &pinned{ref: full, sha: v.ID, files: v.Files}
	return v.ID, nil
}

func (s *session) PoolExists(name string) bool {
	ok, err := store.PoolExists(s.ctx, s.c.DB, name)
	return ok && s.dbErr(err) == nil
}

func (s *session) EnvironmentExists(name string) bool {
	ok, err := store.EnvironmentExists(s.ctx, s.c.DB, s.req.Pipeline.Project, name)
	return ok && s.dbErr(err) == nil
}

// CheckConnection refuses a step input's connection that is missing from the project, of another
// kind (connection:git takes any git kind), or a git connection that polls or reports status,
// whose token must stay on the server (R12, docs/git-hosts.md section 7.1).
func (s *session) CheckConnection(name, kind string) error {
	c, err := s.connection(name)
	switch {
	case err != nil:
		return err
	case !gitprovider.InputTakes(kind, c.Kind):
		return fmt.Errorf("connection '%s' is a %s connection, not %s", name, c.Kind, kind)
	case gitprovider.IsGit(c.Kind) && (c.ReportStatus || c.TriggerMode == "poll" || c.TriggerMode == "both"):
		return fmt.Errorf("connection '%s' polls its host or reports status, so a step cannot use it", name)
	}
	return nil
}

// PluginTask returns the highest imported major.x.y of plugin task name (ADR 0029); nil, nil for
// none.
func (s *session) PluginTask(name string, major int) (*tasks.Task, error) {
	t, err := plugins.Latest(s.ctx, s.c.DB, name, major)
	return t, s.dbErr(err)
}

// connection returns the project's connection named name, or the pipeline's own for "".
func (s *session) connection(name string) (store.Connection, error) {
	if name == "" {
		return s.conn, nil
	}
	c, err := store.ConnectionByName(s.ctx, s.c.DB, s.req.Pipeline.Project, name)
	if errors.Is(err, store.ErrNotFound) {
		return c, fmt.Errorf("connection '%s' does not exist in project '%s'", name, s.req.Pipeline.Project)
	}
	return c, s.dbErr(err)
}

// dbErr keeps the first database error, so the compile fails as a whole instead of reporting a
// diagnostic the database caused.
func (s *session) dbErr(err error) error {
	if err != nil && s.err == nil {
		s.err = err
	}
	return err
}

// fullRef writes a short branch name as refs/heads/<name>; a full ref stays as it is.
func fullRef(ref string) string {
	if strings.HasPrefix(ref, "refs/") {
		return ref
	}
	return "refs/heads/" + ref
}
