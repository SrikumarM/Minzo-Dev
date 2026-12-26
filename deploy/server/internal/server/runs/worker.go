// SPDX-License-Identifier: Apache-2.0

package runs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/pipeline/diag"
	"minzo.dev/minzo/internal/pipeline/schema"
	"minzo.dev/minzo/internal/pipeline/ytree"
	"minzo.dev/minzo/internal/server/compiler"
	"minzo.dev/minzo/internal/server/cronrunner"
	"minzo.dev/minzo/internal/server/gitprovider"
	"minzo.dev/minzo/internal/server/store"
)

const (
	// maxAttempts is how often an event other than a check is tried before it is given up; a
	// repository still out of reach then gives each pipeline it concerns a failed run (KTD10).
	maxAttempts = 10
	// maxRetry caps the wait between attempts; a check waits that long until the host answers.
	maxRetry = 5 * time.Minute
)

// Options are the trigger queue workers' settings. The zero values take the defaults in brackets.
type Options struct {
	// Workers is how many events this replica handles at once [2] (KTD3).
	Workers int
	// Lease is how long a claimed event stays with this replica; a worker renews it while it
	// works [2 min].
	Lease time.Duration
	// Idle is the wait before an idle worker looks for an event again, unless woken first [1 s].
	Idle time.Duration
	// Retry is the wait before a failed event's second attempt; it doubles with each attempt up to
	// 5 min [10 s].
	Retry time.Duration
}

// Worker turns trigger events into runs on one replica (KTD10). Every replica claims from the same
// queue, and a run is unique per event, pipeline and branch, so an event handled twice makes
// nothing twice.
type Worker struct {
	db   *pgxpool.Pool
	c    *Creator
	log  *slog.Logger
	o    Options
	wake chan struct{}
	// created, when set, is called in a run's transaction after the run is inserted; tests use it to
	// hold the transaction open or to stop a worker half way.
	created func(store.Run)
}

// NewWorker returns the trigger queue worker of a replica. c compiles the runs; its mirrors and
// sealer also serve the worker's own git work.
func NewWorker(db *pgxpool.Pool, c *Creator, log *slog.Logger, o Options) *Worker {
	if o.Workers == 0 {
		o.Workers = 2
	}
	if o.Lease == 0 {
		o.Lease = 2 * time.Minute
	}
	if o.Idle == 0 {
		o.Idle = time.Second
	}
	if o.Retry == 0 {
		o.Retry = 10 * time.Second
	}
	return &Worker{db: db, c: c, log: log, o: o, wake: make(chan struct{}, 1)}
}

// Run handles events with o.Workers loops until ctx ends, and returns when every loop has. A loop
// that finds no event looks again after o.Idle, or at once when woken.
func (w *Worker) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for range w.o.Workers {
		wg.Go(func() {
			for ctx.Err() == nil {
				worked, err := w.once(ctx)
				if err != nil && ctx.Err() == nil {
					w.log.Error("trigger queue", "err", err)
				}
				if worked && err == nil {
					continue
				}
				select {
				case <-ctx.Done():
				case <-w.wake:
				case <-time.After(w.o.Idle):
				}
			}
		})
	}
	wg.Wait()
}

// Wake wakes an idle loop of this replica. Webhooks and polls call it after they queue an event.
// It never blocks.
func (w *Worker) Wake() {
	select {
	case w.wake <- struct{}{}:
	default: // already woken
	}
}

// once claims one event and handles it under a renewed lease. It reports whether there was one. A
// failed event is tried again later, waiting longer after each attempt: a check until the host
// answers, any other kind until maxAttempts, after which it is kept with its error. The claim counts
// the attempt before the work, so an event whose handling stops the server, which no attempt then
// records, is given up once its attempts pass maxAttempts; a check counts only such attempts past
// its sixth (store.RetryEvent).
func (w *Worker) once(ctx context.Context) (bool, error) {
	e, err := store.ClaimEvent(ctx, w.db, w.o.Lease)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if e.Attempts > maxAttempts {
		w.log.Error("trigger event given up: its last attempts did not finish", "id", e.ID, "kind", e.Kind, "attempts", e.Attempts)
		return true, store.CompleteEvent(ctx, w.db, e.ID, fmt.Sprintf("given up after %d attempts that did not finish", e.Attempts))
	}
	stop := w.renew(ctx, e.ID)
	err = w.safeHandle(ctx, e)
	stop()
	switch {
	case err == nil:
		return true, store.CompleteEvent(ctx, w.db, e.ID, "")
	case ctx.Err() != nil:
		return true, nil // the lease runs out and another worker takes the event
	case e.Kind != "check" && e.Attempts >= maxAttempts:
		w.log.Error("trigger event given up", "id", e.ID, "kind", e.Kind, "attempts", e.Attempts, "err", err)
		return true, store.CompleteEvent(ctx, w.db, e.ID, err.Error())
	}
	wait := min(w.o.Retry<<min(e.Attempts-1, 10), maxRetry)
	w.log.Warn("trigger event failed; retrying", "id", e.ID, "kind", e.Kind, "attempt", e.Attempts, "in", wait, "err", err)
	return true, store.RetryEvent(ctx, w.db, e.ID, wait, err.Error())
}

