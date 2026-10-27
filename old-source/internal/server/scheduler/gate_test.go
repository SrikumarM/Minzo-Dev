// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

// setChecks replaces the checks of environment env with kind and JSON config pairs, in order.
func (f *fixture) setChecks(env int64, pairs ...string) {
	f.t.Helper()
	var kinds, configs []string
	for i := 0; i < len(pairs); i += 2 {
		kinds, configs = append(kinds, pairs[i]), append(configs, pairs[i+1])
	}
	if err := store.InTx(ctx, f.db, func(tx pgx.Tx) error {
		_, _, err := store.ReplaceChecks(ctx, tx, env, kinds, configs)
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
}

// deployTo is a resourceless deployment job name to environment env, in pool linux.
func deployTo(name, env string) *plan.Job {
	return deployment(name, plan.Environment{Name: env}, "runOnce", "")
}

// approvalsOf returns the approvals of run, oldest first.
func (f *fixture) approvalsOf(run int64) []store.Approval {
	f.t.Helper()
	all, err := store.ListApprovals(ctx, f.db, store.ApprovalFilter{}, 0, 1000)
	if err != nil {
		f.t.Fatal(err)
	}
	var out []store.Approval
	for _, a := range slices.Backward(all) {
		if a.RunID == run {
			out = append(out, a)
		}
	}
	return out
}

// decideAs records user's decision on approval id, creating the user when it does not exist.
func (f *fixture) decideAs(id int64, user, decision, comment string) {
	f.t.Helper()
	u, err := store.UserByName(ctx, f.db, user)
	if errors.Is(err, store.ErrNotFound) {
		u, err = store.CreateUser(ctx, f.db, user, "", "", "hash", false)
	}
	if err != nil {
		f.t.Fatal(err)
	}
	if err := store.InTx(ctx, f.db, func(tx pgx.Tx) error {
		return store.DecideApproval(ctx, tx, id, u.ID, decision, comment, 1)
	}); err != nil {
		f.t.Fatal(err)
	}
}

// wantStopped fails unless the instances of stage name of run are Skipped with one issue of kind
// that holds each of parts.
func (f *fixture) wantStopped(run int64, name, kind string, parts ...string) {
	f.t.Helper()
	st := f.stages(run)[name]
	for _, j := range f.jobs(run) {
		if j.StageID != st.ID {
			continue
		}
		if j.Result == nil || *j.Result != protocol.Skipped || len(j.Issues) != 1 || j.Issues[0].Type != kind {
			f.t.Fatalf("instance %s: %v %+v, want Skipped with one %s issue", j.Name, j.Result, j.Issues, kind)
		}
		for _, p := range parts {
			if !strings.Contains(j.Issues[0].Message, p) {
				f.t.Fatalf("issue %q does not name %q", j.Issues[0].Message, p)
			}
		}
	}
}

const approvalCheck = `{"approverRoles": ["release_manager"], "timeoutMinutes": 60}`

// Covers AE4, R8, R10, KTD11: a feature branch stops at branch control before any job, approval or
// dispatch; a config that no longer decodes fails closed; main passes.
func TestGateBranchControl(t *testing.T) {
	for _, c := range []struct {
		name, branch, config string
		parts                []string // "": the stage runs
	}{
		{"AE4 a feature branch", "refs/heads/feature/x", `{"allowedBranches": ["refs/heads/main", "refs/heads/release/*"]}`,
			[]string{"refs/heads/feature/x", "production", "branch_control"}},
		{"a stored config that no longer decodes", "refs/heads/main", `{"branches": ["main"]}`,
			[]string{"production", "branch_control", "invalid"}},
		{"main passes", "refs/heads/main", `{"allowedBranches": ["main"]}`, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			env := f.environment("platform", "production")
			f.setChecks(env, "branch_control", c.config, "approval", approvalCheck)
			run := f.newRun(newPlan(stage("Deploy", nil, deployTo("Web", "production"))),
				func(r *store.NewRun) { r.SourceBranch = c.branch })
			f.reconcile(run.ID)
			if c.parts == nil { // on to the approval check
				f.wantStage(run.ID, "Deploy", "waiting", "")
				if len(f.approvalsOf(run.ID)) != 1 {
					t.Fatal("a passing branch did not reach the approval check")
				}
				return
			}
			f.wantStage(run.ID, "Deploy", "completed", protocol.Failed)
			f.wantRun(run.ID, "completed", protocol.Failed)
			f.wantStopped(run.ID, "Deploy", protocol.IssueError, c.parts...)
			if len(f.dispatches(run.ID)) != 0 || len(f.approvalsOf(run.ID)) != 0 {
				t.Fatal("a stage stopped at the gate has dispatches or approvals")
			}
		})
	}
}

// Covers KTD11: an approval config that no longer decodes fails the stage, with no approval row.
func TestGateApprovalInvalidConfig(t *testing.T) {
	f := newFixture(t)
	env := f.environment("platform", "production")
	f.setChecks(env, "approval", `{"approvers": ["x"]}`)
	run := f.newRun(newPlan(stage("Deploy", nil, deployTo("Web", "production"))))
	f.reconcile(run.ID)
	f.wantStage(run.ID, "Deploy", "completed", protocol.Failed)
	f.wantStopped(run.ID, "Deploy", protocol.IssueError, "production", "approval", "invalid")
	if len(f.dispatches(run.ID)) != 0 || len(f.approvalsOf(run.ID)) != 0 {
		t.Fatal("a stage stopped at the gate has dispatches or approvals")
	}
}

// Covers AE15, R34, R8: an authorized fork run deploys to staging, which has no checks, and its
// production stage fails at branch control.
func TestGateForkRun(t *testing.T) {
	f := newFixture(t)
	f.online(f.pool, "b-01")
	f.environment("platform", "staging")
	f.setChecks(f.environment("platform", "production"), "branch_control", `{"allowedBranches": ["refs/heads/main"]}`)
	user, err := store.CreateUser(ctx, f.db, "maintainer", "", "", "hash", false)
	if err != nil {
		t.Fatal(err)
	}
	run := f.newRun(newPlan(stage("Staging", nil, deployTo("Site", "staging")), stage("Production", nil, deployTo("Web", "production"))),
		func(r *store.NewRun) {
			r.Reason, r.SourceBranch = "PullRequest", "refs/pull/7/head"
			r.PullRequest = map[string]any{"number": 7, "source": "refs/heads/feature", "target": "refs/heads/main", "isFork": true}
		})
	f.reconcile(run.ID)
	if err := store.AuthorizeRun(ctx, f.db, run.ID, user.ID); err != nil {
		t.Fatal(err)
	}
	f.reconcile(run.ID)
	f.wantStage(run.ID, "Staging", "running", "")
	if len(f.hook(run.ID, "lifecycle")) != 1 {
		t.Fatalf("dispatches %+v, want the staging lifecycle only", f.dispatches(run.ID))
	}
	f.wantStage(run.ID, "Production", "completed", protocol.Failed)
	f.wantStopped(run.ID, "Production", protocol.IssueError, "refs/pull/7/head", "production", "branch_control")
}

// Covers R11 to R13, R18, R19, R26, R39, KTD2, KTD4, KTD6, KTD7, AE7 and AE10: a stage waits for
// its approval, on the tick, across a leader change, until it is approved, rejected, expired, its
// check removed, its run canceled or the run given up.
func TestGateApproval(t *testing.T) {
	f := newFixture(t)
	env := f.environment("platform", "production")
	p := newPlan(stage("Deploy", nil, deployTo("Web", "production")))
	waiting := func(t *testing.T) (store.Run, store.Approval) {
		t.Helper()
		f.t = t
		f.setChecks(env, "approval", approvalCheck)
		run := f.newRun(p)
		f.reconcile(run.ID)
		f.reconcile(run.ID) // a second look creates nothing
		st := f.stages(run.ID)["Deploy"]
		if st.Status != "waiting" || st.WaitingReason != "approval" || st.WaitingEnvironmentID == nil || *st.WaitingEnvironmentID != env {
			t.Fatalf("stage %+v", st)
		}
		if r := f.wantRun(run.ID, "running", ""); r.WaitingReason != "approval" {
			t.Fatalf("run waiting reason %q", r.WaitingReason)
		}
		if n := f.events(run.ID, "run_waiting"); n != 1 {
			t.Fatalf("%d run_waiting events", n)
		}
		if ids, _ := store.TickRunIDs(ctx, f.db); !slices.Contains(ids, run.ID) {
			t.Fatal("a run waiting for approval left the tick")
		}
		as := f.approvalsOf(run.ID)
		if len(as) != 1 || as[0].Status != "pending" || as[0].Kind != "environment" || as[0].Environment != "production" ||
			!strings.Contains(string(as[0].Config), `"minApprovals": 1`) ||
			as[0].ExpiresAt.Sub(as[0].CreatedAt).Round(time.Minute) != time.Hour {
			t.Fatalf("approvals %+v", as)
		}
		if len(f.dispatches(run.ID)) != 0 {
			t.Fatal("a stage waiting for approval queued work")
		}
		return run, as[0]
	}

	t.Run("approved after a check edit and a leader change", func(t *testing.T) {
		run, a := waiting(t)
		f.setChecks(env, "approval", `{"approverRoles": ["admin"], "minApprovals": 2}`)
		f.s = New(f.db, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{})
		f.reconcile(run.ID)
		if as := f.approvalsOf(run.ID); len(as) != 1 || as[0].ID != a.ID || string(as[0].Config) != string(a.Config) {
			t.Fatalf("approvals after an edit and a new leader %+v", as)
		}
		f.decideAs(a.ID, "rm.ong", "approve", "")
		f.reconcile(run.ID)
		f.wantStage(run.ID, "Deploy", "running", "")
		if r := f.run(run.ID); r.WaitingReason != "" || len(f.dispatches(run.ID)) != 1 {
			t.Fatalf("run %+v after the approve", r)
		}
	})
	t.Run("rejected", func(t *testing.T) {
		run, a := waiting(t)
		f.decideAs(a.ID, "rm.ong", "reject", "not today")
		f.reconcile(run.ID)
		f.wantStage(run.ID, "Deploy", "completed", protocol.Failed)
		f.wantRun(run.ID, "completed", protocol.Failed)
		f.wantStopped(run.ID, "Deploy", protocol.IssueError, "production", "rejected by rm.ong: not today")
	})
	t.Run("AE7 expired", func(t *testing.T) {
		run, a := waiting(t)
		f.exec("UPDATE approvals SET expires_at = now() WHERE id = $1", a.ID)
		f.reconcile(run.ID)
		f.wantStage(run.ID, "Deploy", "completed", protocol.Skipped)
		f.wantStopped(run.ID, "Deploy", protocol.IssueWarning, "production", "expired")
		var n int
		f.db.QueryRow(ctx, "SELECT count(*) FROM audit_log WHERE action = 'approval.expire'").Scan(&n)
		if as := f.approvalsOf(run.ID); as[0].Status != "expired" || n < 1 {
			t.Fatalf("approval %+v, %d expiry audit rows", as[0], n)
		}
	})
	t.Run("R13 check removed", func(t *testing.T) {
		run, _ := waiting(t)
		f.setChecks(env)
		f.reconcile(run.ID)
		f.wantStage(run.ID, "Deploy", "running", "")
		if as := f.approvalsOf(run.ID); as[0].Status != "canceled" {
			t.Fatalf("approval %+v", as[0])
		}
	})
	t.Run("AE10 run canceled", func(t *testing.T) {
		run, _ := waiting(t)
		if _, err := store.RequestRunCancel(ctx, f.db, run.ID, nil); err != nil {
			t.Fatal(err)
		}
		f.reconcile(run.ID)
		f.wantStage(run.ID, "Deploy", "completed", protocol.Skipped)
		f.wantRun(run.ID, "completed", protocol.Canceled)
		if as := f.approvalsOf(run.ID); as[0].Status != "canceled" {
			t.Fatalf("approval %+v", as[0])
		}
	})
	t.Run("given up", func(t *testing.T) {
		run, _ := waiting(t)
		if err := f.s.giveUp(ctx, run.ID, errors.New("boom")); err != nil {
			t.Fatal(err)
		}
		f.wantRun(run.ID, "completed", protocol.Failed)
		if st := f.stages(run.ID)["Deploy"]; st.Status != "completed" || st.WaitingEnvironmentID != nil {
			t.Fatalf("stage %+v", st)
		}
		if as := f.approvalsOf(run.ID); as[0].Status != "canceled" {
			t.Fatalf("approval %+v", as[0])
		}
	})
}

// Covers R6: a stage that deploys to two environments asks the first-named one's approval first,
// and the second only once the first is approved. A manual stage started by a user that then waits
// for approval makes the run wait for approval (R39).
func TestGateTwoEnvironments(t *testing.T) {
	f := newFixture(t)
	for _, name := range []string{"staging", "production"} {
		f.setChecks(f.environment("platform", name), "approval", approvalCheck)
	}
	user, err := store.CreateUser(ctx, f.db, "rel.mgr", "", "", "hash", false)
	if err != nil {
		t.Fatal(err)
	}
	release := stage("Release", nil, deployTo("Site", "staging"), deployTo("Web", "production"), deployTo("Api", "staging"))
	release.Trigger = "manual"
	run := f.newRun(newPlan(release))
	f.reconcile(run.ID)
	if _, err := store.StartManualStage(ctx, f.db, run.ID, "Release", user.ID); err != nil {
		t.Fatal(err)
	}
	f.reconcile(run.ID)
	as := f.approvalsOf(run.ID)
	if len(as) != 1 || as[0].Environment != "staging" {
		t.Fatalf("approvals %+v, want staging's only", as)
	}
	if r := f.run(run.ID); r.WaitingReason != "approval" {
		t.Fatalf("run waiting reason %q", r.WaitingReason)
	}
	if _, err := store.StartManualStage(ctx, f.db, run.ID, "Release", user.ID); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("start of a stage waiting for approval: err = %v", err)
	}
	f.decideAs(as[0].ID, "rm.ong", "approve", "")
	f.reconcile(run.ID)
	if as = f.approvalsOf(run.ID); len(as) != 2 || as[1].Environment != "production" || as[1].Status != "pending" {
		t.Fatalf("approvals %+v, want production's next", as)
	}
	f.decideAs(as[1].ID, "rm.ong", "approve", "")
	f.reconcile(run.ID)
	f.wantStage(run.ID, "Release", "running", "")
}

