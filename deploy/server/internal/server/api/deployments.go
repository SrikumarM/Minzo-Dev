// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// deployedJSON is the run live in a deployed-where cell (R24).
type deployedJSON struct {
	RunID        int64   `json:"runId"`
	BuildNumber  string  `json:"buildNumber"`
	SourceBranch string  `json:"sourceBranch"`
	SourceSHA    string  `json:"sourceSha"`
	RequestedBy  string  `json:"requestedBy"`
	StartedAt    *string `json:"startedAt"`
	FinishedAt   *string `json:"finishedAt"`
	IsRedeploy   bool    `json:"isRedeploy"`
	// RedeployOfBuildNumber is the build number of a redeploy's source run; nil: not a redeploy.
	RedeployOfBuildNumber *string `json:"redeployOfBuildNumber"`
}

// mixedJSON is the "Mixed: count of total targets on buildNumber" line of a VM cell.
type mixedJSON struct {
	Count       int    `json:"count"`
	Total       int    `json:"total"`
	RunID       int64  `json:"runId"`
	BuildNumber string `json:"buildNumber"`
}

type deploymentCellJSON struct {
	Live       deployedJSON `json:"live"`
	Mixed      *mixedJSON   `json:"mixed"`
	Undeployed int          `json:"undeployed,omitempty"` // targets with no passed deployment, see undeployed
}

type deploymentItemJSON struct {
	PipelineID int64                         `json:"pipelineId"`
	Pipeline   string                        `json:"pipeline"`
	Cells      map[string]deploymentCellJSON `json:"cells"` // by environment name; none: nothing live
}

type environmentRefJSON struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// toDeployed describes live run r; runs holds the source run of a redeploy.
func toDeployed(r store.Run, runs map[int64]store.Run) deployedJSON {
	d := deployedJSON{RunID: r.ID, BuildNumber: r.BuildNumber, SourceBranch: r.SourceBranch, SourceSHA: r.SourceSHA,
		RequestedBy: r.RequestedFor, StartedAt: optTS(r.StartedAt), FinishedAt: optTS(r.FinishedAt), IsRedeploy: r.RedeployOfRunID != nil}
	if r.RedeployOfRunID != nil {
		b := runs[*r.RedeployOfRunID].BuildNumber
		d.RedeployOfBuildNumber = &b
	}
	return d
}

// liveOf returns the run most targets run, the newer (higher id) on a tie, and when targets
// differ the newest other run and how many targets run it (KTD14). A 0 target has no build: it
// counts in the total but never wins. live is 0 when no target has a build.
// undeployed counts the targets with no passed lifecycle dispatch (0 in targets): new, failed,
// skipped while offline or deleted. liveOf never counts them, so without this a cell would look
// fully deployed when one is not.
func undeployed(targets []int64) (n int) {
	for _, r := range targets {
		if r == 0 {
			n++
		}
	}
	return n
}

func liveOf(targets []int64) (live, mixed int64, count int) {
	n := map[int64]int{}
	for _, r := range targets {
		if r != 0 {
			n[r]++
		}
	}
	for r, c := range n {
		if c > n[live] || c == n[live] && r > live {
			live = r
		}
	}
	for r := range n {
		if r != live && r > mixed {
			mixed = r
		}
	}
	return live, mixed, n[mixed]
}

// currentDeployments answers, per pipeline of the project with a started deployment job and per
// environment, the live run and for a VM cell the mixed line (R39, KTD14). A caller who sees only
// their own runs gets the cells whose live run they see, and a mixed line only when they see its
// run (plan R18).
// shortcut: no Deploying, Pending approval, Waiting for lock or Last attempt failed lines (rest of
// A11), add them when the grid must show deployments in flight (TD-83).
func (s *Server) currentDeployments(c *call) error {
	envs, cells, runs, err := store.CurrentDeployments(c.ctx(), s.pool, c.r.PathValue("p"))
	if err != nil {
		return err
	}
	all := c.p.Scope(rbac.RunsView, c.r.PathValue("p")) == rbac.All
	sees := func(id int64) bool { return all || c.ownsRun(runs[id]) }
	out := struct {
		Environments []environmentRefJSON `json:"environments"`
		Items        []deploymentItemJSON `json:"items"`
	}{Environments: make([]environmentRefJSON, len(envs)), Items: []deploymentItemJSON{}}
	for i, e := range envs {
		out.Environments[i] = environmentRefJSON{e.ID, e.Name}
	}
	for _, cell := range cells {
		live, mixed, count := cell.LiveRunID, int64(0), 0
		if cell.TargetRuns != nil {
			live, mixed, count = liveOf(cell.TargetRuns)
		}
		// At Own, a pipeline shows only with a cell whose live run the caller sees.
		if !sees(live) {
			continue
		}
		if n := len(out.Items); n == 0 || out.Items[n-1].PipelineID != cell.PipelineID {
			out.Items = append(out.Items, deploymentItemJSON{PipelineID: cell.PipelineID, Pipeline: cell.Pipeline,
				Cells: map[string]deploymentCellJSON{}})
		}
		if live == 0 {
			continue
		}
		d := deploymentCellJSON{Live: toDeployed(runs[live], runs), Undeployed: undeployed(cell.TargetRuns)}
		if mixed != 0 && sees(mixed) {
			d.Mixed = &mixedJSON{Count: count, Total: len(cell.TargetRuns), RunID: mixed, BuildNumber: runs[mixed].BuildNumber}
		}
		out.Items[len(out.Items)-1].Cells[cell.Environment] = d
	}
	writeJSON(c.w, http.StatusOK, out)
	return nil
}
