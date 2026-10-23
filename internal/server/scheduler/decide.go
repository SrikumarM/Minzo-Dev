// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/store"
)

// snapshot is what one pass of a reconcile decides on: the run and its rows as read under the
// run lock, at the database time now.
type snapshot struct {
	now        time.Time
	run        store.Run
	plan       *plan.Plan // nil: the run has none, or it cannot be read (planErr)
	planErr    error
	stages     []store.RunStage // Plan order
	jobs       []store.RunJob   // id order
	dispatches []store.Dispatch // id order
	vars       runVars
}

// op is one kind of change decide asks for.
type op string

const (
	opFailRun       op = "failRun"       // a queued run that cannot start: msg says why
	opSkipRun       op = "skipRun"       // a queued run with a cancel request: every stage Skipped, run Canceled
	opWait          op = "wait"          // set the run's waiting reason
	opStartRun      op = "startRun"      // rows for every stage and instance, run running
	opWaitStage     op = "waitStage"     // a manual stage waits for a user
	opStartStage    op = "startStage"    // through the stage gate, then running
	opSkipStage     op = "skipStage"     // the stage and its instances Skipped
	opFailStage     op = "failStage"     // its condition failed to evaluate: msg
	opCompleteStage op = "completeStage" // every instance is final: result
	opSkipJob       op = "skipJob"       // the instance Skipped
	opFailJob       op = "failJob"       // its condition failed to evaluate: msg
	opStartJob      op = "startJob"      // the instance kind's start
	opAdvance       op = "advance"       // the instance kind's advance
	opCancelJob     op = "cancelJob"     // cancel a not-started instance's queued dispatches ids
	opFlag          op = "flag"          // ask the agents to stop running dispatches ids
	opFinishRun     op = "finishRun"     // every stage is final: result
)

// nothingDeployed is the run issue of a redeploy run in which every deployment job instance was
// skipped (R44).
const nothingDeployed = "nothing was deployed: every deployment job was skipped"

// action is one change decide asks for.
type action struct {
	op     op
	stage  string  // the stage of a stage op
	job    int64   // the instance of an instance op
	result string  // completeStage, finishRun
	reason string  // wait
	msg    string  // failRun, failStage, failJob; finishRun: a run issue (R44)
	ids    []int64 // cancelJob, flag
	stop   bool    // advance: the instance's work must stop
}

// decide returns the next changes of the run in s: a pure function of its rows and the clock. A
// change it makes possible, such as a stage that becomes ready once another completes, comes in
// the next pass.
func decide(s *snapshot) []action {
	switch s.run.Status {
	case "queued":
		return decideQueued(s)
	case "completed":
		return nil
	}
	var acts []action
	for i := range s.stages {
		acts = append(acts, s.decideStage(&s.stages[i])...)
	}
	if len(acts) == 0 && s.stagesFinal(stageNames(s.stages)) {
		results := make([]string, len(s.stages))
		for i, st := range s.stages {
			results[i] = *st.Result
		}
		result := worst(results, protocol.Succeeded)
		if s.canceled() {
			result = protocol.Canceled
		} else if s.nothingDeployed() {
			return []action{{op: opFinishRun, result: protocol.Failed, msg: nothingDeployed}}
		}
		return []action{{op: opFinishRun, result: result}}
	}
	if r := s.waitingReason(); r != s.run.WaitingReason {
		acts = append(acts, action{op: opWait, reason: r})
	}
	return acts
}

// decideQueued starts a queued run (R1), unless it cannot (KTD3 step 7), was canceled before it
// started (KTD14), or comes from a fork and waits for authorization (R26).
func decideQueued(s *snapshot) []action {
	switch r := s.run; {
	case s.plan == nil:
		return []action{{op: opFailRun, msg: s.planErr.Error()}}
	case r.CancelRequestedAt != nil:
		return []action{{op: opSkipRun}}
	case r.IsFork() && r.AuthorizedAt == nil:
		if r.WaitingReason != "fork" {
			return []action{{op: opWait, reason: "fork"}}
		}
		return nil
	}
	return []action{{op: opStartRun}}
}

