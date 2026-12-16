// SPDX-License-Identifier: Apache-2.0

package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/gitprovider"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/runs"
	"minzo.dev/minzo/internal/server/store"
)

type pipelineJSON struct {
	ID            int64        `json:"id"`
	Name          string       `json:"name"`
	Connection    string       `json:"connection"`
	Repo          string       `json:"repo"`
	DefaultBranch string       `json:"defaultBranch"`
	YAMLPath      string       `json:"yamlPath"`
	StatusName    string       `json:"statusName"`
	RulesError    *string      `json:"rulesError"` // why the last read of the default-branch file failed (R8)
	CreatedAt     string       `json:"createdAt"`
	LastRun       *runItemJSON `json:"lastRun"` // its newest run on any branch that the caller sees; null: none
	Folder        string       `json:"folder"`  // its /-separated folder path; "": the root (plan R63)
	Enabled       bool         `json:"enabled"` // false: disabled, so no run starts
}

// failingJSON is a pipeline that fails on its default branch (docs/web-ui.md, Failing pipelines).
type failingJSON struct {
	pipelineJSON
	FailedRun     runItemJSON     `json:"failedRun"` // its newest failed run, which lastRun may not be (AE3)
	FirstError    *firstErrorJSON `json:"firstError"`
	FailureStreak int             `json:"failureStreak"`
	FailingSince  string          `json:"failingSince"`
}

type firstErrorJSON struct {
	Stage   string `json:"stage"` // "": a compile failure
	Job     string `json:"job"`
	Step    string `json:"step"` // "": the job failed before any step ran
	Message string `json:"message"`
}

func toPipeline(p store.Pipeline) pipelineJSON {
	out := pipelineJSON{ID: p.ID, Name: p.Name, Connection: p.Connection, Repo: p.Repo, DefaultBranch: p.DefaultBranch,
		YAMLPath: p.YAMLPath, StatusName: p.StatusName, CreatedAt: ts(p.CreatedAt), Folder: p.Folder,
		Enabled: p.Enabled}
	if p.RulesError != "" {
		out.RulesError = &p.RulesError
	}
	return out
}

func withLastRun(p pipelineJSON, last map[int64]store.Run) pipelineJSON {
	if r, ok := last[p.ID]; ok {
		item := toRunItem(r)
		p.LastRun = &item
	}
	return p
}

// pipelineItemJSON is a pipeline as the project's list shows it to its caller.
type pipelineItemJSON struct {
	pipelineJSON
	Favourite bool `json:"favourite"` // the caller starred it
}

// pipelines lists the project's pipelines the caller sees, each with the caller's star;
// ?favourite=true keeps the starred ones.
// shortcut: ?favourite=true pages through the project's pipelines and keeps the starred ones, move
// the filter into the query when a project holds thousands of pipelines (TD-133).
func (s *Server) pipelines(c *call) error {
	if c.r.URL.Query().Get("failing") == "true" {
		return s.failingPipelines(c)
	}
	limit, after, err := page(c)
	if err != nil {
		return err
	}
	vis := c.p.Visibility(rbac.PipelinesView)
	fav, err := store.FavouriteIDs(c.ctx(), s.pool, c.p.User.ID)
	if err != nil {
		return err
	}
	var ps []store.Pipeline
	for onlyFav := c.r.URL.Query().Get("favourite") == "true"; ; {
		batch, err := store.ListPipelines(c.ctx(), s.pool, c.r.PathValue("p"), vis, after, limit)
		if err != nil {
			return err
		}
		if !onlyFav {
			ps = batch
			break
		}
		for _, p := range batch {
			if fav[p.ID] && len(ps) < limit {
				ps = append(ps, p)
			}
		}
		if len(batch) < limit || len(ps) == limit || len(fav) == 0 {
			break
		}
		after = batch[len(batch)-1].ID
	}
	ids := make([]int64, len(ps))
	for i, p := range ps {
		ids[i] = p.ID
	}
	last, err := store.LastRuns(c.ctx(), s.pool, ids, c.p.Visibility(rbac.RunsView))
	if err != nil {
		return err
	}
	items := make([]pipelineItemJSON, len(ps))
	for i, p := range ps {
		items[i] = pipelineItemJSON{pipelineJSON: withLastRun(toPipeline(p), last), Favourite: fav[p.ID]}
	}
	writeJSON(c.w, http.StatusOK, paged(items, limit, func(p pipelineItemJSON) int64 { return p.ID }))
	return nil
}

