// SPDX-License-Identifier: Apache-2.0

package api

import (
	"cmp"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/gitprovider"
	"minzo.dev/minzo/internal/server/objects"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/runs"
	"minzo.dev/minzo/internal/server/store"
)

// runJSON is a run as a queue answers it.
type runJSON struct {
	ID              int64   `json:"id"`
	Project         string  `json:"project"`
	PipelineID      int64   `json:"pipelineId"`
	Number          int64   `json:"number"`
	BuildNumber     string  `json:"buildNumber"`
	Name            string  `json:"name"`
	Status          string  `json:"status"`
	Result          *string `json:"result"`
	Reason          string  `json:"reason"`
	SourceBranch    string  `json:"sourceBranch"`
	SourceSHA       string  `json:"sourceSha"`
	IsRedeploy      bool    `json:"isRedeploy"`
	RedeployOfRunID *int64  `json:"redeployOfRunId"`
	RequestedBy     string  `json:"requestedBy"`
	RequestedFor    string  `json:"requestedFor"` // the host user of a CI run, else the user who queued it
	Attempt         int     `json:"attempt"`      // 1, then one more per rerun that reopened the run (ADR 0026)
	CreatedAt       string  `json:"createdAt"`
	// WaitingReason is fork, manual or approval while all the run waits for is a person (KTD4, R39).
	WaitingReason   string `json:"waitingReason,omitempty"`
	CancelRequested bool   `json:"cancelRequested"`
	SourceMessage   string `json:"sourceMessage"` // the commit subject its name carries; "": none (plan R66)
}

// runItemJSON is a run as GET /api/runs lists it.
type runItemJSON struct {
	runJSON
	StartedAt  *string `json:"startedAt"`
	FinishedAt *string `json:"finishedAt"`
}

// stageMarkJSON is one stage of a run's stage strip (plan R67).
type stageMarkJSON struct {
	Name   string  `json:"name"`
	Status string  `json:"status"` // pending, waiting, running or completed
	Result *string `json:"result"`
}

// runRowJSON is a run as GET /api/runs lists it, with its stages in Plan order.
type runRowJSON struct {
	runItemJSON
	Pinned bool            `json:"pinned"` // the run holds a pin (retention lease)
	Stages []stageMarkJSON `json:"stages"`
}

// runDetailJSON is a run as GET /api/runs/{id} returns it. Queue-time variables are never
// returned (KTD13).
type runDetailJSON struct {
	runItemJSON
	// FirstFinishedAt is when the run first completed (finishedAt until a rerun) and AttemptStartedAt when its current attempt
	// began (a rerun reopens the run and clears finishedAt); the second is null on the first attempt.
	FirstFinishedAt  *string         `json:"firstFinishedAt"`
	AttemptStartedAt *string         `json:"attemptStartedAt"`
	Resources        json.RawMessage `json:"resources"`
	Parameters       json.RawMessage `json:"parameters"`
	PullRequest      json.RawMessage `json:"pullRequest"`
	Plan             json.RawMessage `json:"plan"`
	Diagnostics      json.RawMessage `json:"diagnostics"`
	GitStatus        []gitStatusJSON `json:"gitStatus"`
	Artifacts        []artifactJSON  `json:"artifacts"`
	// Repositories are the repositories the run pinned, self first, as the run page's table shows them.
	Repositories []repositoryJSON `json:"repositories"`
}

// repositoryJSON is a repository a run pinned to a commit.
type repositoryJSON struct {
	Alias      string `json:"alias"`
	Path       string `json:"path"`
	Connection string `json:"connection"` // the name of the connection it is reached by
	Ref        string `json:"ref"`
	SHA        string `json:"sha"`
}

// artifactJSON is an artifact of a run (R38).
type artifactJSON struct {
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
	CreatedAt string `json:"createdAt"`
	Pruned    bool   `json:"pruned"`
	Stage     string `json:"stage"` // the stage of the job that published it; "": none (plan R71)
	Attempt   int    `json:"attempt"`
	File      string `json:"file"` // the file name of an artifact that is one file stored as it is; "": a folder's tar.gz
	Warning   string `json:"warning,omitempty"`
}

// gitStatusJSON is one status the run reports to the git host (docs/git-hosts.md section 5.4).
type gitStatusJSON struct {
	Target      string `json:"target"`                // commit or pullRequest
	PullRequest int    `json:"pullRequest,omitempty"` // the pull request of a pullRequest target
	SHA         string `json:"sha"`
	Name        string `json:"name"`
	State       string `json:"state"`
	Description string `json:"description"`
	Delivery    string `json:"delivery"` // pending, delivered or failed (the server stopped retrying)
	// LastError is why a post of the undelivered state failed; nil: none did.
	LastError *string `json:"lastError"`
}

