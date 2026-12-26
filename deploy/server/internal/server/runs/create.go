// SPDX-License-Identifier: Apache-2.0

package runs

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/pipeline/diag"
	"minzo.dev/minzo/internal/pipeline/plan"
	"minzo.dev/minzo/internal/server/compiler"
	"minzo.dev/minzo/internal/server/gitprovider"
	"minzo.dev/minzo/internal/server/secrets"
	"minzo.dev/minzo/internal/server/store"
)

// ErrHost marks a failure to fetch the pipeline's own commit: the git host cannot be reached, or no
// longer has it (R10). A manual queue answers 502; the trigger worker retries.
var ErrHost = errors.New("git host")

// Creator compiles pipelines at a commit, with the mirrors as the file source, for Create. One
// serves every run of a replica.
type Creator struct {
	DB        store.DB
	Compiler  *compiler.Compiler
	Mirrors   *gitprovider.Mirrors
	Sealer    *secrets.Sealer
	PublicURL string // MZ_PUBLIC_URL, for System.ServerUri

	now func() time.Time // the clock of run names; tests fix it
}

// Request is what one run is made of.
type Request struct {
	Pipeline store.Pipeline
	// Reason is Build.Reason: Manual, IndividualCI, BatchedCI, Schedule, PullRequest or
	// ResourceTrigger.
	Reason string
	// Branch is the ref the run builds, such as refs/heads/main. A short name is a branch, and ""
	// the pipeline's default branch. A pull request run builds refs/pull/<n>/head, whatever
	// Branch says (AS1).
	Branch string
	// SHA is the commit of the pipeline's own repository; "": the head of Branch, fetched now.
	SHA         string
	PullRequest *gitprovider.PullRequest
	// Repositories pins repository resources, by alias, to the change that triggers the run
	// instead of their YAML ref (KTD14).
	Repositories map[string]Override
	// Pipelines pins pipeline resources, by alias, to a run id (R25).
	Pipelines      map[string]int64
	TriggerEventID int64       // 0: none
	User           *store.User // who queued a manual run; nil for every other run
	// AllowProject reports whether the requester may fully see a project other than the pipeline's
	// own, for a pipeline resource that names one (F26). nil (a trigger, schedule or CI run, which
	// has no interactive requester) forbids resolving such a resource, so the run cannot be used to
	// probe projects the requester cannot see. Same-project resources never consult it. Pins in
	// Pipelines are always same-project (finished.go), so a cross-project pin cannot slip through.
	AllowProject func(project string) bool
	Parameters   map[string]string
	Variables    map[string]string // queue-time variables

	// noAutoCancel is pr.autoCancel: false in the file that starts a pull request run (KTD17).
	noAutoCancel bool
}

// Override pins a repository resource to a triggering ref and commit.
type Override struct{ Ref, SHA string }

// Prepared is a run compiled at its commit, ready for Create. Plan is nil when the pipeline could
// not be compiled; Diagnostics then say why, and Create stores a failed run.
type Prepared struct {
	Request
	Plan        *plan.Plan
	Diagnostics []diag.Diagnostic

	name         Name
	subject      string // the commit's first line, for the display name; "" for none
	requestedFor string
	resources    map[string]any
	variables    map[string]string
	publicURL    string // the Creator's, for the status link
}

// repoEntry and PipelineEntry are the values of runs.resources, by alias (the gitproxy reads
// repository entries).
type repoEntry struct {
	Repository int64  `json:"repository"`
	SHA        string `json:"sha"`
	Ref        string `json:"ref,omitempty"` // "": pinned by SHA
}

type PipelineEntry struct {
	Pipeline int64 `json:"pipeline"`
	Run      int64 `json:"run,omitempty"`
}

// PipelineEntries returns the pipeline resource entries of resources, a runs.resources value,
// by alias.
func PipelineEntries(resources json.RawMessage) map[string]PipelineEntry {
	var all map[string]json.RawMessage
	_ = json.Unmarshal(resources, &all)
	out := map[string]PipelineEntry{}
	for alias, raw := range all {
		var e PipelineEntry
		if json.Unmarshal(raw, &e) == nil && e.Pipeline != 0 {
			out[alias] = e
		}
	}
	return out
}

type pullRequest struct {
	Number int    `json:"number"`
	Source string `json:"source"`
	Target string `json:"target"`
	IsFork bool   `json:"isFork"`
}

