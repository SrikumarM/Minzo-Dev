// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"minzo.dev/minzo/internal/pipeline/plan"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/notify"
	"minzo.dev/minzo/internal/server/runs"
	"minzo.dev/minzo/internal/server/store"
)

const (
	// maxFailures is how many reconciles of one run may fail in a row before the run fails.
	maxFailures = 10
	// maxPasses bounds the decide and apply passes of one reconcile; a run that still changes
	// after them continues on the next tick.
	maxPasses = 32
)

// runCtx is one reconcile of one run: the transaction, the options, and the snapshot the current
// pass decided on. A kind function writes through rc.tx and never commits.
type runCtx struct {
	*snapshot
	tx    pgx.Tx
	o     Options
	log   *slog.Logger
	calls []httpCall // HttpRequest@1 attempts to hand to the worker pool once tx commits (KTD10)
	// inFlight reports whether an attempt is with this term's worker pool.
	inFlight func(httpKey) bool
	// takeDropped reports whether the full queue dropped an attempt, and clears its flag.
	takeDropped func(httpKey) bool
}

// instance is one job instance: its row, with the Plan job and stage it runs.
type instance struct {
	store.RunJob
	job   *plan.Job
	stage *plan.Stage
	// stop is set for advance when the run has a cancel request and the instance's condition is
	// false under canceled(): its work must stop (KTD14).
	stop bool
}

// Reconcile carries run id as far as its rows allow, in one transaction. A failure other than a
// canceled context, a deadlock, a serialization failure or a unique violation is counted, and
// the run fails after maxFailures in a row (KTD3 step 5).
func (s *Scheduler) Reconcile(ctx context.Context, id int64) error {
	err := s.reconcile(ctx, id)
	if err == nil || !counts(ctx, err) {
		return err
	}
	n, cerr := store.CountReconcileFailure(ctx, s.db, id)
	switch {
	case cerr != nil:
		return errors.Join(err, cerr)
	case n < maxFailures:
		return err
	}
	return errors.Join(err, s.giveUp(ctx, id, err))
}

// counts reports whether a failed reconcile counts towards maxFailures: the next reconcile
// resolves a canceled context, a deadlock, a serialization failure and a unique violation.
func counts(ctx context.Context, err error) bool {
	var pe *pgconn.PgError
	switch {
	case ctx.Err() != nil, errors.Is(err, context.Canceled), errors.Is(err, store.ErrConflict):
		return false
	case errors.As(err, &pe):
		return pe.Code != "40P01" && pe.Code != "40001" && pe.Code != "23505"
	}
	return true
}

func (s *Scheduler) reconcile(ctx context.Context, id int64) error {
	var recomputed bool
	var calls []httpCall
	err := store.InTx(ctx, s.db, func(tx pgx.Tx) error {
		now, err := store.Now(ctx, tx)
		if err != nil {
			return err
		}
		run, err := store.LockRun(ctx, tx, id)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if s.fault != nil {
			if err := s.fault(id); err != nil {
				return err
			}
		}
		if run.Status == "completed" {
			s.forget(id)
			if run.StatusStale {
				recomputed, err = s.recompute(ctx, tx, run)
				return err
			}
			return nil
		}
		p, perr := s.planOf(run)
		if perr != nil && run.Status != "queued" {
			return perr
		}
		vars, err := runVarsOf(ctx, tx, run, p, s.o.PublicURL)
		if err != nil {
			return err
		}
		first, err := load(ctx, tx, now, run, p)
		if err != nil {
			return err
		}
		first.planErr, first.vars = perr, vars
		rc := &runCtx{snapshot: first, tx: tx, o: s.o, log: s.log, inFlight: s.inFlight, takeDropped: s.takeDropped}
		defer func() { calls = rc.calls }()
		for range maxPasses {
			acts := decide(rc.snapshot)
			if len(acts) == 0 {
				break
			}
			if err := rc.apply(ctx, acts); err != nil {
				return err
			}
			run, err := store.RunByID(ctx, tx, id)
			if err != nil {
				return err
			}
			next, err := load(ctx, tx, now, run, p)
			if err != nil {
				return err
			}
			next.planErr, next.vars = perr, vars
			same := next.same(rc.snapshot)
			rc.snapshot = next
			if same {
				break
			}
		}
		last := rc.snapshot
		// The status changes when the run starts, its first instance starts, its waiting reason or
		// the approval or lock wait it shows changes, or it completes (KTD15, AS10, KTD12); a stale
		// one is recomputed too.
		if first.run.Status != last.run.Status || first.run.WaitingReason != last.run.WaitingReason ||
			!started(first.jobs) && started(last.jobs) || first.statusWait() != last.statusWait() || last.run.StatusStale {
			if recomputed, err = s.recompute(ctx, tx, last.run); err != nil {
				return err
			}
		}
		if last.run.Status == "completed" {
			s.forget(id)
		}
		return store.ResetReconcileFailures(ctx, tx, id)
	})
	s.statusWake(err, recomputed)
	if err == nil {
		s.sendHTTP(calls) // never inside the transaction: a request may take its whole timeout (R20)
	}
	return err
}

