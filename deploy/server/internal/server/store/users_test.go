// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

var ctx = context.Background()

func mustUser(t *testing.T, db store.DB, name string) store.User {
	t.Helper()
	u, err := store.CreateUser(ctx, db, name, "", "", "hash", false)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func mustProject(t *testing.T, db store.DB, name string) {
	t.Helper()
	if _, err := store.CreateProject(ctx, db, name); err != nil {
		t.Fatal(err)
	}
}

func TestCreateUserCaseConflict(t *testing.T) {
	pool := storetest.New(t)
	u := mustUser(t, pool, "Dev.Tan")
	if u.Username != "Dev.Tan" || u.MustChangePassword || u.Disabled || len(u.Roles) != 0 {
		t.Fatalf("created %+v", u)
	}
	if _, err := store.CreateUser(ctx, pool, "dev.tan", "", "", "hash", false); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
	got, err := store.UserByName(ctx, pool, "DEV.TAN")
	if err != nil || got.ID != u.ID {
		t.Fatalf("UserByName = %+v, %v", got, err)
	}
	if _, err := store.UserByID(ctx, pool, 9999); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing user: err = %v", err)
	}
}

// TestDeleteUserFreesName: a user with no history is removed outright; a user that history pins is
// kept as a tombstone with its username suffixed. Either way the plain name frees for a new user.
func TestDeleteUserFreesName(t *testing.T) {
	pool := storetest.New(t)
	del := func(id int64) {
		t.Helper()
		if err := store.InTx(ctx, pool, func(tx pgx.Tx) error { return store.DeleteUser(ctx, tx, id) }); err != nil {
			t.Fatal(err)
		}
	}

	// No history: the row is removed, and the name is free for a new, distinct user.
	stub := mustUser(t, pool, "stub")
	del(stub.ID)
	if _, err := store.AnyUserByName(ctx, pool, "stub"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("hard-deleted user still found: %v", err)
	}
	if again := mustUser(t, pool, "stub"); again.ID == stub.ID {
		t.Fatal("reused the deleted id")
	}

	// History pins the row (an audit row names the user as actor): it is tombstoned, not removed.
	pinned := mustUser(t, pool, "actor")
	if err := store.Audit(ctx, pool, store.Event{ActorID: pinned.ID, Action: "x", TargetType: "user", TargetID: "1"}); err != nil {
		t.Fatal(err)
	}
	del(pinned.ID)
	if _, err := store.UserByName(ctx, pool, "actor"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("tombstoned name still live: %v", err)
	}
	var name string
	var deleted *time.Time
	if err := pool.QueryRow(ctx, "SELECT username, deleted_at FROM users WHERE id = $1", pinned.ID).Scan(&name, &deleted); err != nil {
		t.Fatalf("tombstone row gone: %v", err)
	}
	if deleted == nil || name != "actor#"+itoa(pinned.ID) {
		t.Fatalf("tombstone = %q, deleted_at %v", name, deleted)
	}
	if reused := mustUser(t, pool, "actor"); reused.ID == pinned.ID {
		t.Fatal("reused the tombstoned id")
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestListUsersCursor(t *testing.T) {
	pool := storetest.New(t)
	for _, n := range []string{"a", "b", "c"} {
		mustUser(t, pool, n)
	}
	first, err := store.ListUsers(ctx, pool, nil, 0, 2)
	if err != nil || len(first) != 2 || first[0].Username != "a" {
		t.Fatalf("page 1 = %v, %v", first, err)
	}
	rest, err := store.ListUsers(ctx, pool, nil, first[1].ID, 2)
	if err != nil || len(rest) != 1 || rest[0].Username != "c" {
		t.Fatalf("page 2 = %v, %v", rest, err)
	}
}

func TestDisableDeletesCredentials(t *testing.T) {
	pool := storetest.New(t)
	u := mustUser(t, pool, "dev.tan")
	if err := store.CreateSession(ctx, pool, u.ID, []byte("s1")); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateToken(ctx, pool, u.ID, "ci", []byte("t1"), 90); err != nil {
		t.Fatal(err)
	}
	if err := store.InTx(ctx, pool, func(tx pgx.Tx) error { return store.SetDisabled(ctx, tx, u.ID, true) }); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, "sessions") + count(t, pool, "api_tokens"); n != 0 {
		t.Fatalf("%d credentials left after disabling", n)
	}
	if err := store.InTx(ctx, pool, func(tx pgx.Tx) error { return store.SetDisabled(ctx, tx, u.ID, false) }); err != nil {
		t.Fatal(err)
	}
	if err := store.InTx(ctx, pool, func(tx pgx.Tx) error { return store.SetDisabled(ctx, tx, 9999, true) }); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing user: err = %v", err)
	}
}

