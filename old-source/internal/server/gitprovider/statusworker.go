// SPDX-License-Identifier: Apache-2.0

package gitprovider

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/batikair/pipelines/internal/server/secrets"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The retry rules of a failed status post (docs/git-hosts.md section 5.4).
const (
	// minBackoff is the wait after a state's first failed post; it doubles with each attempt up to
	// maxBackoff.
	minBackoff = 10 * time.Second
	maxBackoff = 10 * time.Minute
	// giveUp is how long the posts of one state may fail before its row stops.
	giveUp = 24 * time.Hour
)

// StatusOptions are the status workers' settings. The zero values take the defaults in brackets.
type StatusOptions struct {
	// Workers is how many rows this replica posts at once [2] (KTD16).
	Workers int
	// Lease is how long a claimed row stays with this replica [60 s].
	Lease time.Duration
	// Timeout bounds each post, inside the lease, so a post never lands after another worker took
	// the row [20 s].
	Timeout time.Duration
	// Idle is the wait before an idle worker looks for a due row again, unless woken first [1 s].
	Idle time.Duration
}

// StatusWorker posts the due rows of the git status outbox to the hosts (KTD16). Every replica
// runs one; a claimed row is leased, so one worker at a time posts it.
type StatusWorker struct {
	db     *pgxpool.Pool
	sealer *secrets.Sealer
	hc     *http.Client
	log    *slog.Logger
	o      StatusOptions
	wake   chan struct{}
}

// NewStatusWorker returns the status worker of a replica. hc makes the host calls; s opens the
// connections' auth.
func NewStatusWorker(db *pgxpool.Pool, s *secrets.Sealer, hc *http.Client, log *slog.Logger, o StatusOptions) *StatusWorker {
	if o.Workers == 0 {
		o.Workers = 2
	}
	if o.Lease == 0 {
		o.Lease = time.Minute
	}
	if o.Timeout == 0 {
		o.Timeout = 20 * time.Second
	}
	if o.Idle == 0 {
		o.Idle = time.Second
	}
	return &StatusWorker{db: db, sealer: s, hc: hc, log: log, o: o, wake: make(chan struct{}, 1)}
}