// statusWake wakes the status workers once a transaction that recomputed a git status has
// committed: err is the transaction's outcome (KTD16).
func (s *Scheduler) statusWake(err error, recomputed bool) {
	if err == nil && recomputed && s.o.StatusWake != nil {
		s.o.StatusWake()
	}
}

// started reports whether any of jobs has started.
func started(jobs []store.RunJob) bool {
	for _, j := range jobs {
		if j.StartedAt != nil {
			return true
		}
	}
	return false
}

// statusWait is the wait the git status shows, as reason:environment id (reason:file:id for a
// secure file): the first stage that
// waits for an approval, else for a lock, in plan order, while no job instance runs; "" for none
// (KTD12, the rule of store.StatusRuns).
func (s *snapshot) statusWait() string {
	if slices.ContainsFunc(s.jobs, func(j store.RunJob) bool { return j.Status == "running" }) {
		return ""
	}
	for _, reason := range []string{"approval", "lock"} {
		for _, st := range s.stages {
			if st.Status == "waiting" && st.WaitingReason == reason {
				if st.WaitingSecureFileID != nil {
					return fmt.Sprintf("%s:file:%d", reason, *st.WaitingSecureFileID)
				}
				return fmt.Sprintf("%s:%d", reason, *st.WaitingEnvironmentID)
			}
		}
	}
	return ""
}

// load reads the rows of run, each in one statement, into a snapshot at now.
func load(ctx context.Context, tx pgx.Tx, now time.Time, run store.Run, p *plan.Plan) (*snapshot, error) {
	s := &snapshot{now: now, run: run, plan: p}
	var err error
	if s.plugins, err = pluginTasks(ctx, tx, p); err != nil {
		return nil, err
	}
	if s.stages, err = store.StagesOfRun(ctx, tx, run.ID); err != nil {
		return nil, err
	}
	if s.jobs, err = store.JobsOfRun(ctx, tx, run.ID); err != nil {
		return nil, err
	}
	if s.dispatches, err = store.DispatchesOfRun(ctx, tx, run.ID); err != nil {
		return nil, err
	}
	// A secret output joins its dispatch's outputs as a marker, so a dependent job can map it (KTD7).
	outs, err := store.SecretOutputs(ctx, tx, run.ID)
	if err != nil {
		return nil, err
	}
	for _, o := range outs {
		for i := range s.dispatches {
			if d := &s.dispatches[i]; d.ID == o.Dispatch {
				if d.Outputs == nil {
					d.Outputs = map[string]string{}
				}
				d.Outputs[o.Step+"."+o.Name] = outputMarker(o)
			}
		}
	}
	return s, s.check()
}

// same reports whether o holds the same rows as s.
func (s *snapshot) same(o *snapshot) bool {
	return reflect.DeepEqual(s.run, o.run) && reflect.DeepEqual(s.stages, o.stages) && reflect.DeepEqual(s.jobs, o.jobs) &&
		reflect.DeepEqual(s.dispatches, o.dispatches)
}

// planOf returns the decoded Plan of run, from the cache when it was decoded before. A Plan never
// changes once the run exists.
func (s *Scheduler) planOf(run store.Run) (*plan.Plan, error) {
	s.mu.Lock()
	p := s.plans[run.ID]
	s.mu.Unlock()
	if p != nil {
		return p, nil
	}
	if run.Plan == nil {
		return nil, errors.New("the run has no plan")
	}
	if err := json.Unmarshal(run.Plan, &p); err != nil || p == nil {
		return nil, fmt.Errorf("the run's plan cannot be read: %v", err)
	}
	s.mu.Lock()
	s.plans[run.ID] = p
	s.mu.Unlock()
	return p, nil
}

func (s *Scheduler) forget(id int64) {
	s.mu.Lock()
	delete(s.plans, id)
	s.mu.Unlock()
}

