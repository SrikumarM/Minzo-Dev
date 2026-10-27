// SPDX-License-Identifier: Apache-2.0

// Package scheduler carries each run from queued to one result (ADR 0015). The leader reconciles
// one run at a time: a transaction under the run's row lock reads the run, its stages, job
// instances and dispatches, decides the next actions from those rows and the database clock,
// writes them, and recomputes the run's git status. A reconcile repeated by a new leader finds the
// work done, so no step happens twice.
package scheduler

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/server/secrets"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/tasks"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Options are the scheduler's settings. The zero values take the defaults in brackets.
type Options struct {
	// Tick is the time between sweeps of the runs store.TickRunIDs returns [2 s] (KTD3).
	Tick time.Duration
	// Recompute recomputes, in tx, the git status of pipelineID on commit sha. Nil reports no
	// status. Serve wires gitprovider.Recompute.
	Recompute func(ctx context.Context, tx pgx.Tx, pipelineID int64, sha string) error
	// StatusWake, when set, is called after a transaction that recomputed a git status commits,
	// so the status workers of this replica post it without waiting for their poll (KTD16).
	StatusWake func()
	// Tasks is the task catalogue, from (*compiler.Compiler).Tasks().
	Tasks *tasks.Catalog
	// PublicURL is the server's public URL, for the links in job messages.
	PublicURL string
	// Sealer opens the auth of the generic connections pool: server HttpRequest@1 steps name.
	Sealer *secrets.Sealer
}

// Scheduler reconciles runs on the leader. Use a new one for each leader term.
type Scheduler struct {
	db  *pgxpool.Pool
	log *slog.Logger
	o   Options

	mu    sync.Mutex
	plans map[int64]*plan.Plan // decoded Plans by run id, dropped when the run completes
	woken map[int64]bool       // runs notified since the loop last looked
	all   bool                 // the loop next sweeps every active run: the listener (re)connected
	wake  chan struct{}

	httpq    chan httpCall    // HttpRequest@1 attempts for the worker pool (httpworker.go)
	inflight map[httpKey]bool // attempts handed to the pool and not yet done, this term
	// dropped holds the attempts the full queue dropped, with their runs: a worker's completion
	// wakes those runs, so their next reconcile sends the attempt again (KTD10).
	// shortcut: flags of runs that end while dropped stay until the leader term ends and each completion wakes every flagged run, prune flags at run completion and wake only flagged runs that fit the free room once queue drops are routine (TD-102)
	dropped map[httpKey]int64

	// fault, when set, is called in each reconcile after the run lock; tests fail reconciles with it.
	fault func(run int64) error
}

// New returns a scheduler over db.
func New(db *pgxpool.Pool, log *slog.Logger, o Options) *Scheduler {
	if o.Tick == 0 {
		o.Tick = 2 * time.Second
	}
	return &Scheduler{db: db, log: log, o: o, plans: map[int64]*plan.Plan{}, woken: map[int64]bool{},
		wake: make(chan struct{}, 1), httpq: make(chan httpCall, httpWorkers), inflight: map[httpKey]bool{},
		dropped: map[httpKey]int64{}}
}

// Run reconciles runs, one at a time, until ctx ends: each run a ci_run notification names, every
// active run once the listener has (re)connected, and on each tick the runs store.TickRunIDs
// returns. Its pool of HttpRequest@1 workers runs until ctx ends too.
func (s *Scheduler) Run(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() { s.listen(ctx) })
	for range httpWorkers {
		wg.Go(func() { s.httpWorker(ctx) })
	}
	t := time.NewTicker(s.o.Tick)
	defer t.Stop()
	for {
		var ids []int64
		var err error
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
			ids, err = s.takeWoken(ctx)
		case <-t.C:
			s.mu.Lock()
			retry := s.all // a full sweep that failed runs again on the tick, not on the next wake
			s.mu.Unlock()
			if retry {
				ids, err = s.takeWoken(ctx)
			} else {
				ids, err = store.TickRunIDs(ctx, s.db)
			}
		}
		if err != nil && ctx.Err() == nil {
			s.log.Error("scheduler sweep", "err", err)
		}
		for _, id := range ids {
			if err := s.Reconcile(ctx, id); err != nil && ctx.Err() == nil {
				s.log.Error("reconcile", "run", id, "err", err)
			}
			if ctx.Err() != nil {
				return
			}
		}
	}
}

// notify records that run id needs a reconcile, or with all that every active run does, and wakes
// the loop.
func (s *Scheduler) notify(id int64, all bool) {
	s.mu.Lock()
	if all {
		s.all = true
	} else {
		s.woken[id] = true
	}
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default: // already woken
	}
}

// takeWoken returns the runs notified since the last call, with every active run when a full
// sweep is due.
func (s *Scheduler) takeWoken(ctx context.Context) ([]int64, error) {
	s.mu.Lock()
	all, woken := s.all, s.woken
	s.all, s.woken = false, map[int64]bool{}
	s.mu.Unlock()
	if all {
		active, err := store.ActiveRunIDs(ctx, s.db)
		if err != nil {
			s.mu.Lock()
			s.all = true // the next wake or tick sweeps again
			s.mu.Unlock()
			return slices.Sorted(maps.Keys(woken)), err
		}
		for _, id := range active {
			woken[id] = true
		}
	}
	return slices.Sorted(maps.Keys(woken)), nil
}
