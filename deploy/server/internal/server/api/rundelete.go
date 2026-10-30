// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"

	"github.com/batikair/pipelines/internal/server/rbac"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

// runDeletionJSON is what deleting a run destroys, and what blocks it.
type runDeletionJSON struct {
	Active           bool                `json:"active"`
	Retained         bool                `json:"retained"`
	DownstreamActive bool                `json:"downstreamActive"` // a downstream run still reads its artifacts
	Finishing        bool                `json:"finishing"`        // its run_finished event is not handled yet
	Artifacts        int                 `json:"artifacts"`
	ArtifactBytes    int64               `json:"artifactBytes"`
	Deployments      []runDeploymentJSON `json:"deployments"`
	DownstreamRuns   []downstreamRunJSON `json:"downstreamRuns"`
	RedeployRuns     []int64             `json:"redeployRuns"` // the numbers of its redeploy runs, which block the delete
}

type runDeploymentJSON struct {
	Environment string `json:"environment"`
	Current     bool   `json:"current"` // the environment's current deployment from this pipeline
}

type downstreamRunJSON struct {
	ID       int64  `json:"id"`
	Project  string `json:"project"`
	Pipeline string `json:"pipeline"`
	Number   int64  `json:"number"`
}

func toRunDeletion(d store.RunDeletion) runDeletionJSON {
	out := runDeletionJSON{Active: d.Active, Retained: d.Retained, DownstreamActive: d.DownstreamActive, Finishing: d.Finishing, Artifacts: d.Artifacts, ArtifactBytes: d.ArtifactBytes,
		Deployments: []runDeploymentJSON{}, DownstreamRuns: []downstreamRunJSON{}, RedeployRuns: d.Redeploys}
	for _, e := range d.Deployments {
		out.Deployments = append(out.Deployments, runDeploymentJSON(e))
	}
	for _, x := range d.Downstream {
		out.DownstreamRuns = append(out.DownstreamRuns, downstreamRunJSON(x))
	}
	return out
}

// runDeletePreview answers what deleting a run destroys, for its dialog.
func (s *Server) runDeletePreview(c *call) error {
	r, err := s.pathRun(c, rbac.RunsDelete)
	if err != nil {
		return err
	}
	d, err := store.RunDeletionOf(c.ctx(), s.pool, r.ID)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, toRunDeletion(d))
	return nil
}

// deleteRun deletes a finished run with every row that hangs off it and queues its objects for
// deletion. An unfinished run, a pinned one, a redeploy source, one a downstream run still reads
// and one whose run_finished event is not handled yet are refused. The pipeline's run counter
// stays, so the number is never used again.
func (s *Server) deleteRun(c *call) error {
	r, err := s.pathRun(c, rbac.RunsDelete)
	if err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		// The run's lock holds off a pin, a redeploy and a prune of it until the delete commits.
		if _, err := store.LockRun(c.ctx(), tx, r.ID); err != nil {
			return err
		}
		d, err := store.RunDeletionOf(c.ctx(), tx, r.ID)
		if err != nil {
			return err
		}
		switch {
		case d.Active:
			return refused(http.StatusConflict, "active_run", "run %d has not finished; cancel it or wait until it finishes, then delete it", r.Number)
		case d.Retained:
			return refused(http.StatusConflict, "retained", "run %d is retained by a pin; release the pin first", r.Number)
		case len(d.Redeploys) > 0:
			return refused(http.StatusConflict, "redeploy_source", "run %d is the source of redeploy runs %v; delete those first", r.Number, d.Redeploys)
		case d.DownstreamActive:
			return refused(http.StatusConflict, "downstream_active",
				"a run of another pipeline still reads the artifacts of run %d (unfinished, or a redeploy source); wait until it finishes, or delete its redeploy runs first", r.Number)
		case d.Finishing:
			return refused(http.StatusConflict, "run_finishing", "run %d has just finished and its triggers are being handled; try again in a moment", r.Number)
		}
		if err := store.DeleteRuns(c.ctx(), tx, []int64{r.ID}); err != nil {
			return err
		}
		envs := []string{}
		for _, e := range d.Deployments {
			envs = append(envs, e.Environment)
		}
		return c.audit(tx, "run.delete", "run", itoa(r.ID), map[string]any{"project": r.Project, "pipeline": r.Pipeline,
			"number": r.Number, "buildNumber": r.BuildNumber, "artifacts": d.Artifacts, "artifactBytes": d.ArtifactBytes,
			"environments": envs, "downstreamRuns": len(d.Downstream)})
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("run")
	}
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}
