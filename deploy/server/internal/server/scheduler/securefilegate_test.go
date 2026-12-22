// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"testing"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/pipeline/plan"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/tasks"
)

// TestGateSecureFile covers ADR 0076 at the gate: a stage whose steps name a secure file fails when
// its pipeline is not permitted or its branch is refused, and waits for the file's approval, after
// an environment's; a name only known at run time is left to the fetch.
func TestGateSecureFile(t *testing.T) {
	setup := func(t *testing.T) (*fixture, int64) {
		f := newFixture(t)
		cat, err := tasks.Load()
		if err != nil {
			t.Fatal(err)
		}
		f.s.o.Tasks = cat
		u, err := store.CreateUser(ctx, f.db, "uploader", "", "", "hash", false)
		if err != nil {
			t.Fatal(err)
		}
		sf, err := store.CreateSecureFile(ctx, f.db, store.SecureFile{Project: "platform", Name: "k.pfx", Content: []byte{1}}, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		return f, sf.ID
	}
	fileChecks := func(f *fixture, id int64, kind, config string) {
		f.t.Helper()
		if err := store.InTx(ctx, f.db, func(tx pgx.Tx) error {
			_, _, err := store.ReplaceSecureFileChecks(ctx, tx, id, []string{kind}, []string{config})
			return err
		}); err != nil {
			f.t.Fatal(err)
		}
	}
	using := func(j *plan.Job, ref string) *plan.Job {
		s := &plan.Step{Kind: plan.StepTask, DisplayName: "key", Condition: "succeeded()", Enabled: true, Task: "SecureFileDownload",
			Major: 1, Version: "1.0.0", Inputs: map[string]string{"secureFile": ref}}
		if j.Deployment != nil {
			j.Deployment.Hooks["deploy"].Steps = append(j.Deployment.Hooks["deploy"].Steps, s)
		} else {
			j.Steps = append(j.Steps, s)
		}
		return j
	}
	build := func(ref string) *plan.Plan { return newPlan(stage("Build", nil, using(job("Sign"), ref))) }

	t.Run("a pipeline that is not permitted fails", func(t *testing.T) {
		f, id := setup(t)
		if err := store.SetSecureFilePipelines(ctx, f.db, id, false, nil); err != nil {
			t.Fatal(err)
		}
		run := f.newRun(build("K.PFX"))
		f.reconcile(run.ID)
		f.wantStage(run.ID, "Build", "completed", protocol.Failed)
		f.wantStopped(run.ID, "Build", protocol.IssueError, "secure file 'k.pfx'", "may not use it")
	})
	t.Run("a refused branch fails", func(t *testing.T) {
		f, id := setup(t)
		fileChecks(f, id, "branch_control", `{"allowedBranches": ["refs/heads/release/*"]}`)
		run := f.newRun(build("k.pfx"))
		f.reconcile(run.ID)
		f.wantStage(run.ID, "Build", "completed", protocol.Failed)
		f.wantStopped(run.ID, "Build", protocol.IssueError, "secure file 'k.pfx'", "branch_control", "refs/heads/main")
	})
	t.Run("an approval waits, then runs", func(t *testing.T) {
		f, id := setup(t)
		fileChecks(f, id, "approval", approvalCheck)
		run := f.newRun(build("k.pfx"))
		f.reconcile(run.ID)
		f.reconcile(run.ID) // a second look creates nothing
		st := f.stages(run.ID)["Build"]
		if st.Status != "waiting" || st.WaitingReason != "approval" || st.WaitingSecureFileID == nil || *st.WaitingSecureFileID != id {
			t.Fatalf("stage %+v", st)
		}
		as := f.approvalsOf(run.ID)
		if len(as) != 1 || as[0].Kind != "secureFile" || as[0].SecureFile != "k.pfx" || as[0].Status != "pending" {
			t.Fatalf("approvals %+v", as)
		}
		if w, err := store.FileWaiters(ctx, f.db, id); err != nil || len(w) != 1 {
			t.Fatalf("waiters %v, %v", w, err)
		}
		f.decideAs(as[0].ID, "rm.ong", "approve", "")
		f.reconcile(run.ID)
		f.wantStage(run.ID, "Build", "running", "")
		if len(f.dispatches(run.ID)) != 1 {
			t.Fatal("an approved stage queued no work")
		}
	})
	t.Run("a removed check cancels the approval and the stage runs", func(t *testing.T) {
		f, id := setup(t)
		fileChecks(f, id, "approval", approvalCheck)
		run := f.newRun(build("k.pfx"))
		f.reconcile(run.ID)
		if err := store.InTx(ctx, f.db, func(tx pgx.Tx) error {
			_, _, err := store.ReplaceSecureFileChecks(ctx, tx, id, nil, nil)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		f.reconcile(run.ID)
		f.wantStage(run.ID, "Build", "running", "")
		if as := f.approvalsOf(run.ID); len(as) != 1 || as[0].Status != "canceled" {
			t.Fatalf("approvals %+v", as)
		}
	})
	t.Run("a rejection fails", func(t *testing.T) {
		f, id := setup(t)
		fileChecks(f, id, "approval", approvalCheck)
		run := f.newRun(build("k.pfx"))
		f.reconcile(run.ID)
		f.decideAs(f.approvalsOf(run.ID)[0].ID, "rm.ong", "reject", "no")
		f.reconcile(run.ID)
		f.wantStage(run.ID, "Build", "completed", protocol.Failed)
		f.wantStopped(run.ID, "Build", protocol.IssueError, "k.pfx", "rejected by rm.ong: no")
	})
	t.Run("an environment and a file both wait", func(t *testing.T) {
		f, id := setup(t)
		env := f.environment("platform", "production")
		f.setChecks(env, "approval", approvalCheck)
		fileChecks(f, id, "approval", approvalCheck)
		run := f.newRun(newPlan(stage("Deploy", nil, using(deployTo("Web", "production"), "k.pfx"))))
		f.reconcile(run.ID)
		// One approval at a time, as with two environments: the environment's first, then the file's.
		as := f.approvalsOf(run.ID)
		if len(as) != 1 || as[0].Kind != "environment" {
			t.Fatalf("approvals %+v", as)
		}
		f.decideAs(as[0].ID, "rm.ong", "approve", "")
		f.reconcile(run.ID)
		if st := f.stages(run.ID)["Deploy"]; st.Status != "waiting" || st.WaitingSecureFileID == nil || st.WaitingEnvironmentID != nil {
			t.Fatalf("after the environment's approve: %+v", st)
		}
		if as = f.approvalsOf(run.ID); len(as) != 2 || as[1].Kind != "secureFile" {
			t.Fatalf("approvals %+v", as)
		}
		f.decideAs(as[1].ID, "rm.ong", "approve", "")
		f.reconcile(run.ID)
		f.wantStage(run.ID, "Deploy", "running", "")
	})
	t.Run("a name from a variable is left to the fetch", func(t *testing.T) {
		f, id := setup(t)
		fileChecks(f, id, "approval", approvalCheck)
		run := f.newRun(build("$(keyFile)"))
		f.reconcile(run.ID)
		f.wantStage(run.ID, "Build", "running", "")
		if len(f.approvalsOf(run.ID)) != 0 {
			t.Fatal("a variable ref asked for an approval")
		}
	})
}
