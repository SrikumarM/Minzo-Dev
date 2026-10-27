// SPDX-License-Identifier: Apache-2.0

// Package retention deletes the log lines and secret variables of dispatches that finished more
// than CI_LOG_RETENTION_DAYS ago (R31, KTD16 of
// docs/plans/2026-10-22-0937-feat-agent-executor-plan.md), and prunes artifacts and deletes their
// objects (ADR 0017). Only the leader runs it.
package retention

import (
	"context"
	"log/slog"
	"time"

	"github.com/batikair/pipelines/internal/server/store"
)

// Options are the purger's settings. The zero durations and sizes take the defaults in brackets.
type Options struct {
	// Days is how long log lines are kept after their dispatch finished; 0 keeps them for ever.
	Days int
	// Tick is the time between passes [24 h].
	Tick time.Duration
	// Chunk is how many log lines one delete statement removes [10,000].
	Chunk int
}

// Purger runs the passes.
type Purger struct {
	db  store.DB
	log *slog.Logger
	o   Options
}

// New returns a purger over db.
func New(db store.DB, log *slog.Logger, o Options) *Purger {
	if o.Tick == 0 {
		o.Tick = 24 * time.Hour
	}
	if o.Chunk == 0 {
		o.Chunk = 10_000
	}
	return &Purger{db: db, log: log, o: o}
}

// Run passes at once, then every tick, until ctx ends. With Days 0 it returns at once.
func (p *Purger) Run(ctx context.Context) {
	if p.o.Days == 0 {
		return
	}
	t := time.NewTicker(p.o.Tick)
	defer t.Stop()
	for {
		if err := p.Pass(ctx); err != nil && ctx.Err() == nil {
			p.log.Error("log retention pass", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Pass purges every finished dispatch older than Days, one at a time: its log lines in chunks,
// each its own short statement, then its variables and the purged mark once its run is
// completed. A dispatch whose run still waits keeps its variables and is visited again next pass.
func (p *Purger) Pass(ctx context.Context) error {
	if p.o.Days == 0 {
		return nil
	}
	var lines, purged int64
	var after int64
	for {
		ids, err := store.PurgeCandidates(ctx, p.db, p.o.Days, after, 1000)
		if err != nil {
			return err
		}
		for _, id := range ids {
			for {
				n, err := store.DeleteLogChunk(ctx, p.db, id, p.o.Chunk)
				if err != nil {
					return err
				}
				lines += n
				if n < int64(p.o.Chunk) {
					break
				}
			}
			ok, err := store.FinishPurge(ctx, p.db, id)
			if err != nil {
				return err
			}
			if ok {
				purged++
			}
		}
		if len(ids) < 1000 {
			break
		}
		after = ids[len(ids)-1]
	}
	if lines > 0 || purged > 0 {
		p.log.Info("log retention", "lines", lines, "dispatches", purged)
	}
	return nil
}
