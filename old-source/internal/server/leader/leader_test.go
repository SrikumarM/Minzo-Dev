// SPDX-License-Identifier: Apache-2.0

package leader_test

import (
	"context"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/leader"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// replica is one competing server.
type replica struct {
	pid     atomic.Int32 // backend of its last connection
	leading atomic.Bool
	started chan struct{}
}

// start runs l as a replica against db until ctx ends; running counts the replicas leading now.
func start(ctx context.Context, db *pgxpool.Pool, l leader.Leader, running *atomic.Int32) *replica {
	r := &replica{started: make(chan struct{}, 10)}
	l.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	l.Connect = func(ctx context.Context) (*pgx.Conn, error) {
		c, err := pgx.Connect(ctx, db.Config().ConnString())
		if err == nil {
			r.pid.Store(int32(c.PgConn().PID()))
		}
		return c, err
	}
	go l.Run(ctx, func(ctx context.Context) {
		running.Add(1)
		r.leading.Store(true)
		r.started <- struct{}{}
		<-ctx.Done()
		r.leading.Store(false)
		running.Add(-1)
	})
	return r
}

func within(c chan struct{}, d time.Duration) bool {
	select {
	case <-c:
		return true
	case <-time.After(d):
		return false
	}
}

func TestFailover(t *testing.T) {
	db := storetest.New(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fast := leader.Leader{Retry: 50 * time.Millisecond, Ping: 50 * time.Millisecond, PingTimeout: time.Second}
	var running atomic.Int32
	a, b := start(ctx, db, fast, &running), start(ctx, db, fast, &running)
	var first, second *replica
	select {
	case <-a.started:
		first, second = a, b
	case <-b.started:
		first, second = b, a
	case <-time.After(5 * time.Second):
		t.Fatal("no replica leads")
	}
	time.Sleep(300 * time.Millisecond) // several retries by the other replica
	if second.leading.Load() || running.Load() != 1 {
		t.Fatalf("%d replicas lead", running.Load())
	}

	// Killing the leader's session frees the lock; the other replica takes over and the old
	// leader's work stops at its next ping.
	if _, err := db.Exec(ctx, "SELECT pg_terminate_backend($1)", first.pid.Load()); err != nil {
		t.Fatal(err)
	}
	if !within(second.started, 2*time.Second) {
		t.Fatal("no takeover after the leader's session ended")
	}
	for deadline := time.Now().Add(2 * time.Second); first.leading.Load(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the old leader's work did not stop")
		}
	}
}

// TestSilentLeader covers a leader that stops pinging, as on a dead host: PostgreSQL ends its
// session after the idle limit and another replica takes over.
func TestSilentLeader(t *testing.T) {
	db := storetest.New(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var running atomic.Int32
	silent := start(ctx, db, leader.Leader{Retry: 50 * time.Millisecond, Ping: time.Hour, Idle: 500 * time.Millisecond}, &running)
	if !within(silent.started, 5*time.Second) {
		t.Fatal("no leader")
	}
	began := time.Now()
	other := start(ctx, db, leader.Leader{Retry: 50 * time.Millisecond, Ping: 50 * time.Millisecond}, &running)
	if !within(other.started, 3*time.Second) {
		t.Fatal("no takeover from a silent leader")
	}
	if d := time.Since(began); d < 400*time.Millisecond {
		t.Fatalf("took over after %v, before the idle limit", d)
	}
}
