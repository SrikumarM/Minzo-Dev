// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

// rerun reruns stage of run in mode, in one transaction.
func (f *fixture) rerun(run int64, stage, mode string) (store.RerunResult, error) {
	f.t.Helper()
	var res store.RerunResult
	err := store.InTx(ctx, f.db, func(tx pgx.Tx) (err error) { res, err = store.RerunStage(ctx, tx, run, stage, mode); return err })
	return res, err
}

func (f *fixture) mustRerun(run int64, stage, mode string) store.RerunResult {
	f.t.Helper()
	res, err := f.rerun(run, stage, mode)
	if err != nil {
		f.t.Fatal(err)
	}
	return res
}

// failedRun is a run of p whose every dispatch fails at each reconcile until it is completed.
func (f *fixture) failedRun(run int64) {
	f.t.Helper()
	for range 8 {
		f.reconcile(run)
		if f.run(run).Status == "completed" {
			return
		}
		f.finishAll(run, protocol.Failed)
	}
	f.t.Fatalf("run %d did not complete", run)
}

// stageAttempts returns the attempts of stage name in the order of StagesOfRunAll.
func (f *fixture) stageAttempts(run int64, name string) []int {
	f.t.Helper()
	all, err := store.StagesOfRunAll(ctx, f.db, run)
	if err != nil {
		f.t.Fatal(err)
	}
	var out []int
	for _, st := range all {
		if st.Name == name {
			out = append(out, st.Attempt)
		}
	}
	return out
}

func (f *fixture) statusRun(sha string) store.StatusRun {
	f.t.Helper()
	rs, err := store.StatusRuns(ctx, f.db, f.pipeline.ID, sha)
	if err != nil || len(rs) != 1 {
		f.t.Fatalf("status runs %+v, %v", rs, err)
	}
	return rs[0]
}

// Covers the reopen: the run runs again, the host status goes pending and then final, run_finished
// is queued on the first completion only, and the failed attempt's rows stay as history.
func TestRerunReopensAndCompletes(t *testing.T) {
	f := newFixture(t)
	recomputes := 0
	f.s.o.Recompute = func(context.Context, pgx.Tx, int64, string) error { recomputes++; return nil }
	run := f.newRun(newPlan(stage("Build", nil, job("Compile")), stage("Deploy", []string{"Build"}, job("Ship"))))
	f.failedRun(run.ID)
	f.wantRun(run.ID, "completed", protocol.Failed)
	if got := f.statusRun(run.SourceSHA); got.Status != "completed" || got.FailedStage != "Build" {
		t.Fatalf("status run after the failure: %+v", got)
	}

	res := f.mustRerun(run.ID, "Build", store.RerunStageMode)
	if res.RunAttempt != 2 || res.StageAttempt != 2 || !slices.Equal(res.Cascaded, []string{"Deploy"}) {
		t.Fatalf("result %+v", res)
	}
	r := f.wantRun(run.ID, "running", "")
	if r.FinishedAt != nil || r.CancelRequestedAt != nil || r.WaitingReason != "" || !r.StatusStale {
		t.Fatalf("reopened run %+v", r)
	}
	if n, _ := store.RunAttempt(ctx, f.db, run.ID); n != 2 {
		t.Fatalf("run attempt %d", n)
	}
	var first bool
	f.db.QueryRow(ctx, "SELECT first_finished_at IS NOT NULL FROM runs WHERE id = $1", run.ID).Scan(&first)
	if !first {
		t.Fatal("first_finished_at not set")
	}
	// The host sees the run running again, with the failed stage of attempt 1 forgotten.
	if got := f.statusRun(run.SourceSHA); got.Status != "running" || got.Result != "" || got.FailedStage != "" {
		t.Fatalf("status run after the reopen: %+v", got)
	}
	before := recomputes
	f.reconcile(run.ID)
	if recomputes != before+1 || f.run(run.ID).StatusStale {
		t.Fatalf("%d recomputes after the reopen (was %d), stale %v", recomputes, before, f.run(run.ID).StatusStale)
	}
	f.wantStage(run.ID, "Build", "running", "")
	f.wantStage(run.ID, "Deploy", "pending", "")
	if a := f.stageAttempts(run.ID, "Build"); !slices.Equal(a, []int{1, 2}) {
		t.Fatalf("Build attempts %v", a)
	}

	f.finishAll(run.ID, protocol.Succeeded)
	f.reconcile(run.ID)
	f.wantStage(run.ID, "Deploy", "running", "")
	recomputes = 0
	f.finishAll(run.ID, protocol.Succeeded)
	f.reconcile(run.ID)
	f.wantRun(run.ID, "completed", protocol.Succeeded)
	if recomputes != 1 {
		t.Fatalf("%d recomputes at the completion, want 1", recomputes)
	}
	if got := f.statusRun(run.SourceSHA); got.Status != "completed" || got.Result != protocol.Succeeded || got.FailedStage != "" {
		t.Fatalf("status run at the end: %+v", got)
	}
	if n := f.events(run.ID, "run_finished"); n != 1 {
		t.Fatalf("%d run_finished events, want 1", n)
	}
	if n := f.events(run.ID, "run_waiting"); n != 1 { // the reopened run only releases its batch
		t.Fatalf("%d run_waiting events, want 1", n)
	}
}