// decideStage moves stage st on (R2, R43): a pending stage whose dependencies are final is
// skipped, waits for a user, or starts by its condition; a waiting one goes back to the stage gate
// once a user started it, or on every pass while it waits for an approval or a lock (KTD2); a
// running one moves its instances on.
func (s *snapshot) decideStage(st *store.RunStage) []action {
	ps := s.planStage(st.Name)
	manual := ps.Trigger == "manual" && st.StartedByUserID == nil
	switch st.Status {
	case "pending":
		if !s.stagesFinal(ps.DependsOn) {
			return nil
		}
		if manual && s.canceled() { // nobody can start it any more (R3)
			return []action{{op: opSkipStage, stage: st.Name}}
		}
		ok, err := s.stageCondition(ps).eval(ps.Condition)
		switch {
		case err != nil:
			return []action{{op: opFailStage, stage: st.Name, msg: conditionError(ps.Condition, err)}}
		case !ok:
			return []action{{op: opSkipStage, stage: st.Name}}
		case manual:
			return []action{{op: opWaitStage, stage: st.Name}}
		}
		return []action{{op: opStartStage, stage: st.Name}}
	case "waiting":
		if s.canceled() {
			return []action{{op: opSkipStage, stage: st.Name}}
		}
		if st.StartedByUserID != nil || st.WaitingReason == "approval" || st.WaitingReason == "lock" {
			return []action{{op: opStartStage, stage: st.Name}}
		}
	case "running":
		return s.decideJobs(st, ps)
	}
	return nil
}

// decideJobs moves the instances of running stage st on (R4, R5): a pending instance whose job
// dependencies are final is skipped or started by its condition, a running one advances or stops
// (KTD14). When every instance is final the stage completes with the worst result (R6).
func (s *snapshot) decideJobs(st *store.RunStage, ps *plan.Stage) []action {
	var acts []action
	var results []string
	done := true
	for i := range s.jobs {
		j := &s.jobs[i]
		if j.StageID != st.ID {
			continue
		}
		if j.Status == "completed" {
			results = append(results, *j.Result)
			continue
		}
		done = false
		pj := planJob(ps, j.Name)
		if j.Status == "pending" {
			if !s.jobsFinal(st.ID, pj.DependsOn) {
				continue
			}
			switch ok, err := s.jobCondition(st, pj).eval(pj.Condition); {
			case err != nil:
				acts = append(acts, action{op: opFailJob, job: j.ID, msg: conditionError(pj.Condition, err)})
			case !ok:
				acts = append(acts, action{op: opSkipJob, job: j.ID})
			default:
				acts = append(acts, action{op: opStartJob, job: j.ID})
			}
			continue
		}
		stop := false
		if s.canceled() {
			ok, err := s.jobCondition(st, pj).eval(pj.Condition)
			stop = err != nil || !ok
		}
		if stop {
			cancel, ended := s.cancelRunning(j)
			if acts = append(acts, cancel...); ended {
				continue
			}
		}
		acts = append(acts, action{op: opAdvance, job: j.ID, stop: stop})
	}
	if done {
		return []action{{op: opCompleteStage, stage: st.Name, result: worst(results, protocol.Skipped)}}
	}
	return acts
}

// waitingReason is approval when the run's only unfinished work is stages that wait for an
// approval or a user and the stages after them, with at least one approval among them (R39);
// manual when they all wait for a user (R43, AS1); else "". A stage that waits for a lock keeps
// the run on the tick (KTD2).
// shortcut: a ManualApproval@1 step is not a stage wait, so its run holds a batched CI run or a
// schedule until the step ends; give server steps a waiting reason when that blocks teams (TD-63).
func (s *snapshot) waitingReason() string {
	blocked := map[string]bool{}
	reason := "manual"
	for _, st := range s.stages {
		switch {
		case st.Status != "waiting" || s.canceled() || st.WaitingReason == "lock":
		case st.WaitingReason == "approval":
			blocked[st.Name], reason = true, "approval"
		case st.StartedByUserID == nil:
			blocked[st.Name] = true
		}
	}
	if len(blocked) == 0 {
		return ""
	}
	for grew := true; grew; {
		grew = false
		for _, st := range s.stages {
			if st.Status == "pending" && !blocked[st.Name] &&
				slices.ContainsFunc(s.planStage(st.Name).DependsOn, func(d string) bool { return blocked[d] }) {
				blocked[st.Name], grew = true, true
			}
		}
	}
	for _, st := range s.stages {
		if st.Status != "completed" && !blocked[st.Name] {
			return ""
		}
	}
	// shortcut: a waiting manual stage holds its run open, let the run end and the stage start
	// later once stage re-runs exist (TD-50).
	return reason
}