// recompute recomputes the git status of run inside a savepoint (KTD3 step 6) and reports whether
// it did. A failure is logged, rolled back to the savepoint and marks the run stale for the tick;
// reporting never changes a run, so it does not fail the reconcile. A success clears the mark.
func (s *Scheduler) recompute(ctx context.Context, tx pgx.Tx, run store.Run) (bool, error) {
	if s.o.Recompute == nil {
		return false, nil
	}
	sp, err := tx.Begin(ctx)
	if err != nil {
		return false, err
	}
	if err := s.o.Recompute(ctx, sp, run.PipelineID, run.SourceSHA); err != nil {
		s.log.Error("git status recompute", "run", run.ID, "err", err)
		if err := sp.Rollback(ctx); err != nil {
			return false, err
		}
		return false, store.SetStatusStale(ctx, tx, run.ID, true)
	}
	if err := sp.Commit(ctx); err != nil {
		return false, err
	}
	if run.StatusStale {
		return true, store.SetStatusStale(ctx, tx, run.ID, false)
	}
	return true, nil
}

// finish completes run id with result and queues its run_finished event in the same transaction
// (R38), and the run.failed or run.succeeded notification (ADR 0036), which never fails the finish.
func finish(ctx context.Context, tx pgx.Tx, log *slog.Logger, id int64, result string) error {
	if err := store.FinishRun(ctx, tx, id, result); err != nil {
		return err
	}
	if err := runs.Finished(ctx, tx, id); err != nil {
		return err
	}
	switch {
	case result == protocol.Failed:
		notify.Emit(ctx, tx, log, store.EventRunFailed, id, 0, nil)
	case protocol.Passed(result):
		notify.Emit(ctx, tx, log, store.EventRunSucceeded, id, 0, nil)
	}
	return nil
}

// giveUp fails run id after maxFailures failed reconciles, in a transaction of its own, through
// the normal finish path: queued dispatches canceled, running ones asked to stop, run_finished
// queued, status recomputed.
func (s *Scheduler) giveUp(ctx context.Context, id int64, cause error) error {
	msg := "internal scheduler error: " + cause.Error()
	s.log.Error("run failed", "run", id, "err", msg)
	defer s.forget(id)
	var recomputed bool
	err := store.InTx(ctx, s.db, func(tx pgx.Tx) error {
		run, err := store.LockRun(ctx, tx, id)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil || run.Status == "completed" {
			return err
		}
		ds, err := store.DispatchesOfRun(ctx, tx, id)
		if err != nil {
			return err
		}
		var queued, running []int64
		for _, d := range ds {
			switch d.Status {
			case "queued":
				queued = append(queued, d.ID)
			case "running":
				running = append(running, d.ID)
			}
		}
		if _, err := store.CancelQueued(ctx, tx, queued, "the run failed: "+msg); err != nil {
			return err
		}
		if _, err := store.FlagRunning(ctx, tx, running); err != nil {
			return err
		}
		if err := store.AddRunDiagnostic(ctx, tx, id, msg); err != nil {
			return err
		}
		if err := store.EndUnfinished(ctx, tx, id, "the run failed: "+msg); err != nil {
			return err
		}
		if err := finish(ctx, tx, s.log, id, protocol.Failed); err != nil {
			return err
		}
		recomputed, err = s.recompute(ctx, tx, run)
		return err
	})
	s.statusWake(err, recomputed)
	return err
}

// markRunning marks in running from now, with its deadline minutes later (KTD8), and writes it.
func (rc *runCtx) markRunning(ctx context.Context, in *instance, minutes int) error {
	deadline := rc.now.Add(time.Duration(minutes) * time.Minute)
	in.Status, in.StartedAt, in.DeadlineAt = "running", &rc.now, &deadline
	return store.SetJob(ctx, rc.tx, in.RunJob)
}

// complete completes in with result, appends issues, and writes it.
func (rc *runCtx) complete(ctx context.Context, in *instance, result string, issues ...protocol.Issue) error {
	in.Status, in.Result, in.FinishedAt = "completed", &result, &rc.now
	in.Issues = append(in.Issues, issues...)
	if err := store.SetJob(ctx, rc.tx, in.RunJob); err != nil {
		return err
	}
	if in.Kind == "deployment" && in.job != nil && in.job.Environment != nil && (result == protocol.Failed || protocol.Passed(result)) {
		notify.Emit(ctx, rc.tx, rc.log, store.EventDeploymentFinished, rc.run.ID, in.ID,
			map[string]string{"job": in.Name, "environment": in.job.Environment.Name, "result": result})
	}
	return nil
}

// fail completes in Failed with an error issue msg.
func (rc *runCtx) fail(ctx context.Context, in *instance, msg string) error {
	return rc.complete(ctx, in, protocol.Failed, protocol.Issue{Type: "error", Message: msg})
}
