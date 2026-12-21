// SPDX-License-Identifier: Apache-2.0

// Package watchdog declares silent agents offline and finishes the work they held (R16, R17 of
// docs/plans/2026-10-21-2248-feat-agent-connectivity-plan.md, ADR 0013). Only the leader runs it.
package watchdog

import (
	"context"
	"log/slog"
	"time"

	"minzo.dev/minzo/internal/server/store"
)

// Options are the watchdog's timers. The zero durations take the defaults in brackets.
type Options struct {
	// Tick is the time between passes [15 s].
	Tick time.Duration
	// Timeout is how old an agent's last heartbeat may be before it is offline [45 s]. It is also
	// how long the watchdog stays in grace after a gap.
	Timeout time.Duration
	// Pinned is how long a queued dispatch waits for the offline agent it is pinned to [5 min].
	Pinned time.Duration
}

// Watchdog runs the passes. It is not safe for concurrent use.
type Watchdog struct {
	db  store.DB
	log *slog.Logger
	o   Options
	now func() time.Time
	// lastGood is when the last pass that completed every step started; graceUntil is when the
	// current grace ends.
	lastGood, graceUntil time.Time
}

// New returns a watchdog over db.
func New(db store.DB, log *slog.Logger, o Options) *Watchdog {
	if o.Tick == 0 {
		o.Tick = 15 * time.Second
	}
	if o.Timeout == 0 {
		o.Timeout = 45 * time.Second
	}
	if o.Pinned == 0 {
		o.Pinned = 5 * time.Minute
	}
	return &Watchdog{db: db, log: log, o: o, now: time.Now}
}

// Run passes every tick until ctx ends. A new Watchdog starts in grace, so a new leader marks no
// one offline before agents have had one timeout to report.
func (w *Watchdog) Run(ctx context.Context) {
	t := time.NewTicker(w.o.Tick)
	defer t.Stop()
	for {
		if err := w.Pass(ctx); err != nil && ctx.Err() == nil {
			w.log.Error("watchdog pass", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Pass runs one pass. Each step is one statement that compares against the database clock, so
// a pass that fails half way is completed by the next one.
func (w *Watchdog) Pass(ctx context.Context) error {
	now := w.now()
	if w.lastGood.IsZero() || now.Sub(w.lastGood) > 2*w.o.Tick {
		// After a gap, heartbeats may have gone unanswered: wait one timeout before judging them.
		w.graceUntil = now.Add(w.o.Timeout)
		w.log.Info("watchdog grace", "until", w.graceUntil)
	}
	if !now.Before(w.graceUntil) {
		// shortcut: a network partition between the agents and every server replica marks the
		// whole fleet offline and fails its running jobs; hold back when most agents go silent at
		// once, if partitions are seen in production (TD-40).
		gone, err := store.MarkStaleOfflineIDs(ctx, w.db, w.o.Timeout)
		if err != nil {
			return err
		}
		if len(gone) > 0 {
			w.log.Info("agents offline", "count", len(gone))
			// shortcut: an agent that goes offline just as the leader dies is never announced, because the
			// mark and the queue insert are two statements; announce from a column the mark sets if this is
			// missed in practice (TD-246)
			if err := store.EnqueueAgentOffline(ctx, w.db, gone); err != nil && ctx.Err() == nil {
				w.log.Error("notification not queued", "event", store.EventAgentOffline, "err", err)
			}
		}
	}
	for _, step := range []struct {
		what string
		run  func() (int64, error)
	}{
		{"failed dispatches of offline agents", func() (int64, error) { return store.FailOrphaned(ctx, w.db) }},
		{"failed dispatches pinned to offline agents", func() (int64, error) { return store.FailPinnedToOffline(ctx, w.db, w.o.Pinned) }},
		{"failed deployment targets of disabled agents", func() (int64, error) { return store.FailPinnedToDisabled(ctx, w.db) }},
		{"failed deployment targets no longer their agent's resource", func() (int64, error) { return store.FailTargetRemoved(ctx, w.db) }},
		{"failed dispatches whose pool no longer serves their project", func() (int64, error) { return store.FailPoolNotAllowed(ctx, w.db) }},
		{"cancelled dispatches past their timeout", func() (int64, error) { return store.FlagTimedOut(ctx, w.db) }},
		{"failed dispatches past their cancel grace", func() (int64, error) { return store.FailCancelTimedOut(ctx, w.db) }},
	} {
		n, err := step.run()
		if err != nil {
			return err
		}
		if n > 0 {
			w.log.Info(step.what, "count", n)
		}
	}
	w.lastGood = now
	return nil
}