// nothingDeployed reports whether s is a redeploy run in which no deployment job instance ran:
// every one was skipped, or there is none (R44).
func (s *snapshot) nothingDeployed() bool {
	return s.run.Reason == "Redeploy" && !slices.ContainsFunc(s.jobs, func(j store.RunJob) bool {
		return j.Kind == "deployment" && j.Result != nil && *j.Result != protocol.Skipped
	})
}

func stageNames(stages []store.RunStage) []string {
	names := make([]string, len(stages))
	for i, st := range stages {
		names[i] = st.Name
	}
	return names
}

// canceled reports whether the run has a cancel request.
func (s *snapshot) canceled() bool { return s.run.CancelRequestedAt != nil }

// check verifies that every row has its Plan stage and job, so decide can rely on them.
func (s *snapshot) check() error {
	if s.plan == nil && (len(s.stages) > 0 || len(s.jobs) > 0) {
		return fmt.Errorf("run %d has rows but no plan", s.run.ID)
	}
	for _, st := range s.stages {
		if s.planStage(st.Name) == nil {
			return fmt.Errorf("stage '%s' is not in the plan of run %d", st.Name, s.run.ID)
		}
	}
	for _, j := range s.jobs {
		st := s.stageByID(j.StageID)
		if st == nil || planJob(s.planStage(st.Name), j.Name) == nil {
			return fmt.Errorf("job '%s' is not in the plan of run %d", j.Name, s.run.ID)
		}
	}
	return nil
}

func (s *snapshot) planStage(name string) *plan.Stage {
	i := slices.IndexFunc(s.plan.Stages, func(st *plan.Stage) bool { return st.Name == name })
	if i < 0 {
		return nil
	}
	return s.plan.Stages[i]
}

func planJob(ps *plan.Stage, name string) *plan.Job {
	i := slices.IndexFunc(ps.Jobs, func(j *plan.Job) bool { return j.Name == name })
	if i < 0 {
		return nil
	}
	return ps.Jobs[i]
}

func (s *snapshot) stageByID(id int64) *store.RunStage {
	i := slices.IndexFunc(s.stages, func(st store.RunStage) bool { return st.ID == id })
	if i < 0 {
		return nil
	}
	return &s.stages[i]
}

func (s *snapshot) stageByName(name string) *store.RunStage {
	i := slices.IndexFunc(s.stages, func(st store.RunStage) bool { return st.Name == name })
	if i < 0 {
		return nil
	}
	return &s.stages[i]
}

// stageResult is the result of stage name; "" while it is not final.
func (s *snapshot) stageResult(name string) string {
	if st := s.stageByName(name); st != nil && st.Result != nil {
		return *st.Result
	}
	return ""
}

// stagesFinal reports whether every stage of names is completed.
func (s *snapshot) stagesFinal(names []string) bool {
	return !slices.ContainsFunc(names, func(n string) bool {
		st := s.stageByName(n)
		return st == nil || st.Status != "completed"
	})
}

// instancesOf returns the instances of job name in stage row stage.
func (s *snapshot) instancesOf(stage int64, name string) []*store.RunJob {
	var out []*store.RunJob
	for i := range s.jobs {
		if j := &s.jobs[i]; j.StageID == stage && j.Name == name {
			out = append(out, j)
		}
	}
	return out
}

