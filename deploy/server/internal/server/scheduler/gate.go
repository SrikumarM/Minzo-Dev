// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"minzo.dev/minzo/internal/pipeline/plan"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/checks"
	"minzo.dev/minzo/internal/server/notify"
	"minzo.dev/minzo/internal/server/store"
)

// environmentNames returns the environments the deployment jobs of ps name, in first-named order.
func environmentNames(ps *plan.Stage) []string {
	var names []string
	for _, j := range ps.Jobs {
		if j.Environment != nil && !slices.Contains(names, j.Environment.Name) {
			names = append(names, j.Environment.Name)
		}
	}
	return names
}

// gate is the stage gate (KTD1, ADR 0018). It evaluates the current checks of every environment
// the deployment jobs of stage st name, environment by environment in first-named order and each
// in stored order (R3, R6, R7). A failed branch_control or required_template check, or a rejected
// approval, fails the stage (R10, R12); an expired approval skips it; a pending one makes it wait
// (R11). Once every other check passed, the stage takes all its environments' locks at once or
// waits for the first one it cannot take (R14, R15); then it runs.
func (rc *runCtx) gate(ctx context.Context, st store.RunStage) error {
	ps := rc.planStage(st.Name)
	names := environmentNames(ps)
	var envs []store.EnvironmentChecks
	if len(names) > 0 {
		var err error
		if envs, err = store.ChecksOf(ctx, rc.tx, rc.run.Project, names); err != nil {
			return err
		}
	}
	var locks []int64
	for _, e := range envs {
		for _, c := range e.Checks {
			var failed error
			switch c.Kind {
			case checks.BranchControlKind:
				failed = checks.Branch(fmt.Sprintf("environment '%s'", e.Name), c.Config, rc.run.SourceBranch)
			case checks.RequiredTemplateKind:
				failed = checks.Template(e.Name, c.Config, rc.plan)
			case checks.ExclusiveLockKind:
				locks = append(locks, e.ID)
			case checks.ApprovalKind:
				a, err := store.StageApproval(ctx, rc.tx, st.ID, e.ID)
				var done bool
				done, failed, err = rc.approvalCheck(ctx, st, fmt.Sprintf("environment '%s'", e.Name), c.Config, a, err,
					store.NewApproval{Kind: "environment", EnvironmentID: e.ID}, func() error { return rc.wait(ctx, st, "approval", e.ID) })
				if done || err != nil {
					return err
				}
			}
			if failed != nil {
				return rc.completeStage(ctx, st.Name, protocol.Failed, protocol.Skipped,
					protocol.Issue{Type: protocol.IssueError, Message: failed.Error()})
			}
		}
	}
	files, err := store.FileRulesOf(ctx, rc.tx, rc.run.PipelineID, rc.run.Project, fileRefs(ps, rc.fileInputs))
	if err != nil {
		return err
	}
	for _, f := range files {
		what := fmt.Sprintf("secure file '%s'", f.Name)
		var failed error
		if !f.Allowed {
			failed = fmt.Errorf("%s: pipeline '%s' may not use it; allow the pipeline on the file's Pipeline permissions tab", what, rc.run.Pipeline)
		}
		for _, c := range f.Checks {
			if failed != nil {
				break
			}
			switch c.Kind {
			case checks.BranchControlKind:
				failed = checks.Branch(what, c.Config, rc.run.SourceBranch)
			case checks.ApprovalKind:
				a, err := store.StageFileApproval(ctx, rc.tx, st.ID, f.ID)
				var done bool
				done, failed, err = rc.approvalCheck(ctx, st, what, c.Config, a, err,
					store.NewApproval{Kind: "secureFile", SecureFileID: f.ID, FileName: f.Name}, func() error { return rc.waitFile(ctx, st, f.ID) })
				if done || err != nil {
					return err
				}
			}
		}
		if failed != nil {
			return rc.completeStage(ctx, st.Name, protocol.Failed, protocol.Skipped,
				protocol.Issue{Type: protocol.IssueError, Message: failed.Error()})
		}
	}
	if len(envs) > 0 || len(files) > 0 {
		// The stage moves on: an approval left pending by a removed check is canceled (R13).
		if err := store.Release(ctx, rc.tx, rc.run.ID, st.ID); err != nil {
			return err
		}
	}
	for _, env := range locks {
		ok, err := store.LockAvailable(ctx, rc.tx, env, rc.run.ID, st.ID)
		if err != nil {
			return err
		}
		if ok {
			continue
		}
		if ps.LockBehavior == "runLatest" {
			if err := store.CancelLockWaiters(ctx, rc.tx, rc.run.PipelineID, env, rc.run.ID); err != nil {
				return err
			}
		}
		// shortcut: a stage that needs several locks queues on the first one it cannot take, so a
		// newer stage can take a lock it needs later; queue on every lock when teams deploy one stage
		// to several locked environments (TD-61).
		return rc.wait(ctx, st, "lock", env)
	}
	if len(locks) > 0 {
		if err := store.TakeLocks(ctx, rc.tx, locks, rc.run.ID, st.ID); err != nil {
			return err
		}
	}
	st.Status, st.WaitingReason, st.WaitingEnvironmentID, st.WaitingSecureFileID, st.StartedAt = "running", "", nil, nil, &rc.now
	return store.SetStage(ctx, rc.tx, st)
}

