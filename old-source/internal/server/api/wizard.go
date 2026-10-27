// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/batikair/pipelines/internal/pipeline/diag"
	"github.com/batikair/pipelines/internal/pipeline/ytree"
	"github.com/batikair/pipelines/internal/server/compiler"
	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/rbac"
	"github.com/batikair/pipelines/internal/server/starters"
	"github.com/batikair/pipelines/internal/server/store"
)

// wizardRoutes declares the New pipeline wizard routes (ADR 0026); table appends them.
func (s *Server) wizardRoutes() []route {
	r := func(method, pattern string, perm rbac.Permission, j rbac.Judged, h func(*call) error) route {
		return route{Route: rbac.Route{Method: method, Pattern: pattern, Perm: perm, Judged: j}, h: h}
	}
	return []route{
		r("GET", "/api/connection-kinds", rbac.Authenticated, rbac.Global, s.connectionKinds),
		r("GET", "/api/starters", rbac.Authenticated, rbac.Global, s.starters),
		r("GET", "/api/starters/{id}", rbac.Authenticated, rbac.Global, s.starter),
		r("GET", "/api/connections/{id}/repositories", rbac.PipelinesCreate, rbac.Project, s.connectionRepositories),
		r("POST", "/api/projects/{p}/pipeline-checks", rbac.PipelinesCreate, rbac.Project, s.pipelineChecks),
	}
}

const (
	// repoCalls is the number of repository list calls a user may make in a minute.
	repoCalls = 30
	// checkCalls is the number of checks that reach the git host a user may make in a minute.
	checkCalls = 60
	// maxChecksRunning is how many such checks one replica runs at once.
	maxChecksRunning = 4
	// maxCheckContent is how much of the checked file the answer carries.
	maxCheckContent = 256 << 10
	// maxCheckBranches is how many branches a typed-path check lists.
	maxCheckBranches = 50
	// textFile names the text of a text-only check in its diagnostics.
	textFile = "pipeline.yml"
)

// candidatePaths are the usual places of a pipeline file, offered when a check finds them.
var candidatePaths = []string{"pipeline.yml", "pipeline.yaml", ".ci/pipeline.yml", ".ci/pipeline.yaml", "ci/pipeline.yml",
	"ci/pipeline.yaml", ".pipelines/pipeline.yml", "build/pipeline.yml"}

// hostUnreachable reports that the git host did not answer a list or fetch call.
func hostUnreachable(format string, args ...any) error {
	return &apiError{status: http.StatusBadGateway, code: "host_unreachable", msg: fmt.Sprintf(format, args...)}
}

type kindJSON struct {
	Kind              string `json:"kind"`
	Label             string `json:"label"`
	Description       string `json:"description"`
	Git               bool   `json:"git"`
	ListsRepositories bool   `json:"listsRepositories"`
}

// connectionKinds lists the connection kinds with the labels the web UI shows, so the UI holds no
// host names.
func (s *Server) connectionKinds(c *call) error {
	items := make([]kindJSON, len(gitprovider.KindInfos))
	for i, k := range gitprovider.KindInfos {
		items[i] = kindJSON{k.Kind, k.Label, k.Description, gitprovider.IsGit(k.Kind), gitprovider.Listable(k.Kind)}
	}
	writeJSON(c.w, http.StatusOK, list{Items: items})
	return nil
}

func (s *Server) starters(c *call) error {
	writeJSON(c.w, http.StatusOK, list{Items: starters.List()})
	return nil
}

type starterJSON struct {
	starters.Starter
	// Content is the YAML; "" for the existing-file entry, which has none.
	Content string `json:"content"`
}

func (s *Server) starter(c *call) error {
	id := c.r.PathValue("id")
	for _, st := range starters.List() {
		if st.ID == id {
			content, _ := starters.Content(id)
			writeJSON(c.w, http.StatusOK, starterJSON{st, content})
			return nil
		}
	}
	return notFound("starter")
}

// hostClient makes the host calls. Production uses the default client; a mirror CA file, which
// only tests set, is the one CA it trusts, as for git.
func (s *Server) hostClient() (*http.Client, error) {
	if s.opts.Mirrors == nil || s.opts.Mirrors.CAFile == "" {
		return http.DefaultClient, nil
	}
	pem, err := os.ReadFile(s.opts.Mirrors.CAFile)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(pem)
	return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}, DisableKeepAlives: true}}, nil
}

type repoJSON struct {
	Path          string `json:"path"`
	DefaultBranch string `json:"defaultBranch"`
	Description   string `json:"description"`
}

