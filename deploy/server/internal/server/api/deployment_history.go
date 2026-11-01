// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"slices"

	"github.com/batikair/pipelines/internal/server/rbac"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

// rollbackTargetJSON is the run a rollback of a pipeline would redeploy.
type rollbackTargetJSON struct {
	RunID       int64   `json:"runId"`
	BuildNumber string  `json:"buildNumber"`
	SourceSha   string  `json:"sourceSha"`
	FinishedAt  *string `json:"finishedAt"`
}

// currentVersionJSON is the version live in an environment for one pipeline (ADR 0038).
type currentVersionJSON struct {
	PipelineID int64        `json:"pipelineId"`
	Pipeline   string       `json:"pipeline"`
	Live       deployedJSON `json:"live"`
	// SourceRunID is the run a redeploy of the live version starts from: the live run, or its source
	// when the live run is a redeploy.
	SourceRunID int64 `json:"sourceRunId"`
	// Artifacts are the names of what the live run deployed: its own, or its source's for a redeploy.
	Artifacts []string `json:"artifacts"`
	Approvers []string `json:"approvers"`
	// Mixed is the "count of total targets on another build" line of a VM environment.
	Mixed *mixedJSON `json:"mixed"`
	// RollbackTo is the run a rollback would redeploy: the newest earlier successful deployment of
	// the pipeline to the environment; nil: none, or the caller does not see it.
	RollbackTo *rollbackTargetJSON `json:"rollbackTo"`
}

// liveCell is a pipeline's deployment cell of one environment with its live run decided.
type liveCell struct {
	store.DeploymentCell
	Live, Mixed int64
	Count       int
}

// environmentLive returns the cells of environment e whose live run the caller sees, in pipeline
// order, and the runs they name (KTD14, plan R18).
func (s *Server) environmentLive(c *call, e store.Environment) ([]liveCell, map[int64]store.Run, error) {
	_, cells, runs, err := store.CurrentDeployments(c.ctx(), s.pool, e.Project)
	if err != nil {
		return nil, nil, err
	}
	var out []liveCell
	for _, cell := range cells {
		if cell.Environment != e.Name {
			continue
		}
		lc := liveCell{DeploymentCell: cell, Live: cell.LiveRunID}
		if cell.TargetRuns != nil {
			lc.Live, lc.Mixed, lc.Count = liveOf(cell.TargetRuns)
		}
		if lc.Live != 0 && c.sees(runs[lc.Live]) {
			out = append(out, lc)
		}
	}
	return out, runs, nil
}

// sees reports whether the caller may see run r: every run at All, their own at Own.
func (c *call) sees(r store.Run) bool {
	return c.p.Scope(rbac.RunsView, r.Project) == rbac.All || c.ownsRun(r)
}

// sourceOf is the run a redeploy of r would start from: r, or the source of a redeploy run.
func sourceOf(r store.Run) int64 {
	if r.RedeployOfRunID != nil {
		return *r.RedeployOfRunID
	}
	return r.ID
}

// rollbackFor returns the newest candidate of pipeline that is not the live source run; 0: none.
func rollbackFor(cands []store.RollbackCandidate, pipeline, liveSource int64) int64 {
	for _, cand := range cands {
		if cand.PipelineID == pipeline && cand.RunID != liveSource {
			return cand.RunID
		}
	}
	return 0
}

// environmentCurrent answers, per pipeline that deploys to the environment, the version live there:
// run, build number, commit, artifacts, approvers, and the run a rollback would redeploy (ADR 0038).
// It reads the same cells as the dashboard grid, so the two agree.
// shortcut: reads the project's whole deployment history per call, as the dashboard grid does, write a deployment row on completion when p95 passes 100 ms (TD-255)
func (s *Server) environmentCurrent(c *call) error {
	e, err := s.pathEnvironment(c, rbac.EnvironmentsView)
	if err != nil {
		return err
	}
	cells, runs, err := s.environmentLive(c, e)
	if err != nil {
		return err
	}
	cands, err := store.RollbackCandidates(c.ctx(), s.pool, e.ID, c.p.Visibility(rbac.RunsView))
	if err != nil {
		return err
	}
	items := []currentVersionJSON{}
	for _, cell := range cells {
		live := runs[cell.Live]
		item := currentVersionJSON{PipelineID: cell.PipelineID, Pipeline: cell.Pipeline, Live: toDeployed(live, runs), SourceRunID: sourceOf(live)}
		if item.Artifacts, err = artifactNames(c, s.pool, sourceOf(live)); err != nil {
			return err
		}
		if item.Approvers, err = store.RunApprovers(c.ctx(), s.pool, live.ID, e.ID); err != nil {
			return err
		}
		if cell.Mixed != 0 && c.sees(runs[cell.Mixed]) {
			item.Mixed = &mixedJSON{Count: cell.Count, Total: len(cell.TargetRuns), RunID: cell.Mixed, BuildNumber: runs[cell.Mixed].BuildNumber}
		}
		if id := rollbackFor(cands, cell.PipelineID, sourceOf(live)); id != 0 {
			if t, err := store.RunByID(c.ctx(), s.pool, id); err == nil && c.sees(t) {
				item.RollbackTo = &rollbackTargetJSON{RunID: t.ID, BuildNumber: t.BuildNumber, SourceSha: t.SourceSHA, FinishedAt: optTS(t.FinishedAt)}
			}
		}
		items = append(items, item)
	}
	writeJSON(c.w, http.StatusOK, struct {
		Items []currentVersionJSON `json:"items"`
	}{items})
	return nil
}