// renew keeps event id claimed until the returned stop is called.
func (w *Worker) renew(ctx context.Context, id int64) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(w.o.Lease / 3)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if err := store.RenewEvent(ctx, w.db, id, w.o.Lease); err != nil && ctx.Err() == nil {
					w.log.Warn("trigger event lease not renewed", "id", id, "err", err)
				}
			}
		}
	}()
	return func() { cancel(); <-done }
}

// safeHandle is handle with a panic turned into the event's error, so one event cannot stop the
// server.
func (w *Worker) safeHandle(ctx context.Context, e store.TriggerEvent) (err error) {
	defer func() {
		if p := recover(); p != nil {
			w.log.Error("trigger event handler panicked", "id", e.ID, "kind", e.Kind, "panic", p, "stack", string(debug.Stack()))
			err = fmt.Errorf("the handler panicked: %v", p)
		}
	}()
	return w.handle(ctx, e)
}

// handle does the work of event e (KTD10).
func (w *Worker) handle(ctx context.Context, e store.TriggerEvent) error {
	switch e.Kind {
	case "check":
		return w.check(ctx, e)
	case "refresh":
		pl, err := store.PipelineByID(ctx, w.db, e.PipelineID)
		if err != nil {
			return err
		}
		if err = w.refresh(ctx, pl); err != nil && e.Attempts >= maxAttempts {
			// The rules stay, and the pipeline shows why they were not read (R8).
			prev, perr := store.RulesOf(ctx, w.db, pl.ID)
			if perr != nil {
				return perr
			}
			return store.SetRulesError(ctx, w.db, pl.ID, prev.SHA, err.Error())
		}
		return err
	case "ref":
		return w.ref(ctx, e)
	case "schedule":
		return w.schedule(ctx, e)
	case "run_finished", "run_waiting":
		return w.finished(ctx, e)
	}
	return fmt.Errorf("unknown trigger event kind %q", e.Kind)
}

// check resolves a check event: it records what the host holds now for the ref (KTD9). The change
// it records is a ref event that the queue handles next.
func (w *Worker) check(ctx context.Context, e store.TriggerEvent) error {
	var c gitprovider.Change
	if err := json.Unmarshal(e.Payload, &c); err != nil {
		return err
	}
	m, err := w.mirror(ctx, e.RepositoryID)
	if err != nil {
		return err
	}
	_, err = gitprovider.Check(ctx, w.db, m, e.RepositoryID, c)
	return err
}

