// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
)

func TestSessions(t *testing.T) {
	pool := storetest.New(t)
	u := mustUser(t, pool, "dev.tan")
	for _, h := range []string{"fresh", "idle", "old", "other"} {
		if err := store.CreateSession(ctx, pool, u.ID, []byte(h)); err != nil {
			t.Fatal(err)
		}
	}
	pool.Exec(ctx, "UPDATE sessions SET last_seen_at = now() - interval '13 hours' WHERE id_hash = 'idle'")
	pool.Exec(ctx, "UPDATE sessions SET expires_at = now() - interval '1 second' WHERE id_hash = 'old'")

	got, err := store.SessionUser(ctx, pool, []byte("fresh"), 12*time.Hour)
	if err != nil || got.ID != u.ID {
		t.Fatalf("fresh session: %+v, %v", got, err)
	}
	for _, h := range []string{"idle", "old", "missing"} {
		if _, err := store.SessionUser(ctx, pool, []byte(h), 12*time.Hour); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s session: err = %v, want ErrNotFound", h, err)
		}
	}

	// A use within a minute of the last recorded one is not recorded again.
	lastSeen := func() time.Time {
		var at time.Time
		pool.QueryRow(ctx, "SELECT last_seen_at FROM sessions WHERE id_hash = 'fresh'").Scan(&at)
		return at
	}
	before := lastSeen()
	store.SessionUser(ctx, pool, []byte("fresh"), 12*time.Hour)
	if !lastSeen().Equal(before) {
		t.Error("a use within a minute was recorded")
	}
	pool.Exec(ctx, "UPDATE sessions SET last_seen_at = now() - interval '2 minutes' WHERE id_hash = 'fresh'")
	stale := lastSeen()
	store.SessionUser(ctx, pool, []byte("fresh"), 12*time.Hour)
	if !lastSeen().After(stale) {
		t.Error("a use after a minute was not recorded")
	}

	if err := store.DeleteExpired(ctx, pool, 12*time.Hour); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, "sessions"); n != 2 {
		t.Fatalf("%d sessions after housekeeping, want 2", n)
	}
	if err := store.DeleteSessions(ctx, pool, u.ID, []byte("fresh")); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SessionUser(ctx, pool, []byte("fresh"), 12*time.Hour); err != nil {
		t.Fatalf("the kept session is gone: %v", err)
	}
	store.DeleteSession(ctx, pool, []byte("fresh"))
	if n := count(t, pool, "sessions"); n != 0 {
		t.Fatalf("%d sessions left", n)
	}
}

func TestSessionOfDisabledUser(t *testing.T) {
	pool := storetest.New(t)
	u := mustUser(t, pool, "dev.tan")
	store.CreateSession(ctx, pool, u.ID, []byte("s"))
	pool.Exec(ctx, "UPDATE users SET disabled = true")
	if _, err := store.SessionUser(ctx, pool, []byte("s"), time.Hour); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestRecordAttempt(t *testing.T) {
	pool := storetest.New(t)
	for want := 1; want <= 6; want++ {
		if n, err := store.RecordAttempt(ctx, pool, "u:dev.tan"); err != nil || n != want {
			t.Fatalf("attempt %d: count %d, %v", want, n, err)
		}
	}
	if n, _ := store.RecordAttempt(ctx, pool, "a:10.0.0.1"); n != 1 {
		t.Fatalf("another key counted %d", n)
	}
	pool.Exec(ctx, "UPDATE login_attempts SET window_start = now() - interval '61 seconds'")
	if n, _ := store.RecordAttempt(ctx, pool, "u:dev.tan"); n != 1 {
		t.Fatalf("after the window: count %d, want 1", n)
	}
	pool.Exec(ctx, "UPDATE login_attempts SET window_start = now() - interval '2 hours' WHERE key = 'a:10.0.0.1'")
	store.DeleteExpired(ctx, pool, time.Hour)
	if n := count(t, pool, "login_attempts"); n != 1 {
		t.Fatalf("%d login rows after housekeeping, want 1", n)
	}
}