// jobsFinal reports whether every instance of each job of names, in stage row stage, is completed.
func (s *snapshot) jobsFinal(stage int64, names []string) bool {
	for _, n := range names {
		for _, j := range s.instancesOf(stage, n) {
			if j.Status != "completed" {
				return false
			}
		}
	}
	return true
}

// jobResult is the worst result of the instances of job name in stage row stage; "" while one of
// them is not final, Skipped when all were skipped.
func (s *snapshot) jobResult(stage int64, name string) string {
	var results []string
	for _, j := range s.instancesOf(stage, name) {
		if j.Result == nil {
			return ""
		}
		results = append(results, *j.Result)
	}
	return worst(results, protocol.Skipped)
}

// dispatchesOf returns the dispatches of job instance id, in id order.
func (s *snapshot) dispatchesOf(id int64) []store.Dispatch {
	var out []store.Dispatch
	for _, d := range s.dispatches {
		if d.JobID != nil && *d.JobID == id {
			out = append(out, d)
		}
	}
	return out
}

// instance returns job instance id with its Plan job and stage.
func (s *snapshot) instance(id int64) *instance {
	i := slices.IndexFunc(s.jobs, func(j store.RunJob) bool { return j.ID == id })
	ps := s.planStage(s.stageByID(s.jobs[i].StageID).Name)
	return &instance{RunJob: s.jobs[i], job: planJob(ps, s.jobs[i].Name), stage: ps}
}

// newJobs returns a row for every instance of the stages of p (R1, R10): one per plain job, one
// per matrix leg and one per parallel slot. ids are the stage row ids by name.
func newJobs(p *plan.Plan, ids map[string]int64) []store.NewJob {
	var out []store.NewJob
	for _, ps := range p.Stages {
		for _, j := range ps.Jobs {
			kind, env := "job", ""
			switch {
			case j.Kind == plan.KindDeployment:
				kind, env = "deployment", j.Environment.Name
			case j.Pool != nil && j.Pool.Server:
				kind = "server"
			}
			add := func(instance string, position, total int) {
				out = append(out, store.NewJob{StageID: ids[ps.Name], Name: j.Name, Instance: instance, Position: position,
					Total: total, Kind: kind, Environment: env})
			}
			switch st := j.Strategy; {
			case st != nil && len(st.Matrix) > 0:
				for i, leg := range st.Matrix {
					add(leg.Name, i+1, len(st.Matrix))
				}
			case st != nil && st.Parallel > 0:
				for i := 1; i <= st.Parallel; i++ {
					add(strconv.Itoa(i), i, st.Parallel)
				}
			default:
				add("", 1, 1)
			}
		}
	}
	return out
}

// kind is how one kind of job instance runs. Both functions run inside the reconcile transaction,
// write through the store, and never commit.
type kind struct {
	// start is called when the instance's dependencies are final and its condition is true. It
	// marks the instance running (markRunning) and creates what it needs, or completes it. An
	// instance it leaves pending is offered again on the next pass.
	start func(ctx context.Context, rc *runCtx, in *instance) error
	// advance is called on every pass while the instance is running. It reads the instance's
	// dispatches from rc, creates follow-up rows, and completes the instance when it is done.
	// in.stop says that a cancel request stops the instance's work.
	advance func(ctx context.Context, rc *runCtx, in *instance) error
}

// kinds are the instance kinds by run_jobs.kind.
var kinds = map[string]kind{
	"job":        {start: startJob, advance: advanceJob},
	"server":     {start: startServer, advance: advanceServer},
	"deployment": {start: startDeployment, advance: advanceDeployment},
}

// apply writes acts.
func (rc *runCtx) apply(ctx context.Context, acts []action) error {
	for _, a := range acts {
		if err := rc.do(ctx, a); err != nil {
			return fmt.Errorf("%s: %w", a.op, err)
		}
	}
	return nil
}