func TestSetPassword(t *testing.T) {
	pool := storetest.New(t)
	u := mustUser(t, pool, "dev.tan")
	store.CreateSession(ctx, pool, u.ID, []byte("s1"))
	store.CreateToken(ctx, pool, u.ID, "ci", []byte("t1"), 90)

	// A change by the user keeps the sessions but revokes the API tokens; a reset ends both.
	if err := store.InTx(ctx, pool, func(tx pgx.Tx) error { return store.SetPassword(ctx, tx, u.ID, "h2", false) }); err != nil {
		t.Fatal(err)
	}
	if s, tk := count(t, pool, "sessions"), count(t, pool, "api_tokens"); s != 1 || tk != 0 {
		t.Fatalf("after a change: %d sessions, %d tokens, want 1 and 0", s, tk)
	}
	if err := store.InTx(ctx, pool, func(tx pgx.Tx) error { return store.SetPassword(ctx, tx, u.ID, "h3", true) }); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, "sessions") + count(t, pool, "api_tokens"); n != 0 {
		t.Fatalf("%d credentials after a reset, want 0", n)
	}
	got, _ := store.UserByID(ctx, pool, u.ID)
	if got.PasswordHash != "h3" || !got.MustChangePassword {
		t.Fatalf("after reset %+v", got)
	}
}

func TestMFALockout(t *testing.T) {
	pool := storetest.New(t)
	u := mustUser(t, pool, "dev.tan")
	if err := store.StartMFA(ctx, pool, u.ID, []byte("sealed")); err != nil {
		t.Fatal(err)
	}
	if err := store.InTx(ctx, pool, func(tx pgx.Tx) error { return store.ConfirmMFA(ctx, tx, u.ID, nil) }); err != nil {
		t.Fatal(err)
	}
	// Up to and including the fifth wrong attempt the account is still open: the fifth arms the lock
	// but is itself evaluated, so a right code on the fifth try still gets in.
	for i := 1; i <= 5; i++ {
		if blocked, err := store.MFAAttempt(ctx, pool, u.ID, 5, 1440); err != nil || blocked {
			t.Fatalf("attempt %d: blocked=%v err=%v, want open", i, blocked, err)
		}
	}
	// The sixth is refused before any code check.
	if blocked, err := store.MFAAttempt(ctx, pool, u.ID, 5, 1440); err != nil || !blocked {
		t.Fatalf("sixth attempt: blocked=%v err=%v, want blocked", blocked, err)
	}
	// A right code (UseStep advancing the step) clears the count and the lock.
	if ok, err := store.UseStep(ctx, pool, u.ID, 1); err != nil || !ok {
		t.Fatalf("UseStep: ok=%v err=%v", ok, err)
	}
	if blocked, err := store.MFAAttempt(ctx, pool, u.ID, 5, 1440); err != nil || blocked {
		t.Fatalf("after a success: blocked=%v err=%v, want open", blocked, err)
	}
}

