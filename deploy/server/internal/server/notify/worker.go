// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The retry rules of a failed delivery (ADR 0036): the wait doubles from minBackoff up to
// maxBackoff, and a delivery whose maxAttempts-th send fails is given up (about twenty minutes).
const (
	minBackoff  = 10 * time.Second
	maxBackoff  = 10 * time.Minute
	maxAttempts = 8
	// keep is how long finished and given-up deliveries stay in the queue table, for the channel's state.
	keep = 14 * 24 * time.Hour
)

// Backoff is the wait after the failed send of a delivery's attempt-th claim.
func Backoff(attempt int) time.Duration {
	return min(minBackoff<<min(max(attempt-1, 0), 10), maxBackoff)
}

// Options are the delivery worker's settings. The zero values take the defaults in brackets.
type Options struct {
	// Workers is how many deliveries this replica sends at once [2].
	Workers int
	// Lease is how long a claimed delivery stays with this replica; it exceeds the send timeout [60 s].
	Lease time.Duration
	// Idle is the wait before an idle worker looks for a due delivery again [2 s].
	Idle time.Duration
	// PublicURL is CI_PUBLIC_URL, the base of the links in messages.
	PublicURL string
}

// Worker drains the delivery queue. Every replica runs one; a claimed delivery is leased, so one
// worker at a time sends it.
type Worker struct {
	db     *pgxpool.Pool
	sender *Sender
	log    *slog.Logger
	o      Options
}

// NewWorker returns the delivery worker of a replica.
func NewWorker(db *pgxpool.Pool, s *Sender, log *slog.Logger, o Options) *Worker {
	if o.Workers == 0 {
		o.Workers = 2
	}
	if o.Lease == 0 {
		o.Lease = time.Minute
	}
	if o.Idle == 0 {
		o.Idle = 2 * time.Second
	}
	return &Worker{db: db, sender: s, log: log, o: o}
}

// Run sends due deliveries with o.Workers loops until ctx ends, and returns when every loop has.
// One loop also prunes old deliveries once an hour.
func (w *Worker) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for i := range w.o.Workers {
		wg.Go(func() {
			prune := time.NewTicker(time.Hour)
			defer prune.Stop()
			for ctx.Err() == nil {
				worked, err := w.once(ctx)
				if err != nil && ctx.Err() == nil {
					w.log.Error("notification delivery", "err", err)
				}
				if worked && err == nil {
					continue
				}
				select {
				case <-ctx.Done():
				case <-time.After(w.o.Idle):
				case <-prune.C:
					if i == 0 {
						if _, err := store.PruneDeliveries(ctx, w.db, keep); err != nil && ctx.Err() == nil {
							w.log.Error("notification prune", "err", err)
						}
					}
				}
			}
		})
	}
	wg.Wait()
}

// once claims one due delivery and sends it. It reports whether one was due.
func (w *Worker) once(ctx context.Context) (bool, error) {
	d, err := store.ClaimDelivery(ctx, w.db, w.o.Lease)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := w.deliver(ctx, d); err != nil && !errors.Is(err, store.ErrNotFound) { // a channel deleted meanwhile took its deliveries
		return true, err
	}
	return true, nil
}

// deliver sends claimed delivery d and records the outcome.
func (w *Worker) deliver(ctx context.Context, d store.Delivery) error {
	if !d.Channel.Enabled {
		return store.StopDelivery(ctx, w.db, d.ID, "the channel is disabled")
	}
	e, err := Resolve(ctx, w.db, w.o.PublicURL, d)
	if errors.Is(err, ErrGone) {
		return store.StopDelivery(ctx, w.db, d.ID, err.Error())
	}
	if err != nil {
		return err // the lease runs out and the delivery is claimed again
	}
	err = w.sender.Send(ctx, d.Channel, e)
	if ctx.Err() != nil {
		return nil // shutting down: the lease runs out and another worker sends it
	}
	var se *SendError
	switch {
	case err == nil:
		return store.FinishDelivery(ctx, w.db, d.ID)
	case errors.As(err, &se) && se.Permanent:
		w.log.Warn("notification refused", "delivery", d.ID, "channel", d.Channel.ID, "kind", d.Channel.Kind, "err", err)
		return store.StopDelivery(ctx, w.db, d.ID, err.Error())
	case d.Attempts >= maxAttempts:
		w.log.Warn("notification given up", "delivery", d.ID, "channel", d.Channel.ID, "kind", d.Channel.Kind, "err", err)
		return store.StopDelivery(ctx, w.db, d.ID, err.Error())
	}
	w.log.Warn("notification failed; retrying", "delivery", d.ID, "channel", d.Channel.ID, "kind", d.Channel.Kind,
		"attempt", d.Attempts, "in", Backoff(d.Attempts), "err", err)
	return store.RetryDelivery(ctx, w.db, d.ID, Backoff(d.Attempts), err.Error())
}
