// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// currentVersionJSON is the version live in an environment for one pipeline (ADR 0038).
type currentVersionJSON struct {
	PipelineID int64        `json:"pipelineId"`
	Pipeline   string       `json:"pipeline"`
	Live       deployedJSON `json:"live"`
	// Artifacts are the names of what the live run deployed: its own, or its source's for a redeploy.
	Artifacts []string `json:"artifacts"`
	Approvers []string `json:"approvers"`
	// Mixed is the "count of total targets on another build" line of a VM environment.
	Mixed      *mixedJSON `json:"mixed"`
	Undeployed int        `json:"undeployed,omitempty"` // targets with no passed deployment, see undeployed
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

// sourceOf is the run whose artifacts r deployed: r, or the source of a redeploy run made before
// redeploy was removed.
func sourceOf(r store.Run) int64 {
	if r.RedeployOfRunID != nil {
		return *r.RedeployOfRunID
	}
	return r.ID
}

// environmentCurrent answers, per pipeline that deploys to the environment, the version live there:
// run, build number, commit, artifacts and approvers (ADR 0038).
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
	items := []currentVersionJSON{}
	for _, cell := range cells {
		live := runs[cell.Live]
		item := currentVersionJSON{PipelineID: cell.PipelineID, Pipeline: cell.Pipeline, Live: toDeployed(live, runs),
			Undeployed: undeployed(cell.TargetRuns)}
		if item.Artifacts, err = artifactNames(c, s.pool, sourceOf(live)); err != nil {
			return err
		}
		if item.Approvers, err = store.RunApprovers(c.ctx(), s.pool, live.ID, e.ID); err != nil {
			return err
		}
		if cell.Mixed != 0 && c.sees(runs[cell.Mixed]) {
			item.Mixed = &mixedJSON{Count: cell.Count, Total: len(cell.TargetRuns), RunID: cell.Mixed, BuildNumber: runs[cell.Mixed].BuildNumber}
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
