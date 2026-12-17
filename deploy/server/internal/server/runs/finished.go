// SPDX-License-Identifier: Apache-2.0

package runs

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/pipeline/schema"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/compiler"
	"minzo.dev/minzo/internal/server/gitprovider"
	"minzo.dev/minzo/internal/server/store"
)

// Finished queues the run_finished event of run id (KTD10). Callers call it in the transaction
// that gives the run its final status, so the event exists exactly when the run has finished. A
// run a rerun reopened (attempt above 1) queues run_waiting instead, which only releases the batch
// the reopened run held back, so no downstream pipeline starts twice (TD-129). The event
// starts the batch the run held back (R24) and the pipelines whose triggers the run meets (R25,
// R39); a pull request run meets none (R52), nor does a redeploy run, which is no build (R29).
func Finished(ctx context.Context, tx pgx.Tx, id int64) error {
	attempt, err := store.RunAttempt(ctx, tx, id)
	if err != nil {
		return err
	}
	kind := "run_finished"
	if attempt > 1 {
		kind = "run_waiting"
	}
	_, err = store.QueueEvent(ctx, tx, store.NewEvent{Kind: kind, RunID: id})
	return err
}

// finished handles a run_finished event, and a run_waiting event, which the scheduler queues when
// a run's only unfinished work waits for a manual stage. Such a run counts as finished for its
// branch's batch (KTD14, AS1), so a run_waiting event only releases the batch.
func (w *Worker) finished(ctx context.Context, e store.TriggerEvent) error {
	run, err := store.RunByID(ctx, w.db, e.RunID)
	if err != nil {
		return err
	}
	var errs []error
	if run.Reason == "IndividualCI" || run.Reason == "BatchedCI" {
		errs = append(errs, w.release(ctx, e, run))
	}
	if e.Kind == "run_finished" && run.PullRequest == nil && run.RedeployOfRunID == nil { // R52, R29
		errs = append(errs, w.downstream(ctx, e, run))
	}
	return errors.Join(errs...)
}

// release starts the batch a CI run held back until it finished or waited for a manual stage (R24,
// KTD12, KTD14): one BatchedCI run of its branch's newest commit in repo_refs, when that commit has
// no run, no other CI run of the branch is unfinished, and the file there still batches and matches
// the push. The checks run again under the pipeline lock that a batched push's worker also takes,
// so the two never both start a run.
func (w *Worker) release(ctx context.Context, e store.TriggerEvent, run store.Run) error {
	pl, err := store.PipelineByID(ctx, w.db, run.PipelineID)
	if err != nil {
		return err
	}
	ref, err := store.RefByName(ctx, w.db, pl.RepositoryID, gitprovider.ChangeBranch, run.SourceBranch)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil || ref.UpdatedAt == nil || ref.Deleted || ref.SHA == run.SourceSHA {
		return err
	}
	skip := func(db store.DB) (bool, error) {
		if built, err := store.HasRunAt(ctx, db, pl.ID, run.SourceBranch, ref.SHA); err != nil || built {
			return true, err
		}
		return store.HasUnfinishedCIRun(ctx, db, pl.ID, run.SourceBranch)
	}
	if skipped, err := skip(w.db); err != nil || skipped {
		return err
	}
	req := Request{Pipeline: pl, Reason: "BatchedCI", Branch: run.SourceBranch, SHA: ref.SHA}
	m, err := w.mirror(ctx, pl.RepositoryID)
	if err != nil {
		return err
	}
	if err := m.EnsureCommit(ctx, ref.SHA, nil); err != nil {
		return w.unreachable(ctx, e, err, req)
	}
	trig, _, found, err := readTriggers(ctx, m, pl, ref.SHA)
	if t := trig.Trigger; err != nil || !found || t == nil || !t.Batch || !compiler.MatchRef(t, run.SourceBranch) {
		return err
	}
	if ok, err := pathsMatch(ctx, m, trig.Trigger.Paths, run.SourceSHA, ref.SHA, compiler.FullRef(pl.DefaultBranch)); err != nil || !ok {
		return err
	}
	return w.start(ctx, e, req, skip, nil)
}

