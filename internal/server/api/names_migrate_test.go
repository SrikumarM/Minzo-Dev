// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/batikair/pipelines/migrations"
)

// TestNamesMigration covers migration 0012 (ADR 0025): on a 0011 schema with data, the three plain
// unique constraints go and lower() indexes take over, rows stay, the folders table exists, and
// the three new permissions are granted at the scope of the permission they follow.
func TestNamesMigration(t *testing.T) {
	pool, err := store.Open(ctx, storetest.Database(t, false), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	migrateTo(t, pool, "0012")
	constraints := func() (names []string) {
		rows, err := pool.Query(ctx, `SELECT conname FROM pg_constraint WHERE conname IN
			('projects_name_key', 'pools_name_key', 'environments_project_id_name_key') ORDER BY conname`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var n string
			rows.Scan(&n)
			names = append(names, n)
		}
		return names
	}
	if got := fmt.Sprint(constraints()); got != "[environments_project_id_name_key pools_name_key projects_name_key]" {
		t.Fatalf("constraints before 0012: %s", got)
	}
	for _, sql := range []string{
		"INSERT INTO projects (name) VALUES ('web')", "INSERT INTO pools (name) VALUES ('linux')",
		"INSERT INTO environments (project_id, name) SELECT id, 'staging' FROM projects",
		// Grants of a custom role and of two built-in ones: each new permission follows its source.
		"INSERT INTO roles (id, name) VALUES ('custom', 'Custom')",
		`INSERT INTO role_grants VALUES ('custom', 'regtokens.revoke', 'own'), ('custom', 'pipelines.create', 'own'),
			('custom', 'pipelines.move', 'all'), ('custom', 'runs.view', 'all')`,
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	var before int64
	pool.QueryRow(ctx, "SELECT version FROM rbac_state").Scan(&before)

	migrateTo(t, pool, "9999")
	migrateTo(t, pool, "9999") // applied once: the second pass changes nothing
	if got := constraints(); len(got) != 0 {
		t.Errorf("constraints after 0012: %v", got)
	}
	var projects, pools, envs, indexes int
	pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM projects), (SELECT count(*) FROM pools), (SELECT count(*) FROM environments),
		(SELECT count(*) FROM pg_indexes WHERE indexname IN ('projects_name_lower_key', 'pools_name_lower_key',
			'environments_project_name_lower_key', 'pipeline_folders_path_key'))`).Scan(&projects, &pools, &envs, &indexes)
	if projects != 1 || pools != 1 || envs != 1 || indexes != 4 {
		t.Errorf("projects %d, pools %d, environments %d, indexes %d", projects, pools, envs, indexes)
	}
	for _, sql := range []string{"INSERT INTO projects (name) VALUES ('Web')", "INSERT INTO pools (name) VALUES ('LINUX')",
		"INSERT INTO environments (project_id, name) SELECT id, 'Staging' FROM projects"} {
		if _, err := pool.Exec(ctx, sql); err == nil {
			t.Errorf("%s: a name that differs only by case was accepted", sql)
		}
	}
	for _, sql := range []string{"INSERT INTO projects (name) VALUES ('Mixed-Case')", "INSERT INTO pools (name) VALUES ('Mixed-Pool')"} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Errorf("%s: %v", sql, err)
		}
	}

	grants := func(role string) string {
		rows, err := pool.Query(ctx, `SELECT permission || ' ' || scope FROM role_grants WHERE role_id = $1 AND
			permission IN ('regtokens.renew', 'pipelines.folders.create', 'pipelines.folders.delete') ORDER BY permission`, role)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var g string
			rows.Scan(&g)
			out = append(out, g)
		}
		return fmt.Sprint(out)
	}
	for role, want := range map[string]string{
		"custom": "[pipelines.folders.create own pipelines.folders.delete all regtokens.renew own]",
		"user":   "[pipelines.folders.create all pipelines.folders.delete all]",
		"own":    "[pipelines.folders.create all pipelines.folders.delete own]",
		"viewer": "[]",
	} {
		if got := grants(role); got != want {
			t.Errorf("role %s holds %s, want %s", role, got, want)
		}
	}
	var after int64
	pool.QueryRow(ctx, "SELECT version FROM rbac_state").Scan(&after)
	if after != before+1 {
		t.Errorf("rbac_state version %d, was %d", after, before)
	}
}

// TestNamesMigrationNamesCollisions covers the pre-check of 0012: names that differ only by case,
// which the old case-sensitive constraints allowed, abort it with a message that names them, and
// nothing of the migration stays.
func TestNamesMigrationNamesCollisions(t *testing.T) {
	pool, err := store.Open(ctx, storetest.Database(t, false), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	migrateTo(t, pool, "0012")
	for _, sql := range []string{"INSERT INTO projects (name) VALUES ('web'), ('Web')", "INSERT INTO pools (name) VALUES ('linux'), ('LINUX')",
		"INSERT INTO environments (project_id, name) SELECT id, n FROM projects, unnest(ARRAY['qa', 'QA']) n WHERE name = 'web'"} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	files := fstest.MapFS{}
	for _, f := range mustReadDir(t) {
		b, err := migrations.FS.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		files[f] = &fstest.MapFile{Data: b}
	}
	_, err = store.Migrate(ctx, pool, files)
	if err == nil {
		t.Fatal("0012 ran over names that collide")
	}
	for _, want := range []string{"project web / Web", "pool linux / LINUX", "environment of project web qa / QA"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %q", err, want)
		}
	}
	var indexes int
	pool.QueryRow(ctx, "SELECT count(*) FROM pg_indexes WHERE indexname = 'projects_name_lower_key'").Scan(&indexes)
	if indexes != 0 {
		t.Error("a failed 0012 left its index behind")
	}
}

func mustReadDir(t *testing.T) []string {
	t.Helper()
	all, err := migrations.FS.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range all {
		if strings.HasSuffix(f.Name(), ".sql") {
			names = append(names, f.Name())
		}
	}
	return names
}