func toRun(r store.Run) runJSON {
	return runJSON{ID: r.ID, Project: r.Project, PipelineID: r.PipelineID, Number: r.Number, BuildNumber: r.BuildNumber, Name: r.Name,
		Status: r.Status, Result: r.Result, Reason: r.Reason, SourceBranch: r.SourceBranch, SourceSHA: r.SourceSHA,
		RequestedBy: r.RequestedFor, RequestedFor: r.RequestedFor, Attempt: r.Attempt, CreatedAt: ts(r.CreatedAt), WaitingReason: r.WaitingReason,
		CancelRequested: r.CancelRequestedAt != nil, IsRedeploy: r.RedeployOfRunID != nil, RedeployOfRunID: r.RedeployOfRunID,
		SourceMessage: r.SourceMessage}
}

func toRunItem(r store.Run) runItemJSON {
	return runItemJSON{runJSON: toRun(r), StartedAt: optTS(r.StartedAt), FinishedAt: optTS(r.FinishedAt)}
}

func toGitStatus(o store.StatusRow) gitStatusJSON {
	g := gitStatusJSON{Target: "commit", PullRequest: o.PullNumber, SHA: o.SHA, Name: "minzo/" + o.StatusName, State: o.State,
		Description: o.Description, Delivery: "delivered"}
	if o.PullNumber != 0 {
		g.Target = "pullRequest"
	}
	if o.DeliveredVersion < o.StateVersion {
		g.Delivery = "pending"
		if o.StoppedAt != nil {
			g.Delivery = "failed"
		}
		// A new state clears first_failed_at and stopped_at but keeps last_error, which then
		// belongs to an older state.
		if o.StoppedAt != nil || o.FirstFailedAt != nil {
			g.LastError = &o.LastError
		}
	}
	return g
}

// projectPipeline loads the {id} pipeline of project {p} for a caller who sees it and holds perm
// on it, which is theirs when they created it (plan R18, R20); another project's pipeline is not
// found.
func (s *Server) projectPipeline(c *call, perm rbac.Permission) (store.Pipeline, error) {
	id, err := pathID(c, "id")
	if err != nil {
		return store.Pipeline{}, notFound("pipeline")
	}
	p, err := store.PipelineByID(c.ctx(), s.pool, id)
	if errors.Is(err, store.ErrNotFound) || err == nil && p.Project != c.r.PathValue("p") {
		return store.Pipeline{}, notFound("pipeline")
	}
	if err != nil {
		return p, err
	}
	owned := store.Owns(p.CreatedByUserID, c.p.User.ID)
	if err := access(c, rbac.PipelinesView, p.Project, owned, "pipeline"); err != nil {
		return p, err
	}
	return p, allowed(c, perm, p.Project, owned)
}

// ownsRun reports whether the caller requested r or created its pipeline (plan R18).
func (c *call) ownsRun(r store.Run) bool {
	return store.OwnsRun(r.RequestedByUserID, r.PipelineCreatedByUserID, c.p.User.ID)
}

// checkQueueBranch refuses a tag or a SHA (AS4); "" means the default branch.
func checkQueueBranch(branch string) error {
	full := branch
	if !strings.HasPrefix(full, "refs/") {
		full = "refs/heads/" + full
	}
	if branch != "" && (gitprovider.ValidSHA(branch) || !strings.HasPrefix(full, "refs/heads/") || gitprovider.CheckRef(full) != nil) {
		return unprocessable(nil, "branch must be a branch name such as main or refs/heads/main; tags and commits cannot be queued")
	}
	return nil
}

// pipelineDisabled refuses a new run of a disabled pipeline.
func pipelineDisabled(name string) error {
	return refused(http.StatusConflict, "pipeline_disabled", "pipeline %s is disabled; resume it to queue runs", name)
}

