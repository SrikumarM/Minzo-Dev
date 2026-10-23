// SPDX-License-Identifier: Apache-2.0

package api

import (
	"cmp"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/rbac"
	"github.com/batikair/pipelines/internal/server/store"
)

// timelineJSON is a run's stages, job instances and dispatches (R41), each dispatch with the step
// records its agent reported.
type timelineJSON struct {
	RunID  int64           `json:"runId"`
	Stages []timelineStage `json:"stages"`
}

type timelineStage struct {
	ID            int64         `json:"id"`
	Name          string        `json:"name"`
	Status        string        `json:"status"` // pending, waiting, running or completed
	Result        *string       `json:"result"`
	WaitingReason string        `json:"waitingReason,omitempty"` // manual, approval or lock
	StartedAt     *string       `json:"startedAt"`
	FinishedAt    *string       `json:"finishedAt"`
	DependsOn     []string      `json:"dependsOn"` // the stages it depends on, from the Plan (plan R71)
	Jobs          []timelineJob `json:"jobs"`
}

type timelineJob struct {
	ID         int64              `json:"id"`
	Name       string             `json:"name"`
	Instance   string             `json:"instance,omitempty"` // a matrix leg or parallel slot
	Kind       string             `json:"kind"`               // job, deployment or server
	Status     string             `json:"status"`             // pending, running or completed
	Result     *string            `json:"result"`
	Issues     []protocol.Issue   `json:"issues,omitempty"` // such as a stage gate's check that stopped it (R40)
	StartedAt  *string            `json:"startedAt"`
	FinishedAt *string            `json:"finishedAt"`
	Dispatches []timelineDispatch `json:"dispatches"`
}

type timelineDispatch struct {
	ID       int64                     `json:"id"`
	Hook     string                    `json:"hook"`               // job, lifecycle, on_failure or on_success
	BatchNo  int                       `json:"batchNo,omitempty"`  // a VM deployment's batch, from 1
	Resource string                    `json:"resource,omitempty"` // a VM deployment's target
	Agent    *string                   `json:"agent"`              // the agent that claimed it, else the one it is pinned to
	Status   string                    `json:"status"`             // queued, running, canceling or completed (KTD4)
	Result   *string                   `json:"result"`
	Steps    []protocol.TimelineRecord `json:"steps"`
}

// timeline returns a run's stages in Plan order, each with its times, the stages it depends on and
// its job instances with their times and dispatches.
func (s *Server) timeline(c *call) error {
	r, err := s.pathRun(c, rbac.RunsView)
	if err != nil {
		return err
	}
	stages, err := store.StagesOfRun(c.ctx(), s.pool, r.ID)
	if err != nil {
		return err
	}
	jobs, err := store.JobsOfRun(c.ctx(), s.pool, r.ID)
	if err != nil {
		return err
	}
	ds, err := store.DispatchesOfRun(c.ctx(), s.pool, r.ID)
	if err != nil {
		return err
	}
	steps, err := store.StepsOfRun(c.ctx(), s.pool, r.ID)
	if err != nil {
		return err
	}
	names := map[int64]*string{}
	byJob := map[int64][]timelineDispatch{}
	for _, d := range ds {
		if d.JobID == nil {
			continue
		}
		td := timelineDispatch{ID: d.ID, Hook: d.Hook, BatchNo: d.BatchNo, Resource: d.TargetName, Status: d.Status,
			Result: d.Result, Steps: append([]protocol.TimelineRecord{}, steps[d.ID]...)}
		switch {
		case d.Status == "finished":
			td.Status = "completed"
		case d.Status == "running" && d.CancelRequestedAt != nil:
			td.Status = "canceling"
		}
		if agent := cmp.Or(d.AgentID, d.PinnedAgentID); agent != nil {
			if _, ok := names[*agent]; !ok {
				a, err := store.AgentByID(c.ctx(), s.pool, *agent)
				switch {
				case err == nil:
					names[*agent] = &a.Name
				case errors.Is(err, store.ErrNotFound): // deleted since the read
					names[*agent] = nil
				default:
					return err
				}
			}
			td.Agent = names[*agent]
		}
		byJob[*d.JobID] = append(byJob[*d.JobID], td)
	}
	byStage := map[int64][]timelineJob{}
	for _, j := range jobs {
		byStage[j.StageID] = append(byStage[j.StageID], timelineJob{ID: j.ID, Name: j.Name, Instance: j.Instance, Kind: j.Kind,
			Status: j.Status, Result: j.Result, Issues: j.Issues, StartedAt: optTS(j.StartedAt), FinishedAt: optTS(j.FinishedAt),
			Dispatches: append([]timelineDispatch{}, byJob[j.ID]...)})
	}
	var pl struct {
		Stages []struct {
			Name      string
			DependsOn []string
		}
	}
	if r.Plan != nil {
		if err := json.Unmarshal(r.Plan, &pl); err != nil {
			return err
		}
	}
	deps := map[string][]string{}
	for _, st := range pl.Stages {
		deps[st.Name] = st.DependsOn
	}
	out := timelineJSON{RunID: r.ID, Stages: []timelineStage{}}
	for _, st := range stages {
		out.Stages = append(out.Stages, timelineStage{ID: st.ID, Name: st.Name, Status: st.Status, Result: st.Result,
			WaitingReason: st.WaitingReason, StartedAt: optTS(st.StartedAt), FinishedAt: optTS(st.FinishedAt),
			DependsOn: append([]string{}, deps[st.Name]...), Jobs: append([]timelineJob{}, byStage[st.ID]...)})
	}
	writeJSON(c.w, http.StatusOK, out)
	return nil
}