// failingPipelines lists every failing pipeline of the project, newest failure first, unpaged (KTD11).
// shortcut: failing=true builds firstError with four queries per failing pipeline, batch them by
// run when the failing list nears 100 ms (TD-91).
func (s *Server) failingPipelines(c *call) error {
	fs, err := store.FailingPipelines(c.ctx(), s.pool, c.r.PathValue("p"), c.p.Visibility(rbac.PipelinesView),
		c.p.Visibility(rbac.RunsView))
	if err != nil {
		return err
	}
	ids := make([]int64, len(fs))
	for i, f := range fs {
		ids[i] = f.Pipeline.ID
	}
	last, err := store.LastRuns(c.ctx(), s.pool, ids, c.p.Visibility(rbac.RunsView))
	if err != nil {
		return err
	}
	items := make([]failingJSON, len(fs))
	for i, f := range fs {
		r, err := store.RunByID(c.ctx(), s.pool, f.RunID)
		if err != nil {
			return err
		}
		fe, err := s.firstError(c, r)
		if err != nil {
			return err
		}
		items[i] = failingJSON{pipelineJSON: withLastRun(toPipeline(f.Pipeline), last), FailedRun: toRunItem(r), FirstError: fe,
			FailureStreak: f.Streak, FailingSince: ts(f.Since)}
	}
	writeJSON(c.w, http.StatusOK, list{Items: items})
	return nil
}

// firstError returns the first error issue of failed run r in plan order, where each job
// instance's step issues come first, then its dispatches', then its own. A run with no plan gives
// its first error diagnostic. nil: none.
func (s *Server) firstError(c *call, r store.Run) (*firstErrorJSON, error) {
	if r.Plan == nil {
		var ds []struct{ Severity, Message string }
		if err := json.Unmarshal(r.Diagnostics, &ds); err != nil {
			return nil, err
		}
		for _, d := range ds {
			if d.Severity == "error" {
				return &firstErrorJSON{Message: d.Message}, nil
			}
		}
		return nil, nil
	}
	stages, err := store.StagesOfRun(c.ctx(), s.pool, r.ID)
	if err != nil {
		return nil, err
	}
	jobs, err := store.JobsOfRun(c.ctx(), s.pool, r.ID)
	if err != nil {
		return nil, err
	}
	ds, err := store.DispatchesOfRun(c.ctx(), s.pool, r.ID)
	if err != nil {
		return nil, err
	}
	steps, err := store.StepsOfRun(c.ctx(), s.pool, r.ID)
	if err != nil {
		return nil, err
	}
	byJob := map[int64][]store.Dispatch{}
	for _, d := range ds {
		if d.JobID != nil {
			byJob[*d.JobID] = append(byJob[*d.JobID], d)
		}
	}
	byStage := map[int64][]store.RunJob{}
	for _, j := range jobs {
		byStage[j.StageID] = append(byStage[j.StageID], j)
	}
	errorIn := func(is []protocol.Issue) (string, bool) {
		for _, i := range is {
			if i.Type == "error" {
				return i.Message, true
			}
		}
		return "", false
	}
	for _, st := range stages {
		for _, j := range byStage[st.ID] {
			for _, d := range byJob[j.ID] {
				for _, step := range steps[d.ID] {
					if m, ok := errorIn(step.Issues); ok {
						return &firstErrorJSON{Stage: st.Name, Job: j.Name, Step: step.Name, Message: m}, nil
					}
				}
				if m, ok := errorIn(d.Issues); ok {
					return &firstErrorJSON{Stage: st.Name, Job: j.Name, Message: m}, nil
				}
			}
			if m, ok := errorIn(j.Issues); ok {
				return &firstErrorJSON{Stage: st.Name, Job: j.Name, Message: m}, nil
			}
		}
	}
	return nil, nil
}