// Prepare compiles req's pipeline at req.SHA with every repository pinned (R11), expands the run
// name and pins the pipeline resources. Compile problems, a missing branch included, come back as
// a Prepared without a Plan. An error wrapping ErrHost means the pipeline's own commit could not be
// fetched; any other error is the server's.
func (c *Creator) Prepare(ctx context.Context, req Request) (*Prepared, error) {
	req = withBranch(req)
	pl := req.Pipeline
	conn, err := store.ConnectionByID(ctx, c.DB, pl.ConnectionID)
	if err != nil {
		return nil, err
	}
	remote, err := gitprovider.RemoteOf(c.Sealer, conn, pl.Repo)
	if err != nil {
		return nil, err
	}
	self := &pinned{id: pl.RepositoryID, mirror: c.Mirrors.Mirror(pl.RepositoryID, remote), ref: req.Branch, pull: req.PullRequest}
	if req.SHA == "" {
		if err := self.mirror.Fetch(ctx); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrHost, err)
		}
		if req.SHA, err = self.mirror.RevParse(ctx, req.Branch); err != nil {
			return c.Failed(req, err), nil
		}
	} else if err := self.mirror.EnsureCommit(ctx, req.SHA, req.PullRequest); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrHost, err)
	}
	self.sha = req.SHA
	commit, err := self.mirror.Commit(ctx, req.SHA)
	if err != nil {
		return nil, err
	}
	p := &Prepared{Request: req, subject: commit.Subject, requestedFor: commit.AuthorName, variables: map[string]string{},
		publicURL: c.PublicURL}
	if u := req.User; u != nil {
		p.requestedFor = cmp.Or(u.DisplayName, u.Username) // AS2
	}
	vars := predefined(req, conn.Kind, remote.URL, p.requestedFor, c.PublicURL)
	for k, v := range req.Variables {
		if _, set := lookup(vars, k); !set { // a predefined variable wins, so a request cannot spoof Build.*
			p.variables[k] = v
		}
	}

	s := &session{ctx: ctx, c: c, req: req, conn: conn, repos: map[string]*pinned{"self": self}}
	res := c.Compiler.Compile(compiler.Context{File: pl.YAMLPath, Commit: req.SHA, Ref: req.Branch, Variables: vars,
		Parameters: req.Parameters}, s, s)
	if s.err != nil {
		return nil, s.err
	}
	p.Plan, p.Diagnostics = res.Plan, res.Diagnostics
	p.resources = map[string]any{}
	for alias, r := range s.repos {
		p.resources[alias] = repoEntry{Repository: r.id, SHA: r.sha, Ref: r.ref}
	}
	if p.Plan != nil {
		if err := c.finish(ctx, p, vars); err != nil {
			return nil, err
		}
	}
	if p.Plan == nil {
		p.name = c.defaultName()
	}
	return p, nil
}

