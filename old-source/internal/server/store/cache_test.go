// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5/pgxpool"
)

// saveCache marks and commits key in scope for dispatch k and returns the entry's object key.
func saveCache(t *testing.T, pool *pgxpool.Pool, k store.JobKey, pipeline int64, scope, key string) string {
	t.Helper()
	e := store.NewCacheEntry{PipelineID: pipeline, Scope: scope, Key: key, ObjectKey: fmt.Sprintf("cache/%s/%s/%d", scope, key, k.Dispatch), Size: 3}
	if held, err := store.MarkCacheSave(ctx, pool, k, e); err != nil || held {
		t.Fatalf("mark %s: %v %v", key, held, err)
	}
	if created, err := store.CommitCache(ctx, pool, k, e); err != nil || !created {
		t.Fatalf("commit %s: %v %v", key, created, err)
	}
	return e.ObjectKey
}

func TestCacheEntries(t *testing.T) {
	pool := storetest.New(t)
	run, _ := runWithJob(t, pool, "job")
	k := reporting(t, pool, &run.ID, 1)
	pl := run.PipelineID
	const main, feat = "refs/heads/main", "refs/heads/feature"

	obj := saveCache(t, pool, k, pl, main, "npm|linux|abc")
	if _, ok := dueAt(t, pool, obj); ok {
		t.Error("a committed entry kept its deletion mark")
	}
	e, err := store.FindCache(ctx, pool, pl, main, "npm|linux|abc", false)
	if err != nil || e.ObjectKey != obj || e.Size != 3 {
		t.Fatalf("exact: %+v %v", e, err)
	}
	if _, err := store.FindCache(ctx, pool, pl, feat, "npm|linux|abc", false); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("another scope: %v", err)
	}
	if _, err := store.FindCache(ctx, pool, pl, main, "npm|linux|ab", false); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a prefix matched exactly: %v", err)
	}

	// A repeated commit of the same upload changes nothing.
	same := store.NewCacheEntry{PipelineID: pl, Scope: main, Key: "npm|linux|abc", ObjectKey: obj, Size: 3}
	if created, err := store.CommitCache(ctx, pool, k, same); err != nil || created {
		t.Errorf("repeated commit: %v %v", created, err)
	}

	// A second save of the key is skipped and marks nothing; a save that raced past the check
	// loses at commit and its object stays marked for the sweep.
	k2 := reporting(t, pool, &run.ID, 1)
	late := store.NewCacheEntry{PipelineID: pl, Scope: main, Key: "npm|linux|abc", ObjectKey: "cache/late", Size: 3}
	if held, err := store.MarkCacheSave(ctx, pool, k2, late); err != nil || !held {
		t.Fatalf("second save: %v %v", held, err)
	}
	if _, ok := dueAt(t, pool, "cache/late"); ok {
		t.Error("a skipped save was marked")
	}
	if _, err := pool.Exec(ctx, "INSERT INTO object_deletions VALUES ('cache/late', now() + interval '1 hour')"); err != nil {
		t.Fatal(err)
	}
	if created, err := store.CommitCache(ctx, pool, k2, late); err != nil || created {
		t.Errorf("losing commit: %v %v", created, err)
	}
	if _, ok := dueAt(t, pool, "cache/late"); !ok {
		t.Error("the losing upload lost its mark")
	}

	// An upload whose mark came due is refused and marked due now.
	gone := store.NewCacheEntry{PipelineID: pl, Scope: main, Key: "gone", ObjectKey: "cache/gone", Size: 3}
	if _, err := pool.Exec(ctx, "INSERT INTO object_deletions VALUES ('cache/gone', now() - interval '1 second')"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CommitCache(ctx, pool, k, gone); !errors.Is(err, store.ErrExpired) {
		t.Errorf("expired commit: %v", err)
	}
	if _, err := store.FindCache(ctx, pool, pl, main, "gone", false); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("expired commit recorded: %v", err)
	}

	// The gate refuses a dispatch that is not running.
	if _, err := store.MarkCacheSave(ctx, pool, store.JobKey{Dispatch: k.Dispatch, Agent: k.Agent, TokenHash: []byte("x")}, gone); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("wrong token: %v", err)
	}

	// A prefix takes the newest entry of the scope that starts with it.
	saveCache(t, pool, k, pl, main, "npm|linux|old")
	newest := saveCache(t, pool, k, pl, main, "npm|linux|new")
	saveCache(t, pool, k, pl, main, "npmx|linux|newer")
	if _, err := pool.Exec(ctx, "UPDATE cache_entries SET created_at = created_at - interval '1 hour' WHERE key IN ('npm|linux|old', 'npm|linux|abc')"); err != nil {
		t.Fatal(err)
	}
	if e, err := store.FindCache(ctx, pool, pl, main, "npm|linux|", true); err != nil || e.ObjectKey != newest {
		t.Errorf("prefix: %+v %v, want %s", e, err, newest)
	}
	if _, err := store.FindCache(ctx, pool, pl, feat, "npm|", true); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("prefix in another scope: %v", err)
	}
}

// TestCacheExpiry covers R14: an entry saved more than 7 days ago goes and its object is swept; a
// live entry's object survives the sweep even with a due mark.
func TestCacheExpiry(t *testing.T) {
	pool := storetest.New(t)
	run, _ := runWithJob(t, pool, "job")
	k := reporting(t, pool, &run.ID, 1)
	old := saveCache(t, pool, k, run.PipelineID, "refs/heads/main", "old")
	live := saveCache(t, pool, k, run.PipelineID, "refs/heads/main", "live")
	if _, err := pool.Exec(ctx, "UPDATE cache_entries SET created_at = now() - interval '8 days' WHERE object_key = $1", old); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE cache_entries SET created_at = now() - interval '6 days' WHERE object_key = $1", live); err != nil {
		t.Fatal(err)
	}
	if n, err := store.ExpireCache(ctx, pool, 7); err != nil || n != 1 {
		t.Fatalf("expire: %d %v", n, err)
	}
	if _, ok := dueAt(t, pool, old); !ok {
		t.Fatal("the expired entry's object was not marked")
	}
	if _, err := pool.Exec(ctx, `INSERT INTO object_deletions VALUES ($1, now()) ON CONFLICT DO NOTHING`, live); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE object_deletions SET due_at = now() - interval '10 minutes'"); err != nil {
		t.Fatal(err)
	}
	var deleted []string
	for _, key := range []string{old, live} {
		if err := store.SweepDeletion(ctx, pool, key, func(_ context.Context, key string) error {
			deleted = append(deleted, key)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if len(deleted) != 1 || deleted[0] != old {
		t.Errorf("deleted %v, want [%s]", deleted, old)
	}
	if _, err := store.FindCache(ctx, pool, run.PipelineID, "refs/heads/main", "live", false); err != nil {
		t.Errorf("live entry: %v", err)
	}
}
