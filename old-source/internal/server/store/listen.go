// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
)

// Listener listens for the notifications of one channel on its own connection (ADR 0023).
type Listener struct {
	Channel string // the channel to LISTEN on
	Name    string // names the listener in its log lines
	Connect func(context.Context) (*pgx.Conn, error)
	// Quiet is how long it waits for a notification before it pings its connection [5 s].
	Quiet time.Duration
	Log   *slog.Logger
	// Connected is called after each (re)connect, because notifications sent while the listener
	// was disconnected are lost.
	Connected func()
	// Notify is called with the payload of each notification.
	Notify func(payload string)
}

// Run listens until ctx ends. A connection that fails, or fails a ping after a quiet spell, is
// replaced after a back-off of 1 s doubling to 30 s.
func (l *Listener) Run(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		err := l.listen(ctx, func() { backoff = time.Second })
		if ctx.Err() != nil {
			return
		}
		l.Log.Warn(l.Name+" lost its database connection; reconnecting", "err", err, "in", backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(2*backoff, 30*time.Second)
	}
}

func (l *Listener) listen(ctx context.Context, listening func()) error {
	quiet := l.Quiet
	if quiet == 0 {
		quiet = 5 * time.Second
	}
	conn, err := l.Connect(ctx)
	if err != nil {
		return err
	}
	defer conn.Close(context.WithoutCancel(ctx))
	if _, err := conn.Exec(ctx, "LISTEN "+l.Channel); err != nil {
		return err
	}
	listening()
	l.Connected()
	for {
		wait, cancel := context.WithTimeout(ctx, quiet)
		n, err := conn.WaitForNotification(wait)
		cancel()
		switch {
		case err == nil:
			l.Notify(n.Payload)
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
