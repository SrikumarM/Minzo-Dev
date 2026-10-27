// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
)

// TestFavourites covers ADR 0026: a star is per user and idempotent, removing one that is not there
// changes nothing, a user stars at most 200 pipelines (starring one again at the cap is fine).
func TestFavourites(t *testing.T) {
	pool := storetest.New(t)
	app := runPipeline(t, pool)
	me, other := mustUser(t, pool, "me"), mustUser(t, pool, "other")
	stars := func(u store.User) int {
		t.Helper()
		set, err := store.FavouriteIDs(ctx, pool, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		return len(set)
	}
	for range 2 {
		if err := store.Favourite(ctx, pool, me.ID, app.ID); err != nil {
			t.Fatal(err)
		}
	}
	if stars(me) != 1 || stars(other) != 0 {
		t.Fatalf("stars: me %d, other %d", stars(me), stars(other))
	}
	for range 2 {
		if err := store.Unfavourite(ctx, pool, me.ID, app.ID); err != nil {
			t.Fatal(err)
		}
	}
	if stars(me) != 0 {
		t.Fatal("the star stayed")
	}

	repo := mustRepository(t, pool, app.ConnectionID, "platform/many")
	var all []store.Pipeline
	for i := range store.MaxFavourites + 1 {
		all = append(all, mustPipeline(t, pool, store.NewPipeline{Project: "platform", Name: fmt.Sprintf("p%03d", i), RepositoryID: repo.ID}))
	}
	for _, p := range all[:store.MaxFavourites] {
		if err := store.Favourite(ctx, pool, me.ID, p.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Favourite(ctx, pool, me.ID, all[store.MaxFavourites].ID); !errors.Is(err, store.ErrTooMany) {
		t.Fatalf("201st star: %v", err)
	}
	if err := store.Favourite(ctx, pool, me.ID, all[0].ID); err != nil {
		t.Fatalf("a star again at the cap: %v", err)
	}
	if err := store.Favourite(ctx, pool, other.ID, all[store.MaxFavourites].ID); err != nil || stars(other) != 1 {
		t.Fatalf("another user at no cap: %v", err)
	}
}

// TestFavouriteCapUnderConcurrency: at 199 stars, ten parallel stars of other pipelines leave 200.
func TestFavouriteCapUnderConcurrency(t *testing.T) {
	pool := storetest.New(t)
	app := runPipeline(t, pool)
	me := mustUser(t, pool, "me")
	repo := mustRepository(t, pool, app.ConnectionID, "platform/many")
	var all []store.Pipeline
	for i := range store.MaxFavourites + 10 {
		all = append(all, mustPipeline(t, pool, store.NewPipeline{Project: "platform", Name: fmt.Sprintf("p%03d", i), RepositoryID: repo.ID}))
	}
	for _, p := range all[:store.MaxFavourites-1] {
		if err := store.Favourite(ctx, pool, me.ID, p.ID); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	for _, p := range all[store.MaxFavourites-1:] {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := store.Favourite(ctx, pool, me.ID, p.ID); err != nil && !errors.Is(err, store.ErrTooMany) {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if set, err := store.FavouriteIDs(ctx, pool, me.ID); err != nil || len(set) != store.MaxFavourites {
		t.Fatalf("%d stars, %v", len(set), err)
	}
}