// queueRun compiles a pipeline at the head of a branch and queues a Manual run (R29). The git
// work runs before the transaction; runs.Create writes the run.queue audit row.
func (s *Server) queueRun(c *call) error {
	var b struct {
		Branch     string
		Parameters map[string]json.RawMessage
		Variables  map[string]string
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	p, err := s.projectPipeline(c, rbac.RunsQueue)
	if err != nil {
		return err
	}
	if !p.Enabled { // spares the git work; runs.Create refuses it again under the pipeline lock
		return pipelineDisabled(p.Name)
	}
	if err := checkQueueBranch(b.Branch); err != nil {
		return err
	}
	// AS5: a string is its text; any other JSON value is its JSON.
	params := map[string]string{}
	for k, raw := range b.Parameters {
		var v string
		if json.Unmarshal(raw, &v) != nil {
			v = string(raw)
		}
		params[k] = v
	}
	prep, err := s.opts.Runs.Prepare(c.ctx(), runs.Request{Pipeline: p, Reason: "Manual", Branch: b.Branch, User: &c.p.User,
		Parameters: params, Variables: b.Variables,
		// F26: a cross-project pipeline resource discloses a pipeline's existence and a run id, so
		// resolve one only for a queuer who sees all of that project's pipelines and runs, not an
		// Own-scoped viewer who can see only their own.
		AllowProject: func(project string) bool {
			name, err := store.ProjectName(c.ctx(), s.pool, project)
			return err == nil && c.p.Scope(rbac.PipelinesView, name) == rbac.All && c.p.Scope(rbac.RunsView, name) == rbac.All
		}})
	if errors.Is(err, runs.ErrHost) {
		return badGateway("%v", err)
	}
	if err != nil {
		return err
	}
	if prep.Plan == nil {
		return unprocessable(prep.Diagnostics, "pipeline did not compile")
	}
	var run store.Run
	err = s.tx(c, func(tx pgx.Tx) (err error) { run, err = runs.Create(c.ctx(), tx, prep); return err })
	if errors.Is(err, store.ErrPipelineDisabled) {
		return pipelineDisabled(p.Name)
	}
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusCreated, toRun(run))
	return nil
}

// runStates are the values of ?state= on the runs list.
var runStates = []string{"queued", "running", "waiting", "succeeded", "failed", "canceled"}

// listRuns lists the runs of ?project= that the caller sees, newest first, narrowed to ?pipelineId=
// (R35, KTD10) and by ?q= (a substring of the pipeline name, run name or build number; a whole
// number is a run number too), ?state= (queued, running, waiting, succeeded with or without issues,
// failed or canceled), ?repository= (a path, in any case), ?requestedFor= (a substring of the
// requester's names), ?branch= (the short name) and ?pinned=true, each with its stage strip (plan
// R67) and whether it is pinned (ADR 0026).
func (s *Server) listRuns(c *call) error {
	q := c.r.URL.Query()
	project := q.Get("project")
	if project == "" {
		return badRequest("project is required")
	}
	if err := c.project(&project); err != nil {
		return err
	}
	f := store.RunFilter{Q: q.Get("q"), State: q.Get("state"), Repository: q.Get("repository"),
		RequestedFor: q.Get("requestedFor"), Branch: q.Get("branch"), Pinned: q.Get("pinned") == "true"}
	if v := q.Get("pipelineId"); v != "" {
		var err error
		if f.Pipeline, err = strconv.ParseInt(v, 10, 64); err != nil || f.Pipeline < 1 {
			return badRequest("pipelineId must be a whole number from 1")
		}
	}
	if f.State != "" && !slices.Contains(runStates, f.State) {
		return badRequest("state must be one of %s", strings.Join(runStates, ", "))
	}
	for _, v := range []string{f.Q, f.Repository, f.RequestedFor, f.Branch} {
		if len(v) > 200 {
			return badRequest("a filter must be at most 200 bytes")
		}
	}
	if !c.p.Can(rbac.RunsView, project) {
		return notFound("project")
	}
	limit, before, err := page(c)
	if err != nil {
		return err
	}
	rs, err := store.ListRunsFiltered(c.ctx(), s.pool, project, c.p.Visibility(rbac.RunsView), f, before, limit)
	if err != nil {
		return err
	}
	ids := make([]int64, len(rs))
	for i, r := range rs {
		ids[i] = r.ID
	}
	stages, err := store.StagesOfRuns(c.ctx(), s.pool, ids)
	if err != nil {
		return err
	}
	pinned, err := store.PinnedRuns(c.ctx(), s.pool, ids)
	if err != nil {
		return err
	}
	items := make([]runRowJSON, len(rs))
	for i, r := range rs {
		items[i] = runRowJSON{runItemJSON: toRunItem(r), Pinned: pinned[r.ID], Stages: []stageMarkJSON{}}
		for _, st := range stages[r.ID] {
			items[i].Stages = append(items[i].Stages, stageMarkJSON{Name: st.Name, Status: st.Status, Result: st.Result})
		}
	}
	writeJSON(c.w, http.StatusOK, paged(items, limit, func(r runRowJSON) int64 { return r.ID }))
	return nil
}

