// SPDX-License-Identifier: Apache-2.0

package api

import (
	"cmp"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"minzo.dev/minzo/internal/pipeline/plan"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// timelineJSON is a run's stages, job instances and dispatches (R41), each dispatch with the step
// records its agent reported.
type timelineJSON struct {
	RunID  int64           `json:"runId"`
	Stages []timelineStage `json:"stages"`
}

type timelineStage struct {
	ID            int64    `json:"id"`
	Name          string   `json:"name"`
	Status        string   `json:"status"` // pending, waiting, running or completed
	Result        *string  `json:"result"`
	WaitingReason string   `json:"waitingReason,omitempty"` // manual, approval or lock
	StartedAt     *string  `json:"startedAt"`
	FinishedAt    *string  `json:"finishedAt"`
	DependsOn     []string `json:"dependsOn"`              // the stages it depends on, from the Plan (plan R71)
	Attempt       int      `json:"attempt"`                // 1, then one more per rerun of the stage (ADR 0026)
	SupersededAt  *string  `json:"supersededAt,omitempty"` // with ?attempts=all: when a rerun replaced this attempt
	// Checks is how many checks the environments of the stage's started deployment jobs hold now:
	// the checks it passed, once it got past its gate; 0 for a stage that deploys nowhere.
	Checks int `json:"checks"`
	// RerunBlocked is why a rerun of the stage would run on inputs retention removed; "" when it
	// would not. The SPA disables the rerun buttons with it (TD-118).
	RerunBlocked string        `json:"rerunBlocked,omitempty"`
	Jobs         []timelineJob `json:"jobs"`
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
	Attempt    int                `json:"attempt"`
	Carried    bool               `json:"carried"` // a rerun kept this job's result; its dispatches are the original's
	Dispatches []timelineDispatch `json:"dispatches"`
}

type timelineDispatch struct {
	ID       int64   `json:"id"`
	Hook     string  `json:"hook"`               // job, lifecycle, on_failure or on_success
	BatchNo  int     `json:"batchNo,omitempty"`  // a VM deployment's batch, from 1
	Resource string  `json:"resource,omitempty"` // a VM deployment's target
	Agent    *string `json:"agent"`              // the agent that claimed it, else the one it is pinned to
	Status   string  `json:"status"`             // queued, running, canceling or completed (KTD4)
	Result   *string `json:"result"`
	// Header is what the claim saw of the pool and agent (pool, agent, agentId, os, arch,
	// agentVersion, image, capabilities); null for a dispatch claimed before it was kept.
	Header    json.RawMessage           `json:"header"`
	Artifacts int                       `json:"artifacts"` // artifacts it published
	Steps     []protocol.TimelineRecord `json:"steps"`
	// Wait is why a queued dispatch has no agent yet (its pool's agents, the queue ahead, what the
	// busy agents run); absent once an agent claims it.
	Wait *store.DispatchWait `json:"wait,omitempty"`
}

// timeline returns a run's stages in Plan order, each with its times, the stages it depends on and
// its job instances with their times and dispatches. It lists the current attempt of each stage;
// ?attempts=all adds the superseded ones, each stage's attempts in order, the current one last.
func (s *Server) timeline(c *call) error {
	r, err := s.pathRun(c, rbac.RunsView)
	if err != nil {
		return err
	}
	all := c.r.URL.Query().Get("attempts") == "all"
	stagesOf, jobsOf := store.StagesOfRun, store.JobsOfRun
	if all {
		stagesOf, jobsOf = store.StagesOfRunAll, store.JobsOfRunAll
	}
	stages, err := stagesOf(c.ctx(), s.pool, r.ID)
	if err != nil {
		return err
	}
	jobs, err := jobsOf(c.ctx(), s.pool, r.ID)
	if err != nil {
		return err
	}
	checks, err := store.StageCheckCounts(c.ctx(), s.pool, r.ID)
	if err != nil {
		return err
	}
	counts, err := store.ArtifactCountsOfRun(c.ctx(), s.pool, r.ID)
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
	var waits map[int64]store.DispatchWait
	for _, d := range ds {
		if d.Status == "queued" {
			if waits, err = store.DispatchWaits(c.ctx(), s.pool, r.ID); err != nil {
				return err
			}
			break
		}
	}
	names := map[int64]*string{}
	byJob := map[int64][]timelineDispatch{}
	for _, d := range ds {
		if d.JobID == nil {
			continue
		}
		td := timelineDispatch{ID: d.ID, Hook: d.Hook, BatchNo: d.BatchNo, Resource: d.TargetName, Status: d.Status,
			Result: d.Result, Header: d.Header, Artifacts: counts[d.ID], Steps: append([]protocol.TimelineRecord{}, steps[d.ID]...)}
		switch {
		case d.Status == "finished":
			td.Status = "completed"
		case d.Status == "running" && d.CancelRequestedAt != nil:
			td.Status = "canceling"
		}
		if w, ok := waits[d.ID]; ok {
			td.Wait = &w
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
		own := byJob[j.ID]
		if j.CarriedFromJobID != nil && len(own) == 0 { // a carried job ran in an earlier attempt
			own = byJob[*j.CarriedFromJobID]
		}
		byStage[j.StageID] = append(byStage[j.StageID], timelineJob{ID: j.ID, Name: j.Name, Instance: j.Instance, Kind: j.Kind,
			Status: j.Status, Result: j.Result, Issues: j.Issues, StartedAt: optTS(j.StartedAt), FinishedAt: optTS(j.FinishedAt),
			Attempt: j.Attempt, Carried: j.CarriedFromJobID != nil, Dispatches: append([]timelineDispatch{}, own...)})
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
	var blocks map[string]string
	var rp *plan.Plan
	if r.Status == "completed" && json.Unmarshal(r.Plan, &rp) == nil && rp != nil {
		current := slices.DeleteFunc(slices.Clone(stages), func(s store.RunStage) bool { return s.SupersededAt != nil })
		if blocks, err = store.RerunBlocks(c.ctx(), s.pool, r.ID, rp, current); err != nil {
			return err
		}
	}
	for _, st := range stages {
		out.Stages = append(out.Stages, timelineStage{ID: st.ID, Name: st.Name, Status: st.Status, Result: st.Result,
			WaitingReason: st.WaitingReason, StartedAt: optTS(st.StartedAt), FinishedAt: optTS(st.FinishedAt),
			DependsOn: append([]string{}, deps[st.Name]...), Attempt: st.Attempt, SupersededAt: optTS(st.SupersededAt),
			Checks: checks[st.ID], RerunBlocked: blocks[st.Name], Jobs: append([]timelineJob{}, byStage[st.ID]...)})
	}
	writeJSON(c.w, http.StatusOK, out)
	return nil
}