// downstream starts a ResourceTrigger run of each pipeline whose default-branch rules hold a
// pipeline trigger that finished run meets, pinned to it (R25, KTD18): one with a stages filter
// when every listed stage ended Succeeded or SucceededWithIssues, whatever the run's result (R39),
// and one without when the run Succeeded. It builds the run's branch and commit when both pipelines
// use the same repository, else the default-branch head (AS15).
func (w *Worker) downstream(ctx context.Context, e store.TriggerEvent, run store.Run) error {
	src, err := store.PipelineByID(ctx, w.db, run.PipelineID)
	if err != nil {
		return err
	}
	stages, err := store.StagesOfRun(ctx, w.db, run.ID)
	if err != nil {
		return err
	}
	succeeded := run.Result != nil && *run.Result == "Succeeded"
	// shortcut: each finished run reads the rules of every pipeline, index pipeline triggers by
	// source pipeline when pipelines number in the thousands (TD-46).
	all, err := store.ListRules(ctx, w.db)
	if err != nil {
		return err
	}
	var errs []error
	for _, sr := range all {
		r, err := decodeRules(sr.Rules)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		var met []schema.PipelineTrigger
		for _, t := range r.Pipelines {
			// Runs carry no tags yet, so a trigger on them is not met (AS9).
			if !t.Enabled || len(t.Tags) > 0 || !strings.EqualFold(t.Source, run.Pipeline) ||
				!compiler.MatchBranch(t.Branches, run.SourceBranch) {
				continue
			}
			// shortcut: a pipeline trigger's stages filter is evaluated when the upstream run
			// finishes, not when the stage finishes, so a later stage, a waiting manual one too,
			// holds the downstream run back; check it as each stage finishes when teams need the
			// downstream run sooner (TD-51).
			if len(t.Stages) == 0 && succeeded || len(t.Stages) > 0 && stagesMet(t.Stages, stages) {
				met = append(met, t)
			}
		}
		if len(met) == 0 {
			continue
		}
		pl, err := store.PipelineByID(ctx, w.db, sr.PipelineID)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		pins := map[string]int64{}
		for _, t := range met {
			// F26: pin only a same-project trigger. A trigger naming another project would pin that
			// project's run into this one, disclosing its existence, id, result and stages to whoever
			// controls this pipeline's file; no grant authorizes that yet (TD-57, TD-59). With no pin
			// the rule is skipped, which looks the same as a pipeline that does not exist.
			if strings.EqualFold(cmp.Or(t.Project, pl.Project), pl.Project) && strings.EqualFold(pl.Project, run.Project) {
				pins[t.Alias] = run.ID
			}
		}
		if len(pins) == 0 {
			continue
		}
		req := Request{Pipeline: pl, Reason: "ResourceTrigger", Pipelines: pins}
		if pl.RepositoryID == src.RepositoryID {
			req.Branch, req.SHA = run.SourceBranch, run.SourceSHA
		}
		errs = append(errs, w.startWithFile(ctx, e, req))
	}
	return errors.Join(errs...)
}

// stagesMet reports whether each stage that names lists ended Succeeded or SucceededWithIssues
// among a run's stages (R39). Stage names compare without case.
func stagesMet(names []string, stages []store.RunStage) bool {
	for _, n := range names {
		i := slices.IndexFunc(stages, func(s store.RunStage) bool { return strings.EqualFold(s.Name, n) })
		if i < 0 || stages[i].Result == nil || !protocol.Passed(*stages[i].Result) {
			return false
		}
	}
	return true
}

// startWithFile starts the run req asks for when the pipeline's file exists at the commit it
// builds: req.SHA, or for "" the head of its branch, which a missing branch lacks too (R27).
func (w *Worker) startWithFile(ctx context.Context, e store.TriggerEvent, req Request) error {
	if !req.Pipeline.Enabled {
		return nil // a disabled pipeline ignores pipeline triggers
	}
	m, err := w.mirror(ctx, req.Pipeline.RepositoryID)
	if err != nil {
		return err
	}
	if req.SHA == "" {
		if err := m.Fetch(ctx); err != nil {
			return w.unreachable(ctx, e, err, req)
		}
		heads, err := m.Branches(ctx)
		if req.SHA = heads[withBranch(req).Branch]; err != nil || req.SHA == "" {
			return err
		}
	} else if err := m.EnsureCommit(ctx, req.SHA, nil); err != nil {
		return w.unreachable(ctx, e, err, req)
	}
	if _, _, found, err := readTriggers(ctx, m, req.Pipeline, req.SHA); err != nil || !found {
		return err
	}
	return w.start(ctx, e, req, nil, nil)
}