// connectionRepositories lists the repositories of a git connection the caller creates pipelines
// from: connections.view on it (Own: its creator) and pipelines.create in its project. A kind
// without a list API answers an empty list with listable false.
func (s *Server) connectionRepositories(c *call) error {
	conn, err := s.pathConnection(c, rbac.ConnectionsView)
	if err != nil {
		return err
	}
	if err := allowed(c, rbac.PipelinesCreate, conn.Project, true); err != nil {
		return err
	}
	if !gitprovider.IsGit(conn.Kind) {
		return unprocessable(nil, "connection %q is a %s connection, not a git one", conn.Name, conn.Kind)
	}
	q := c.r.URL.Query()
	limit := 25
	if v := q.Get("limit"); v != "" {
		if limit, err = strconv.Atoi(v); err != nil || limit < 1 {
			return badRequest("limit must be a whole number from 1")
		}
		limit = min(limit, 50)
	}
	if n, err := strconv.Atoi(q.Get("cursor")); q.Get("cursor") != "" && (err != nil || n < 1) {
		return badRequest("cursor must be one that an earlier page returned")
	}
	if utf8.RuneCountInString(q.Get("q")) > 200 {
		return badRequest("q must be at most 200 characters")
	}
	out := struct {
		Items      []repoJSON `json:"items"`
		NextCursor *string    `json:"nextCursor"`
		Listable   bool       `json:"listable"`
	}{Items: []repoJSON{}}
	if !gitprovider.Listable(conn.Kind) {
		writeJSON(c.w, http.StatusOK, out)
		return nil
	}
	if n, err := store.RecordAttempt(c.ctx(), s.pool, "repos:"+itoa(c.p.User.ID)); err != nil {
		return err
	} else if n > repoCalls {
		return errRateLimited
	}
	auth, err := gitprovider.OpenAuth(s.opts.Sealer, conn)
	if err != nil {
		return err
	}
	hc, err := s.hostClient()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.ctx(), 30*time.Second)
	defer cancel()
	pg, err := gitprovider.ListRepositories(ctx, hc, conn.Kind, conn.URL, auth, strings.TrimSpace(q.Get("q")), q.Get("cursor"), limit)
	var rl *gitprovider.RateLimitError
	switch {
	case errors.As(err, &rl):
		return &apiError{status: http.StatusTooManyRequests, code: "rate_limited",
			msg: "the git host is limiting calls; try again after " + rl.Until.UTC().Format("15:04 MST")}
	case err != nil:
		return hostUnreachable("cannot list the repositories of connection %q: %v", conn.Name, err)
	}
	out.Listable = true
	for _, r := range pg.Items {
		out.Items = append(out.Items, repoJSON{r.Path, r.DefaultBranch, r.Description})
	}
	if pg.Next != "" {
		out.NextCursor = &pg.Next
	}
	writeJSON(c.w, http.StatusOK, out)
	return nil
}

// checkSource reads files of one repository at the fetched commit of a check. The files of any
// other repository are not read.
type checkSource struct {
	ctx    context.Context
	mirror *gitprovider.Mirror
}

func (s checkSource) ReadFile(repo ytree.Repo, sha, p string) ([]byte, error) {
	if repo.Alias != "self" {
		return nil, fmt.Errorf("repository '%s' is not read by a check; it is read when a run starts", repo.Alias)
	}
	return s.mirror.ReadFile(s.ctx, sha, p)
}

// textSource serves one text as the pipeline file.
type textSource string

func (t textSource) ReadFile(_ ytree.Repo, _, p string) ([]byte, error) {
	if p != textFile {
		return nil, fmt.Errorf("%s@self: %w", p, fs.ErrNotExist)
	}
	return []byte(t), nil
}

// checkResolver answers a check's compile as a run in project would: its pools and environments
// exist, its connections are of the right kind. A repository resource is not pinned.
type checkResolver struct {
	ctx     context.Context
	db      store.DB
	project string
	failed  error // the first database error
}

func (r *checkResolver) Pin(repo ytree.Repo, _ string) (string, error) {
	return "", fmt.Errorf("repository '%s' is not pinned by a check; it is pinned when a run starts", repo.Alias)
}

func (r *checkResolver) PoolExists(name string) bool {
	ok, err := store.PoolExists(r.ctx, r.db, name)
	r.failed = errors.Join(r.failed, err)
	return ok
}

func (r *checkResolver) EnvironmentExists(name string) bool {
	ok, err := store.EnvironmentExists(r.ctx, r.db, r.project, name)
	r.failed = errors.Join(r.failed, err)
	return ok
}

