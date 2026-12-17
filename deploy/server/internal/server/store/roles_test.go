// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

// TestRoleWrites covers plan R25 on the store side: every role write bumps rbac_state.version,
// which the next user read carries.
func TestRoleWrites(t *testing.T) {
	pool := storetest.New(t)
	u := mustUser(t, pool, "dev.tan")
	version := func() int64 {
		t.Helper()
		u, err := store.UserByID(ctx, pool, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		return u.RBACVersion
	}
	tx := func(fn func(pgx.Tx) error) error { return store.InTx(ctx, pool, fn) }
	grants := func(id string) map[string]string {
		t.Helper()
		roles, _, err := store.Matrix(ctx, pool)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range roles {
			if r.ID == id {
				return r.Grants
			}
		}
		return nil
	}

	v := version()
	qa := store.Role{ID: "qa", Name: "QA", Grants: map[string]string{"runs.view": "own", "guide.view": "all"}}
	if err := tx(func(tx pgx.Tx) error { return store.CreateRole(ctx, tx, qa) }); err != nil {
		t.Fatal(err)
	}
	if version() != v+1 || !maps.Equal(grants("qa"), qa.Grants) {
		t.Fatalf("after create: version %d, grants %v", version(), grants("qa"))
	}
	if err := tx(func(tx pgx.Tx) error { return store.CreateRole(ctx, tx, qa) }); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("second create: %v", err)
	}

	err := tx(func(tx pgx.Tx) error {
		old, err := store.LockRole(ctx, tx, "qa")
		if err != nil || old.Name != "QA" || old.Assignable != "both" || !maps.Equal(old.Grants, qa.Grants) {
			t.Fatalf("locked %+v, %v", old, err)
		}
		return store.UpdateRole(ctx, tx, store.Role{ID: "qa", Name: "Testers", Assignable: "project", Grants: map[string]string{"runs.view": "all"}})
	})
	if err != nil || version() != v+2 || !maps.Equal(grants("qa"), map[string]string{"runs.view": "all"}) {
		t.Fatalf("after update: %v, version %d, grants %v", err, version(), grants("qa"))
	}
	if err := tx(func(tx pgx.Tx) error { _, err := store.LockRole(ctx, tx, "nope"); return err }); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("lock of an unknown role: %v", err)
	}

	if err := tx(func(tx pgx.Tx) error { return store.DeleteRole(ctx, tx, "qa") }); err != nil || version() != v+3 || grants("qa") != nil {
		t.Fatalf("after delete: %v, version %d", err, version())
	}
	var n int
	pool.QueryRow(ctx, "SELECT count(*) FROM role_grants WHERE role_id = 'qa'").Scan(&n)
	if n != 0 {
		t.Fatalf("%d grants left", n)
	}
}

