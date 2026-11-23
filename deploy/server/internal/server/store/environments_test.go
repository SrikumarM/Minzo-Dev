// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"slices"
	"testing"

	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

func TestEnvironments(t *testing.T) {
	pool := storetest.New(t)
	if _, err := store.CreateEnvironment(ctx, pool, "nope", "production"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing project: err = %v", err)
	}
	prod := mustEnvironment(t, pool, "platform", "production")
	mustEnvironment(t, pool, "payments", "production") // same name, other project
	if _, err := store.CreateEnvironment(ctx, pool, "platform", "production"); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("duplicate: err = %v", err)
	}
	only, err := store.ListEnvironments(ctx, pool, store.Visibility{Global: "none", Projects: map[string]string{"payments": "all"}}, "", 0, 10)
	if err != nil || len(only) != 1 || only[0].Project != "payments" {
		t.Fatalf("payments only: %+v, %v", only, err)
	}

	// The delivery path (migration 0039): a new environment goes last in its own project, and the
	// count is per project, so platform's first is 1 and both projects' second is 2.
	if prod.Position != 1 || prod.Production {
		t.Fatalf("first platform environment %+v", prod)
	}
	later, err := store.CreateEnvironmentBy(ctx, pool, "platform", "staging", nil, false)
	if err != nil || later.Position != 2 {
		t.Fatalf("appended environment %+v, %v", later, err)
	}
	live, err := store.CreateEnvironmentBy(ctx, pool, "payments", "live", nil, true)
	if err != nil || live.Position != 2 || !live.Production {
		t.Fatalf("payments live %+v, %v", live, err)
	}
	if got, err := store.EnvironmentByID(ctx, pool, live.ID); err != nil || got.Position != 2 || !got.Production {
		t.Fatalf("read back %+v, %v", got, err)
	}

	mustPool(t, pool, "p")
	tok := mustRegToken(t, pool, store.RegToken{Name: "t", AllowedPools: []string{"p"}, AllowedEnvironments: []string{"platform/production"}})
	r, _ := mustRegister(t, pool, tok, "web-01", "p", env("production", "iis"))
	rs, err := store.ListResources(ctx, pool, prod.ID, 0, 10)
	if err != nil || len(rs) != 1 || rs[0].Name != "web-01" || rs[0].AgentID != r.AgentID || rs[0].AgentState != "offline" {
		t.Fatalf("resources %+v, %v", rs, err)
	}
	got, err := store.SetResourceTags(ctx, pool, prod.ID, rs[0].ID, []string{"iis", "eu"})
	if err != nil || !slices.Equal(got.Tags, []string{"iis", "eu"}) {
		t.Fatalf("retag: %+v, %v", got, err)
	}
	if _, err := store.DeleteResource(ctx, pool, prod.ID+1, rs[0].ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("resource of another environment: err = %v", err)
	}
	if gone, err := store.DeleteResource(ctx, pool, prod.ID, rs[0].ID); err != nil || gone.Name != "web-01" {
		t.Fatal(err)
	}
	if _, err := store.AgentByID(ctx, pool, r.AgentID); err != nil {
		t.Fatalf("agent gone with its resource: %v", err)
	}
	if e, _ := store.EnvironmentByID(ctx, pool, prod.ID); e.Resources != 0 {
		t.Fatalf("environment %+v", e)
	}
}
