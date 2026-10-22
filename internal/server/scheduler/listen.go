// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// quiet is how long the listener waits for a notification before it pings its connection.
const quiet = 5 * time.Second

// listen listens for ci_run notifications on its own connection until ctx ends (KTD3 step 1).
// After each (re)connect it asks for a sweep of every active run, because notifications sent while
// it was disconnected are lost; the first connect is the sweep of a new leader term. A connection
// that fails, or fails a ping after a quiet spell, is replaced after a back-off of 1 s doubling to
// 30 s.
func (s *Scheduler) listen(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		err := s.listenOnce(ctx, func() { backoff = time.Second })
		if ctx.Err() != nil {
			return
		}
		s.log.Warn("scheduler listener lost its database connection; reconnecting", "err", err, "in", backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(2*backoff, 30*time.Second)
	}
}

func (s *Scheduler) listenOnce(ctx context.Context, listening func()) error {
	conn, err := pgx.ConnectConfig(ctx, s.db.Config().ConnConfig.Copy())
	if err != nil {
		return err
	}
	defer conn.Close(context.WithoutCancel(ctx))
	if _, err := conn.Exec(ctx, "LISTEN ci_run"); err != nil {
		return err
	}
	listening()
	s.notify(0, true)
	for {
		wait, cancel := context.WithTimeout(ctx, quiet)
		n, err := conn.WaitForNotification(wait)
		cancel()
		switch {
		case err == nil:
			if id, err := strconv.ParseInt(n.Payload, 10, 64); err == nil {
				s.notify(id, false)
			}
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.Is(err, context.DeadlineExceeded):
			// A half-open connection never errors on its own; a ping notices it.
			ping, cancel := context.WithTimeout(ctx, 3*time.Second)
			err = conn.Ping(ping)
			cancel()
			if err != nil {
				return err
			}
		default:
			return err
		}
	}
}