// pathRun returns the run of the path to a caller with perm on it, which is theirs when they
// requested it or created its pipeline (plan R18); a run the caller cannot see is not found.
func (s *Server) pathRun(c *call, perm rbac.Permission) (store.Run, error) {
	id, err := pathID(c, "id")
	if err != nil {
		return store.Run{}, notFound("run")
	}
	r, err := store.RunByID(c.ctx(), s.pool, id)
	if errors.Is(err, store.ErrNotFound) {
		return r, notFound("run")
	}
	if err != nil {
		return r, err
	}
	return r, access(c, perm, r.Project, c.ownsRun(r), "run")
}

// run returns a run with its pinned resources, parameters, plan and git statuses to readers of its
// project (R31, R35).
func (s *Server) run(c *call) error {
	r, err := s.pathRun(c, rbac.RunsView)
	if err != nil {
		return err
	}
	rows, err := store.StatusesOfRun(c.ctx(), s.pool, r.ID)
	if err != nil {
		return err
	}
	gs := make([]gitStatusJSON, len(rows))
	for i, o := range rows {
		gs[i] = toGitStatus(o)
	}
	arts, err := store.RunArtifacts(c.ctx(), s.pool, r.ID)
	if err != nil {
		return err
	}
	as := make([]artifactJSON, len(arts))
	for i, a := range arts {
		file, _ := objects.FileName(a.ObjectKey)
		as[i] = artifactJSON{Name: a.Name, Size: a.Size, SHA256: a.SHA256, CreatedAt: ts(a.CreatedAt), Pruned: a.PrunedAt != nil,
			Stage: a.Stage, Attempt: a.Attempt, File: file}
		if file == "" && a.OldAgent != "" {
			as[i].Warning = "Published by the agent " + a.OldAgent + ", which is older than single-file artifacts: a single file it publishes is stored inside a .tar.gz. Update the agent to store it as it is."
		}
	}
	repos, err := s.runRepositories(c, r)
	if err != nil {
		return err
	}
	began, err := store.AttemptStartedAt(c.ctx(), s.pool, r.ID)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, runDetailJSON{runItemJSON: toRunItem(r), FirstFinishedAt: optTS(cmp.Or(r.FirstFinishedAt, r.FinishedAt)), AttemptStartedAt: optTS(began), Resources: r.Resources, Parameters: r.Parameters,
		PullRequest: r.PullRequest, Plan: r.Plan, Diagnostics: r.Diagnostics, GitStatus: gs, Artifacts: as, Repositories: repos})
	return nil
}

// runRepositories lists the repositories run r pinned, self first and then the Plan's repository
// resources in order, with the path and connection name the SPA shows, so it keeps no knowledge of
// hosts.
func (s *Server) runRepositories(c *call, r store.Run) ([]repositoryJSON, error) {
	var pins map[string]struct {
		Repository int64  `json:"repository"`
		SHA        string `json:"sha"`
		Ref        string `json:"ref"`
	}
	_ = json.Unmarshal(r.Resources, &pins) // pipeline resources have no repository
	aliases := []string{"self"}
	var pl struct {
		Resources struct{ Repositories []struct{ Alias string } }
	}
	if r.Plan != nil && json.Unmarshal(r.Plan, &pl) == nil {
		for _, rp := range pl.Resources.Repositories {
			aliases = append(aliases, rp.Alias)
		}
	}
	var ids []int64
	for _, a := range aliases {
		if p, ok := pins[a]; ok && p.Repository != 0 {
			ids = append(ids, p.Repository)
		}
	}
	refs, err := store.RepositoryRefs(c.ctx(), s.pool, ids)
	if err != nil {
		return nil, err
	}
	out := []repositoryJSON{}
	for _, a := range aliases {
		if p, ok := pins[a]; ok && p.Repository != 0 {
			out = append(out, repositoryJSON{Alias: a, Path: refs[p.Repository].Path, Connection: refs[p.Repository].Connection,
				Ref: p.Ref, SHA: p.SHA})
		}
	}
	return out, nil
}

// redeployRun queues a redeploy of a Succeeded run (R18, KTD9): its stored Plan, rewritten to its
// deployment jobs, against its artifacts and pinned commits. The git work runs before the
// transaction; runs.CreateRedeploy writes the run.redeploy audit row.
func (s *Server) redeployRun(c *call) error {
	src, err := s.pathRun(c, rbac.RunsRedeploy)
	if err != nil {
		return err
	}
	run, err := s.redeploy(c, src, nil)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusCreated, toRun(run))
	return nil
}

