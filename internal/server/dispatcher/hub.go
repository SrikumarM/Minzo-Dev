// SPDX-License-Identifier: Apache-2.0

package dispatcher

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// Hub wakes the polls waiting on a pool when the database notifies that work was queued there.
// Each server replica runs one Hub on one dedicated connection.
type Hub struct {
	log     *slog.Logger
	mu      sync.Mutex
	waiters map[int64]map[*Sub]struct{}
	// quiet is how long the listener waits for a notification before it pings its connection.
	quiet time.Duration
}

// Sub is one poll's subscription to its pool. C receives a value when the poll should look for
// work again.
type Sub struct {
	C    chan struct{}
	pool int64
	h    *Hub
}

// NewHub returns a hub with no waiters.
func NewHub(log *slog.Logger) *Hub {
	return &Hub{log: log, waiters: map[int64]map[*Sub]struct{}{}, quiet: 5 * time.Second}
}

// Subscribe registers a waiter on pool. Subscribe before the first look for work, so a dispatch
// queued in between still wakes it.
func (h *Hub) Subscribe(pool int64) *Sub {
	s := &Sub{C: make(chan struct{}, 1), pool: pool, h: h}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.waiters[pool] == nil {
		h.waiters[pool] = map[*Sub]struct{}{}
	}
	h.waiters[pool][s] = struct{}{}
	return s
}

// Close removes the waiter.
func (s *Sub) Close() {
	s.h.mu.Lock()
	defer s.h.mu.Unlock()
	delete(s.h.waiters[s.pool], s)
	if len(s.h.waiters[s.pool]) == 0 {
		delete(s.h.waiters, s.pool)
	}
}

// Wake wakes every waiter of pool.
// shortcut: one new dispatch wakes every agent polling its pool and all but one find nothing;
// wake only as many waiters as there is queued work once pools hold hundreds of idle agents
// (TD-39).
func (h *Hub) Wake(pool int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.waiters[pool] {
		s.wake()
	}
}

// WakeAll wakes every waiter.
func (h *Hub) WakeAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, subs := range h.waiters {
		for s := range subs {
			s.wake()
		}
	}
}

func (s *Sub) wake() {
	select {
	case s.C <- struct{}{}:
	default: // already woken
	}
}

// Run listens for ci_dispatch notifications on connections from connect until ctx ends. After
// each (re)connect it wakes every waiter, because notifications sent while it was disconnected
// are lost. A connection that fails, or fails a ping after a quiet spell, is replaced after a
// back-off of 1 s doubling to 30 s.
func (h *Hub) Run(ctx context.Context, connect func(context.Context) (*pgx.Conn, error)) {
	backoff := time.Second
	for ctx.Err() == nil {
		err := h.listen(ctx, connect, func() { backoff = time.Second })
		if ctx.Err() != nil {
			return
		}
		h.log.Warn("dispatch listener lost its database connection; reconnecting", "err", err, "in", backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(2*backoff, 30*time.Second)
	}
}

func (h *Hub) listen(ctx context.Context, connect func(context.Context) (*pgx.Conn, error), listening func()) error {
	conn, err := connect(ctx)
	if err != nil {
		return err
	}
	defer conn.Close(context.WithoutCancel(ctx))
	if _, err := conn.Exec(ctx, "LISTEN ci_dispatch"); err != nil {
		return err
	}
	listening()
	h.WakeAll()
	for {
		wait, cancel := context.WithTimeout(ctx, h.quiet)
		n, err := conn.WaitForNotification(wait)
		cancel()
		switch {
		case err == nil:
			if pool, err := strconv.ParseInt(n.Payload, 10, 64); err == nil {
				h.Wake(pool)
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
