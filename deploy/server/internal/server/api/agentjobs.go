// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"

	"github.com/batikair/pipelines/internal/server/rbac"
	"github.com/batikair/pipelines/internal/server/store"
)

type agentJobJSON struct {
	DispatchID  int64   `json:"dispatchId"`
	RunID       int64   `json:"runId"`
	BuildNumber string  `json:"buildNumber"`
	Pipeline    string  `json:"pipeline"`
	Project     string  `json:"project"`
	Job         string  `json:"job"`
	Instance    string  `json:"instance"`
	Hook        string  `json:"hook"`
	Status      string  `json:"status"`
	Result      *string `json:"result"`
	QueuedAt    string  `json:"queuedAt"`
	ClaimedAt   *string `json:"claimedAt"`
	StartedAt   *string `json:"startedAt"`
	FinishedAt  *string `json:"finishedAt"`
	AgentID     *int64  `json:"agentId"`
	Agent       *string `json:"agent"`
}

func toAgentJob(j store.Job) agentJobJSON {
	return agentJobJSON{DispatchID: j.DispatchID, RunID: j.RunID, BuildNumber: j.BuildNumber, Pipeline: j.Pipeline, Project: j.Project,
		Job: j.Job, Instance: j.Instance, Hook: j.Hook, Status: j.Status, Result: j.Result, QueuedAt: ts(j.QueuedAt),
		ClaimedAt: optTS(j.ClaimedAt), StartedAt: optTS(j.StartedAt), FinishedAt: optTS(j.FinishedAt), AgentID: j.AgentID, Agent: j.Agent}
}

// agentJobs lists the jobs an agent ran or runs, and poolJobs the jobs of a pool, newest first.
// agents.view opens the route; a job of a project the caller cannot see runs.view in is left out,
// so a viewer never learns that such a job exists.
func (s *Server) agentJobs(c *call) error { return s.jobsOf(c, false) }
func (s *Server) poolJobs(c *call) error  { return s.jobsOf(c, true) }

func (s *Server) jobsOf(c *call, byPool bool) error {
	what := "agent"
	if byPool {
		what = "pool"
	}
	id, err := pathID(c, "id")
	if err != nil {
		return notFound(what)
	}
	limit, cursor, err := page(c)
	if err != nil {
		return err
	}
	if byPool {
		_, err = store.PoolNameByID(c.ctx(), s.pool, id)
	} else {
		_, err = store.AgentByID(c.ctx(), s.pool, id)
	}
	if errors.Is(err, store.ErrNotFound) {
		return notFound(what)
	}
	if err != nil {
		return err
	}
	jobs, err := store.JobsOf(c.ctx(), s.pool, byPool, id, c.p.Visibility(rbac.RunsView), cursor, limit)
	if err != nil {
		return err
	}
	items := make([]agentJobJSON, len(jobs))
	for i, j := range jobs {
		items[i] = toAgentJob(j)
	}
	writeJSON(c.w, http.StatusOK, paged(items, limit, func(j agentJobJSON) int64 { return j.DispatchID }))
	return nil
}
