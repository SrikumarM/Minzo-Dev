// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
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

	"minzo.dev/minzo/internal/pipeline/diag"
	"minzo.dev/minzo/internal/pipeline/plan"
	"minzo.dev/minzo/internal/pipeline/schema"
	"minzo.dev/minzo/internal/pipeline/template"
	"minzo.dev/minzo/internal/pipeline/ytree"
	"minzo.dev/minzo/internal/safedial"
	"minzo.dev/minzo/internal/server/compiler"
	"minzo.dev/minzo/internal/server/gitprovider"
	"minzo.dev/minzo/internal/server/plugins"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/starters"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/tasks"
)

// wizardRoutes declares the New pipeline wizard routes (ADR 0026) and the two the environment's
// Branch control picker browses with, which serve the same repository list and branch list under
// environments.checks.edit on the environment they are keyed by; table appends them.
func (s *Server) wizardRoutes() []route {
	r := func(method, pattern string, perm rbac.Permission, j rbac.Judged, h func(*call) error) route {
		return route{Route: rbac.Route{Method: method, Pattern: pattern, Perm: perm, Judged: j}, h: h}
	}
	return []route{
		r("GET", "/api/pipeline-schema", rbac.Authenticated, rbac.Global, s.pipelineSchema),
		r("GET", "/api/connection-kinds", rbac.Authenticated, rbac.Global, s.connectionKinds),
		r("GET", "/api/starters", rbac.Authenticated, rbac.Global, s.starters),
		r("GET", "/api/starters/{id}", rbac.Authenticated, rbac.Global, s.starter),
		r("GET", "/api/connections/{id}/repositories", rbac.PipelinesCreate, rbac.Project, s.connectionRepositories),
		r("POST", "/api/projects/{p}/pipeline-checks", rbac.Authenticated, rbac.Project, s.pipelineChecks), // judged in the handler
		r("GET", "/api/environments/{id}/repositories", rbac.EnvironmentsChecksEdit, rbac.Project, s.environmentRepositories),
		r("POST", "/api/environments/{id}/branches", rbac.EnvironmentsChecksEdit, rbac.Project, s.environmentBranches),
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
	// maxCheckFiles is how many YAML files a branch check lists.
	maxCheckFiles = 500
	// maxCheckRepos is how many repository resources one check pins.
	maxCheckRepos = 5
)

// hostUnreachable reports that the git host did not answer a list or fetch call.
func hostUnreachable(format string, args ...any) error {
	return &apiError{status: http.StatusBadGateway, code: "host_unreachable", msg: fmt.Sprintf(format, args...)}
}

type kindJSON struct {
	Kind              string `json:"kind"`
	Label             string `json:"label"`
	Description       string `json:"description"`
	Details           string `json:"details"`
	Git               bool   `json:"git"`
	ListsRepositories bool   `json:"listsRepositories"`
}

// connectionKinds lists the connection kinds with the labels the web UI shows, so the UI holds no
// host names. details is the longer note the Connections dialog and the kinds reference page show.
func (s *Server) connectionKinds(c *call) error {
	items := make([]kindJSON, len(gitprovider.KindInfos))
	for i, k := range gitprovider.KindInfos {
		items[i] = kindJSON{k.Kind, k.Label, k.Description, k.Details, gitprovider.IsGit(k.Kind), gitprovider.Listable(k.Kind)}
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

// hostClient makes the host calls that test a connection and list its repositories, both reachable
// by a project administrator who names the URL. It refuses redirects and refuses dialing the
// loopback, link-local, multicast or unspecified addresses: without the first a host could 302 the
// server to the cloud metadata endpoint, and without the second the admin could name an internal
// address directly, turning connection-test into an SSRF probe (finding 2). A mirror CA file, which
// only tests set, is the one CA it trusts, as for git.
func (s *Server) hostClient() (*http.Client, error) {
	tr := &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: safedial.Dialer(10 * time.Second).DialContext,
		DisableKeepAlives: true, TLSHandshakeTimeout: 10 * time.Second}
	noRedirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if s.opts.Mirrors == nil || s.opts.Mirrors.CAFile == "" {
		return &http.Client{Transport: tr, CheckRedirect: noRedirect, Timeout: 30 * time.Second}, nil
	}
	pem, err := os.ReadFile(s.opts.Mirrors.CAFile)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(pem)
	tr.TLSClientConfig = &tls.Config{RootCAs: pool}
	return &http.Client{Transport: tr, CheckRedirect: noRedirect, Timeout: 30 * time.Second}, nil
}

type repoJSON struct {
	Path          string `json:"path"`
	DefaultBranch string `json:"defaultBranch"`
	Description   string `json:"description"`
}

// connectionRepositories lists the repositories of a git connection the caller creates pipelines
// from: connections.view on it (Own: its creator) and pipelines.create in its project. A kind
// without a list API answers an empty list with listable false. all=true answers every repository
// in one call (AllRepositories), with truncated true past its limit, and takes no q or cursor.
func (s *Server) connectionRepositories(c *call) error {
	conn, err := s.pathConnection(c, rbac.ConnectionsView)
	if err != nil {
		return err
	}
	if err := allowed(c, rbac.PipelinesCreate, conn.Project, true); err != nil {
		return err
	}
	return s.repositories(c, conn)
}

// repositories answers the repository list of conn, with the query of whichever route reached it.
func (s *Server) repositories(c *call, conn store.Connection) error {
	if !gitprovider.IsGit(conn.Kind) {
		return unprocessable(nil, "connection %q is %s, not a git one", conn.Name, gitprovider.AConnection(conn.Kind))
	}
	q := c.r.URL.Query()
	limit := 25
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return badRequest("limit must be a whole number from 1")
		}
		limit = min(n, 50)
	}
	if n, err := strconv.Atoi(q.Get("cursor")); q.Get("cursor") != "" && (err != nil || n < 1) {
		return badRequest("cursor must be one that an earlier page returned")
	}
	if utf8.RuneCountInString(q.Get("q")) > 200 {
		return badRequest("q must be at most 200 characters")
	}
	all := q.Get("all") == "true"
	if all && (q.Get("q") != "" || q.Get("cursor") != "") {
		return badRequest("all takes no q or cursor")
	}
	out := struct {
		Items      []repoJSON `json:"items"`
		NextCursor *string    `json:"nextCursor"`
		Listable   bool       `json:"listable"`
		Truncated  bool       `json:"truncated"`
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
	var pg gitprovider.RepoPage
	if all {
		pg.Items, out.Truncated, err = gitprovider.AllRepositories(ctx, hc, conn.Kind, conn.URL, auth)
	} else {
		pg, err = gitprovider.ListRepositories(ctx, hc, conn.Kind, conn.URL, auth, strings.TrimSpace(q.Get("q")), q.Get("cursor"), limit)
	}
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

// checkSource reads the files of a check: the pipeline's own repository through self, and a
// repository resource at the commit the check pinned it to. The files of any repository the check
// did not pin are not read.
type checkSource struct {
	ctx  context.Context
	self ytree.FileSource
	res  *checkResolver
}

func (s checkSource) ReadFile(repo ytree.Repo, sha, p string) ([]byte, error) {
	if repo.Alias == "self" {
		return s.self.ReadFile(repo, sha, p)
	}
	if files, ok := s.res.libs[repo.Alias]; ok {
		body, ok := files[p]
		if !ok {
			return nil, fmt.Errorf("%s@%s: %w", p, repo.Alias, fs.ErrNotExist)
		}
		return []byte(body), nil
	}
	m := s.res.pinned[repo.Alias]
	if m == nil {
		return nil, fmt.Errorf("repository '%s' is not read by a check; it is read when a run starts", repo.Alias)
	}
	return m.ReadFile(s.ctx, sha, p)
}

// mirrorFile reads the pipeline's own repository from the mirror a check fetched.
type mirrorFile struct {
	ctx    context.Context
	mirror *gitprovider.Mirror
}

func (f mirrorFile) ReadFile(_ ytree.Repo, sha, p string) ([]byte, error) {
	return f.mirror.ReadFile(f.ctx, sha, p)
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
// exist, its connections are of the right kind. With an own connection (the one the wizard names) a
// repository resource of that connection is pinned and read as a run does, from throwaway mirrors;
// any other repository resource is not pinned by a check.
type checkResolver struct {
	ctx      context.Context
	db       store.DB
	project  string
	failed   error // the first database error
	own      *store.Connection
	remoteOf func(path string) (gitprovider.Remote, error)
	mirrors  *gitprovider.Mirrors
	pinned   map[string]*gitprovider.Mirror // by alias
	libs     map[string]map[string]string   // the pinned template library versions, by alias
}

func (r *checkResolver) Pin(repo ytree.Repo, ref string) (string, error) {
	if repo.Type == "library" {
		v, _, err := store.PinTemplateLibrary(r.ctx, r.db, r.project, repo.Name, ref)
		if err != nil {
			return "", err
		}
		if r.libs == nil {
			r.libs = map[string]map[string]string{}
		}
		r.libs[repo.Alias] = v.Files
		return v.ID, nil
	}
	if r.own == nil || (repo.Endpoint != "" && !strings.EqualFold(repo.Endpoint, r.own.Name)) {
		return "", fmt.Errorf("repository '%s' is not pinned by a check; it is pinned when a run starts", repo.Alias)
	}
	if repo.Type != "git" && repo.Type != r.own.Kind {
		return "", fmt.Errorf("a repository of type %s needs %s, and '%s' is %s", repo.Type, gitprovider.AConnection(repo.Type), r.own.Name, gitprovider.AConnection(r.own.Kind))
	}
	if len(r.pinned) >= maxCheckRepos {
		return "", fmt.Errorf("a check pins at most %d repository resources", maxCheckRepos)
	}
	remote, err := r.remoteOf(repo.Name)
	if err != nil {
		return "", err
	}
	m := r.mirrors.Mirror(int64(100+len(r.pinned)), remote) // 1 is the pipeline's own repository
	var sha string
	switch {
	case gitprovider.ValidSHA(ref):
		sha, err = ref, m.EnsureCommit(r.ctx, ref, nil)
	case strings.HasPrefix(ref, "refs/tags/"):
		if err = m.Fetch(r.ctx); err == nil {
			sha, err = m.RevParse(r.ctx, ref)
		}
	default:
		full := ref
		if !strings.HasPrefix(ref, "refs/") {
			full = "refs/heads/" + ref
		}
		branch, ok := strings.CutPrefix(full, "refs/heads/")
		if !ok {
			return "", fmt.Errorf("a check pins a branch, a tag or a commit, and '%s' is none", ref)
		}
		if err = m.FetchBranch(r.ctx, branch); err == nil {
			sha, err = m.RevParse(r.ctx, full)
		}
	}
	if err != nil {
		return "", err
	}
	r.pinned[repo.Alias] = m
	return sha, nil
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
	case !gitprovider.InputTakes(kind, conn.Kind):
		return fmt.Errorf("connection '%s' is %s, not %s", name, gitprovider.AConnection(conn.Kind), kind)
	case gitprovider.IsGit(conn.Kind) && (conn.ReportStatus || conn.TriggerMode == "poll" || conn.TriggerMode == "both"):
		return fmt.Errorf("connection '%s' polls its host or reports status, so a step cannot use it", name)
	}
	return nil
}

func (r *checkResolver) PluginTask(name string, major int) (*tasks.Task, error) {
	t, err := plugins.Latest(r.ctx, r.db, name, major)
	r.failed = errors.Join(r.failed, err)
	return t, err
}

type checkJSON struct {
	OK          bool              `json:"ok"`
	SHA         *string           `json:"sha,omitempty"`
	Content     *string           `json:"content,omitempty"`
	Truncated   bool              `json:"truncated,omitempty"`
	Diagnostics []diag.Diagnostic `json:"diagnostics"`
	Candidates  []string          `json:"candidates,omitempty"`
	// CandidatesTruncated says the branch has more YAML files than the maxCheckFiles listed.
	CandidatesTruncated bool `json:"candidatesTruncated,omitempty"`
	// Graph is the editor's Visualize view: the stage and job DAG of the compiled plan, set on the
	// text check only (plan A5). It is nil when the text did not compile, so the editor keeps the
	// last good graph and marks it stale.
	Graph *graphJSON `json:"graph,omitempty"`
	// Templates are the parameters of each template the text calls, by the reference as written, for
	// the editor's completion. Set on the text check only, also when the text does not compile.
	Templates map[string][]templateParamJSON `json:"templates,omitempty"`
}

// templateParamJSON is one declared parameter, in the shape of a task's input (GET /api/tasks).
type templateParamJSON struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Required bool   `json:"required,omitempty"`
	Default  any    `json:"default,omitempty"`
	Options  []any  `json:"options,omitempty"`
}

// templateParams projects the compiler's declarations onto the answer.
func templateParams(in map[string][]template.RootParam) map[string][]templateParamJSON {
	out := make(map[string][]templateParamJSON, len(in))
	for ref, ds := range in {
		ps := make([]templateParamJSON, len(ds))
		for i, d := range ds {
			ps[i] = templateParamJSON{Name: d.Name, Type: d.Type, Required: d.Default == nil}
			if d.Default != nil {
				ps[i].Default = typedValue(d.Default)
			}
			for _, v := range d.Values {
				ps[i].Options = append(ps[i].Options, typedValue(v))
			}
		}
		out[ref] = ps
	}
	return out
}

// typedValue is compiler.Value with booleans, numbers and null kept as such, so the editor writes a
// default back as the template has it: true, not "true".
func typedValue(n *ytree.Node) any {
	switch n.Kind {
	case ytree.Map:
		m := map[string]any{}
		for _, p := range n.Pairs {
			m[p.Key.Value] = typedValue(p.Value)
		}
		return m
	case ytree.List:
		l := make([]any, len(n.Items))
		for i, it := range n.Items {
			l[i] = typedValue(it)
		}
		return l
	}
	switch n.Tag {
	case ytree.TagNull:
		return nil
	case ytree.TagBool:
		return strings.EqualFold(n.Value, "true")
	case ytree.TagInt, ytree.TagFloat:
		if json.Valid([]byte(n.Value)) { // not .inf or 0x10, which stay text
			return json.Number(n.Value)
		}
	}
	return n.Value
}

// graphJSON is the reduced plan the Visualize view draws: stages and jobs with their dependencies,
// not the resolved steps the full plan carries.
type graphJSON struct {
	Stages []graphStage `json:"stages"`
}

type graphStage struct {
	Name        string     `json:"name"`
	DisplayName string     `json:"displayName,omitempty"`
	DependsOn   []string   `json:"dependsOn,omitempty"`
	Jobs        []graphJob `json:"jobs"`
}

type graphJob struct {
	Name        string   `json:"name"`
	DisplayName string   `json:"displayName,omitempty"`
	Kind        string   `json:"kind,omitempty"`
	DependsOn   []string `json:"dependsOn,omitempty"`
}

// planGraph projects p onto the reduced graph; nil for a nil plan (a compile that failed).
func planGraph(p *plan.Plan) *graphJSON {
	if p == nil {
		return nil
	}
	g := &graphJSON{Stages: make([]graphStage, len(p.Stages))}
	for i, st := range p.Stages {
		gs := graphStage{Name: st.Name, DisplayName: st.DisplayName, DependsOn: st.DependsOn, Jobs: make([]graphJob, len(st.Jobs))}
		for j, jb := range st.Jobs {
			gs.Jobs[j] = graphJob{Name: jb.Name, DisplayName: jb.DisplayName, Kind: jb.Kind, DependsOn: jb.DependsOn}
		}
		g.Stages[i] = gs
	}
	return g
}

// pipelineSchema serves the keys each context accepts, the step kinds and the rejected keys, so the
// editor's completion and hover never offer or misexplain a key (plan A0). Static per build.
func (s *Server) pipelineSchema(c *call) error {
	writeJSON(c.w, http.StatusOK, struct {
		Keys      map[string][]string `json:"keys"`
		StepKinds []string            `json:"stepKinds"`
		Rejected  map[string]string   `json:"rejected"`
		Docs      map[string]string   `json:"docs"`
	}{schema.Keys(), schema.StepKinds(), schema.Rejected(), schema.Docs()})
	return nil
}

// compile compiles file of src at sha, a commit of ref, with the resolver res.
func (s *Server) compile(ctx context.Context, res *checkResolver, src ytree.FileSource, file, sha, ref string) (compiler.Result, error) {
	out := s.opts.Runs.Compiler.Compile(compiler.Context{File: file, Commit: sha, Ref: ref, Variables: map[string]string{
		"Build.SourceBranch": ref, "Build.SourceBranchName": path.Base(ref), "Build.SourceVersion": sha, "Build.Reason": "Manual"}}, src, res)
	if out.Diagnostics == nil {
		out.Diagnostics = []diag.Diagnostic{}
	}
	return out, res.failed
}

// pipelineChecks checks what the wizard is about to register, and writes nothing. The body is one
// of: {yaml} (compile the text), or {yaml, connection} (the same, pinning the repository resources
// that use that connection); {connection, repo} (the host's branches, by ls-remote); {connection,
// repo, branch, yamlPath} (fetch the branch, read the file, compile it).
// shortcut: a check fetches the newest commit of the branch, and of each repository resource of the wizard's connection (5 at most), into throwaway mirrors each time, and it reads no repository resource of another connection,
// reuse the pipeline's mirror and pin them as a run does when checks get slow or those are common (TD-132).
//
// The shapes that read a repository need pipelines.create. The text check, which the editor's
// Validate sends too, also takes pipelines.edit.
func (s *Server) pipelineChecks(c *call) error {
	project := c.r.PathValue("p")
	create := c.p.Can(rbac.PipelinesCreate, project)
	if !create && !c.p.Can(rbac.PipelinesEdit, project) {
		return missing(rbac.PipelinesCreate)
	}
	var b struct {
		Connection, Repo, Branch, YAMLPath string
		YAML                               *string
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	if b.YAML == nil && !create {
		return missing(rbac.PipelinesCreate)
	}
	if b.YAML != nil {
		if b.Repo != "" || b.Branch != "" || b.YAMLPath != "" {
			return badRequest("send yaml alone or with its connection, or connection and repo, with branch and yamlPath to read a file")
		}
		return s.checkText(c, project, *b.YAML, b.Connection)
	}
	if b.Connection == "" || b.Repo == "" {
		return badRequest("send yaml, or connection and repo")
	}
	if (b.Branch == "") != (b.YAMLPath == "") {
		return badRequest("send branch and yamlPath together")
	}
	conn, err := s.checkConnection(c, project, b.Connection)
	if err != nil {
		return err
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
	return s.writeBranches(ctx, c, b.Repo, probe)
}

// writeBranches answers the branches of the repository at probe, read by ls-remote: the host's
// default branch, or the first of main, master and the list when the host named no usable HEAD;
// at most maxCheckBranches names, the default branch among them, and truncated when the list was
// cut, since a release/* branch can fall past the cut in a repository with many branches.
func (s *Server) writeBranches(ctx context.Context, c *call, repo string, probe *gitprovider.Mirror) error {
	def, branches, err := probe.Heads(ctx)
	if err != nil {
		return unprocessable(nil, "cannot read repository %s: %v", repo, err)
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
	truncated := len(branches) > maxCheckBranches
	if truncated { // the default branch stays in the list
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
		Truncated     bool     `json:"truncated"`
	}{def, branches, truncated})
	return nil
}

// environmentRepositories lists the repositories of a connection of the environment's project,
// for the Branch control picker: environments.checks.edit on the environment (Own: one the caller
// created) and connections.view on the connection, which must be in the same project. The answer
// is that of GET /api/connections/{id}/repositories, and the two share one repository-list limit.
func (s *Server) environmentRepositories(c *call) error {
	e, err := s.pathEnvironment(c, rbac.EnvironmentsChecksEdit)
	if err != nil {
		return err
	}
	name := c.r.URL.Query().Get("connection")
	if name == "" {
		return badRequest("connection must name a connection of the project")
	}
	conn, err := s.checkConnection(c, e.Project, name)
	if err != nil {
		return err
	}
	return s.repositories(c, conn)
}

// environmentBranches answers the branches of one repository for the Branch control picker, which
// offers them as refs to allow; it writes nothing and pins nothing. Its gates are those of
// environmentRepositories, and it is admitted and timed out as a wizard check is.
func (s *Server) environmentBranches(c *call) error {
	var b struct{ Connection, Repo string }
	if err := decode(c, &b); err != nil {
		return err
	}
	if b.Connection == "" || b.Repo == "" {
		return badRequest("send connection and repo")
	}
	e, err := s.pathEnvironment(c, rbac.EnvironmentsChecksEdit)
	if err != nil {
		return err
	}
	conn, err := s.checkConnection(c, e.Project, b.Connection)
	if err != nil {
		return err
	}
	auth, err := gitprovider.OpenAuth(s.opts.Sealer, conn)
	if err != nil {
		return err
	}
	remote, err := gitprovider.NewRemote(conn.Kind, conn.URL, b.Repo, auth)
	if err != nil {
		return badRequest("repo: %v", err)
	}
	release, err := s.admitCheck(c)
	if err != nil {
		return err
	}
	defer release()
	ctx, cancel := context.WithTimeout(c.ctx(), 2*time.Minute)
	defer cancel()
	// ls-remote needs no mirror folder, so the repository may not exist yet: 0 names none.
	return s.writeBranches(ctx, c, b.Repo, s.opts.Mirrors.Mirror(0, remote))
}

// checkConnection loads the git connection a check names, which the caller must be able to see.
func (s *Server) checkConnection(c *call, project, name string) (store.Connection, error) {
	conn, err := store.ConnectionByName(c.ctx(), s.pool, project, name)
	if errors.Is(err, store.ErrNotFound) {
		return conn, notFound("connection")
	}
	if err != nil {
		return conn, err
	}
	by, err := store.ConnectionCreator(c.ctx(), s.pool, conn.ID)
	if err != nil {
		return conn, err
	}
	if err := access(c, rbac.ConnectionsView, project, store.Owns(by, c.p.User.ID), "connection"); err != nil {
		return conn, err
	}
	if !gitprovider.IsGit(conn.Kind) {
		return conn, unprocessable(nil, "connection %q is %s, not a git one", conn.Name, gitprovider.AConnection(conn.Kind))
	}
	return conn, nil
}

// newCheckResolver is the resolver of one check in project, with no connection of its own yet.
func (s *Server) newCheckResolver(ctx context.Context, project string) *checkResolver {
	return &checkResolver{ctx: ctx, db: s.pool, project: project, pinned: map[string]*gitprovider.Mirror{}}
}

// useConnection lets the check pin the repository resources of conn, through mirrors under dir.
func (s *Server) useConnection(r *checkResolver, conn store.Connection, dir string) {
	r.own, r.mirrors = &conn, s.opts.Mirrors.Scratch(dir)
	r.remoteOf = func(path string) (gitprovider.Remote, error) { return gitprovider.RemoteOf(s.opts.Sealer, conn, path) }
}

// checkText compiles the text of a pipeline file. With a connection, the repository resources that
// use it are pinned and read from the host, so a pipeline with templates compiles as it will run.
func (s *Server) checkText(c *call, project, text, connection string) error {
	ctx := c.ctx()
	res := s.newCheckResolver(ctx, project)
	if connection != "" {
		conn, err := s.checkConnection(c, project, connection)
		if err != nil {
			return err
		}
		release, err := s.admitCheck(c)
		if err != nil {
			return err
		}
		defer release()
		dir, err := os.MkdirTemp("", "ci-check-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		res.ctx = ctx
		s.useConnection(res, conn, dir)
	}
	out, err := s.compile(ctx, res, checkSource{ctx, textSource(text), res}, textFile, strings.Repeat("0", 40), "refs/heads/main")
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, checkJSON{OK: out.Plan != nil, Diagnostics: out.Diagnostics, Graph: planGraph(out.Plan), Templates: templateParams(out.Templates)})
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
	if err := m.FetchBranchTree(ctx, branch); err != nil {
		return hostUnreachable("cannot fetch branch %s of %s: %v", branch, remote.Path, err)
	}
	sha, err := m.RevParse(ctx, ref)
	if err != nil {
		return hostUnreachable("cannot read branch %s of %s: %v", branch, remote.Path, err)
	}
	rs := s.newCheckResolver(ctx, conn.Project)
	s.useConnection(rs, conn, dir)
	out, err := s.compile(ctx, rs, checkSource{ctx, mirrorFile{ctx, m}, rs}, file, sha, ref)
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
	if files, err := m.YAMLFiles(ctx, sha, maxCheckFiles+1); err == nil {
		res.Candidates, res.CandidatesTruncated = files[:min(len(files), maxCheckFiles)], len(files) > maxCheckFiles
	}
	writeJSON(c.w, http.StatusOK, res)
	return nil
}