// ref matches a recorded change against every pipeline it concerns (R21, R22, R27): those on the
// changed repository, by the trigger or pr rules of their file at the changed commit, and those
// whose default-branch rules hold a repository trigger on it.
func (w *Worker) ref(ctx context.Context, e store.TriggerEvent) error {
	var ev gitprovider.RefEvent
	if err := json.Unmarshal(e.Payload, &ev); err != nil {
		return err
	}
	c := ev.Change
	if c.Closed {
		return w.closed(ctx, e.RepositoryID, c.Pull.Number) // a closed or merged pull request starts no run (R27)
	}
	if c.Deleted {
		return nil // a deleted branch or tag starts no run (R27)
	}
	pls, err := store.PipelinesForRepository(ctx, w.db, e.RepositoryID)
	if err != nil || len(pls) == 0 {
		return err
	}
	m, err := w.mirror(ctx, e.RepositoryID)
	if err != nil {
		return err
	}
	sha, pull, reason := c.After, (*gitprovider.PullRequest)(nil), "IndividualCI"
	if c.Kind == gitprovider.ChangePull {
		sha, pull, reason = c.Pull.Head, &c.Pull, "PullRequest"
	}
	if err = m.EnsureCommit(ctx, sha, pull); err == nil && c.Kind == gitprovider.ChangeTag {
		sha, err = m.RevParse(ctx, sha) // an annotated tag's target is a tag object: build its commit (KTD9)
	}
	if err != nil {
		var reqs []Request
		for _, pl := range pls {
			if pl.RepositoryID == e.RepositoryID {
				reqs = append(reqs, Request{Pipeline: pl, Reason: reason, Branch: c.Ref, SHA: sha, PullRequest: pull})
			} else if pull == nil {
				// A trigger that takes the ref fails; its path filter needs the commit, so it is not read.
				rts, err := w.repoTriggers(ctx, pl, e.RepositoryID, c.Ref)
				if err != nil {
					return err
				}
				if len(rts) > 0 {
					reqs = append(reqs, Request{Pipeline: pl, Reason: "ResourceTrigger"})
				}
			}
		}
		return w.unreachable(ctx, e, err, reqs...)
	}
	var errs []error
	for _, pl := range pls {
		if pl.RepositoryID == e.RepositoryID {
			errs = append(errs, w.own(ctx, e, pl, m, ev, sha))
		} else if pull == nil { // resource triggers ignore pull requests (KTD12)
			errs = append(errs, w.resource(ctx, e, pl, m, c, sha))
		}
	}
	return errors.Join(errs...)
}

// own matches a change of pipeline pl's own repository, at commit sha, against the trigger or pr
// rules of its file at that commit (R21, R23, R24, KTD12), and starts its IndividualCI or
// PullRequest run; a pull request its path filters exclude gets the neutral pass instead (R31). A
// push to the default branch first refreshes the pipeline's rules (R8).
func (w *Worker) own(ctx context.Context, e store.TriggerEvent, pl store.Pipeline, m *gitprovider.Mirror, ev gitprovider.RefEvent, sha string) error {
	c := ev.Change
	if c.Kind == gitprovider.ChangeBranch && c.Ref == compiler.FullRef(pl.DefaultBranch) {
		if err := w.refresh(ctx, pl); err != nil {
			return err
		}
	}
	trig, _, found, err := readTriggers(ctx, m, pl, sha)
	if err != nil || !found {
		return err // a commit without the pipeline file starts no run (R27)
	}
	req := Request{Pipeline: pl, Reason: "IndividualCI", Branch: c.Ref, SHA: sha}
	t, from, base := trig.Trigger, c.Before, compiler.FullRef(pl.DefaultBranch)
	if c.Kind == gitprovider.ChangePull {
		req.Reason, req.PullRequest = "PullRequest", &c.Pull
		// A pull request's paths are its whole diff (docs/git-hosts.md section 3.4).
		t, from, base = trig.PR, "", c.Pull.Target
		if !pullStarts(t, ev) {
			return nil
		}
		req.noAutoCancel = t != nil && !t.AutoCancel
	} else if !compiler.MatchRef(t, c.Ref) {
		return nil
	}
	var skip func(store.DB) (bool, error)
	if t != nil {
		ok, err := pathsMatch(ctx, m, t.Paths, from, sha, base)
		if err != nil || !ok && req.PullRequest == nil {
			return err
		}
		// A fork's filters come from its own head, which could exclude its diff to post a pass
		// without review, so a fork always gets a run that waits for authorization (R26).
		if !ok && !c.Pull.Fork {
			return w.neutral(ctx, pl.ID, c.Pull.Number, sha)
		}
		if t.Batch && c.Kind == gitprovider.ChangeBranch {
			// The branch's unfinished CI run, when it finishes, starts the batch (finished.go).
			skip = func(db store.DB) (bool, error) { return store.HasUnfinishedCIRun(ctx, db, pl.ID, c.Ref) }
		}
	}
	return w.start(ctx, e, req, skip, nil)
}

// neutral gives pull request number the neutral pass of pipeline on commit sha, whose changed paths
// the pr path filters exclude, and recomputes the commit's status; no run is created (R31).
func (w *Worker) neutral(ctx context.Context, pipeline int64, number int, sha string) error {
	return store.InTx(ctx, w.db, func(tx pgx.Tx) error {
		if err := store.UpsertNeutralPass(ctx, tx, pipeline, number, sha); err != nil {
			return err
		}
		return gitprovider.Recompute(ctx, tx, w.c.PublicURL, pipeline, sha)
	})
}