// checkFolder refuses a folder path that is not "" or up to 8 segments separated by '/', each
// following the project-name rule, of at most 255 characters (plan R63).
func checkFolder(folder string) error {
	segs := strings.Split(folder, "/")
	bad := func(seg string) bool { return !nameRule.MatchString(seg) }
	if folder != "" && (len(folder) > 255 || len(segs) > 8 || slices.ContainsFunc(segs, bad)) {
		return badRequest("folder must be up to 8 names separated by '/', each of 1 to 64 characters from A-Z, a-z, 0-9, '.', '_' " +
			"and '-' starting with a letter or digit, and at most 255 characters in all")
	}
	return nil
}

// createPipeline registers a pipeline, in a folder, on a repository of a git connection of the
// project that the caller can see (plan R20); the caller becomes its creator. The repository and
// default branch are checked with the host; the file itself is read by the refresh the
// registration queues, so a missing or broken file still registers (AS3).
func (s *Server) createPipeline(c *call) error {
	var b struct {
		Name, Connection, Repo, DefaultBranch, YAMLPath, StatusName, Folder string
		Settings                                                            struct{ Variables map[string]string }
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	if err := checkFolder(b.Folder); err != nil {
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
		return unprocessable(nil, "connection %q is %s, not a git one", conn.Name, gitprovider.AConnection(conn.Kind))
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
		if b.Folder, err = store.CanonicalFolder(c.ctx(), tx, project, b.Folder); err != nil {
			return err
		}
		p, err = store.CreatePipeline(c.ctx(), tx, store.NewPipeline{Project: project, Name: b.Name, RepositoryID: repo.ID,
			DefaultBranch: b.DefaultBranch, YAMLPath: b.YAMLPath, StatusName: b.StatusName, Variables: b.Settings.Variables,
			Folder: b.Folder, CreatedByUserID: c.p.User.ID})
		if errors.Is(err, store.ErrConflict) {
			return conflictErr("pipeline %q exists in project %q, or another pipeline on that repository uses statusName %q",
				b.Name, project, b.StatusName)
		}
		if err != nil {
			return err
		}
		if err := c.audit(tx, "pipeline.create", "pipeline", itoa(p.ID), map[string]any{"project": p.Project, "name": p.Name,
			"connection": p.Connection, "repo": p.Repo, "defaultBranch": p.DefaultBranch, "yamlPath": p.YAMLPath,
			"statusName": p.StatusName, "variables": slices.Sorted(maps.Keys(p.Variables)), "folder": p.Folder}); err != nil {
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

// pipelineParameters answers the runtime parameters pipeline {id} declares at the head of
// ?branch= (R37, KTD12), refusing the pipeline and the branch as queueRun does. It needs
// runs.queue because it fetches from the git host.
func (s *Server) pipelineParameters(c *call) error {
	p, err := s.projectPipeline(c, rbac.RunsQueue)
	if err != nil {
		return err
	}
	branch := c.r.URL.Query().Get("branch")
	if err := checkQueueBranch(branch); err != nil {
		return err
	}
	got, err := s.opts.Runs.Parameters(c.ctx(), runs.Request{Pipeline: p, Branch: branch})
	if errors.Is(err, runs.ErrHost) {
		return badGateway("%v", err)
	}
	if err != nil {
		return err
	}
	if got.Diagnostics != nil {
		return unprocessable(got.Diagnostics, "pipeline parameters could not be read")
	}
	writeJSON(c.w, http.StatusOK, got)
	return nil
}

// pipelineRefBranches lists the live branches of the pipeline's repository, read by ls-remote, for
// the Run dialog's branch picker. Same gate as queuing and parameters (runs.queue), because it
// reaches the git host; it is admitted and timed out like a wizard check so the picker cannot
// hammer the host. The answer is writeBranches' {defaultBranch, branches, truncated}.
func (s *Server) pipelineRefBranches(c *call) error {
	p, err := s.projectPipeline(c, rbac.RunsQueue)
	if err != nil {
		return err
	}
	conn, err := store.ConnectionByID(c.ctx(), s.pool, p.ConnectionID)
	if err != nil {
		return err
	}
	auth, err := gitprovider.OpenAuth(s.opts.Sealer, conn)
	if err != nil {
		return err
	}
	remote, err := gitprovider.NewRemote(conn.Kind, conn.URL, p.Repo, auth)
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
	return s.writeBranches(ctx, c, p.Repo, s.opts.Mirrors.Mirror(0, remote))
}

// historyRoutes declares the run history routes (plan R59-R75, ADR 0022); table appends them (plan
// KTD3).
func (s *Server) historyRoutes() []route {
	r := func(method, pattern string, perm rbac.Permission, h func(*call) error) route {
		return route{Route: rbac.Route{Method: method, Pattern: pattern, Perm: perm, Judged: rbac.Project}, h: h}
	}
	return []route{
		r("PATCH", "/api/projects/{p}/pipelines/{id}", rbac.PipelinesMove, s.movePipeline),
		critical("pipeline.save", r("PATCH", "/api/projects/{p}/pipelines/{id}/settings", rbac.PipelinesEdit, s.editPipeline)),
		critical("pipeline.delete", r("DELETE", "/api/projects/{p}/pipelines/{id}", rbac.PipelinesDelete, s.deletePipeline)),
		r("GET", "/api/projects/{p}/pipelines/{id}/delete-preview", rbac.PipelinesDelete, s.pipelineDeletePreview),
		critical("pipeline.disable", r("POST", "/api/projects/{p}/pipelines/{id}/disable", rbac.PipelinesEdit, s.setPipelineEnabled(false))),
		critical("pipeline.disable", r("POST", "/api/projects/{p}/pipelines/{id}/resume", rbac.PipelinesEdit, s.setPipelineEnabled(true))),
		r("GET", "/api/projects/{p}/pipelines/{id}/yaml", rbac.PipelinesView, s.pipelineYAML),
		r("PUT", "/api/projects/{p}/pipelines/{id}/yaml", rbac.PipelinesEdit, s.commitPipelineYAML),
		r("GET", "/api/projects/{p}/pipelines/{id}/stages", rbac.RunsView, s.pipelineStages),
		r("GET", "/api/projects/{p}/pipelines/{id}/branches", rbac.RunsView, s.pipelineBranches),
		// r("GET", "/api/projects/{p}/pipelines/{id}/analytics", rbac.RunsView, s.pipelineAnalytics), // turned off
	}
}

// movePipeline sets a pipeline's folder, the one field a pipeline edit changes (plan R64, TD-79).
func (s *Server) movePipeline(c *call) error {
	var b struct{ Folder string }
	if err := decode(c, &b); err != nil {
		return err
	}
	p, err := s.projectPipeline(c, rbac.PipelinesMove)
	if err != nil {
		return err
	}
	if err := checkFolder(b.Folder); err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		var err error
		if b.Folder, err = store.CanonicalFolder(c.ctx(), tx, p.Project, b.Folder); err != nil {
			return err
		}
		if err := store.MovePipeline(c.ctx(), tx, p.ID, b.Folder); err != nil {
			return err
		}
		return c.audit(tx, "pipeline.update", "pipeline", itoa(p.ID), map[string]any{"project": p.Project, "name": p.Name,
			"old": p.Folder, "new": b.Folder})
	})
	if err != nil {
		return err
	}
	p.Folder = b.Folder
	writeJSON(c.w, http.StatusOK, toPipeline(p))
	return nil
}

// editPipeline changes a pipeline's name, YAML path and default branch; an omitted field keeps its
// value. The statusName, and so the check name on the git host, stays. A new path or branch queues
// a rules refresh, as registering does, so triggers, schedules and the poll set follow the file
// there; a branch the host lacks shows as the pipeline's rulesError.
func (s *Server) editPipeline(c *call) error {
	var b struct{ Name, YAMLPath, DefaultBranch *string }
	if err := decode(c, &b); err != nil {
		return err
	}
	p, err := s.projectPipeline(c, rbac.PipelinesEdit)
	if err != nil {
		return err
	}
	name, yamlPath, branch := p.Name, p.YAMLPath, p.DefaultBranch
	if b.Name != nil {
		name = *b.Name
	}
	if b.YAMLPath != nil {
		yamlPath = *b.YAMLPath
	}
	if b.DefaultBranch != nil {
		branch = strings.TrimPrefix(*b.DefaultBranch, "refs/heads/")
	}
	if n := utf8.RuneCountInString(name); n < 1 || n > 100 {
		return badRequest("name must be 1 to 100 characters")
	}
	if yamlPath == "" || yamlPath != path.Clean(yamlPath) || path.IsAbs(yamlPath) || strings.HasPrefix(yamlPath, "../") ||
		len(yamlPath) > 255 || strings.ContainsAny(yamlPath, "\n\r\x00") {
		return badRequest("yamlPath must be a clean path inside the repository")
	}
	if gitprovider.CheckRef("refs/heads/"+branch) != nil {
		return badRequest("defaultBranch must be a branch name")
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		if _, err := store.LockPipeline(c.ctx(), tx, p.ID); err != nil {
			return err
		}
		err := store.UpdatePipelineSettings(c.ctx(), tx, p.ID, name, yamlPath, branch)
		if errors.Is(err, store.ErrConflict) {
			return conflictErr("pipeline %q exists in project %q", name, p.Project)
		}
		if err != nil {
			return err
		}
		if err := c.audit(tx, "pipeline.update", "pipeline", itoa(p.ID), map[string]any{"project": p.Project, "name": name,
			"old": map[string]string{"name": p.Name, "yamlPath": p.YAMLPath, "defaultBranch": p.DefaultBranch},
			"new": map[string]string{"name": name, "yamlPath": yamlPath, "defaultBranch": branch}}); err != nil {
			return err
		}
		if yamlPath == p.YAMLPath && branch == p.DefaultBranch {
			return nil
		}
		if _, err := store.QueueEvent(c.ctx(), tx, store.NewEvent{Kind: "refresh", RepositoryID: p.RepositoryID, PipelineID: p.ID}); err != nil {
			return err
		}
		return store.SyncPollSet(c.ctx(), tx)
	})
	if err != nil {
		return err
	}
	s.opts.Wake()
	if p, err = store.PipelineByID(c.ctx(), s.pool, p.ID); err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, toPipeline(p))
	return nil
}

