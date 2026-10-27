// SPDX-License-Identifier: Apache-2.0

// Package leader runs work on one server replica at a time. The leader holds PostgreSQL advisory
// lock store.LockScheduler on a connection of its own and pings it; PostgreSQL frees the lock when
// that session ends, including when idle_session_timeout ends a leader that stopped pinging
// (ADR 0006, ADR 0013).
package leader

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

// Leader competes for leadership. The zero durations take the defaults in brackets.
type Leader struct {
	// Connect opens the dedicated connection that holds the lock.
	Connect func(ctx context.Context) (*pgx.Conn, error)
	Log     *slog.Logger
	// Retry is how long a replica waits before trying for the lock again [5 s].
	Retry time.Duration
	// Ping is how often the leader checks its connection [5 s], each check within PingTimeout [3 s].
	Ping, PingTimeout time.Duration
	// Idle is the leader session's idle_session_timeout: PostgreSQL ends a leader that has not
	// pinged for this long and frees the lock [15 s].
	Idle time.Duration
}

func (l *Leader) defaults() {
	or := func(d *time.Duration, v time.Duration) {
		if *d == 0 {
			*d = v
		}
	}
	or(&l.Retry, 5*time.Second)
	or(&l.Ping, 5*time.Second)
	or(&l.PingTimeout, 3*time.Second)
	or(&l.Idle, 15*time.Second)
	if l.Log == nil {
		l.Log = slog.Default()
	}
}

// Run calls fn while this replica leads, until ctx ends. fn's context ends when leadership is
// lost, and Run waits for fn to return before it tries for the lock again.
func (l *Leader) Run(ctx context.Context, fn func(ctx context.Context)) {
	l.defaults()
	for {
		if err := l.session(ctx, fn); err != nil && ctx.Err() == nil {
			l.Log.Warn("leader election", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(l.Retry):
		}
	}
}

// session opens one connection, tries for the lock on it every Retry, and once it holds the lock
// runs fn until the connection fails, fn returns or ctx ends.
func (l *Leader) session(ctx context.Context, fn func(ctx context.Context)) error {
	conn, err := l.Connect(ctx)
	if err != nil {
		return err
	}
	defer func() {
		// Closing the session frees the lock.
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		conn.Close(c) //nolint:errcheck // the connection is dropped either way
	}()
	if _, err := conn.Exec(ctx, fmt.Sprintf("SET idle_session_timeout = %d", l.Idle.Milliseconds())); err != nil {
		return err
	}
	for {
		var got bool
		if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", store.LockScheduler).Scan(&got); err != nil {
			return err
		}
		if got {
			return l.lead(ctx, conn, fn)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(l.Retry):
		}
	}
}

// lead runs fn while conn holds the lock, pinging it every Ping.
func (l *Leader) lead(ctx context.Context, conn *pgx.Conn, fn func(ctx context.Context)) error {
	l.Log.Info("leading")
	work, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn(work)
	}()
	defer func() {
		stop()
		<-done
	}()
	t := time.NewTicker(l.Ping)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-done:
			return nil
		case <-t.C:
			c, cancel := context.WithTimeout(ctx, l.PingTimeout)
			err := conn.Ping(c)
			cancel()
			if err != nil && ctx.Err() == nil {
				return fmt.Errorf("lost leadership: %w", err)
			}
		}
	}
}