// closed requests the cancel of the unfinished runs of closed or merged pull request number, in
// every pipeline on repository repo, whose own pr.autoCancel is on (R29, KTD17).
func (w *Worker) closed(ctx context.Context, repo int64, number int) error {
	pls, err := store.PipelinesForRepository(ctx, w.db, repo)
	if err != nil {
		return err
	}
	return store.InTx(ctx, w.db, func(tx pgx.Tx) error {
		for _, pl := range pls {
			// A pipeline that only triggers on repo builds the pull requests of its own repository.
			if pl.RepositoryID != repo {
				continue
			}
			if err := cancelPullRuns(ctx, tx, pl.ID, number, 0); err != nil {
				return err
			}
		}
		return nil
	})
}

// pullStarts reports whether a pull request change starts a run under pr rule t (R23, KTD12): a new
// pull request, head or target branch, or a reopen, onto a target t includes, unless it is a draft
// and t skips drafts. A change of only the draft flag starts one when the pull request becomes ready
// and t skips drafts, because only then was its head not built.
func pullStarts(t *schema.Trigger, ev gitprovider.RefEvent) bool {
	pr, old := ev.Change.Pull, ev.Old
	drafts := t == nil || t.Drafts
	if pr.Draft && !drafts || !compiler.MatchRef(t, pr.Target) {
		return false
	}
	if old.UpdatedAt != nil && !old.Deleted && old.SHA == pr.Head && old.Target == pr.Target {
		return !pr.Draft && !drafts
	}
	return true
}

// resource starts a ResourceTrigger run of pipeline pl when a repository trigger of its
// default-branch rules matches the change of the event's repository at commit sha (R22, KTD12): its
// own repository at the default-branch head, and every matching alias at the change.
func (w *Worker) resource(ctx context.Context, e store.TriggerEvent, pl store.Pipeline, m *gitprovider.Mirror, c gitprovider.Change, sha string) error {
	rts, err := w.repoTriggers(ctx, pl, e.RepositoryID, c.Ref)
	if err != nil {
		return err
	}
	pins := map[string]Override{}
	for _, rt := range rts {
		// shortcut: a new branch or a force push of a resource repository matches every path filter,
		// because the server does not know that repository's default branch to take a merge base
		// with; read the host's HEAD when path-filtered resource triggers start too many runs (TD-45).
		ok, err := pathsMatch(ctx, m, rt.Trigger.Paths, c.Before, sha, "")
		if err != nil {
			return err
		}
		if ok {
			pins[rt.Alias] = Override{Ref: c.Ref, SHA: sha}
		}
	}
	if len(pins) == 0 {
		return nil
	}
	return w.start(ctx, e, Request{Pipeline: pl, Reason: "ResourceTrigger", Repositories: pins}, nil, nil)
}

// repoTriggers returns the repository triggers of pipeline pl's default-branch rules on repository
// repo whose branch or tag filter takes ref.
func (w *Worker) repoTriggers(ctx context.Context, pl store.Pipeline, repo int64, ref string) ([]repoRule, error) {
	sr, err := store.RulesOf(ctx, w.db, pl.ID)
	if err != nil {
		return nil, err
	}
	r, err := decodeRules(sr.Rules)
	if err != nil {
		return nil, err
	}
	var out []repoRule
	for _, rt := range r.Repositories {
		if rt.RepositoryID == repo && compiler.MatchRef(rt.Trigger, ref) {
			out = append(out, rt)
		}
	}
	return out, nil
}

// schedule starts the runs of a schedule firing (R26, KTD15): one per branch its filter selects, by
// default the default branch.
func (w *Worker) schedule(ctx context.Context, e store.TriggerEvent) error {
	var ev cronrunner.Event
	if err := json.Unmarshal(e.Payload, &ev); err != nil {
		return err
	}
	pl, err := store.PipelineByID(ctx, w.db, e.PipelineID)
	if err != nil || !pl.Enabled {
		return err // a disabled pipeline's firing is ignored, not replayed on resume
	}
	m, err := w.mirror(ctx, pl.RepositoryID)
	if err != nil {
		return err
	}
	if err := m.Fetch(ctx); err != nil {
		return w.unreachable(ctx, e, err, Request{Pipeline: pl, Reason: "Schedule"})
	}
	heads, err := m.Branches(ctx)
	if err != nil {
		return err
	}
	f := ev.Schedule.Branches
	if len(f.Include) == 0 {
		f.Include = []string{pl.DefaultBranch}
	}
	var errs []error
	for _, branch := range slices.Sorted(maps.Keys(heads)) {
		if compiler.MatchBranch(f, branch) {
			errs = append(errs, w.fire(ctx, e, pl, m, ev, branch, heads[branch]))
		}
	}
	return errors.Join(errs...)
}

