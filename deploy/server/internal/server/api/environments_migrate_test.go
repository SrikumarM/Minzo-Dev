// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"testing"
	"time"

	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

// TestEnvironmentOrderMigration covers migration 0039 on a 0038 schema with data: every project's
// positions come out contiguous from 1 with its production environments last, only an exact name
// is flagged, and a project whose environments look nothing like production keeps every flag
// false rather than having one guessed for it.
func TestEnvironmentOrderMigration(t *testing.T) {
	pool, err := store.Open(ctx, storetest.Database(t, false), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	migrateTo(t, pool, "0039")

	// created_at is deliberately against the pipeline order: web's Production is its oldest
	// environment, as it is for a project that deployed to production first and added the rest
	// later. ops has no production-looking name at all, and the two near-misses must not be taken
	// for one. shop names two regional production environments.
	for _, p := range []string{"web", "ops", "shop"} {
		if _, err := pool.Exec(ctx, "INSERT INTO projects (name) VALUES ($1)", p); err != nil {
			t.Fatal(err)
		}
	}
	for _, e := range []struct {
		project, name, created string
	}{
		{"web", "Production", "2026-01-01"},
		{"web", "dev", "2026-02-01"},
		{"web", "staging", "2026-03-01"},
		{"ops", "preprod", "2026-01-01"},
		{"ops", "non-prod", "2026-02-01"},
		{"ops", "qa", "2026-03-01"},
		{"shop", "prod-eu", "2026-01-01"}, // not an exact name: not production
		{"shop", "live", "2026-02-01"},
		{"shop", "PRD", "2026-03-01"},
	} {
		if _, err := pool.Exec(ctx, `INSERT INTO environments (project_id, name, created_at)
			SELECT id, $2, $3::timestamptz FROM projects WHERE name = $1`, e.project, e.name, e.created); err != nil {
			t.Fatal(err)
		}
	}

	migrateTo(t, pool, "0040")
	rows, err := pool.Query(ctx, `SELECT p.name || '/' || e.name || ':' || e.position || ':' || e.production
		FROM environments e JOIN projects p ON p.id = e.project_id ORDER BY p.name, e.position, e.id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		got = append(got, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	// ops: nothing matched, so nothing is production and creation order stands. shop: live and PRD
	// both go last, prod-eu does not.
	want := "[ops/preprod:1:false ops/non-prod:2:false ops/qa:3:false" +
		" shop/prod-eu:1:false shop/live:2:true shop/PRD:3:true" +
		" web/dev:1:false web/staging:2:false web/Production:3:true]"
	if fmt.Sprint(got) != want {
		t.Fatalf("after 0039:\n%s\nwant\n%s", fmt.Sprint(got), want)
	}

	// The new environment of an upgraded project appends to its path, it does not collide with the
	// backfilled positions.
	next, err := store.CreateEnvironment(ctx, pool, "web", "canary")
	if err != nil || next.Position != 4 {
		t.Fatalf("appended after the backfill: %+v, %v", next, err)
	}
}