func artifactNames(c *call, db store.DB, run int64) ([]string, error) {
	arts, err := store.RunArtifacts(c.ctx(), db, run)
	names := make([]string, len(arts))
	for i, a := range arts {
		names[i] = a.Name
	}
	return names, err
}

// resourceDeployments lists the deployments that reached one resource of the environment, newest
// first: its lifecycle dispatches, of the runs the caller may see (ADR 0038).
func (s *Server) resourceDeployments(c *call) error {
	e, err := s.pathEnvironment(c, rbac.EnvironmentsView)
	if err != nil {
		return err
	}
	res, err := pathID(c, "resourceId")
	if err != nil {
		return notFound("resource")
	}
	limit, before, err := page(c)
	if err != nil {
		return err
	}
	ds, err := store.ResourceDeployments(c.ctx(), s.pool, e.ID, res, c.p.Visibility(rbac.RunsView), before, limit)
	if err != nil {
		return err
	}
	items := make([]*deploymentJSON, len(ds))
	for i, d := range ds {
		items[i] = toDeployment(d)
	}
	writeJSON(c.w, http.StatusOK, paged(items, limit, func(d *deploymentJSON) int64 { return d.ID }))
	return nil
}

// rollbackEnvironment redeploys, through the redeploy path and its guard, an earlier successful
// deployment of one pipeline to the environment: the run in runId, else the newest one before the
// live version. It audits environment.rollback beside the run.redeploy row (ADR 0039).
// shortcut: the redeploy runs every deployment job of the target run, also those of other environments (TD-256), and the default target is not checked against the redeploy rules, so a pruned artifact answers 409 instead of falling back to an older run (TD-257)
func (s *Server) rollbackEnvironment(c *call) error {
	var b struct{ PipelineID, RunID int64 }
	if err := decode(c, &b); err != nil {
		return err
	}
	e, err := s.pathEnvironment(c, rbac.EnvironmentsView)
	if err != nil {
		return err
	}
	cells, runs, err := s.environmentLive(c, e)
	if err != nil {
		return err
	}
	var cell *liveCell
	for i := range cells {
		if cells[i].PipelineID == b.PipelineID {
			cell = &cells[i]
		}
	}
	if cell == nil {
		return conflictErr("pipeline %d has no live deployment to %s to roll back from", b.PipelineID, e.Name)
	}
	live := runs[cell.Live]
	cands, err := store.RollbackCandidates(c.ctx(), s.pool, e.ID, c.p.Visibility(rbac.RunsView))
	if err != nil {
		return err
	}
	target := b.RunID
	switch {
	case target == 0:
		if target = rollbackFor(cands, cell.PipelineID, sourceOf(live)); target == 0 {
			return conflictErr("%s has no earlier successful deployment of %s to roll back to", e.Name, cell.Pipeline)
		}
	case target == sourceOf(live):
		return conflictErr("run %d is the version live in %s", target, e.Name)
	case !slices.Contains(cands, store.RollbackCandidate{PipelineID: cell.PipelineID, RunID: target}):
		return unprocessable(nil, "run %d did not deploy successfully to %s", target, e.Name)
	}
	src, err := store.RunByID(c.ctx(), s.pool, target)
	if err != nil {
		return err
	}
	if err := access(c, rbac.RunsRedeploy, src.Project, c.ownsRun(src), "run"); err != nil {
		return err
	}
	run, err := s.redeploy(c, src, func(tx pgx.Tx, nr store.Run) error {
		return c.audit(tx, "environment.rollback", "environment", itoa(e.ID), map[string]any{"project": e.Project,
			"environment": e.Name, "pipeline": cell.Pipeline, "fromRunId": live.ID, "fromBuildNumber": live.BuildNumber,
			"toRunId": src.ID, "toBuildNumber": src.BuildNumber, "runId": nr.ID, "buildNumber": nr.BuildNumber})
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusCreated, toRun(run))
	return nil
}