// fire starts the run of schedule firing ev on branch, whose head is sha, unless always: false
// finds that head already built by the schedule, or batch: true finds the schedule's last run
// there unfinished. The run records itself as the schedule's last on the branch.
func (w *Worker) fire(ctx context.Context, e store.TriggerEvent, pl store.Pipeline, m *gitprovider.Mirror, ev cronrunner.Event, branch, sha string) error {
	s := ev.Schedule
	skip := func(db store.DB) (bool, error) {
		st, err := store.ScheduleStateOf(ctx, db, pl.ID, ev.Key, branch)
		return !s.Always && st.LastSHA == sha || s.Batch && st.LastRunID != 0 && !st.LastRunFinished, err
	}
	// The check runs again under the pipeline lock; this one saves a compile.
	if skipped, err := skip(w.db); err != nil || skipped {
		return err
	}
	if _, _, found, err := readTriggers(ctx, m, pl, sha); err != nil || !found {
		return err
	}
	return w.start(ctx, e, Request{Pipeline: pl, Reason: "Schedule", Branch: branch, SHA: sha}, skip,
		func(tx pgx.Tx, run store.Run) error {
			return store.SetScheduleState(ctx, tx, pl.ID, ev.Key, branch, sha, run.ID)
		})
}

// start prepares the run req asks for as event e's and stores it with create. When the host cannot
// give the pipeline's commit, the event fails for a retry; after its last attempt the run is a
// failed run that names the error (KTD10).
func (w *Worker) start(ctx context.Context, e store.TriggerEvent, req Request, skip func(store.DB) (bool, error), after func(pgx.Tx, store.Run) error) error {
	if !req.Pipeline.Enabled {
		return nil // a disabled pipeline ignores its triggers; create checks again under the lock
	}
	req.TriggerEventID = e.ID
	p, err := w.c.Prepare(ctx, req)
	if errors.Is(err, ErrHost) && e.Attempts >= maxAttempts {
		p, err = w.c.Failed(req, err), nil
	}
	if err != nil {
		return err
	}
	return w.create(ctx, p, skip, after)
}

// create stores p in a transaction of its own (KTD13). Under the pipeline's row lock, skip, when not
// nil, may decline the run; after runs in the run's transaction. A run the event already made is
// not made again.
func (w *Worker) create(ctx context.Context, p *Prepared, skip func(store.DB) (bool, error), after func(pgx.Tx, store.Run) error) error {
	err := store.InTx(ctx, w.db, func(tx pgx.Tx) error {
		if _, err := store.LockPipeline(ctx, tx, p.Pipeline.ID); err != nil {
			return err
		}
		if skip != nil {
			if skipped, err := skip(tx); err != nil || skipped {
				return err
			}
		}
		run, err := Create(ctx, tx, p)
		if err == nil && after != nil {
			err = after(tx, run)
		}
		if err == nil && w.created != nil {
			w.created(run)
		}
		return err
	})
	if errors.Is(err, store.ErrConflict) || errors.Is(err, store.ErrPipelineDisabled) {
		return nil // made already, or the pipeline was disabled meanwhile: the trigger is ignored
	}
	return err
}

// unreachable handles event e whose own repository could not be fetched: the event fails for a
// retry, and after its last attempt each of reqs becomes a failed run that names the error, so
// nothing is dropped silently (KTD10).
func (w *Worker) unreachable(ctx context.Context, e store.TriggerEvent, err error, reqs ...Request) error {
	err = fmt.Errorf("%w: %w", ErrHost, err)
	if e.Attempts < maxAttempts {
		return err
	}
	var errs []error
	for _, req := range reqs {
		req.TriggerEventID = e.ID
		errs = append(errs, w.create(ctx, w.c.Failed(req, err), nil, nil))
	}
	return errors.Join(errs...)
}

// mirror returns the mirror of repository id, reached with its connection's credentials.
func (w *Worker) mirror(ctx context.Context, id int64) (*gitprovider.Mirror, error) {
	m, _, err := gitprovider.MirrorOf(ctx, w.db, w.c.Mirrors, w.c.Sealer, id)
	return m, err
}

