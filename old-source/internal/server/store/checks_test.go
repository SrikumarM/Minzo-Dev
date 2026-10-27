// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"testing"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5"
)

func TestChecks(t *testing.T) {
	pool := storetest.New(t)
	prod := mustEnvironment(t, pool, "platform", "production")
	staging := mustEnvironment(t, pool, "platform", "staging")
	mustEnvironment(t, pool, "payments", "qa")
	replace := func(env int64, kinds, configs []string) (old, stored []store.Check, err error) {
		err = store.InTx(ctx, pool, func(tx pgx.Tx) (err error) {
			old, stored, err = store.ReplaceChecks(ctx, tx, env, kinds, configs)
			return err
		})
		return old, stored, err
	}

	_, stored, err := replace(prod.ID, []string{"branch_control", "exclusive_lock"}, []string{`{"allowedBranches": ["refs/heads/main"]}`, `{}`})
	if err != nil || len(stored) != 2 || stored[0].Ordinal != 1 || stored[1].Kind != "exclusive_lock" || stored[1].Ordinal != 2 {
		t.Fatalf("stored %+v, %v", stored, err)
	}
	old, stored, err := replace(prod.ID, []string{"exclusive_lock"}, []string{`{}`})
	if err != nil || len(old) != 2 || len(stored) != 1 || stored[0].Ordinal != 1 {
		t.Fatalf("replace: old %+v, stored %+v, %v", old, stored, err)
	}
	if got, err := store.ChecksOfEnvironment(ctx, pool, prod.ID); err != nil || len(got) != 1 || got[0].ID != stored[0].ID {
		t.Fatalf("checks %+v, %v", got, err)
	}
	if _, _, err := replace(prod.ID, []string{"approval", "approval"}, []string{`{}`, `{}`}); err == nil {
		t.Fatal("two checks of one kind stored")
	}
	if _, _, err := replace(prod.ID+100, nil, nil); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing environment: err = %v", err)
	}

	got, err := store.ChecksOf(ctx, pool, "platform", []string{"staging", "nope", "qa", "production"})
	if err != nil || len(got) != 2 || got[0].ID != staging.ID || len(got[0].Checks) != 0 ||
		got[1].Name != "production" || len(got[1].Checks) != 1 || got[1].Checks[0].Kind != "exclusive_lock" {
		t.Fatalf("ChecksOf %+v, %v", got, err)
	}
}