// lockedRun creates a run of pipeline app (or pipeline when not 0) whose stage Deploy deploys to
// production under lockBehavior, and reconciles it.
func (f *fixture) lockedRun(behavior string, pipeline int64) store.Run {
	f.t.Helper()
	st := stage("Deploy", nil, deployTo("Web", "production"))
	st.LockBehavior = behavior
	run := f.newRun(newPlan(st), func(r *store.NewRun) {
		if pipeline != 0 {
			r.PipelineID = pipeline
		}
	})
	f.reconcile(run.ID)
	return run
}

// holder returns the stage and run holding the production lock; 0, 0 when it is free.
func (f *fixture) holder() (stage, run int64) {
	f.t.Helper()
	err := f.db.QueryRow(ctx, "SELECT stage_id, run_id FROM environment_locks").Scan(&stage, &run)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		f.t.Fatal(err)
	}
	return stage, run
}

// Covers AE3, AE8, R14 to R17, KTD5: one stage holds the lock, the oldest waiter takes it once the
// holder's stage completes, and a waiting run stays on the tick with no run waiting reason.
func TestGateLockSequential(t *testing.T) {
	f := newFixture(t)
	f.setChecks(f.environment("platform", "production"), "exclusive_lock", `{}`)
	r40 := f.lockedRun("sequential", 0)
	f.wantStage(r40.ID, "Deploy", "running", "")
	if st, run := f.holder(); st != f.stages(r40.ID)["Deploy"].ID || run != r40.ID {
		t.Fatalf("holder stage %d run %d", st, run)
	}
	r41, r42 := f.lockedRun("sequential", 0), f.lockedRun("sequential", 0)
	for _, r := range []store.Run{r41, r42} {
		if st := f.stages(r.ID)["Deploy"]; st.Status != "waiting" || st.WaitingReason != "lock" {
			t.Fatalf("run %d stage %+v", r.ID, st)
		}
		if f.run(r.ID).WaitingReason != "" {
			t.Fatal("a lock wait set a run waiting reason")
		}
	}
	if ids, _ := store.TickRunIDs(ctx, f.db); !slices.Contains(ids, r41.ID) {
		t.Fatal("a run waiting for a lock left the tick")
	}

	f.finishAll(r40.ID, protocol.Succeeded)
	f.reconcile(r40.ID)
	f.wantRun(r40.ID, "completed", protocol.Succeeded)
	f.reconcile(r42.ID) // the newer run, reconciled first, does not take the freed lock
	f.wantStage(r42.ID, "Deploy", "waiting", "")
	f.reconcile(r41.ID)
	f.wantStage(r41.ID, "Deploy", "running", "")
	if _, run := f.holder(); run != r41.ID {
		t.Fatalf("holder run %d, want %d", run, r41.ID)
	}
}