// readTriggers reads the trigger rules of pipeline pl's file at commit sha, with the diagnostics of
// reading them. found is false when the file does not exist there. A file that does not parse has
// no rules, so it matches like a file without trigger keys, and its run fails with the parse error
// (R28).
func readTriggers(ctx context.Context, m *gitprovider.Mirror, pl store.Pipeline, sha string) (t schema.Triggers, l *diag.List, found bool, err error) {
	l = &diag.List{}
	data, err := m.ReadFile(ctx, sha, pl.YAMLPath)
	if errors.Is(err, fs.ErrNotExist) {
		return t, l, false, nil
	}
	if err != nil {
		return t, l, false, err
	}
	if root := ytree.Parse(pl.YAMLPath, data, &ytree.Budget{}, l); root != nil {
		t = schema.ReadTriggers(root, l)
	}
	return t, l, true, nil
}

// pathsMatch reports whether the files a change touched pass path filter f (R23, docs/git-hosts.md
// section 3.4): those between from and to when to descends from from, else those since the merge
// base of to and branch base. With neither, or when that merge base is to, every path matches.
func pathsMatch(ctx context.Context, m *gitprovider.Mirror, f schema.Filter, from, to, base string) (bool, error) {
	if len(f.Include) == 0 && len(f.Exclude) == 0 {
		return true, nil
	}
	if from != "" {
		c, err := m.RevParse(ctx, from) // fails when the mirror lacks it, as after a force push
		from = ""
		if err == nil {
			mb, err := m.MergeBase(ctx, c, to)
			if err != nil {
				return false, err
			}
			if mb == c {
				from = c
			}
		}
	}
	if from == "" && base != "" {
		if b, err := m.RevParse(ctx, base); err == nil {
			if from, err = m.MergeBase(ctx, b, to); err != nil {
				return false, err
			}
		}
	}
	// A base that already holds to, as after a push of the base itself or a tag on it, tells no more
	// than none.
	if from == "" || from == to {
		return true, nil
	}
	paths, err := m.ChangedPaths(ctx, from, to)
	if err != nil {
		return false, err
	}
	return compiler.MatchPaths(f, paths), nil
}

// rules are what the worker stores in pipeline_rules.rules: the rules of a pipeline's file on its
// default branch (KTD11). The cron runner reads Schedules, in file order, invalid crons included.
type rules struct {
	cronrunner.Rules
	Repositories []repoRule
	Pipelines    []schema.PipelineTrigger
}

// repoRule is a repository trigger and the repository it names.
type repoRule struct {
	schema.RepositoryTrigger
	RepositoryID int64
}

func decodeRules(raw json.RawMessage) (rules, error) {
	var r rules
	if len(raw) == 0 {
		return r, nil
	}
	return r, json.Unmarshal(raw, &r)
}

// refresh reads the rules of pipeline pl's file at the head of its default branch (R8, KTD11): the
// commit repo_refs holds, or the mirror's head while no state is recorded. Rules already read at
// that commit stay. A branch that moves while the file is read is read again at its new head.
func (w *Worker) refresh(ctx context.Context, pl store.Pipeline) error {
	m, err := w.mirror(ctx, pl.RepositoryID)
	if err != nil {
		return err
	}
	branch := compiler.FullRef(pl.DefaultBranch)
	for {
		prev, err := store.RulesOf(ctx, w.db, pl.ID)
		if err != nil {
			return err
		}
		ref, err := store.RefByName(ctx, w.db, pl.RepositoryID, gitprovider.ChangeBranch, branch)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		known := err == nil && ref.UpdatedAt != nil
		if known && (ref.Deleted || ref.SHA == prev.SHA) {
			return nil // nothing new to read; a deleted branch has no file
		}
		sha := ref.SHA
		if known {
			err = m.EnsureCommit(ctx, sha, nil)
		} else if err = m.Fetch(ctx); err == nil {
			if sha, err = m.RevParse(ctx, branch); err != nil {
				return store.SetRulesError(ctx, w.db, pl.ID, prev.SHA, err.Error()) // the host has no such branch
			}
			if sha == prev.SHA {
				return nil
			}
		}
		if err != nil {
			return fmt.Errorf("%w: %w", ErrHost, err)
		}
		r, ids, msg, err := w.readRules(ctx, pl, m, sha)
		if err != nil {
			return err
		}
		if written, err := w.writeRules(ctx, pl, sha, r, ids, msg); err != nil || written {
			return err
		}
	}
}

