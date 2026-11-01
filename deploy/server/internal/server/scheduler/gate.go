// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/checks"
	"github.com/batikair/pipelines/internal/server/notify"
	"github.com/batikair/pipelines/internal/server/store"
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
				failed = checks.Branch(e.Name, c.Config, rc.run.SourceBranch)
			case checks.RequiredTemplateKind:
				failed = checks.Template(e.Name, c.Config, rc.plan)
			case checks.ExclusiveLockKind:
				locks = append(locks, e.ID)
			case checks.ApprovalKind:
				a, err := store.StageApproval(ctx, rc.tx, st.ID, e.ID)
				switch {
				case errors.Is(err, store.ErrNotFound):
					cfg, err := checks.DecodeApproval(c.Config)
					if err != nil {
						failed = fmt.Errorf("environment '%s': approval: the stored config is invalid: %v", e.Name, err)
						break
					}
					approval, err := store.CreateApproval(ctx, rc.tx, store.NewApproval{RunID: rc.run.ID, StageID: st.ID,
						Kind: "environment", EnvironmentID: e.ID, Config: cfg,
						ExpiresAt: rc.now.Add(time.Duration(cfg.TimeoutMinutes) * time.Minute)})
					if err != nil {
						return err
					}
					notify.Emit(ctx, rc.tx, rc.log, store.EventApprovalWaiting, rc.run.ID, approval, nil)
					return rc.wait(ctx, st, "approval", e.ID)
				case err != nil:
					return err
				case a.Status == "pending" && rc.now.Before(a.ExpiresAt):
					return rc.wait(ctx, st, "approval", e.ID)
				case a.Status == "pending", a.Status == "expired":
					if err := store.ExpireApproval(ctx, rc.tx, a.ID); err != nil {
						return err
					}
					return rc.completeStage(ctx, st.Name, protocol.Skipped, protocol.Skipped, protocol.Issue{Type: protocol.IssueWarning,
						Message: fmt.Sprintf("environment '%s': approval %d expired", e.Name, a.ID)})
				case a.Status == "rejected":
					why, err := rc.rejection(ctx, a.ID)
					if err != nil {
						return err
					}
					failed = fmt.Errorf("environment '%s': approval %d was rejected by %s", e.Name, a.ID, why)
				}
			}
			if failed != nil {
				return rc.completeStage(ctx, st.Name, protocol.Failed, protocol.Skipped,
					protocol.Issue{Type: protocol.IssueError, Message: failed.Error()})
			}
		}
	}
	if len(envs) > 0 {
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
	st.Status, st.WaitingReason, st.WaitingEnvironmentID, st.StartedAt = "running", "", nil, &rc.now
	return store.SetStage(ctx, rc.tx, st)
}

// wait makes stage st wait for reason on environment env, writing it only when that changes, so
// a pass that changes nothing ends the reconcile (KTD1).
func (rc *runCtx) wait(ctx context.Context, st store.RunStage, reason string, env int64) error {
	if st.Status == "waiting" && st.WaitingReason == reason && st.WaitingEnvironmentID != nil && *st.WaitingEnvironmentID == env {
		return nil
	}
	st.Status, st.WaitingReason, st.WaitingEnvironmentID = "waiting", reason, &env
	return store.SetStage(ctx, rc.tx, st)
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
