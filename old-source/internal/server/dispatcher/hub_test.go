// SPDX-License-Identifier: Apache-2.0

package dispatcher

import (
	"context"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5"
)

func woken(s *Sub, within time.Duration) bool {
	select {
	case <-s.C:
		return true
	case <-time.After(within):
		return false
	}
}

func TestHub(t *testing.T) {
	db := storetest.New(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := NewHub(slog.New(slog.NewTextHandler(io.Discard, nil)))
	h.quiet = 100 * time.Millisecond // several quiet pings during the test
	var conns atomic.Int32
	var backend atomic.Int32
	go h.Run(ctx, func(ctx context.Context) (*pgx.Conn, error) {
		c, err := pgx.Connect(ctx, db.Config().ConnString())
		if err == nil {
			conns.Add(1)
			backend.Store(int32(c.PgConn().PID()))
		}
		return c, err
	})
	one, two := h.Subscribe(1), h.Subscribe(2)
	defer one.Close()
	defer two.Close()
	if !woken(one, 2*time.Second) || !woken(two, time.Second) {
		t.Fatal("connecting did not wake every waiter")
	}

	time.Sleep(300 * time.Millisecond) // past a few quiet pings: the connection must still deliver
	if _, err := db.Exec(ctx, "SELECT pg_notify('ci_dispatch', '1')"); err != nil {
		t.Fatal(err)
	}
	if !woken(one, 2*time.Second) || woken(two, 200*time.Millisecond) {
		t.Fatal("a notification for pool 1 must wake pool 1 only")
	}
	if conns.Load() != 1 {
		t.Fatalf("%d connections; quiet pings must not reconnect", conns.Load())
	}

	// A killed listener reconnects and wakes everyone.
	if _, err := db.Exec(ctx, "SELECT pg_terminate_backend($1)", backend.Load()); err != nil {
		t.Fatal(err)
	}
	if !woken(one, 5*time.Second) || !woken(two, time.Second) || conns.Load() != 2 {
		t.Fatalf("after the listener died: %d connections", conns.Load())
	}
}