// wait makes stage st wait for reason on environment env, writing it only when that changes, so
// a pass that changes nothing ends the reconcile (KTD1).
func (rc *runCtx) wait(ctx context.Context, st store.RunStage, reason string, env int64) error {
	if st.Status == "waiting" && st.WaitingReason == reason && st.WaitingEnvironmentID != nil && *st.WaitingEnvironmentID == env {
		return nil
	}
	st.Status, st.WaitingReason, st.WaitingEnvironmentID, st.WaitingSecureFileID = "waiting", reason, &env, nil
	return store.SetStage(ctx, rc.tx, st)
}

// waitFile makes stage st wait for the approval of secure file id, as wait does for an environment.
func (rc *runCtx) waitFile(ctx context.Context, st store.RunStage, id int64) error {
	if st.Status == "waiting" && st.WaitingReason == "approval" && st.WaitingSecureFileID != nil && *st.WaitingSecureFileID == id {
		return nil
	}
	st.Status, st.WaitingReason, st.WaitingEnvironmentID, st.WaitingSecureFileID = "waiting", "approval", nil, &id
	return store.SetStage(ctx, rc.tx, st)
}

// approvalCheck evaluates the approval check config of what for stage st, given the stage's newest
// approval a for it (findErr ErrNotFound: none yet). With none it creates na and waits; while a
// waits it waits; once a expired it skips the stage. done reports that it wrote the stage's next
// state, so the gate stops; failed is a rejection, which fails the stage.
func (rc *runCtx) approvalCheck(ctx context.Context, st store.RunStage, what string, config json.RawMessage, a store.Approval, findErr error,
	na store.NewApproval, wait func() error) (done bool, failed, err error) {
	switch {
	case errors.Is(findErr, store.ErrNotFound):
		cfg, err := checks.DecodeApproval(config)
		if err != nil {
			return false, fmt.Errorf("%s: approval: the stored config is invalid: %v", what, err), nil
		}
		na.RunID, na.StageID, na.Config = rc.run.ID, st.ID, cfg
		na.ExpiresAt = rc.now.Add(time.Duration(cfg.TimeoutMinutes) * time.Minute)
		approval, err := store.CreateApproval(ctx, rc.tx, na)
		if err != nil {
			return true, nil, err
		}
		notify.Emit(ctx, rc.tx, rc.log, store.EventApprovalWaiting, rc.run.ID, approval, nil)
		return true, nil, wait()
	case findErr != nil:
		return true, nil, findErr
	case a.Status == "pending" && rc.now.Before(a.ExpiresAt):
		return true, nil, wait()
	case a.Status == "pending", a.Status == "expired":
		if err := store.ExpireApproval(ctx, rc.tx, a.ID); err != nil {
			return true, nil, err
		}
		return true, nil, rc.completeStage(ctx, st.Name, protocol.Skipped, protocol.Skipped, protocol.Issue{Type: protocol.IssueWarning,
			Message: fmt.Sprintf("%s: approval %d expired", what, a.ID)})
	case a.Status == "rejected":
		why, err := rc.rejection(ctx, a.ID)
		if err != nil {
			return true, nil, err
		}
		return false, fmt.Errorf("%s: approval %d was rejected by %s", what, a.ID, why), nil
	}
	return false, nil, nil
}

// fileRefs returns the secure files the enabled task steps of stage ps name, its deployment hooks
// included, in first-named order: the value of each input inputs reports as typed secureFile. A
// name set by a variable is left out; the file fetch judges it (ADR 0076).
func fileRefs(ps *plan.Stage, inputs func(*plan.Step) []string) []string {
	var refs []string
	for _, j := range ps.Jobs {
		steps := j.Steps
		if j.Deployment != nil {
			for _, h := range append(slices.Clone(lifecycleHooks), "onFailure", "onSuccess") {
				if hk := j.Deployment.Hooks[h]; hk != nil {
					steps = append(steps, hk.Steps...)
				}
			}
		}
		for _, s := range steps {
			if !s.Enabled || s.Kind != plan.StepTask {
				continue
			}
			for _, in := range inputs(s) {
				ref := strings.TrimSpace(s.Inputs[in])
				if ref != "" && !strings.Contains(ref, "$(") && !slices.ContainsFunc(refs, func(r string) bool { return strings.EqualFold(r, ref) }) {
					refs = append(refs, ref)
				}
			}
		}
	}
	return refs
}

// fileInputs returns the inputs of task step s typed secureFile; none without a task catalogue or
// for a task it cannot resolve.
func (rc *runCtx) fileInputs(s *plan.Step) []string {
	if rc.o.Tasks == nil {
		return nil
	}
	t, err := rc.task(s)
	if err != nil {
		return nil
	}
	var out []string
	for _, def := range t.Inputs {
		if def.Type == "secureFile" {
			out = append(out, def.Name)
		}
	}
	return out
}

// rejection names who rejected approval id and their comment.
func (rc *runCtx) rejection(ctx context.Context, id int64) (string, error) {
	ds, err := store.ApprovalDecisions(ctx, rc.tx, id)
	for _, d := range ds {
		if d.Decision == "reject" {
			return fmt.Sprintf("%s: %s", d.User, d.Comment), err
		}
	}
	return "", err
}