// Run posts due rows with o.Workers loops until ctx ends, and returns when every loop has. A loop
// that finds no due row looks again after o.Idle, or at once when woken.
func (w *StatusWorker) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for range w.o.Workers {
		wg.Go(func() {
			for ctx.Err() == nil {
				worked, err := w.once(ctx)
				if err != nil && ctx.Err() == nil {
					w.log.Error("status delivery", "err", err)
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

// Wake wakes an idle loop of this replica. A status recompute calls it after it made a row due.
// It never blocks.
func (w *StatusWorker) Wake() {
	select {
	case w.wake <- struct{}{}:
	default: // already woken
	}
}

// once claims one due row and delivers it. It reports whether one was due.
func (w *StatusWorker) once(ctx context.Context) (bool, error) {
	row, err := store.ClaimStatus(ctx, w.db, w.o.Lease)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := w.deliver(ctx, row); err != nil && !errors.Is(err, store.ErrNotFound) {
		return true, err
	}
	return true, nil // a row or connection deleted meanwhile has nothing left to post
}

// deliver posts the state of claimed row and records the outcome by the retry table of
// docs/git-hosts.md section 5.4, with gitlab's forward-only rule of section 6.
func (w *StatusWorker) deliver(ctx context.Context, row store.StatusRow) error {
	conn, err := store.ConnectionByID(ctx, w.db, row.ConnectionID)
	if err != nil {
		return err
	}
	gitlab := conn.Kind == GitLab
	s := HostStatus{SHA: row.SHA, Pull: row.PullNumber, Name: row.StatusName, State: hostStates[conn.Kind][row.State],
		Description: row.Description, Link: row.Link, Ref: row.Ref}
	if gitlab && s.State == "pending" && row.DeliveredState == "running" {
		s.State = "running" // gitlab refuses running to pending
	}
	// Nothing to post when reporting was switched off after the row was written, or when gitlab
	// already shows this state and description.
	if !conn.ReportStatus || gitlab && s.State == row.DeliveredState && s.Description == row.DeliveredDescription {
		return store.DeliveredStatus(ctx, w.db, row.ID, row.StateVersion, row.DeliveredState, row.DeliveredDescription)
	}
	a, err := OpenAuth(w.sealer, conn)
	if err == nil {
		pctx, cancel := context.WithTimeout(ctx, w.o.Timeout)
		err = PostStatus(pctx, w.hc, conn.Kind, conn.URL, row.RepositoryPath, a, s)
		cancel()
	}
	if ctx.Err() != nil {
		return nil // shutting down: the lease runs out and another worker posts the row
	}
	var pe *PostError
	var ue *url.Error
	switch {
	case err == nil:
		return store.DeliveredStatus(ctx, w.db, row.ID, row.StateVersion, s.State, s.Description)
	case gitlab && errors.As(err, &pe) && pe.Code == http.StatusBadRequest && strings.Contains(pe.Body, gitlabRefusedTransition):
		// shortcut: a GitLab 400 on a state change counts as delivered, as read from GitLab's source
		// and not tested against a live GitLab; test against each supported GitLab version when a
		// status is reported stuck there (TD-49).
		w.log.Info("status state change refused by the host; counted as delivered", "id", row.ID, "state", s.State,
			"err", err)
		return store.DeliveredStatus(ctx, w.db, row.ID, row.StateVersion, s.State, s.Description)
	case errors.As(err, &pe) && (pe.Limited || pe.Code == http.StatusConflict || pe.Code >= 500):
		if pe.Limited {
			// The limit belongs to the token: every row of the connection waits.
			if err := store.RateLimitConnection(ctx, w.db, conn.ID, time.Until(pe.Until)); err != nil {
				return err
			}
		}
		return w.retry(ctx, row, max(backoff(row.Attempts), time.Until(pe.Until)), err)
	case pe != nil || !errors.As(err, &ue):
		// Another 4xx (bad token, missing scope, unknown commit), or a connection that cannot post.
		return w.stop(ctx, row, err)
	}
	// A network error or a post timeout: the connection waits for the row, so one unreachable host
	// cannot hold every loop for a timeout per row while other connections wait (KTD16).
	wait := backoff(row.Attempts)
	if err := store.RateLimitConnection(ctx, w.db, conn.ID, wait); err != nil {
		return err
	}
	return w.retry(ctx, row, wait, err)
}

// backoff is the wait after the failed post of a state's attempt-th claim.
func backoff(attempt int) time.Duration {
	return min(minBackoff<<min(max(attempt-1, 0), 10), maxBackoff)
}

// retry makes row due again after wait with failure err, or stops it once posts of its state have
// failed for giveUp.
func (w *StatusWorker) retry(ctx context.Context, row store.StatusRow, wait time.Duration, err error) error {
	if row.FirstFailedAt != nil {
		now, nerr := store.Now(ctx, w.db)
		if nerr != nil {
			return nerr
		}
		if now.Sub(*row.FirstFailedAt) >= giveUp {
			return w.stop(ctx, row, fmt.Errorf("no success for 24 hours: %w", err))
		}
	}
	w.log.Warn("status post failed; retrying", "id", row.ID, "attempt", row.Attempts, "in", wait, "err", err)
	return store.RetryStatus(ctx, w.db, row.ID, row.StateVersion, wait, err.Error())
}

// stop ends the delivery of row's state with failure err, until the state changes or the
// connection's token is replaced.
func (w *StatusWorker) stop(ctx context.Context, row store.StatusRow, err error) error {
	w.log.Warn("status delivery stopped", "id", row.ID, "connection", row.ConnectionID, "err", err)
	return store.StopStatus(ctx, w.db, row.ID, row.StateVersion, err.Error())
}