// Covers R15: a stage whose approval comes after its lock check holds no lock while it waits.
func TestGateLockBeforeApproval(t *testing.T) {
	f := newFixture(t)
	f.setChecks(f.environment("platform", "production"), "exclusive_lock", `{}`, "approval", approvalCheck)
	run := f.lockedRun("sequential", 0)
	if st := f.stages(run.ID)["Deploy"]; st.WaitingReason != "approval" {
		t.Fatalf("stage %+v", st)
	}
	if _, holder := f.holder(); holder != 0 {
		t.Fatal("a stage waiting for approval holds the lock")
	}
	f.decideAs(f.approvalsOf(run.ID)[0].ID, "rm.ong", "approve", "")
	f.reconcile(run.ID)
	if _, holder := f.holder(); holder != run.ID {
		t.Fatal("the approved stage did not take the lock")
	}
}

// Covers AE9, R16: under runLatest a new waiter cancels the older waiters of its own pipeline, not
// the holder and not another pipeline's; the canceled waiters are skipped and the newest deploys.
func TestGateLockRunLatest(t *testing.T) {
	f := newFixture(t)
	f.setChecks(f.environment("platform", "production"), "exclusive_lock", `{}`)
	api, err := store.CreatePipeline(ctx, f.db, store.NewPipeline{Project: "platform", Name: "api",
		RepositoryID: f.pipeline.RepositoryID, DefaultBranch: "main", YAMLPath: "api.yml", StatusName: "api"})
	if err != nil {
		t.Fatal(err)
	}
	r40 := f.lockedRun("runLatest", 0)
	r41, r42, other := f.lockedRun("sequential", 0), f.lockedRun("sequential", 0), f.lockedRun("runLatest", api.ID)
	r43 := f.lockedRun("runLatest", 0)
	for id, want := range map[int64]bool{r40.ID: false, r41.ID: true, r42.ID: true, other.ID: false, r43.ID: false} {
		if r := f.run(id); (r.CancelRequestedAt != nil) != want || r.CanceledByUserID != nil {
			t.Errorf("run %d: cancel requested %v, want %v", id, r.CancelRequestedAt, want)
		}
	}
	for _, r := range []store.Run{r41, r42} {
		f.reconcile(r.ID)
		f.wantStage(r.ID, "Deploy", "completed", protocol.Skipped)
		f.wantRun(r.ID, "completed", protocol.Canceled)
	}
	f.finishAll(r40.ID, protocol.Succeeded)
	f.reconcile(r40.ID)
	f.reconcile(other.ID) // the api run waited before r43
	f.wantStage(other.ID, "Deploy", "running", "")
	f.reconcile(r43.ID)
	f.wantStage(r43.ID, "Deploy", "waiting", "")
}