// readRules reads the rules of pipeline pl's file at commit sha, and the ids of the repositories its
// repository triggers name. A missing file has no rules (KTD11). For a file whose triggers do not
// read, r is nil and msg says why, so the previous rules stay (R8). Otherwise msg reports what is
// left out of r or not run: an invalid cron (KTD15), and a repository trigger on a missing
// connection or on the pipeline's own repository (KTD12).
func (w *Worker) readRules(ctx context.Context, pl store.Pipeline, m *gitprovider.Mirror, sha string) (r *rules, ids []int64, msg string, err error) {
	t, l, found, err := readTriggers(ctx, m, pl, sha)
	if err != nil || !found {
		return &rules{}, nil, "", err
	}
	var msgs []string
	for _, d := range l.Items() {
		if d.Severity == diag.Error {
			msgs = append(msgs, d.String())
		}
	}
	if l.HasErrors() {
		return nil, nil, strings.Join(msgs, "; "), nil
	}
	r = &rules{Rules: cronrunner.Rules{Schedules: t.Schedules}, Pipelines: t.Pipelines}
	for i, s := range t.Schedules {
		if _, err := cronrunner.Parse(s.Cron); err != nil {
			msgs = append(msgs, fmt.Sprintf("%s: schedule %d: cron '%s': %v", pl.YAMLPath, i+1, s.Cron, err))
		}
	}
	for _, rt := range t.Repositories {
		var conn store.Connection
		var err error
		if rt.Endpoint != "" {
			conn, err = store.ConnectionByName(ctx, w.db, pl.Project, rt.Endpoint)
		} else {
			conn, err = store.ConnectionByID(ctx, w.db, pl.ConnectionID)
		}
		switch {
		case errors.Is(err, store.ErrNotFound) || err == nil && !gitprovider.IsGit(conn.Kind):
			msgs = append(msgs, fmt.Sprintf("%s: repository '%s': project '%s' has no git connection '%s'", pl.YAMLPath, rt.Alias, pl.Project, rt.Endpoint))
			continue
		case err != nil:
			return nil, nil, "", err
		case gitprovider.CheckRepoPath(rt.Name) != nil:
			msgs = append(msgs, fmt.Sprintf("%s: repository '%s': %v", pl.YAMLPath, rt.Alias, gitprovider.CheckRepoPath(rt.Name)))
			continue
		}
		repo, err := store.UpsertRepository(ctx, w.db, conn.ID, rt.Name)
		if err != nil {
			return nil, nil, "", err
		}
		if repo.ID == pl.RepositoryID {
			msgs = append(msgs, fmt.Sprintf("%s: warning: repository '%s' is the pipeline's own repository, so trigger and pr start its runs and this trigger is ignored", pl.YAMLPath, rt.Alias))
			continue
		}
		r.Repositories = append(r.Repositories, repoRule{RepositoryTrigger: rt, RepositoryID: repo.ID})
		ids = append(ids, repo.ID)
	}
	return r, ids, strings.Join(msgs, "; "), nil
}

// writeRules stores r, read at commit sha, as pipeline pl's rules, with msg as their error, and
// recomputes the poll set, while pl's default branch still holds sha in repo_refs (KTD11). For a
// nil r it stores only msg. It reports false, writing nothing, when the branch has moved.
func (w *Worker) writeRules(ctx context.Context, pl store.Pipeline, sha string, r *rules, ids []int64, msg string) (bool, error) {
	written := false
	err := store.InTx(ctx, w.db, func(tx pgx.Tx) error {
		ref, err := store.ShareRef(ctx, tx, pl.RepositoryID, gitprovider.ChangeBranch, compiler.FullRef(pl.DefaultBranch))
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if err == nil && ref.UpdatedAt != nil && (ref.Deleted || ref.SHA != sha) {
			return nil
		}
		if r != nil {
			if err := store.SetRules(ctx, tx, pl.ID, sha, r, ids); err != nil {
				return err
			}
		}
		if msg != "" {
			if err := store.SetRulesError(ctx, tx, pl.ID, sha, msg); err != nil {
				return err
			}
		}
		written = true
		return store.SyncPollSet(ctx, tx)
	})
	return written, err
}
