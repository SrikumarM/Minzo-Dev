// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5"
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
		if err != nil || old.Name != "QA" || !maps.Equal(old.Grants, qa.Grants) {
			t.Fatalf("locked %+v, %v", old, err)
		}
		return store.UpdateRole(ctx, tx, store.Role{ID: "qa", Name: "Testers", Grants: map[string]string{"runs.view": "all"}})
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