// finish completes a compiled run: its name, the triggering refs of overridden repositories, the
// pipeline resource pins (KTD14), and the check that every variable group it names exists (R9).
func (c *Creator) finish(ctx context.Context, p *Prepared, vars map[string]string) error {
	var l diag.List
	at := diag.Pos{File: p.Pipeline.YAMLPath, Line: 1, Col: 1}
	name, err := ExpandName(p.Plan.Name, c.clock(), vars)
	if err != nil {
		l.Errorf(at, "name: %v", err)
	}
	p.name = name
	if !p.Plan.AppendCommitMessageToRunName {
		p.subject = ""
	}
	for i, r := range p.Plan.Resources.Repositories {
		if o, ok := p.Repositories[r.Alias]; ok {
			p.Plan.Resources.Repositories[i].Ref = o.Ref
		}
	}
	for _, r := range p.Plan.Resources.Pipelines {
		rawProject := cmp.Or(r.Project, p.Pipeline.Project)
		// F26: resolve a cross-project pipeline resource only for a requester allowed to see that
		// project (AllowProject; nil for a trigger, schedule or CI run, which has no requester, and
		// whose pins are always same-project). Otherwise warn with the typed name and touch no
		// database, so a missing, present-but-inaccessible and present-and-accessible target are
		// indistinguishable and no run id leaks.
		if !strings.EqualFold(rawProject, p.Pipeline.Project) && (p.AllowProject == nil || !p.AllowProject(rawProject)) {
			l.Warnf(at, "pipeline resource '%s': project '%s' is not available", r.Alias, rawProject)
			continue
		}
		project, err := store.ProjectName(ctx, c.DB, rawProject)
		if err != nil {
			return err
		}
		src, err := store.PipelineByName(ctx, c.DB, project, r.Source)
		if errors.Is(err, store.ErrNotFound) {
			l.Errorf(at, "pipeline resource '%s': project '%s' has no pipeline '%s'", r.Alias, project, r.Source)
			continue
		} else if err != nil {
			return err
		}
		if project != p.Pipeline.Project {
			l.Warnf(at, "pipeline resource '%s': artifacts of project '%s' cannot be downloaded from project '%s'",
				r.Alias, project, p.Pipeline.Project)
		}
		e := PipelineEntry{Pipeline: src.ID}
		switch run, ok := p.Pipelines[r.Alias]; {
		case ok:
			e.Run = run
		case len(r.Tags) > 0:
			// shortcut: runs carry no tags, so a resource with tags pins no run, add run tags with the
			// build.addbuildtag command (TD-58).
		case r.Version != "":
			// The version is the source run's build number (R36).
			pinned, err := store.RunByBuildNumber(ctx, c.DB, src.ID, r.Version)
			if errors.Is(err, store.ErrNotFound) {
				l.Errorf(at, "pipeline resource '%s': pipeline '%s' has no completed run with build number '%s'", r.Alias, r.Source, r.Version)
				continue
			} else if err != nil {
				return err
			}
			e.Run = pinned.ID
		default:
			newest, err := store.NewestSucceededRun(ctx, c.DB, project, r.Source, compiler.FullRef(cmp.Or(r.Branch, src.DefaultBranch)))
			if err == nil {
				e.Run = newest.ID
			} else if !errors.Is(err, store.ErrNotFound) {
				return err
			}
		}
		p.resources[r.Alias] = e
	}
	if err := c.canonicalNames(ctx, p); err != nil {
		return err
	}
	// shortcut: the project is the boundary of the library, so any pipeline of a project, on any
	// branch, may use any of its groups and secure files, and environment checks do not gate them;
	// add a grant table when teams need to limit a group or file to some pipelines (TD-64).
	groups, err := store.GroupVariables(ctx, c.DB, p.Pipeline.Project, p.Plan.Groups())
	if err != nil {
		return err
	}
	for _, g := range p.Plan.Groups() {
		if _, ok := groups[strings.ToLower(g)]; !ok {
			l.Errorf(at, "variables: project '%s' has no variable group '%s'", p.Pipeline.Project, g)
		}
	}
	p.Diagnostics = append(p.Diagnostics, l.Items()...)
	if l.HasErrors() {
		p.Plan = nil
	}
	return nil
}

// canonicalNames writes the pool and environment of each job of the plan in the spelling the
// server stores, so the names the run keeps and compares match (ADR 0025). A name that matches no
// object, or holds a $(macro), stays as typed.
func (c *Creator) canonicalNames(ctx context.Context, p *Prepared) (err error) {
	pools, envs := map[string]string{}, map[string]string{}
	for _, st := range p.Plan.Stages {
		for _, j := range st.Jobs {
			if j.Pool != nil && !j.Pool.Server && j.Pool.Name != "" {
				typed := j.Pool.Name
				if _, seen := pools[typed]; !seen {
					if pools[typed], err = store.PoolName(ctx, c.DB, typed); err != nil {
						return err
					}
				}
				j.Pool.Name = pools[typed]
			}
			if e := j.Environment; e != nil && e.Name != "" {
				typed := e.Name
				if _, seen := envs[typed]; !seen {
					if envs[typed], err = store.EnvironmentName(ctx, c.DB, p.Pipeline.Project, typed); err != nil {
						return err
					}
				}
				e.Name = envs[typed]
			}
		}
	}
	return nil
}

// Failed prepares a run that could not be compiled because of err, such as a commit that stayed out
// of reach after the trigger worker's last attempt (KTD10). err is its one diagnostic.
func (c *Creator) Failed(req Request, err error) *Prepared {
	req = withBranch(req)
	at := diag.Pos{File: req.Pipeline.YAMLPath, Line: 1, Col: 1}
	return &Prepared{Request: req, Diagnostics: []diag.Diagnostic{{Severity: diag.Error, Pos: at, Message: err.Error()}},
		name: c.defaultName(), resources: map[string]any{"self": repoEntry{Repository: req.Pipeline.RepositoryID, SHA: req.SHA, Ref: req.Branch}},
		publicURL: c.PublicURL}
}

// nextBuildNumber locks pipeline id, counts $(Rev) for name and returns the build number of the
// run about to be inserted.
func nextBuildNumber(ctx context.Context, tx pgx.Tx, id int64, name Name) (string, error) {
	if _, err := store.LockPipeline(ctx, tx, id); err != nil {
		return "", err
	}
	var rev int64
	if key, ok := name.RevKey(); ok {
		var err error
		if rev, err = store.NextRev(ctx, tx, id, key); err != nil {
			return "", err
		}
	}
	return name.BuildNumber(int(rev)), nil
}

