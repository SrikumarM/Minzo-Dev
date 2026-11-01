// SPDX-License-Identifier: Apache-2.0

package retention

import (
	"context"
	"log/slog"
	"time"

	"github.com/batikair/pipelines/internal/server/objects"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ArtifactOptions are the artifact pruner's settings.
type ArtifactOptions struct {
	// Days is how long a finished run's artifacts are kept; 0 keeps them for ever.
	Days int
	// Keep is how many newest selectable Succeeded runs of each pipeline keep their artifacts.
	Keep int
	// Tick is the time between passes [24 h].
	Tick time.Duration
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
	return &ArtifactPruner{pool: pool, objects: st, log: log, o: o}
}

// Run passes at once, then every tick, until ctx ends.
func (p *ArtifactPruner) Run(ctx context.Context) {
	t := time.NewTicker(p.o.Tick)
	defer t.Stop()
	for {
		if err := p.Pass(ctx); err != nil && ctx.Err() == nil {
			p.log.Error("artifact retention pass", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// pageSize is the rows one query of a pass reads.
const pageSize = 1000

// shortcut: Days and Keep are the global CI_ARTIFACT_* settings, not per project, move them into retention_policies when a project needs its own (TD-251)
// cacheDays is how long a cache entry is kept after its save when no retention policy says (R14, ADR 0037).
const cacheDays = 7

// Pass prunes the artifacts of every expired run that is not kept, each run in its own transaction
// under its row lock, when Days is not 0. It deletes the cache entries saved more than cacheDays
// ago, or as the policy says, and the least recently used entries beyond a cache size cap. Then it sweeps every deletion mark that is due, whatever Days says. A run or an object it
// fails on is left for the next pass.
func (p *ArtifactPruner) Pass(ctx context.Context) error {
	var pruned int
	if p.o.Days > 0 {
		var after int64
		for {
			ids, err := store.PruneCandidates(ctx, p.pool, p.o.Days, p.o.Keep, after, pageSize)
			if err != nil {
				return err
			}
			for _, id := range ids {
				err := store.InTx(ctx, p.pool, func(tx pgx.Tx) error {
					if _, err := store.LockRun(ctx, tx, id); err != nil {
						return err
					}
					keys, err := store.PruneRun(ctx, tx, id)
					pruned += len(keys)
					return err
				})
				if err != nil {
					return err
				}
			}
			if len(ids) < pageSize {
				break
			}
			after = ids[len(ids)-1]
		}
	}
	expired, err := store.ExpireCache(ctx, p.pool, cacheDays)
	if err != nil {
		return err
	}
	evicted, err := store.EvictCache(ctx, p.pool)
	if err != nil {
		return err
	}
	expired += evicted
	deleted, failed, err := sweepDue(ctx, p.pool, p.objects, p.log)
	if err != nil {
		return err
	}
	if pruned > 0 || expired > 0 || deleted > 0 || failed > 0 {
		p.log.Info("artifact retention", "pruned", pruned, "cacheExpired", expired, "swept", deleted, "failed", failed)
	}
	return nil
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
