// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"testing"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5"
)

func TestRefs(t *testing.T) {
	pool := storetest.New(t)
	c := mustConnection(t, pool, "platform", "repos", "github", "https://git.example", "webhook")
	repo := mustRepository(t, pool, c.ID, "platform/app")
	before, err := store.Now(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}

	// The lock step inserts a row with no state, so it never looks updated after a reading.
	err = store.InTx(ctx, pool, func(tx pgx.Tx) error {
		r, err := store.LockRef(ctx, tx, repo.ID, "branch", "refs/heads/main")
		if err != nil {
			return err
		}
		if r.UpdatedAt != nil || r.SHA != "" || r.Deleted {
			t.Errorf("new row %+v, want no state", r)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var sha *string
	if err := pool.QueryRow(ctx, "SELECT sha FROM repo_refs WHERE repository_id = $1", repo.ID).Scan(&sha); err != nil || sha != nil {
		t.Fatalf("stored sha %v, %v; want NULL", sha, err)
	}

	pr := store.Ref{RepositoryID: repo.ID, Kind: "pr", Name: "7", SHA: "b", Draft: true, Target: "refs/heads/main"}
	err = store.InTx(ctx, pool, func(tx pgx.Tx) error {
		if _, err := store.LockRef(ctx, tx, repo.ID, "pr", "7"); err != nil {
			return err
		}
		return store.SetRef(ctx, tx, pr)
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := store.RefByName(ctx, pool, repo.ID, "pr", "7")
	if err != nil || got.SHA != "b" || !got.Draft || got.Target != "refs/heads/main" || got.UpdatedAt == nil || !got.UpdatedAt.After(before) {
		t.Fatalf("recorded %+v, %v", got, err)
	}
	if _, err := store.RefByName(ctx, pool, repo.ID, "tag", "refs/tags/v1"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing ref: err = %v", err)
	}
	if refs, err := store.ListRefs(ctx, pool, repo.ID); err != nil || len(refs) != 2 || refs[0].Kind != "branch" || refs[1].Kind != "pr" {
		t.Fatalf("refs %+v, %v", refs, err)
	}
}