// Create stores p as a run of its pipeline in tx (KTD13): it locks the pipeline row, counts $(Rev),
// and inserts the run, queued, or completed with result Failed when p has no Plan. A pull request
// run then requests the cancel of its pull request's older unfinished runs (KTD17). A manual run
// also writes its run.queue audit row. Last, the status of the run's commit is recomputed (KTD15).
// ErrConflict: p's trigger event already made a run of the pipeline on that branch; tx is then
// aborted. store.ErrPluginTaskGone: a plugin task version p pins was deleted after the compile.
func Create(ctx context.Context, tx pgx.Tx, p *Prepared) (store.Run, error) {
	id := p.Pipeline.ID
	number, err := nextBuildNumber(ctx, tx, id, p.name)
	if err != nil {
		return store.Run{}, err
	}
	if err := store.LockPluginTasks(ctx, tx, pluginPins(p.Plan)); err != nil {
		return store.Run{}, err
	}
	r := store.NewRun{PipelineID: id, BuildNumber: number, Name: displayName(number, p.subject), Reason: p.Reason,
		SourceBranch: p.Branch, SourceSHA: p.SHA, Resources: p.resources, Parameters: p.Parameters,
		Variables: p.variables, Diagnostics: p.Diagnostics, TriggerEventID: p.TriggerEventID, RequestedFor: p.requestedFor}
	if p.Plan == nil {
		r.Result = "Failed"
	} else {
		params := map[string]any{}
		for _, prm := range p.Plan.Parameters {
			params[prm.Name] = prm.Value
		}
		r.Plan, r.Parameters = p.Plan, params
	}
	if pr := p.PullRequest; pr != nil {
		r.PullRequest = pullRequest{Number: pr.Number, Source: pr.Source, Target: pr.Target, IsFork: pr.Fork}
		r.AutoCancel = p.Plan == nil || !p.noAutoCancel
	}
	// shortcut: a run started by a trigger has no requester, so the self-approval rule refuses
	// nobody for it, give it one once git identities map to users (TD-59).
	if p.User != nil {
		r.RequestedByUserID = p.User.ID
	}
	run, err := store.CreateRun(ctx, tx, r)
	if err != nil {
		return run, err
	}
	if pr := p.PullRequest; pr != nil {
		if err := cancelPullRuns(ctx, tx, id, pr.Number, run.ID); err != nil {
			return run, err
		}
	}
	if p.User != nil {
		if err := store.Audit(ctx, tx, store.Event{ActorID: p.User.ID, Action: "run.queue", TargetType: "run",
			TargetID: strconv.FormatInt(run.ID, 10), Data: map[string]any{"project": run.Project, "pipeline": run.Pipeline,
				"number": run.Number, "buildNumber": run.BuildNumber, "sourceBranch": run.SourceBranch, "sourceSha": run.SourceSHA}}); err != nil {
			return run, err
		}
	}
	return run, recompute(ctx, tx, p.publicURL, run)
}

// pluginPins returns each plugin task version the task steps of p pin, in its jobs and deployment
// hooks, once; nil for a nil p.
func pluginPins(p *plan.Plan) []store.PluginTaskPin {
	if p == nil {
		return nil
	}
	var out []store.PluginTaskPin
	add := func(steps []*plan.Step) {
		for _, s := range steps {
			pin := store.PluginTaskPin{ID: s.TaskID, Name: s.Task, Version: s.Version}
			if s.TaskID != "" && !slices.Contains(out, pin) {
				out = append(out, pin)
			}
		}
	}
	for _, st := range p.Stages {
		for _, j := range st.Jobs {
			add(j.Steps)
			if d := j.Deployment; d != nil {
				for _, h := range d.Hooks {
					add(h.Steps)
				}
			}
		}
	}
	return out
}