func TestReplaceRoles(t *testing.T) {
	pool := storetest.New(t)
	u := mustUser(t, pool, "rm.lee")
	mustProject(t, pool, "platform")
	replace := func(want ...store.Assignment) (added, removed []store.Assignment, err error) {
		err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			added, removed, err = store.ReplaceRoles(ctx, tx, u.ID, want)
			return err
		})
		return added, removed, err
	}
	dev := store.Assignment{Role: "developer"}
	viewer := store.Assignment{Role: "viewer"}
	rm := store.Assignment{Role: "release_manager", Project: "platform"}

	if _, _, err := replace(dev); err != nil {
		t.Fatal(err)
	}
	added, removed, err := replace(viewer, rm)
	if err != nil {
		t.Fatal(err)
	}
	if len(added) != 2 || !slices.Contains(added, viewer) || !slices.Contains(added, rm) ||
		len(removed) != 1 || removed[0] != dev {
		t.Fatalf("added %v, removed %v", added, removed)
	}
	got, _ := store.UserByID(ctx, pool, u.ID)
	if !slices.Equal(got.Roles, []store.Assignment{viewer, rm}) {
		t.Fatalf("roles = %v", got.Roles)
	}
	if added, removed, err := replace(viewer, rm); err != nil || added != nil || removed != nil {
		t.Fatalf("no-op replace: %v %v %v", added, removed, err)
	}
	if _, _, err := replace(store.Assignment{Role: "viewer", Project: "nope"}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown project: err = %v", err)
	}
	if added, removed, err := replace(dev, viewer); err != nil || !slices.Equal(added, []store.Assignment{dev}) || !slices.Equal(removed, []store.Assignment{rm}) {
		t.Fatalf("two global roles: added %v, removed %v, err = %v", added, removed, err)
	}
}

func TestCountEnabledGlobalAdmins(t *testing.T) {
	pool := storetest.New(t)
	mustProject(t, pool, "platform")
	a, b := mustUser(t, pool, "a"), mustUser(t, pool, "b")
	pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		store.ReplaceRoles(ctx, tx, a.ID, []store.Assignment{{Role: "admin"}})
		_, _, err := store.ReplaceRoles(ctx, tx, b.ID, []store.Assignment{{Role: "admin", Project: "platform"}})
		return err
	})
	if n, err := store.CountEnabledGlobalAdmins(ctx, pool); err != nil || n != 1 {
		t.Fatalf("count = %d, %v", n, err)
	}
	store.InTx(ctx, pool, func(tx pgx.Tx) error { return store.SetDisabled(ctx, tx, a.ID, true) })
	if n, _ := store.CountEnabledGlobalAdmins(ctx, pool); n != 0 {
		t.Fatalf("count after disable = %d", n)
	}
}

func count(t *testing.T, db store.DB, table string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestCredentialChangesSerialize covers a reset racing an API token mint and a login racing a
// disable: each side takes the user's row lock first, so the later one sees the earlier one.
func TestCredentialChangesSerialize(t *testing.T) {
	pool := storetest.New(t)
	u := mustUser(t, pool, "dev.tan")
	if err := store.CreateSession(ctx, pool, u.ID, []byte("s1")); err != nil {
		t.Fatal(err)
	}

	// The mint holds the lock; the reset waits, then deletes the new token.
	mint, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer mint.Rollback(ctx)
	if live, err := store.HoldCredential(ctx, mint, u.ID, []byte("s1"), 0); err != nil || !live {
		t.Fatalf("live = %v, %v", live, err)
	}
	if _, err := store.CreateToken(ctx, mint, u.ID, "ci", []byte("t1"), 90); err != nil {
		t.Fatal(err)
	}
	reset := make(chan error, 1)
	go func() {
		reset <- store.InTx(ctx, pool, func(tx pgx.Tx) error { return store.SetPassword(ctx, tx, u.ID, "h2", true) })
	}()
	waitForLock(t, pool)
	if err := mint.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-reset; err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, "api_tokens"); n != 0 {
		t.Fatalf("%d tokens survive the reset", n)
	}
	// A mint after the reset finds its session gone.
	err = store.InTx(ctx, pool, func(tx pgx.Tx) error {
		live, err := store.HoldCredential(ctx, tx, u.ID, []byte("s1"), 0)
		if err == nil && live {
			t.Error("the session ended by the reset is still live")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	// The disable holds the lock; LockUser waits and returns the disabled user.
	off, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer off.Rollback(ctx)
	if err := store.SetDisabled(ctx, off, u.ID, true); err != nil {
		t.Fatal(err)
	}
	got := make(chan store.User, 1)
	go func() {
		store.InTx(ctx, pool, func(tx pgx.Tx) error {
			v, err := store.LockUser(ctx, tx, u.ID)
			got <- v
			return err
		})
	}()
	waitForLock(t, pool)
	if err := off.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if v := <-got; !v.Disabled {
		t.Error("LockUser returned the user as it was before the disable")
	}
}

// waitForLock returns once another backend of this database waits for a lock.
func waitForLock(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	for range 500 {
		var n int
		err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&n)
		if err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no backend waits for the lock")
}
