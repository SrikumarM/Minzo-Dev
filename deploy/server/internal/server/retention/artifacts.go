// SPDX-License-Identifier: Apache-2.0

package retention

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/server/objects"
	"minzo.dev/minzo/internal/server/store"
)

// ArtifactOptions are the artifact pruner's settings. The zero values take the defaults in
// brackets. The retention window and kept-runs count are not here: they are admin settings read
// from retention_settings each pass (store.ArtifactRetention), with a built-in default.
type ArtifactOptions struct {
	// Tick is the time between passes [24 h]; a pass that hit PassRuns runs again after Backlog.
	Tick time.Duration
	// Backlog is the wait after a pass that stopped at its cap [1 min].
	Backlog time.Duration
	// PassRuns is the most runs one pass prunes [2,000], so a pass cannot run unbounded.
	PassRuns int
	// Pause is the wait between two prune transactions, so the pass leaves the database to the scheduler [100 ms].
	Pause time.Duration
}

// ArtifactPruner prunes expired artifacts and deletes the objects of pruned artifacts and of
// uploads never committed (R31 to R34, KTD13).
type ArtifactPruner struct {
	pool    *pgxpool.Pool
	objects objects.Store
	log     *slog.Logger
	o       ArtifactOptions
}

// NewArtifactPruner returns a pruner over pool and the bucket.
func NewArtifactPruner(pool *pgxpool.Pool, st objects.Store, log *slog.Logger, o ArtifactOptions) *ArtifactPruner {
	if o.Tick == 0 {
		o.Tick = 24 * time.Hour
	}
	if o.Backlog == 0 {
		o.Backlog = time.Minute
	}
	if o.PassRuns == 0 {
		o.PassRuns = 2000
	}
	if o.Pause == 0 {
		o.Pause = 100 * time.Millisecond
	}
	return &ArtifactPruner{pool: pool, objects: st, log: log, o: o}
}

// Run passes at once, then every tick, until ctx ends; a pass that hit its cap runs again after
// Backlog. A ticker is not used: it would re-fire the moment a long pass returns, stacking passes
// back to back instead of pausing between them.
func (p *ArtifactPruner) Run(ctx context.Context) {
	for {
		wait := p.o.Tick
		n, err := p.Pass(ctx)
		if err != nil && ctx.Err() == nil {
			p.log.Error("artifact retention pass", "err", err)
		} else if n >= p.o.PassRuns {
			wait = p.o.Backlog
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// pageSize is the rows one query of a pass reads.
const pageSize = 1000

// shortcut: the retention window and kept-runs count are global admin settings, not per project, move them into retention_policies when a project needs its own (TD-251)
// Pass prunes the artifacts of every expired run that is not kept, each run in its own transaction
// under its row lock, when the window is not 0. It deletes the cache entries saved longer ago than
// the policy says, and the least recently used entries beyond a cache size cap. Then it sweeps every deletion mark that is due, whatever Days says. A run or an object it
// fails on is left for the next pass. It prunes at most PassRuns runs and pauses Pause between
// transactions, so one pass cannot run unbounded or hog the database from the scheduler; the
// candidates left over wait for the next tick (or Backlog, when Run drives it).
// It returns how many candidate runs it considered, so Run can tell a pass that stopped at its cap
// (and should re-fire after Backlog) from one that drained the candidates.
func (p *ArtifactPruner) Pass(ctx context.Context) (int, error) {
	var pruned, runs int
	days, keep, err := store.ArtifactRetention(ctx, p.pool)
	if err != nil {
		return 0, err
	}
	if days > 0 {
		var after int64
		for runs < p.o.PassRuns {
			limit := min(pageSize, p.o.PassRuns-runs)
			ids, err := store.PruneCandidates(ctx, p.pool, days, keep, after, limit)
			if err != nil {
				return runs, err
			}
			if len(ids) == 0 {
				break
			}
			after = ids[len(ids)-1]
			for _, id := range ids {
				marked := 0
				err := store.InTx(ctx, p.pool, func(tx pgx.Tx) error {
					if _, err := store.LockRun(ctx, tx, id); err != nil {
						return err
					}
					keys, err := store.PruneRun(ctx, tx, id)
					marked = len(keys)
					return err
				})
				if ctx.Err() != nil {
					return runs, ctx.Err()
				}
				// the run pruner may have deleted the run meanwhile; any other failure waits for the next pass
				if err != nil && !errors.Is(err, store.ErrNotFound) {
					p.log.Warn("artifact retention: run not pruned; the next pass tries again", "run", id, "err", err)
				}
				if err == nil {
					pruned += marked
				}
				runs++
				select {
				case <-ctx.Done():
					return runs, ctx.Err()
				case <-time.After(p.o.Pause):
				}
			}
			if len(ids) < limit {
				break
			}
		}
	}
	expired, err := store.ExpireCache(ctx, p.pool)
	if err != nil {
		return runs, err
	}
	evicted, err := store.EvictCache(ctx, p.pool)
	if err != nil {
		return runs, err
	}
	expired += evicted
	deleted, failed, err := sweepDue(ctx, p.pool, p.objects, p.log)
	if err != nil {
		return runs, err
	}
	if pruned > 0 || expired > 0 || deleted > 0 || failed > 0 {
		p.log.Info("artifact retention", "pruned", pruned, "cacheExpired", expired, "swept", deleted, "failed", failed)
	}
	return runs, nil
}

// sweepDue deletes the object of every deletion mark that is due, in key order, page by page. An
// object it fails on keeps its mark for the next sweep; only a cancelled ctx is an error. Both the
// artifact pruner and the run pruner end with it.
func sweepDue(ctx context.Context, pool *pgxpool.Pool, st objects.Store, log *slog.Logger) (deleted, failed int, err error) {
	after := ""
	for {
		keys, err := store.DueDeletions(ctx, pool, after, pageSize)
		if err != nil {
			return deleted, failed, err
		}
		for _, key := range keys {
			if err := store.SweepDeletion(ctx, pool, key, st.Delete); err != nil {
				if ctx.Err() != nil {
					return deleted, failed, err
				}
				log.Warn("artifact retention: object not deleted; the next pass tries again", "key", key, "err", err)
				failed++
				continue
			}
			deleted++
		}
		if len(keys) < pageSize {
			return deleted, failed, nil
		}
		after = keys[len(keys)-1]
	}
}
