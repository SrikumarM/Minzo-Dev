// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"context"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/store"
)

// The cancel cascade (KTD14, R23, R49). With a cancel request, every stage or instance that has
// not started is evaluated with canceled() true and skipped when its condition is false; a stage
// that waits for a user, an approval or a lock is skipped (R19). A running instance whose condition is false under canceled() stops: when
// all its dispatches are still queued it never started, so they are canceled and it ends Canceled;
// otherwise its running dispatches are asked to stop on every pass, and it ends when they finish.

// cancelRunning returns the cancel actions of running instance j when its work must stop: cancel
// it when it never started, else flag its running dispatches not asked yet. done reports that the
// instance needs no advance.
func (s *snapshot) cancelRunning(j *store.RunJob) (acts []action, done bool) {
	ds := s.dispatchesOf(j.ID)
	var queued, running []int64
	for _, d := range ds {
		switch {
		case d.Status == "queued":
			queued = append(queued, d.ID)
		case d.Status == "running" && d.CancelRequestedAt == nil:
			running = append(running, d.ID)
		}
	}
	// A VM deployment stops in its own advance, which also skips the batches not created yet.
	if len(ds) > 0 && len(queued) == len(ds) && j.Targets == nil {
		return []action{{op: opCancelJob, job: j.ID, ids: queued}}, true
	}
	if len(running) > 0 {
		acts = append(acts, action{op: opFlag, job: j.ID, ids: running})
	}
	return acts, false
}

// cancelJob cancels the queued dispatches of an instance that never started and completes it
// Canceled. A dispatch an agent claimed meanwhile is left running, and the next pass flags it.
func (rc *runCtx) cancelJob(ctx context.Context, a action) error {
	n, err := store.CancelQueued(ctx, rc.tx, a.ids, "the run was canceled")
	if err != nil || n < int64(len(a.ids)) {
		return err
	}
	return rc.complete(ctx, rc.instance(a.job), protocol.Canceled)
}

// skipRun ends a queued run with a cancel request: a Skipped row for every stage, and the run
// Canceled.
func (rc *runCtx) skipRun(ctx context.Context) error {
	if _, err := rc.createStages(ctx); err != nil {
		return err
	}
	rows, err := store.StagesOfRun(ctx, rc.tx, rc.run.ID)
	if err != nil {
		return err
	}
	result := protocol.Skipped
	for _, st := range rows {
		st.Status, st.Result, st.FinishedAt = "completed", &result, &rc.now
		if err := store.SetStage(ctx, rc.tx, st); err != nil {
			return err
		}
	}
	return finish(ctx, rc.tx, rc.log, rc.run.ID, protocol.Canceled)
}