func (rc *runCtx) do(ctx context.Context, a action) error {
	tx, id := rc.tx, rc.run.ID
	switch a.op {
	case opFailRun:
		rc.log.Error("run cannot start", "run", id, "err", a.msg)
		if err := store.AddRunDiagnostic(ctx, tx, id, a.msg); err != nil {
			return err
		}
		return finish(ctx, tx, id, protocol.Failed)
	case opSkipRun:
		return rc.skipRun(ctx)
	case opWait:
		if err := store.SetRunWaiting(ctx, tx, id, a.reason); err != nil {
			return err
		}
		person := func(r string) bool { return r == "manual" || r == "approval" }
		if person(a.reason) && !person(rc.run.WaitingReason) { // a batch or schedule behind the run moves on (KTD7)
			_, err := store.QueueEvent(ctx, tx, store.NewEvent{Kind: "run_waiting", RunID: id})
			return err
		}
		return nil
	case opStartRun:
		ids, err := rc.createStages(ctx)
		if err != nil {
			return err
		}
		if err := store.CreateJobs(ctx, tx, id, newJobs(rc.plan, ids)); err != nil {
			return err
		}
		return store.StartRun(ctx, tx, id)
	case opWaitStage:
		st := *rc.stageByName(a.stage)
		st.Status, st.WaitingReason = "waiting", "manual"
		return store.SetStage(ctx, tx, st)
	case opStartStage:
		return rc.gate(ctx, *rc.stageByName(a.stage))
	case opSkipStage:
		return rc.completeStage(ctx, a.stage, protocol.Skipped, protocol.Skipped)
	case opFailStage:
		return rc.completeStage(ctx, a.stage, protocol.Failed, protocol.Failed, protocol.Issue{Type: "error", Message: a.msg})
	case opCompleteStage:
		return rc.completeStage(ctx, a.stage, a.result, a.result)
	case opSkipJob:
		return rc.complete(ctx, rc.instance(a.job), protocol.Skipped)
	case opFailJob:
		return rc.fail(ctx, rc.instance(a.job), a.msg)
	case opStartJob:
		in := rc.instance(a.job)
		return kinds[in.Kind].start(ctx, rc, in)
	case opAdvance:
		in := rc.instance(a.job)
		in.stop = a.stop
		return kinds[in.Kind].advance(ctx, rc, in)
	case opCancelJob:
		return rc.cancelJob(ctx, a)
	case opFlag:
		_, err := store.FlagRunning(ctx, tx, a.ids)
		return err
	case opFinishRun:
		if a.msg != "" {
			if err := store.AddRunDiagnostic(ctx, tx, id, a.msg); err != nil {
				return err
			}
		}
		return finish(ctx, tx, id, a.result)
	}
	return fmt.Errorf("unknown action %q", a.op)
}

// createStages inserts a pending row for every stage of the Plan and returns their ids by name.
func (rc *runCtx) createStages(ctx context.Context) (map[string]int64, error) {
	names := make([]string, len(rc.plan.Stages))
	for i, ps := range rc.plan.Stages {
		names[i] = ps.Name
	}
	if err := store.CreateStages(ctx, rc.tx, rc.run.ID, names); err != nil {
		return nil, err
	}
	rows, err := store.StagesOfRun(ctx, rc.tx, rc.run.ID)
	ids := map[string]int64{}
	for _, st := range rows {
		ids[st.Name] = st.ID
	}
	return ids, err
}

// completeStage completes stage name with result and its unfinished instances with jobResult and
// issues (KTD3): a skipped parent skips its children; a stage whose condition failed fails them; a
// stage stopped at the gate skips them with the check's issue. It releases the stage's pending
// approvals and locks (KTD6).
func (rc *runCtx) completeStage(ctx context.Context, name, result, jobResult string, issues ...protocol.Issue) error {
	st := *rc.stageByName(name)
	for _, j := range rc.jobs {
		if j.StageID == st.ID && j.Status != "completed" {
			if err := rc.complete(ctx, rc.instance(j.ID), jobResult, issues...); err != nil {
				return err
			}
		}
	}
	if err := store.Release(ctx, rc.tx, rc.run.ID, st.ID); err != nil {
		return err
	}
	st.Status, st.WaitingReason, st.WaitingEnvironmentID, st.Result, st.FinishedAt = "completed", "", nil, &result, &rc.now
	return store.SetStage(ctx, rc.tx, st)
}
