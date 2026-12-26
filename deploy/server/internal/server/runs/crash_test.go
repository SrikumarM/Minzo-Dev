// SPDX-License-Identifier: Apache-2.0

package runs

import (
	"strings"
	"testing"

	"minzo.dev/minzo/internal/server/gitprovider"
	"minzo.dev/minzo/internal/server/store"
)

// eventState returns the attempts, last error and processed flag of trigger event id.
func (f *fixture) eventState(id int64) (attempts int, lastErr string, processed bool) {
	f.t.Helper()
	var msg *string
	if err := f.pool.QueryRow(ctx, "SELECT attempts, last_error, processed_at IS NOT NULL FROM trigger_events WHERE id = $1", id).
		Scan(&attempts, &msg, &processed); err != nil {
		f.t.Fatal(err)
	}
	if msg != nil {
		lastErr = *msg
	}
	return attempts, lastErr, processed
}

// TestEventPastLimitNotHandled: an event whose earlier attempts never finished, as when its handling
// stopped the server, is given up when it is claimed past the limit, without being handled again.
func TestEventPastLimitNotHandled(t *testing.T) {
	f := newFixture(t)
	w := f.worker()
	head := f.host.Repo(t, "team/app").Commit("main", "add", map[string]string{"pipeline.yml": minimal})
	pl := f.pipeline(f.conn, "app", "team/app.git")
	f.push(pl.RepositoryID, "refs/heads/main", head)
	// Ten claims that each ended with the process.
	if _, err := f.pool.Exec(ctx, "UPDATE trigger_events SET attempts = $1, claimed_until = NULL", maxAttempts); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := f.pool.QueryRow(ctx, "SELECT id FROM trigger_events").Scan(&id); err != nil {
		t.Fatal(err)
	}
	drain(t, w)
	attempts, msg, processed := f.eventState(id)
	if !processed || !strings.Contains(msg, "did not finish") || attempts != maxAttempts+1 {
		t.Fatalf("event: processed %v, attempts %d, error %q", processed, attempts, msg)
	}
	if got := summary(f.runsOf(pl.ID)); got != "" {
		t.Fatalf("the event was handled again: %s", got)
	}
}

// TestHandlerPanic: a panic while an event is handled fails that event for a retry; the worker
// goes on.
func TestHandlerPanic(t *testing.T) {
	f := newFixture(t)
	w := f.worker()
	head := f.host.Repo(t, "team/app").Commit("main", "add", map[string]string{"pipeline.yml": minimal})
	pl := f.pipeline(f.conn, "app", "team/app.git")
	w.created = func(store.Run) { panic("boom") }
	f.push(pl.RepositoryID, "refs/heads/main", head)
	var id int64
	if err := f.pool.QueryRow(ctx, "SELECT id FROM trigger_events").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if worked, err := w.once(ctx); !worked || err != nil {
		t.Fatalf("once: %v, %v", worked, err)
	}
	attempts, msg, processed := f.eventState(id)
	if processed || attempts != 1 || !strings.Contains(msg, "panicked: boom") || len(f.runsOf(pl.ID)) != 0 {
		t.Fatalf("event: processed %v, attempts %d, error %q, runs %s", processed, attempts, msg, summary(f.runsOf(pl.ID)))
	}
}

// TestCheckRetriesPastLimit: a check whose host stays down is retried past the limit, because its
// failed attempts, which finish, do not count toward it.
func TestCheckRetriesPastLimit(t *testing.T) {
	f := newFixture(t)
	w := f.worker()
	f.conn = f.connection(store.Connection{Name: "down", Kind: gitprovider.GenericGit, URL: "https://127.0.0.1:1"})
	pl := f.pipeline(f.conn, "app", "team/app.git")
	id := f.queue(store.NewEvent{Kind: "check", RepositoryID: pl.RepositoryID,
		Payload: gitprovider.Change{Kind: gitprovider.ChangeBranch, Ref: "refs/heads/main", After: strings.Repeat("d", 40)}})
	for range 2 * maxAttempts {
		if _, err := f.pool.Exec(ctx, "UPDATE trigger_events SET claimed_until = NULL WHERE id = $1", id); err != nil {
			t.Fatal(err)
		}
		if _, err := w.once(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if attempts, msg, processed := f.eventState(id); processed || attempts > 6 || msg == "" {
		t.Fatalf("check: processed %v, attempts %d, error %q", processed, attempts, msg)
	}
}