func (r *checkResolver) CheckConnection(name, kind string) error {
	conn, err := store.ConnectionByName(r.ctx, r.db, r.project, name)
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("connection '%s' does not exist in project '%s'", name, r.project)
	}
	if err != nil {
		r.failed = errors.Join(r.failed, err)
		return err
	}
	switch {
	case conn.Kind != kind:
		return fmt.Errorf("connection '%s' is a %s connection, not %s", name, conn.Kind, kind)
	case gitprovider.IsGit(conn.Kind) && (conn.ReportStatus || conn.TriggerMode == "poll" || conn.TriggerMode == "both"):
		return fmt.Errorf("connection '%s' polls its host or reports status, so a step cannot use it", name)
	}
	return nil
}

type checkJSON struct {
	OK          bool              `json:"ok"`
	SHA         *string           `json:"sha,omitempty"`
	Content     *string           `json:"content,omitempty"`
	Truncated   bool              `json:"truncated,omitempty"`
	Diagnostics []diag.Diagnostic `json:"diagnostics"`
	Candidates  []string          `json:"candidates,omitempty"`
}

// compile compiles file of src at sha, a commit of ref, with the resolver of project.
func (s *Server) compile(ctx context.Context, project string, src ytree.FileSource, file, sha, ref string) (compiler.Result, error) {
	res := &checkResolver{ctx: ctx, db: s.pool, project: project}
	out := s.opts.Runs.Compiler.Compile(compiler.Context{File: file, Commit: sha, Ref: ref, Variables: map[string]string{
		"Build.SourceBranch": ref, "Build.SourceBranchName": path.Base(ref), "Build.SourceVersion": sha, "Build.Reason": "Manual"}}, src, res)
	if out.Diagnostics == nil {
		out.Diagnostics = []diag.Diagnostic{}
	}
	return out, res.failed
}

