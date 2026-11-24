// SPDX-License-Identifier: Apache-2.0

package retention

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/server/objects"
	"minzo.dev/minzo/internal/server/store"
)

// RunOptions are the run pruner's settings. The zero values take the defaults in brackets.
type RunOptions struct {
	// Tick is the time between passes [1 h]; a pass that hit PassRuns runs again after Backlog.
	Tick time.Duration
	// Backlog is the wait after a pass that stopped at its cap [1 min].
	Backlog time.Duration
	// PassRuns is the most runs one pass deletes [2,000].
	PassRuns int
	// Batch is how many runs one transaction deletes [20].
	Batch int
	// Pause is the wait between two transactions, so the pass leaves the database to the scheduler [100 ms].
	Pause time.Duration
}

// RunPruner deletes the finished runs the retention policy (ADR 0037) no longer keeps, through the
// delete path of the run delete route, and then sweeps the objects that deletion queued. Only the
// leader runs it.
type RunPruner struct {
	pool    *pgxpool.Pool
	objects objects.Store
	log     *slog.Logger
	o       RunOptions
}

// NewRunPruner returns a pruner over pool and the bucket.
func NewRunPruner(pool *pgxpool.Pool, st objects.Store, log *slog.Logger, o RunOptions) *RunPruner {
	if o.Tick == 0 {
		o.Tick = time.Hour
	}
	if o.Backlog == 0 {
		o.Backlog = time.Minute
	}
	if o.PassRuns == 0 {
		o.PassRuns = 2000
	}
	if o.Batch == 0 {
		o.Batch = 20
	}
	if o.Pause == 0 {
		o.Pause = 100 * time.Millisecond
	}
	return &RunPruner{pool: pool, objects: st, log: log, o: o}
}

// Run passes at once, then every tick, until ctx ends.
func (p *RunPruner) Run(ctx context.Context) {
	for {
		wait := p.o.Tick
		n, err := p.Pass(ctx)
		if err != nil && ctx.Err() == nil {
			p.log.Error("run retention pass", "err", err)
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

// Pass deletes up to PassRuns candidate runs of the policy, Batch runs to a short transaction that
// locks each run, applies the run delete guard again, and audits each deletion as the run delete
// route does, with no actor. A run that became guarded since the query is skipped. It returns how
// many runs it deleted.
func (p *RunPruner) Pass(ctx context.Context) (int, error) {
	deleted, skipped, bytes, err := p.prune(ctx)
	if deleted > 0 || skipped > 0 {
		p.log.Info("run retention", "deleted", deleted, "skipped", skipped, "artifactBytes", bytes)
	}
	if deleted > 0 {
		// The pass summary; each deletion has its own run.delete row.
		if aerr := store.Audit(context.WithoutCancel(ctx), p.pool, store.Event{Action: "retention.pass", TargetType: "retention", TargetID: "runs",
			Data: map[string]any{"deleted": deleted, "skipped": skipped, "artifactBytes": bytes}}); aerr != nil {
			p.log.Error("audit retention.pass", "err", aerr)
		}
	}
	if err != nil {
		return deleted, err
	}
	// Marks come due a grace after the delete, so this sweep takes those of earlier passes.
	_, _, err = sweepDue(ctx, p.pool, p.objects, p.log)
	return deleted, err
}

// prune deletes the candidate runs and returns the runs deleted, the runs skipped because they were
// guarded again by the time they were locked, and the artifact bytes deleted.
func (p *RunPruner) prune(ctx context.Context) (deleted, skipped int, bytes int64, err error) {
	on, err := store.RetentionActive(ctx, p.pool)
	if err != nil || !on {
		return 0, 0, 0, err
	}
	var after int64
	for deleted+skipped < p.o.PassRuns {
		limit := min(pageSize, p.o.PassRuns-deleted-skipped)
		ids, err := store.RetentionCandidates(ctx, p.pool, store.RetentionScope{}, after, limit)
		if err != nil {
			return deleted, skipped, bytes, err
		}
		if len(ids) == 0 {
			break
		}
		after = ids[len(ids)-1]
		for rest := ids; len(rest) > 0; {
			n := min(p.o.Batch, len(rest))
			d, b, err := p.deleteBatch(ctx, rest[:n])
			deleted, skipped, bytes = deleted+d, skipped+n-d, bytes+b
			if err != nil {
				return deleted, skipped, bytes, err
			}
			rest = rest[n:]
			select {
			case <-ctx.Done():
				return deleted, skipped, bytes, ctx.Err()
			case <-time.After(p.o.Pause):
			}
		}
		if len(ids) < limit {
			break
		}
	}
	return deleted, skipped, bytes, nil
}

// deleteBatch deletes those of ids the run delete guard still allows, in one transaction, and
// returns how many it deleted and how many artifact bytes they held. A run another transaction
// holds for more than a few seconds ends the batch with an error; the next pass tries again.
func (p *RunPruner) deleteBatch(ctx context.Context, ids []int64) (int, int64, error) {
	var deleted int
	var bytes int64
	err := store.InTx(ctx, p.pool, func(tx pgx.Tx) error {
		deleted, bytes = 0, 0
		if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '5s'"); err != nil {
			return err
		}
		// shortcut: the log lines of the batch go with the delete cascade in this transaction, add chunked DeleteLogChunk calls before it when a batch is slow (TD-250)
		var gone []int64
		audit := map[int64]map[string]any{}
		for _, id := range ids {
			r, err := store.LockRun(ctx, tx, id)
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			// shortcut: RunDeletionOf reads each run of the batch with three queries, hoist it into one set-based read that keeps downstreamActive's per-run pinner rule (which the under-lock re-check relies on) when a retention pass is slow (TD-294)
			d, err := store.RunDeletionOf(ctx, tx, id)
			if err != nil {
				return err
			}
			if d.Blocked() || d.Current() {
				continue
			}
			envs := []string{}
			for _, e := range d.Deployments {
				envs = append(envs, e.Environment)
			}
			gone = append(gone, id)
			bytes += d.ArtifactBytes
			audit[id] = map[string]any{"project": r.Project, "pipeline": r.Pipeline, "number": r.Number, "buildNumber": r.BuildNumber,
				"artifacts": d.Artifacts, "artifactBytes": d.ArtifactBytes, "environments": envs, "downstreamRuns": len(d.Downstream), "by": "retention"}
		}
		if err := store.DeleteRuns(ctx, tx, gone); err != nil {
			return err
		}
		for _, id := range gone {
			if err := store.Audit(ctx, tx, store.Event{Action: "run.delete", TargetType: "run", TargetID: itoa(id), Data: audit[id]}); err != nil {
				return err
			}
		}
		deleted = len(gone)
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	return deleted, bytes, nil
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
