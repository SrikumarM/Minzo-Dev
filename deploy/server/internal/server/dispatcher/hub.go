// SPDX-License-Identifier: Apache-2.0

package dispatcher

import (
	"context"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/store"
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

// Run listens for mz_dispatch notifications on connections from connect until ctx ends. After
// each (re)connect it wakes every waiter, because notifications sent while it was disconnected
// are lost. A connection that fails, or fails a ping after a quiet spell, is replaced after a
// back-off of 1 s doubling to 30 s.
func (h *Hub) Run(ctx context.Context, connect func(context.Context) (*pgx.Conn, error)) {
	h.Listen(ctx, "mz_dispatch", "dispatch listener", connect)
}

// Listen is Run on another channel whose payload is an id, such as mz_run_view with a run's id:
// a Hub keyed by run ids wakes the run page streams watching that run.
func (h *Hub) Listen(ctx context.Context, channel, name string, connect func(context.Context) (*pgx.Conn, error)) {
	(&store.Listener{Channel: channel, Name: name, Connect: connect, Quiet: h.quiet, Log: h.log,
		Connected: h.WakeAll, Notify: func(payload string) {
			if pool, err := strconv.ParseInt(payload, 10, 64); err == nil {
				h.Wake(pool)
			}
		}}).Run(ctx)
}