// deletePipeline deletes a pipeline. Without ?force=true only a pipeline without runs goes (409
// otherwise, naming the count). With it, and the pipeline's exact name in the body's confirm, the
// pipeline goes with all its runs and everything that hangs off them; that also takes runs.delete
// at All in the project, since other people's runs go too. An unfinished run, a downstream run
// that still reads its artifacts, or a run_finished event not handled yet blocks it.
func (s *Server) deletePipeline(c *call) error {
	force := c.r.URL.Query().Get("force") == "true"
	var b struct{ Confirm string }
	if force {
		if err := decode(c, &b); err != nil {
			return err
		}
	}
	p, err := s.projectPipeline(c, rbac.PipelinesDelete)
	if err != nil {
		return err
	}
	if force && c.p.Scope(rbac.RunsDelete, p.Project) != rbac.All {
		return &apiError{status: http.StatusForbidden, code: "forbidden", reason: "permission", perm: string(rbac.RunsDelete),
			msg: "deleting a pipeline with its runs needs runs.delete for every run of project " + p.Project}
	}
	if force && b.Confirm != p.Name {
		return refused(http.StatusBadRequest, "confirm_mismatch", "confirm must be the pipeline name %q exactly", p.Name)
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		if _, err := store.LockPipeline(c.ctx(), tx, p.ID); err != nil {
			return err
		}
		data := map[string]any{"project": p.Project, "name": p.Name, "repo": p.Repo, "yamlPath": p.YAMLPath}
		if force {
			if err := store.LockPipelineRuns(c.ctx(), tx, p.ID); err != nil {
				return err
			}
			d, err := store.PipelineDeletionOf(c.ctx(), tx, p.ID)
			if err != nil {
				return err
			}
			switch {
			case d.ActiveRuns > 0:
				return refused(http.StatusConflict, "active_runs", "pipeline %q has %d unfinished runs; cancel them or wait until they finish, then delete it",
					p.Name, d.ActiveRuns)
			case d.DownstreamActive > 0:
				return refused(http.StatusConflict, "downstream_active",
					"%d runs of other pipelines still read the artifacts of pipeline %q (unfinished, or redeploy sources); wait until they finish, or delete their redeploy runs first",
					d.DownstreamActive, p.Name)
			case d.Finishing > 0:
				return refused(http.StatusConflict, "run_finishing", "a run of pipeline %q has just finished and its triggers are being handled; try again in a moment", p.Name)
			}
			if err := store.ForceDeletePipeline(c.ctx(), tx, p.ID); err != nil {
				return err
			}
			data["force"], data["runs"], data["artifacts"], data["artifactBytes"], data["retainedRuns"] =
				true, d.Runs, d.Artifacts, d.ArtifactBytes, d.RetainedRuns
		} else {
			err := store.DeletePipeline(c.ctx(), tx, p.ID)
			if errors.Is(err, store.ErrConflict) {
				d, derr := store.PipelineDeletionOf(c.ctx(), tx, p.ID)
				if derr != nil {
					return derr
				}
				return conflictErr("pipeline %q has %d runs; delete it with force=true to delete them too, with their logs, artifacts and deployment history",
					p.Name, d.Runs)
			}
			if err != nil {
				return err
			}
		}
		if err := c.audit(tx, "pipeline.delete", "pipeline", itoa(p.ID), data); err != nil {
			return err
		}
		return store.SyncPollSet(c.ctx(), tx)
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("pipeline")
	}
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// pipelineDeletionJSON is what a force delete of a pipeline destroys.
type pipelineDeletionJSON struct {
	Runs             int               `json:"runs"`
	ActiveRuns       int               `json:"activeRuns"`
	DownstreamActive int               `json:"downstreamActive"`
	Finishing        int               `json:"finishing"`
	Artifacts        int               `json:"artifacts"`
	ArtifactBytes    int64             `json:"artifactBytes"`
	RetainedRuns     int               `json:"retainedRuns"`
	Deployments      []deploymentsJSON `json:"deployments"`
	Downstream       []downstreamJSON  `json:"downstreamPipelines"`
}

type deploymentsJSON struct {
	Environment string `json:"environment"`
	Runs        int    `json:"runs"`
}

type downstreamJSON struct {
	Project string `json:"project"`
	Name    string `json:"name"`
	Runs    int    `json:"runs"`
}

// pipelineDeletePreview answers what deleting a pipeline with force destroys, for the dialog.
func (s *Server) pipelineDeletePreview(c *call) error {
	p, err := s.projectPipeline(c, rbac.PipelinesDelete)
	if err != nil {
		return err
	}
	d, err := store.PipelineDeletionOf(c.ctx(), s.pool, p.ID)
	if err != nil {
		return err
	}
	out := pipelineDeletionJSON{Runs: d.Runs, ActiveRuns: d.ActiveRuns, DownstreamActive: d.DownstreamActive, Finishing: d.Finishing, Artifacts: d.Artifacts, ArtifactBytes: d.ArtifactBytes,
		RetainedRuns: d.RetainedRuns, Deployments: []deploymentsJSON{}, Downstream: []downstreamJSON{}}
	for _, e := range d.Deployments {
		out.Deployments = append(out.Deployments, deploymentsJSON(e))
	}
	for _, x := range d.Downstream {
		out.Downstream = append(out.Downstream, downstreamJSON{Project: x.Project, Name: x.Name, Runs: x.Runs})
	}
	writeJSON(c.w, http.StatusOK, out)
	return nil
}

// setPipelineEnabled disables or resumes a pipeline; a call that changes nothing is not audited.
// Triggers missed while it was disabled are not replayed.
func (s *Server) setPipelineEnabled(enabled bool) func(*call) error {
	action := map[bool]string{true: "pipeline.resume", false: "pipeline.disable"}[enabled]
	return func(c *call) error {
		p, err := s.projectPipeline(c, rbac.PipelinesEdit)
		if err != nil {
			return err
		}
		err = s.tx(c, func(tx pgx.Tx) error {
			changed, err := store.SetPipelineEnabled(c.ctx(), tx, p.ID, enabled)
			if err != nil || !changed {
				return err
			}
			return c.audit(tx, action, "pipeline", itoa(p.ID), map[string]any{"project": p.Project, "name": p.Name})
		})
		if err != nil {
			return err
		}
		if p, err = store.PipelineByID(c.ctx(), s.pool, p.ID); err != nil {
			return err
		}
		writeJSON(c.w, http.StatusOK, toPipeline(p))
		return nil
	}
}

// stageRowJSON is a stage of a pipeline on its Stages tab (plan R68).
type stageRowJSON struct {
	Name string `json:"name"`
	// Run is the newest of the pipeline's latest 50 runs that ran the stage; null: none of them did.
	Run        *runItemJSON `json:"run"`
	Status     *string      `json:"status"`
	Result     *string      `json:"result"`
	StartedAt  *string      `json:"startedAt"`
	FinishedAt *string      `json:"finishedAt"`
}

// pipelineStages answers each stage of a pipeline with the newest of its latest 50 runs that ran
// it, among the runs the caller sees, then the stages none of them ran (plan R68, AE18).
func (s *Server) pipelineStages(c *call) error {
	p, err := s.projectPipeline(c, rbac.PipelinesView)
	if err != nil {
		return err
	}
	ran, notRun, err := store.PipelineStages(c.ctx(), s.pool, p.ID, c.p.Visibility(rbac.RunsView))
	if err != nil {
		return err
	}
	items := []stageRowJSON{}
	for _, st := range ran {
		item := toRunItem(st.Run)
		items = append(items, stageRowJSON{Name: st.Name, Run: &item, Status: &st.Status, Result: st.Result,
			StartedAt: optTS(st.StartedAt), FinishedAt: optTS(st.FinishedAt)})
	}
	for _, name := range notRun {
		items = append(items, stageRowJSON{Name: name})
	}
	writeJSON(c.w, http.StatusOK, list{Items: items})
	return nil
}

// pipelineBranches answers the newest run of each branch of a pipeline, newest first, among the
// runs the caller sees (plan R69).
func (s *Server) pipelineBranches(c *call) error {
	p, err := s.projectPipeline(c, rbac.PipelinesView)
	if err != nil {
		return err
	}
	rs, err := store.NewestRunPerBranch(c.ctx(), s.pool, p.ID, c.p.Visibility(rbac.RunsView))
	if err != nil {
		return err
	}
	items := make([]runItemJSON, len(rs))
	for i, r := range rs {
		items[i] = toRunItem(r)
	}
	writeJSON(c.w, http.StatusOK, list{Items: items})
	return nil
}

// Turned off with its route and the page's Analytics tab, kept to bring back:
// // pipelineAnalytics answers the pass counts and the average duration of a pipeline's latest 50
// // completed runs among those the caller sees, each with the number of runs it covers (plan R70).
// func (s *Server) pipelineAnalytics(c *call) error {
// 	p, err := s.projectPipeline(c, rbac.PipelinesView)
// 	if err != nil {
// 		return err
// 	}
// 	a, err := store.PipelineAnalytics(c.ctx(), s.pool, p.ID, c.p.Visibility(rbac.RunsView))
// 	if err != nil {
// 		return err
// 	}
// 	writeJSON(c.w, http.StatusOK, map[string]any{"completed": a.Completed, "succeeded": a.Succeeded,
// 		"succeededWithIssues": a.SucceededWithIssues, "averageDurationSeconds": a.AverageSeconds, "durationRuns": a.DurationRuns})
// 	return nil
// }