// cancelPullRuns requests the cancel of pipeline's unfinished runs of pull request number, those
// before run id before unless it is 0, whose own pr.autoCancel is on: only the older run's flag
// decides (KTD17). It locks them in id order, before any status lock (KTD15).
func cancelPullRuns(ctx context.Context, tx pgx.Tx, pipeline int64, number int, before int64) error {
	older, err := store.UnfinishedPullRuns(ctx, tx, pipeline, number, before)
	if err != nil {
		return err
	}
	for _, r := range older {
		if r.AutoCancel {
			if _, err := store.RequestRunCancel(ctx, tx, r.ID, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// recompute recomputes the status of run's commit inside a savepoint (KTD15). Reporting never
// changes a run, so a failure does not fail the creation: it is rolled back to the savepoint and
// marks the run stale, and the scheduler's tick recomputes it.
func recompute(ctx context.Context, tx pgx.Tx, publicURL string, run store.Run) error {
	sp, err := tx.Begin(ctx)
	if err != nil {
		return err
	}
	if err := gitprovider.Recompute(ctx, sp, publicURL, run.PipelineID, run.SourceSHA); err != nil {
		if err := sp.Rollback(ctx); err != nil {
			return err
		}
		return store.SetStatusStale(ctx, tx, run.ID, true)
	}
	return sp.Commit(ctx)
}

// Predefined rebuilds from run's row the compile-time predefined variables its creation compiled
// with (docs/variables.md), through the same code: pl is its pipeline, conn that pipeline's
// connection. The scheduler gives them to the run's job instances (KTD6).
func Predefined(run store.Run, pl store.Pipeline, conn store.Connection, publicURL string) map[string]string {
	req := Request{Pipeline: pl, Reason: run.Reason, Branch: run.SourceBranch, SHA: run.SourceSHA}
	var pr pullRequest
	if json.Unmarshal(run.PullRequest, &pr) == nil && pr.Number > 0 {
		req.PullRequest = &gitprovider.PullRequest{Number: pr.Number, Head: run.SourceSHA, Source: pr.Source, Target: pr.Target,
			Fork: pr.IsFork}
	}
	// A remote's URL never holds its credentials. Creation checked the connection URL and the path.
	remote, _ := gitprovider.NewRemote(conn.Kind, conn.URL, pl.Repo, gitprovider.Auth{})
	v := predefined(req, conn.Kind, remote.URL, run.RequestedFor, publicURL)
	if run.RedeployOfRunID != nil {
		v["Build.IsRedeploy"] = "True"
		v["Build.RedeployOfBuildId"] = strconv.FormatInt(*run.RedeployOfRunID, 10)
	}
	return v
}

// withBranch sets the ref a run builds: the default branch for "", refs/heads/ before a short name,
// and refs/pull/<n>/head for a pull request (AS1).
func withBranch(req Request) Request {
	req.Branch = compiler.FullRef(cmp.Or(req.Branch, req.Pipeline.DefaultBranch))
	if pr := req.PullRequest; pr != nil {
		req.Branch = fmt.Sprintf("refs/pull/%d/head", pr.Number)
	}
	return req
}

// predefined returns the compile-time predefined variables of a run (docs/variables.md).
func predefined(req Request, kind, uri, requestedFor, publicURL string) map[string]string {
	if kind == gitprovider.GenericGit {
		kind = "git" // AS16
	}
	v := map[string]string{
		"Build.DefinitionName":      req.Pipeline.Name,
		"Build.IsRedeploy":          "False",
		"Build.Reason":              req.Reason,
		"Build.RedeployOfBuildId":   "",
		"Build.RequestedFor":        requestedFor,
		"Build.Repository.Name":     req.Pipeline.Repo,
		"Build.Repository.Provider": kind,
		"Build.Repository.Uri":      uri,
		"Build.SourceBranch":        req.Branch,
		"Build.SourceBranchName":    path.Base(req.Branch),
		"Build.SourceVersion":       req.SHA,
		"System.DefinitionId":       strconv.FormatInt(req.Pipeline.ID, 10),
		"System.Project":            req.Pipeline.Project,
	}
	if publicURL != "" {
		v["System.ServerUri"] = strings.TrimSuffix(publicURL, "/") + "/"
	}
	if pr := req.PullRequest; pr != nil {
		v["System.PullRequest.PullRequestId"] = strconv.Itoa(pr.Number)
		v["System.PullRequest.SourceBranch"] = pr.Source
		v["System.PullRequest.SourceCommitId"] = pr.Head
		v["System.PullRequest.TargetBranch"] = pr.Target
		v["System.PullRequest.IsFork"] = map[bool]string{true: "True", false: "False"}[pr.Fork]
	}
	return v
}

// displayName is the build number and the commit's first line, without control characters and cut
// at 255 characters (KTD13).
func displayName(number, subject string) string {
	s := strings.TrimSpace(number + " " + subject)
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 255 {
		s = string(r[:255])
	}
	return s
}

func (c *Creator) defaultName() Name {
	n, _ := ExpandName(DefaultNameFormat, c.clock(), nil) // the default format always expands
	return n
}

func (c *Creator) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}