// Covers failed mode: passed instances are carried over (completed, pointing at the instance that
// really ran, also across a second rerun), their outputs reach dependencies, and the Skipped
// dependents run.
func TestRerunFailedCarriesPassedJobs(t *testing.T) {
	f := newFixture(t)
	run := f.newRun(newPlan(stage("Build", nil, job("A"), job("B"), job("C", "A", "B")), stage("Deploy", []string{"Build"}, job("Ship"))))
	f.reconcile(run.ID)
	var a store.RunJob
	for _, j := range f.jobs(run.ID) {
		if j.Name == "A" {
			a = j
		}
	}
	for _, d := range f.dispatches(run.ID) {
		if *d.JobID == a.ID {
			f.exec(`UPDATE dispatches SET outputs = '{"s.v": "1"}' WHERE id = $1`, d.ID)
			f.claim(d.ID)
			f.finish(d.ID, protocol.Succeeded)
		} else {
			f.claim(d.ID)
			f.finish(d.ID, protocol.Failed)
		}
	}
	f.reconcile(run.ID)
	f.wantStage(run.ID, "Build", "completed", protocol.Failed)
	f.wantRun(run.ID, "completed", protocol.Failed)

	for i := range 2 { // the second rerun follows the carry to its root
		f.mustRerun(run.ID, "Build", store.RerunFailedMode)
		var carried, pending int
		for _, j := range f.jobs(run.ID) {
			switch {
			case j.Name == "A" && j.StageID == f.stages(run.ID)["Build"].ID:
				if j.CarriedFromJobID == nil || *j.CarriedFromJobID != a.ID || j.Status != "completed" || *j.Result != protocol.Succeeded ||
					j.Attempt != 2+i || j.StartedAt == nil || j.FinishedAt == nil {
					t.Fatalf("carried A: %+v", j)
				}
				carried++
			case j.Status == "pending":
				pending++
			}
		}
		if carried != 1 || pending != 3 { // B, C and Ship
			t.Fatalf("attempt %d: %d carried, %d pending", 2+i, carried, pending)
		}
		f.reconcile(run.ID)
		if got := f.dispatches(run.ID); got[len(got)-1].Status != "queued" || len(got) != 3+i {
			t.Fatalf("dispatches after the rerun: %+v", got)
		}
		if i == 0 { // B fails again
			f.finishAll(run.ID, protocol.Failed)
			f.reconcile(run.ID)
			f.wantRun(run.ID, "completed", protocol.Failed)
		}
	}

	// A's output reaches C's condition through the carry.
	if err := store.InTx(ctx, f.db, func(tx pgx.Tx) error {
		s, err := load(ctx, tx, f.dbNow(), f.run(run.ID), newPlan(stage("Build", nil, job("A"), job("B"), job("C", "A", "B")),
			stage("Deploy", []string{"Build"}, job("Ship"))))
		if err != nil {
			return err
		}
		ps := s.planStage("Build")
		if got := s.jobOutputs(s.stageByName("Build").ID, planJob(ps, "A")); got["s.v"] != "1" {
			t.Errorf("outputs of the carried A: %v", got)
		}
		if dep := s.jobDependency(s.stageByName("Build").ID, planJob(ps, "A")); dep.result != protocol.Succeeded {
			t.Errorf("dependency A: %+v", dep)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	f.finishAll(run.ID, protocol.Succeeded) // B passes
	f.reconcile(run.ID)
	f.wantStage(run.ID, "Build", "running", "") // C starts, as A and B passed
	f.finishAll(run.ID, protocol.Succeeded)
	f.reconcile(run.ID)
	f.wantStage(run.ID, "Build", "completed", protocol.Succeeded)
	f.wantStage(run.ID, "Deploy", "running", "")
	f.finishAll(run.ID, protocol.Succeeded)
	f.reconcile(run.ID)
	f.wantRun(run.ID, "completed", protocol.Succeeded)
}

// dbNow is the database time of a snapshot a test loads.
func (f *fixture) dbNow() (now time.Time) {
	f.t.Helper()
	if err := f.db.QueryRow(ctx, "SELECT now()").Scan(&now); err != nil {
		f.t.Fatal(err)
	}
	return now
}

// Covers 6.2 step 3: a Skipped dependent is re-attempted with the stage, a stage that already ran
// (here an always() stage) is untouched.
func TestRerunCascadesToSkippedOnly(t *testing.T) {
	f := newFixture(t)
	report := stage("Report", []string{"Build"}, job("Summarize"))
	report.Condition = "always()"
	run := f.newRun(newPlan(stage("Build", nil, job("Compile")), stage("Pack", []string{"Build"}, job("Zip")), report,
		stage("Ship", []string{"Pack"}, job("Push"))))
	f.reconcile(run.ID)
	f.finishAll(run.ID, protocol.Failed)
	f.reconcile(run.ID) // Pack and Ship Skipped, Report runs
	f.finishAll(run.ID, protocol.Succeeded)
	f.reconcile(run.ID)
	f.wantRun(run.ID, "completed", protocol.Failed)
	reportRow := f.stages(run.ID)["Report"]

	res := f.mustRerun(run.ID, "Build", store.RerunAllMode)
	if !slices.Equal(res.Cascaded, []string{"Pack", "Ship"}) {
		t.Fatalf("cascaded %v", res.Cascaded)
	}
	if got := f.stages(run.ID)["Report"]; got.ID != reportRow.ID || got.Attempt != 1 || *got.Result != protocol.Succeeded {
		t.Fatalf("Report was touched: %+v", got)
	}
	for _, name := range []string{"Pack", "Ship"} {
		if a := f.stageAttempts(run.ID, name); !slices.Equal(a, []int{1, 2}) {
			t.Fatalf("%s attempts %v", name, a)
		}
	}
	f.reconcile(run.ID)
	f.finishAll(run.ID, protocol.Succeeded)
	f.reconcile(run.ID)
	f.wantStage(run.ID, "Pack", "running", "") // the Skipped dependent runs
	f.finishAll(run.ID, protocol.Succeeded)
	f.reconcile(run.ID)
	f.finishAll(run.ID, protocol.Succeeded)
	f.reconcile(run.ID)
	f.wantRun(run.ID, "completed", protocol.Succeeded)
	if a := f.stageAttempts(run.ID, "Report"); !slices.Equal(a, []int{1}) {
		t.Fatalf("Report attempts %v", a)
	}
}

// Covers 6.3: a rerun of a gated stage is a new stage row, so the environment's approval is asked
// again and the older attempt's approval stays as history.
func TestRerunGatedStageAsksApprovalAgain(t *testing.T) {
	f := newFixture(t)
	env := f.environment("platform", "production")
	f.setChecks(env, "approval", approvalCheck)
	run := f.newRun(newPlan(stage("Deploy", nil, deployTo("Web", "production"))))
	f.reconcile(run.ID)
	f.decideAs(f.approvalsOf(run.ID)[0].ID, "rm.ong", "approve", "")
	f.failedRun(run.ID)
	f.wantRun(run.ID, "completed", protocol.Failed)

	f.mustRerun(run.ID, "Deploy", store.RerunStageMode)
	f.reconcile(run.ID)
	st := f.stages(run.ID)["Deploy"]
	if st.Status != "waiting" || st.WaitingReason != "approval" || st.Attempt != 2 {
		t.Fatalf("stage %+v", st)
	}
	as := f.approvalsOf(run.ID)
	if len(as) != 2 || as[0].Status != "approved" || as[0].StageAttempt != 1 || as[1].Status != "pending" || as[1].StageAttempt != 2 {
		t.Fatalf("approvals %+v", as)
	}
	if r := f.run(run.ID); r.WaitingReason != "approval" {
		t.Fatalf("run waiting reason %q", r.WaitingReason)
	}
	f.decideAs(as[1].ID, "rm.ong", "approve", "")
	f.reconcile(run.ID)
	f.wantStage(run.ID, "Deploy", "running", "")
	f.finishAll(run.ID, protocol.Succeeded)
	f.reconcile(run.ID)
	f.wantRun(run.ID, "completed", protocol.Succeeded)
}

// Covers 6.3: the lock row is keyed by the new stage, a lock another run holds delays the rerun,
// and the superseded stage held none.
func TestRerunWaitsForLock(t *testing.T) {
	f := newFixture(t)
	f.setChecks(f.environment("platform", "production"), "exclusive_lock", `{}`)
	r0 := f.lockedRun("sequential", 0)
	f.failedRun(r0.ID)
	if _, run := f.holder(); run != 0 {
		t.Fatal("a completed run holds the lock")
	}
	r1 := f.lockedRun("sequential", 0) // takes the lock
	if _, run := f.holder(); run != r1.ID {
		t.Fatalf("holder %d, want %d", run, r1.ID)
	}

	f.mustRerun(r0.ID, "Deploy", store.RerunStageMode)
	f.reconcile(r0.ID)
	if st := f.stages(r0.ID)["Deploy"]; st.Status != "waiting" || st.WaitingReason != "lock" || st.Attempt != 2 {
		t.Fatalf("rerun stage %+v", st)
	}
	f.finishAll(r1.ID, protocol.Succeeded)
	f.reconcile(r1.ID)
	f.reconcile(r0.ID)
	f.wantStage(r0.ID, "Deploy", "running", "")
	if stage, run := f.holder(); run != r0.ID || stage != f.stages(r0.ID)["Deploy"].ID {
		t.Fatalf("holder stage %d run %d", stage, run)
	}
	f.finishAll(r0.ID, protocol.Succeeded)
	f.reconcile(r0.ID)
	f.wantRun(r0.ID, "completed", protocol.Succeeded)
	if _, run := f.holder(); run != 0 {
		t.Fatal("the lock was not released")
	}
}

// Covers 6.3: a canceled run is rerunnable (the cancel flag is cleared) and a cancel of the
// reopened run ends it Canceled as before.
func TestRerunThenCancel(t *testing.T) {
	f := newFixture(t)
	run := f.newRun(newPlan(stage("Build", nil, job("Compile"))))
	f.reconcile(run.ID)
	f.claim(f.dispatches(run.ID)[0].ID)
	if _, err := store.RequestRunCancel(ctx, f.db, run.ID, nil); err != nil {
		t.Fatal(err)
	}
	f.reconcile(run.ID)
	f.finishAll(run.ID, protocol.Canceled)
	f.reconcile(run.ID)
	f.wantRun(run.ID, "completed", protocol.Canceled)

	f.mustRerun(run.ID, "Build", store.RerunStageMode)
	if r := f.wantRun(run.ID, "running", ""); r.CancelRequestedAt != nil || r.CanceledByUserID != nil {
		t.Fatalf("the cancel request survived the rerun: %+v", r)
	}
	f.reconcile(run.ID)
	f.wantStage(run.ID, "Build", "running", "")
	if _, err := store.RequestRunCancel(ctx, f.db, run.ID, nil); err != nil {
		t.Fatal(err)
	}
	f.reconcile(run.ID)
	f.finishAll(run.ID, protocol.Canceled)
	f.reconcile(run.ID)
	f.wantRun(run.ID, "completed", protocol.Canceled)
}

// Covers 6.4: the watchdog fails a lost rerun dispatch on its own, and leaves the finished ones.
func TestRerunDispatchLost(t *testing.T) {
	f := newFixture(t)
	agent := f.online(f.pool, "a1")
	run := f.newRun(newPlan(stage("Build", nil, job("Compile"))))
	f.failedRun(run.ID)
	f.mustRerun(run.ID, "Build", store.RerunStageMode)
	f.reconcile(run.ID)
	ds := f.dispatches(run.ID)
	if len(ds) != 2 || ds[1].Status != "queued" {
		t.Fatalf("dispatches %+v", ds)
	}
	f.exec(`UPDATE dispatches SET status = 'running', agent_id = $2, claimed_at = now(), started_at = now(),
		timeout_at = now() + interval '1 hour' WHERE id = $1`, ds[1].ID, agent.agent)
	f.exec("UPDATE agents SET online = false, offline_at = now() WHERE id = $1", agent.agent)
	if n, err := store.FailOrphaned(ctx, f.db); err != nil || n != 1 {
		t.Fatalf("FailOrphaned: %d, %v", n, err)
	}
	f.reconcile(run.ID)
	f.wantRun(run.ID, "completed", protocol.Failed)
	if d := f.dispatches(run.ID)[1]; d.Result == nil || *d.Result != protocol.Failed || len(d.Issues) == 0 || d.Issues[0].Code != protocol.IssueAgentLost {
		t.Fatalf("lost dispatch %+v", d)
	}
}

// poison gives every current stage and job of run a superseded twin of attempt 0 that completed
// Failed: a reader that forgets the superseded filter sees it first and reads a failure.
func (f *fixture) poison(run int64) {
	f.t.Helper()
	f.exec(`WITH s AS (INSERT INTO run_stages (run_id, name, position, attempt, status, result, superseded_at, finished_at)
			SELECT run_id, name, position, 0, 'completed', 'Failed', now(), now() FROM run_stages
			WHERE run_id = $1 AND superseded_at IS NULL RETURNING id, name)
		INSERT INTO run_jobs (run_id, stage_id, name, instance, position, total, kind, status, result, attempt, superseded_at, finished_at)
		SELECT j.run_id, s.id, j.name, j.instance, j.position, j.total, j.kind, 'completed', 'Failed', 0, now(), now()
		FROM run_jobs j JOIN run_stages o ON o.id = j.stage_id AND o.superseded_at IS NULL JOIN s ON s.name = o.name
		WHERE j.run_id = $1 AND j.superseded_at IS NULL`, run)
}

// Covers 6.3: each decide rule gives the same answer with superseded rows present as without.
func TestDecideRulesIgnoreSupersededRows(t *testing.T) {
	clean := job("Clean")
	clean.Condition = "always()"
	cleanup := stage("Cleanup", []string{"Build"}, clean)
	cleanup.Condition = "always()"
	cont := job("Compile")
	cont.ContinueOnError = true
	for _, c := range []struct {
		name   string
		plan   *plan.Plan
		result string // what every dispatch finishes with
		run    string
		stages map[string]string
	}{
		{"succeeded stages run in order", newPlan(stage("Build", nil, job("Compile")), stage("Deploy", []string{"Build"}, job("Ship"))),
			protocol.Succeeded, protocol.Succeeded, map[string]string{"Build": protocol.Succeeded, "Deploy": protocol.Succeeded}},
		{"a failed job skips the dependent stage", newPlan(stage("Build", nil, job("Compile")), stage("Deploy", []string{"Build"}, job("Ship"))),
			protocol.Failed, protocol.Failed, map[string]string{"Build": protocol.Failed, "Deploy": protocol.Skipped}},
		{"continueOnError turns a failure into issues", newPlan(stage("Build", nil, cont)),
			protocol.Failed, protocol.SucceededWithIssues, map[string]string{"Build": protocol.SucceededWithIssues}},
		{"an always() stage runs after a failure", newPlan(stage("Build", nil, job("Compile")), cleanup, stage("Deploy", []string{"Build"}, job("Ship"))),
			protocol.Failed, protocol.Failed, map[string]string{"Build": protocol.Failed, "Cleanup": protocol.Failed, "Deploy": protocol.Skipped}},
		{"a failed job skips the job that depends on it", newPlan(stage("Build", nil, job("A"), job("B", "A"))),
			protocol.Failed, protocol.Failed, map[string]string{"Build": protocol.Failed}},
	} {
		for _, poisoned := range []bool{false, true} {
			name := c.name
			if poisoned {
				name += " with superseded rows"
			}
			t.Run(name, func(t *testing.T) {
				f := newFixture(t)
				run := f.newRun(c.plan)
				f.reconcile(run.ID)
				if poisoned {
					f.poison(run.ID)
				}
				for range 10 {
					if f.run(run.ID).Status == "completed" {
						break
					}
					f.finishAll(run.ID, c.result)
					f.reconcile(run.ID)
				}
				f.wantRun(run.ID, "completed", c.run)
				for name, want := range c.stages {
					f.wantStage(run.ID, name, "completed", want)
				}
				if n := f.events(run.ID, "run_finished"); n != 1 {
					t.Fatalf("%d run_finished events", n)
				}
			})
		}
	}
}

// Covers the biggest risk of ADR 0026: every reader of run_stages and run_jobs reads current rows
// only. A rerun of a deployment leaves a Failed attempt behind; the scheduler's load, the status
// outbox, the lock queue, the approval and deployment views and the stage and job helpers must
// each see the Succeeded attempt, once.
func TestCurrentRowsOnly(t *testing.T) {
	f := newFixture(t)
	envID := f.environment("platform", "production")
	f.setChecks(envID, "approval", approvalCheck)
	p := newPlan(stage("Deploy", nil, deployTo("Web", "production")))
	run := f.newRun(p)
	f.reconcile(run.ID)
	f.decideAs(f.approvalsOf(run.ID)[0].ID, "rm.ong", "approve", "")
	f.failedRun(run.ID)
	f.mustRerun(run.ID, "Deploy", store.RerunAllMode)
	f.reconcile(run.ID)
	f.decideAs(f.approvalsOf(run.ID)[1].ID, "rm.ong", "approve", "")
	f.reconcile(run.ID)
	f.finishAll(run.ID, protocol.Succeeded)
	f.reconcile(run.ID)
	f.wantRun(run.ID, "completed", protocol.Succeeded)

	// The scheduler's load and the helpers.
	if st, js := f.stages(run.ID), f.jobs(run.ID); len(st) != 1 || len(js) != 1 || st["Deploy"].Attempt != 2 || js[0].Attempt != 2 {
		t.Fatalf("current rows: stages %+v, jobs %+v", st, js)
	}
	all, _ := store.StagesOfRunAll(ctx, f.db, run.ID)
	jobsAll, _ := store.JobsOfRunAll(ctx, f.db, run.ID)
	if len(all) != 2 || len(jobsAll) != 2 {
		t.Fatalf("history: %d stage rows, %d job rows", len(all), len(jobsAll))
	}
	if err := store.InTx(ctx, f.db, func(tx pgx.Tx) error {
		s, err := load(ctx, tx, f.dbNow(), f.run(run.ID), p)
		if err != nil {
			return err
		}
		if len(s.stages) != 1 || len(s.jobs) != 1 || s.stageResult("Deploy") != protocol.Succeeded {
			t.Errorf("snapshot: %d stages, %d jobs, Deploy %q", len(s.stages), len(s.jobs), s.stageResult("Deploy"))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// The status outbox reads the current attempt: no Failed stage, nothing waiting.
	if got := f.statusRun(run.SourceSHA); got.FailedStage != "" || got.Result != protocol.Succeeded || got.Wait != "" || !got.Started {
		t.Fatalf("status run %+v", got)
	}

	// The approvals keep both attempts, each with its own stage attempt.
	as := f.approvalsOf(run.ID)
	if len(as) != 2 || as[0].StageAttempt != 1 || as[1].StageAttempt != 2 || as[0].Stage != "Deploy" {
		t.Fatalf("approvals %+v", as)
	}

	// Deployments: the live run counts the Succeeded attempt, the history lists both attempts.
	_, cells, _, err := store.CurrentDeployments(ctx, f.db, "platform")
	if err != nil || len(cells) != 1 || cells[0].LiveRunID != run.ID {
		t.Fatalf("cells %+v, %v", cells, err)
	}
	ds, err := store.Deployments(ctx, f.db, []int64{envID}, store.Visibility{Global: "all"}, 0, 10)
	if err != nil || len(ds) != 2 || ds[0].Attempt != 2 || ds[1].Attempt != 1 || *ds[0].Result != protocol.Succeeded || *ds[1].Result != protocol.Failed {
		t.Fatalf("deployments %+v, %v", ds, err)
	}

	// The helpers leave history alone: EndUnfinished skips a superseded row that never finished.
	f.exec("UPDATE run_jobs SET status = 'running', result = NULL, finished_at = NULL WHERE run_id = $1 AND superseded_at IS NOT NULL", run.ID)
	if err := store.EndUnfinished(ctx, f.db, run.ID, "x"); err != nil {
		t.Fatal(err)
	}
	var open int
	f.db.QueryRow(ctx, "SELECT count(*) FROM run_jobs WHERE run_id = $1 AND superseded_at IS NOT NULL AND status = 'running'", run.ID).Scan(&open)
	if open != 1 {
		t.Fatalf("EndUnfinished changed a superseded job (%d left running)", open)
	}
	if _, err := store.StartManualStage(ctx, f.db, run.ID, "Deploy", 1); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("StartManualStage: %v", err)
	}
}

// The lock queue reads current rows: a superseded stage that still says it waits for the lock is
// no waiter, so it neither blocks a newer stage nor gets its run canceled by runLatest.
func TestLockQueueIgnoresSupersededRows(t *testing.T) {
	f := newFixture(t)
	envID := f.environment("platform", "production")
	f.setChecks(envID, "exclusive_lock", `{}`)
	old := f.lockedRun("sequential", 0)
	f.failedRun(old.ID)
	f.mustRerun(old.ID, "Deploy", store.RerunStageMode)
	f.exec(`UPDATE run_stages SET status = 'waiting', waiting_reason = 'lock', waiting_environment_id = $2, result = NULL, finished_at = NULL
		WHERE run_id = $1 AND superseded_at IS NOT NULL`, old.ID, envID)
	f.exec(`UPDATE run_stages SET status = 'completed', result = 'Failed', waiting_reason = NULL WHERE run_id = $1 AND superseded_at IS NULL`, old.ID)
	f.exec(`UPDATE runs SET status = 'running' WHERE id = $1`, old.ID)

	if ok, err := store.LockAvailable(ctx, f.db, envID, old.ID+1, 1<<40); err != nil || !ok {
		t.Fatalf("LockAvailable behind a superseded waiter: %v, %v", ok, err)
	}
	if err := store.CancelLockWaiters(ctx, f.db, f.pipeline.ID, envID, old.ID+1); err != nil || f.run(old.ID).CancelRequestedAt != nil {
		t.Fatalf("CancelLockWaiters canceled a run that waits only in history: %v", err)
	}
}