// TestRoleUses covers what R26's in-use refusal names: the holders and the approval checks.
func TestRoleUses(t *testing.T) {
	pool := storetest.New(t)
	store.CreateProject(ctx, pool, "platform")
	u := mustUser(t, pool, "rm.lee")
	err := store.InTx(ctx, pool, func(tx pgx.Tx) error {
		_, _, err := store.ReplaceRoles(ctx, tx, u.ID, []store.Assignment{{Role: "viewer"}, {Role: "release_manager", Project: "platform"}})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	h, err := store.Holders(ctx, pool)
	if err != nil || !slices.Equal(h["release_manager"], []store.Holder{{UserID: u.ID, Username: "rm.lee", Project: "platform"}}) ||
		!slices.Equal(h["viewer"], []store.Holder{{UserID: u.ID, Username: "rm.lee"}}) || h["admin"] != nil {
		t.Fatalf("holders %v, %v", h, err)
	}

	for _, env := range []string{"production", "staging"} {
		e, err := store.CreateEnvironment(ctx, pool, "platform", env)
		if err != nil {
			t.Fatal(err)
		}
		config := `{"approverRoles": ["release_manager"]}`
		if env == "staging" {
			config = `{"approverRoles": ["viewer"]}`
		}
		err = store.InTx(ctx, pool, func(tx pgx.Tx) error {
			_, _, err := store.ReplaceChecks(ctx, tx, e.ID, []string{"approval"}, []string{config})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	got, err := store.ApprovalChecksNaming(ctx, pool, "release_manager")
	if err != nil || !slices.Equal(got, []string{"platform/production"}) {
		t.Fatalf("checks naming release_manager: %v, %v", got, err)
	}
	if got, _ := store.ApprovalChecksNaming(ctx, pool, "developer"); len(got) != 0 {
		t.Fatalf("checks naming developer: %v", got)
	}
}

// TestRolePlaceRace: a role limited to projects while someone gives it globally is not given, by hand or at
// a sign-in, whichever of the two began first (ADR 0073).
func TestRolePlaceRace(t *testing.T) {
	pool := storetest.New(t)
	u := mustUser(t, pool, "dev.tan")
	viewer := store.Assignment{Role: "viewer"}
	var place *store.ErrRolePlace
	gives := map[string]func(pgx.Tx) error{
		"by hand": func(tx pgx.Tx) error {
			_, _, err := store.ReplaceRoles(ctx, tx, u.ID, []store.Assignment{viewer})
			if !errors.As(err, &place) {
				return fmt.Errorf("got %v, want ErrRolePlace", err)
			}
			return nil
		},
		"at a sign-in": func(tx pgx.Tx) error {
			added, _, err := store.SyncSourcedRoles(ctx, tx, u.ID, "oidc:1", []store.Assignment{viewer, {Role: "gone"}}, nil)
			if err != nil || len(added) != 0 {
				return fmt.Errorf("gave %v, %v", added, err)
			}
			return nil
		},
		"in a mapping": func(tx pgx.Tx) error {
			if err := store.CheckPlace(ctx, tx, viewer); !errors.As(err, &place) {
				return fmt.Errorf("got %v, want ErrRolePlace", err)
			}
			return nil
		},
	}
	set := func(tx pgx.Tx, assignable string) {
		t.Helper()
		r, err := store.LockRole(ctx, tx, "viewer")
		if err != nil {
			t.Fatal(err)
		}
		r.Assignable = assignable
		if err := store.UpdateRole(ctx, tx, r); err != nil {
			t.Fatal(err)
		}
	}
	waiting := func() {
		t.Helper()
		for n := 0; n == 0; time.Sleep(10 * time.Millisecond) {
			if err := pool.QueryRow(ctx, "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(&n); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, give := range gives {
		done := make(chan error, 1)
		err := store.InTx(ctx, pool, func(tx pgx.Tx) error {
			set(tx, "project")
			go func() { done <- store.InTx(ctx, pool, give) }()
			waiting()
			return nil
		})
		if err := errors.Join(err, <-done); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if err := store.InTx(ctx, pool, func(tx pgx.Tx) error { set(tx, "both"); return nil }); err != nil {
			t.Fatal(err)
		}
	}

	// The other way round, the change of the role waits and then sees the holder.
	done := make(chan error, 1)
	err := store.InTx(ctx, pool, func(tx pgx.Tx) error {
		if err := store.CheckPlace(ctx, tx, viewer); err != nil {
			return err
		}
		go func() {
			done <- store.InTx(ctx, pool, func(tx pgx.Tx) error {
				if _, err := store.LockRole(ctx, tx, "viewer"); err != nil {
					return err
				}
				h, err := store.Holders(ctx, tx)
				if err == nil && len(h["viewer"]) != 1 {
					err = fmt.Errorf("holders %v", h)
				}
				return err
			})
		}()
		waiting()
		_, _, err := store.ReplaceRoles(ctx, tx, u.ID, []store.Assignment{viewer})
		return err
	})
	if err := errors.Join(err, <-done); err != nil {
		t.Fatal(err)
	}
}