// pipelineChecks checks what the wizard is about to register, and writes nothing. The body is one
// of: {yaml} (compile the text); {connection, repo} (the host's branches, by ls-remote); {connection,
// repo, branch, yamlPath} (fetch the branch, read the file, compile it).
// shortcut: a check fetches the newest commit of the branch into a throwaway mirror each time, and it reads no repository resources or templates from other repositories,
// reuse the pipeline's mirror and pin them as a run does when checks get slow or those are common (TD-132).
func (s *Server) pipelineChecks(c *call) error {
	var b struct {
		Connection, Repo, Branch, YAMLPath string
		YAML                               *string
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	project := c.r.PathValue("p")
	if b.YAML != nil {
		if b.Connection != "" || b.Repo != "" || b.Branch != "" || b.YAMLPath != "" {
			return badRequest("send yaml alone, or connection and repo, with branch and yamlPath to read a file")
		}
		out, err := s.compile(c.ctx(), project, textSource(*b.YAML), textFile, strings.Repeat("0", 40), "refs/heads/main")
		if err != nil {
			return err
		}
		writeJSON(c.w, http.StatusOK, checkJSON{OK: out.Plan != nil, Diagnostics: out.Diagnostics})
		return nil
	}
	if b.Connection == "" || b.Repo == "" {
		return badRequest("send yaml, or connection and repo")
	}
	if (b.Branch == "") != (b.YAMLPath == "") {
		return badRequest("send branch and yamlPath together")
	}
	conn, err := store.ConnectionByName(c.ctx(), s.pool, project, b.Connection)
	if errors.Is(err, store.ErrNotFound) {
		return notFound("connection")
	}
	if err != nil {
		return err
	}
	by, err := store.ConnectionCreator(c.ctx(), s.pool, conn.ID)
	if err != nil {
		return err
	}
	if err := access(c, rbac.ConnectionsView, project, store.Owns(by, c.p.User.ID), "connection"); err != nil {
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
	branch := strings.TrimPrefix(b.Branch, "refs/heads/")
	if b.Branch != "" {
		if err := validCheckTarget(branch, b.YAMLPath); err != nil {
			return err
		}
	}
	release, err := s.admitCheck(c) // only a check that reaches the host counts
	if err != nil {
		return err
	}
	defer release()
	ctx, cancel := context.WithTimeout(c.ctx(), 2*time.Minute)
	defer cancel()
	// ls-remote needs no mirror folder, so the repository may not exist yet: 0 names none.
	probe := s.opts.Mirrors.Mirror(0, remote)
	if b.Branch != "" {
		return s.checkBranchFile(ctx, c, conn, remote, probe, branch, b.YAMLPath)
	}
	def, branches, err := probe.Heads(ctx)
	if err != nil {
		return unprocessable(nil, "cannot read repository %s: %v", b.Repo, err)
	}
	if !slices.Contains(branches, def) { // the host named no usable HEAD
		def = ""
		for _, name := range []string{"main", "master"} {
			if slices.Contains(branches, name) {
				def = name
				break
			}
		}
		if def == "" && len(branches) > 0 {
			def = branches[0]
		}
	}
	if len(branches) > maxCheckBranches { // the default branch stays in the list
		branches = branches[:maxCheckBranches]
		if def != "" && !slices.Contains(branches, def) {
			branches[maxCheckBranches-1] = def
		}
	}
	if branches == nil {
		branches = []string{}
	}
	writeJSON(c.w, http.StatusOK, struct {
		DefaultBranch string   `json:"defaultBranch"`
		Branches      []string `json:"branches"`
	}{def, branches})
	return nil
}

// admitCheck limits the checks that reach the git host: checkCalls a minute for the user, counted
// in the database like the other limits, and maxChecksRunning at once on this replica. The returned
// func frees the slot. 429 when either limit is passed.
func (s *Server) admitCheck(c *call) (release func(), err error) {
	select {
	case s.checkSlots <- struct{}{}:
	default:
		return nil, &apiError{status: http.StatusTooManyRequests, code: "rate_limited", msg: "too many repository checks are running; try again in a moment"}
	}
	release = func() { <-s.checkSlots }
	n, err := store.RecordAttempt(c.ctx(), s.pool, "checks:"+itoa(c.p.User.ID))
	if err == nil && n > checkCalls {
		err = errRateLimited
	}
	if err != nil {
		release()
		return nil, err
	}
	return release, nil
}

// validCheckTarget refuses a branch name or a pipeline file path a check will not read: the path is
// clean, inside the repository and a .yml or .yaml file, so a check cannot be pointed at other files.
func validCheckTarget(branch, file string) error {
	if gitprovider.CheckRef("refs/heads/"+branch) != nil {
		return badRequest("branch must be a branch name")
	}
	if file != path.Clean(file) || path.IsAbs(file) || strings.HasPrefix(file, "../") || len(file) > 255 || strings.ContainsAny(file, "\n\r\x00") {
		return badRequest("yamlPath must be a clean path inside the repository")
	}
	if ext := strings.ToLower(path.Ext(file)); ext != ".yml" && ext != ".yaml" {
		return badRequest("yamlPath must name a .yml or .yaml file")
	}
	return nil
}

// checkBranchFile fetches branch of the remote into a throwaway mirror and answers the check of
// file; branch and file are valid (validCheckTarget).
func (s *Server) checkBranchFile(ctx context.Context, c *call, conn store.Connection, remote gitprovider.Remote, probe *gitprovider.Mirror, branch, file string) error {
	ref := "refs/heads/" + branch
	refs, err := probe.LsRemote(ctx, ref)
	if err != nil {
		return unprocessable(nil, "cannot read repository %s: %v", remote.Path, err)
	}
	if refs[ref] == "" {
		return unprocessable(nil, "repository %s has no branch %s", remote.Path, branch)
	}
	dir, err := os.MkdirTemp("", "ci-check-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	m := s.opts.Mirrors.Scratch(dir).Mirror(1, remote)
	if err := m.FetchBranch(ctx, branch); err != nil {
		return hostUnreachable("cannot fetch branch %s of %s: %v", branch, remote.Path, err)
	}
	sha, err := m.RevParse(ctx, ref)
	if err != nil {
		return hostUnreachable("cannot read branch %s of %s: %v", branch, remote.Path, err)
	}
	out, err := s.compile(ctx, conn.Project, checkSource{ctx, m}, file, sha, ref)
	if err != nil {
		return err
	}
	res := checkJSON{OK: out.Plan != nil, SHA: &sha, Diagnostics: out.Diagnostics, Candidates: []string{}}
	if data, err := m.ReadFile(ctx, sha, file); err == nil {
		if len(data) > maxCheckContent {
			data, res.Truncated = data[:maxCheckContent], true
			for i := 0; i < utf8.UTFMax && len(data) > 0; i++ { // do not end in half a character
				if r, n := utf8.DecodeLastRune(data); r != utf8.RuneError || n != 1 {
					break
				}
				data = data[:len(data)-1]
			}
		}
		text := string(data)
		res.Content = &text
	}
	for _, p := range candidatePaths {
		if _, err := m.ReadFile(ctx, sha, p); err == nil {
			res.Candidates = append(res.Candidates, p)
		}
	}
	writeJSON(c.w, http.StatusOK, res)
	return nil
}
