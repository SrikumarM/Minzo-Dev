// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"testing"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5"
)

// TestCounter covers R7: counter(prefix, seed) grows by one per run, and every read of one run gets
// the same value.
func TestCounter(t *testing.T) {
	pool := storetest.New(t)
	p := runPipeline(t, pool)
	var runs []int64
	for range 3 {
		r, err := createRun(t, pool, store.NewRun{PipelineID: p.ID, Reason: "Manual", SourceBranch: "refs/heads/main"})
		if err != nil {
			t.Fatal(err)
		}
		runs = append(runs, r.ID)
	}
	counter := func(run int64, prefix string, seed int64) int64 {
		t.Helper()
		var v int64
		if err := store.InTx(ctx, pool, func(tx pgx.Tx) error {
			var err error
			v, err = store.Counter(ctx, tx, p.ID, run, prefix, seed)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return v
	}
	for i, c := range []struct {
		run    int64
		prefix string
		seed   int64
		want   int64
	}{
		{runs[0], "v", 100, 100}, // the first value of a prefix is the seed
		{runs[0], "v", 100, 100}, // the same run reads the same value
		{runs[1], "v", 100, 101}, // the next run gets the next one
		{runs[1], "w", 5, 5},     // another prefix counts on its own
		{runs[0], "w", 50, 6},    // the seed only starts a prefix
	} {
		if got := counter(c.run, c.prefix, c.seed); got != c.want {
			t.Errorf("read %d: counter(%q, %d) of run %d = %d, want %d", i, c.prefix, c.seed, c.run, got, c.want)
		}
	}

	// A rolled-back reconcile uses no number.
	errRollback := errors.New("rollback")
	if err := store.InTx(ctx, pool, func(tx pgx.Tx) error {
		if v, err := store.Counter(ctx, tx, p.ID, runs[2], "v", 100); err != nil || v != 102 {
			t.Errorf("in the rolled-back reconcile: %d, %v", v, err)
		}
		return errRollback
	}); !errors.Is(err, errRollback) {
		t.Fatal(err)
	}
	if got := counter(runs[2], "v", 100); got != 102 {
		t.Fatalf("after a rollback: %d, want 102", got)
	}
}