// redeploy queues the redeploy of src for the caller and, when after is set, runs it in the same
// transaction as the run's creation (the rollback's audit row).
func (s *Server) redeploy(c *call, src store.Run, after func(tx pgx.Tx, run store.Run) error) (store.Run, error) {
	// A redeploy is a new run, so a disabled pipeline refuses it too.
	if pl, err := store.PipelineByID(c.ctx(), s.pool, src.PipelineID); err != nil {
		return store.Run{}, err
	} else if !pl.Enabled {
		return store.Run{}, pipelineDisabled(pl.Name)
	}
	prep, err := s.opts.Runs.PrepareRedeploy(c.ctx(), src, &c.p.User)
	var nr *runs.NotRedeployable
	if errors.As(err, &nr) {
		return store.Run{}, conflictErr("%s", nr.Error())
	}
	if err != nil {
		return store.Run{}, err
	}
	var run store.Run
	err = s.tx(c, func(tx pgx.Tx) (err error) {
		if run, err = runs.CreateRedeploy(c.ctx(), tx, prep); err != nil || after == nil {
			return err
		}
		return after(tx, run)
	})
	if errors.As(err, &nr) {
		return run, conflictErr("%s", nr.Error())
	}
	if errors.Is(err, store.ErrPipelineDisabled) {
		return run, pipelineDisabled(src.Pipeline)
	}
	return run, err
}

// changeRun runs fn in one transaction on the path's run, locked FOR UPDATE before fn checks its
// state (KTD19), for a caller with perm in its project, and returns the run as fn left it.
func (s *Server) changeRun(c *call, perm rbac.Permission, fn func(tx pgx.Tx, r store.Run) error) (store.Run, error) {
	r, err := s.pathRun(c, perm)
	if err != nil {
		return r, err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		if r, err = store.LockRun(c.ctx(), tx, r.ID); err != nil {
			return err
		}
		if err = fn(tx, r); err != nil {
			return err
		}
		r, err = store.RunByID(c.ctx(), tx, r.ID)
		return err
	})
	if errors.Is(err, store.ErrNotFound) {
		return r, notFound("run")
	}
	return r, err
}

// runAudit is the data of a run's audit rows.
func runAudit(r store.Run) map[string]any {
	return map[string]any{"project": r.Project, "pipeline": r.Pipeline, "number": r.Number}
}

// cancelRun asks a run to cancel (R25, KTD14); the scheduler carries the request out. A run asked
// already answers the same and writes nothing.
func (s *Server) cancelRun(c *call) error {
	r, err := s.changeRun(c, rbac.RunsCancel, func(tx pgx.Tx, r store.Run) error {
		if r.Status == "completed" {
			return conflictErr("run %d is completed", r.ID)
		}
		changed, err := store.RequestRunCancel(c.ctx(), tx, r.ID, &c.p.User.ID)
		if err != nil || !changed {
			return err
		}
		return c.audit(tx, "run.cancel", "run", itoa(r.ID), runAudit(r))
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusAccepted, toRun(r))
	return nil
}

// authorizeRun lets a queued fork pull request run start (R26).
func (s *Server) authorizeRun(c *call) error {
	r, err := s.changeRun(c, rbac.RunsAuthorize, func(tx pgx.Tx, r store.Run) error {
		if r.Status != "queued" || !r.IsFork() || r.AuthorizedAt != nil ||
			r.CancelRequestedAt != nil {
			return conflictErr("run %d is not a fork pull request run waiting for authorization", r.ID)
		}
		if err := store.AuthorizeRun(c.ctx(), tx, r.ID, c.p.User.ID); err != nil {
			return err
		}
		return c.audit(tx, "run.authorize", "run", itoa(r.ID), runAudit(r))
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, toRun(r))
	return nil
}

// startStage starts a waiting manual stage of a run (R3).
func (s *Server) startStage(c *call) error {
	name := c.r.PathValue("name")
	r, err := s.changeRun(c, rbac.RunsStageStart, func(tx pgx.Tx, r store.Run) error {
		if r.Status == "completed" || r.CancelRequestedAt != nil {
			return conflictErr("run %d is completed or asked to cancel; its stages cannot start", r.ID)
		}
		_, err := store.StartManualStage(c.ctx(), tx, r.ID, name, c.p.User.ID)
		switch {
		case errors.Is(err, store.ErrNotFound):
			return notFound("stage")
		case errors.Is(err, store.ErrConflict):
			return conflictErr("stage %s is not waiting to be started", name)
		case err != nil:
			return err
		}
		data := runAudit(r)
		data["stage"] = name
		return c.audit(tx, "run.stage.start", "run", itoa(r.ID), data)
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusAccepted, toRun(r))
	return nil
}
