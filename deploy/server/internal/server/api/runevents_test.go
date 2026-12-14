// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// A wake on the run sends one changed event, a burst of wakes still sends one, and a quiet stream
// sends keepalives.
func TestRunEventsStream(t *testing.T) {
	oldGap := runEventGap
	runEventGap = 50 * time.Millisecond
	t.Cleanup(func() { runEventGap = oldGap })
	f := newStreamFixture(t, time.Second, 300*time.Millisecond, time.Minute)
	var run int64
	if err := f.pool.QueryRow(ctx, "SELECT run_id FROM dispatches WHERE id = $1", f.id).Scan(&run); err != nil {
		t.Fatal(err)
	}
	s := f.open(fmt.Sprintf("/api/runs/%d/events", run), f.reader, nil)

	for range 3 {
		f.s.opts.RunViews.Wake(run)
	}
	if got := s.next(); got != "event: changed\ndata: {}" {
		t.Fatalf("after a wake: %q, want a changed event", got)
	}
	if got := s.next(); got != ": keepalive" {
		t.Fatalf("after the burst: %q, want a keepalive, not a second changed event", got)
	}
	f.s.opts.RunViews.Wake(run + 1000) // another run's change is not this stream's
	if got := s.next(); got != ": keepalive" {
		t.Fatalf("after another run's wake: %q, want a keepalive", got)
	}
}

// The triggers notify mz_run_view with the run's id for a step record and for the dispatch, and
// not the scheduler's mz_run.
func TestRunViewNotify(t *testing.T) {
	f := newStreamFixture(t, time.Second, time.Minute, time.Minute)
	var run int64
	if err := f.pool.QueryRow(ctx, "SELECT run_id FROM dispatches WHERE id = $1", f.id).Scan(&run); err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.ConnectConfig(ctx, f.pool.Config().ConnConfig.Copy())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close(ctx) })
	if _, err := conn.Exec(ctx, "LISTEN mz_run_view"); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprint(run)
	for what, sql := range map[string]string{
		"step record": "INSERT INTO timeline (dispatch_id, seq, name, status, started_at) VALUES ($1, 1, 'Build', 'running', now())",
		"dispatch":    "UPDATE dispatches SET upload_count = upload_count + 1 WHERE id = $1",
	} {
		if _, err := f.pool.Exec(ctx, sql, f.id); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		wctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		n, err := conn.WaitForNotification(wctx)
		cancel()
		if err != nil || n.Payload != want {
			t.Fatalf("%s: notification %+v, %v; want payload %s", what, n, err, want)
		}
	}
}
