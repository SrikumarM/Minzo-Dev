// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/batikair/pipelines/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func emptyPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := store.Open(context.Background(), storetest.Database(t, false), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestMigrateEmptyThenAgain(t *testing.T) {
	ctx := context.Background()
	pool := emptyPool(t)
	applied, err := store.Migrate(ctx, pool, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if len(applied) != len(mustList(t)) || applied[0] != "0001_init.sql" {
		t.Fatalf("applied %v", applied)
	}
	for _, table := range []string{"users", "projects", "roles", "permissions", "role_permissions",
		"user_roles", "sessions", "api_tokens", "login_attempts", "audit_log",
		"pools", "registration_tokens", "agents", "environments", "environment_resources", "dispatches",
		"connections", "repositories", "pipelines", "pipeline_rules", "repo_poll_state", "repo_refs", "trigger_events",
		"webhook_deliveries", "runs", "run_name_counters", "schedule_state",
		"run_stages", "run_jobs", "pipeline_counters", "run_counter_values", "git_status_outbox", "pull_neutral_passes",
		"timeline", "log_lines", "run_variables", "artifacts", "object_deletions",
		"environment_checks", "approvals", "approval_decisions", "environment_locks",
		"variable_groups", "secure_files", "cache_entries", "run_server_results"} {
		var ok bool
		if err := pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", table).Scan(&ok); err != nil || !ok {
			t.Errorf("table %s missing (%v)", table, err)
		}
	}
	var grants int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM role_permissions WHERE role_id = 'admin'").Scan(&grants); err != nil {
		t.Fatal(err)
	}
	if grants != 15 {
		t.Errorf("admin has %d permissions, want 15", grants)
	}

	again, err := store.Migrate(ctx, pool, migrations.FS)
	if err != nil || len(again) != 0 {
		t.Fatalf("second run applied %v, %v", again, err)
	}
}

func TestMigrateConcurrent(t *testing.T) {
	ctx := context.Background()
	pool := emptyPool(t)
	var wg sync.WaitGroup
	results := make([][]string, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Go(func() { results[i], errs[i] = store.Migrate(ctx, pool, migrations.FS) })
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("migration %d: %v", i, err)
		}
	}
	if total := len(results[0]) + len(results[1]); total != len(mustList(t)) {
		t.Fatalf("applied %v and %v; each migration must run exactly once", results[0], results[1])
	}
}

func TestMigrateFailureKeepsEarlier(t *testing.T) {
	ctx := context.Background()
	pool := emptyPool(t)
	files := fstest.MapFS{
		"0001_a.sql": {Data: []byte("CREATE TABLE a (id int);")},
		"0002_b.sql": {Data: []byte("CREATE TABLE b (id int); SELECT no_such_function();")},
	}
	applied, err := store.Migrate(ctx, pool, files)
	if err == nil || !strings.Contains(err.Error(), "0002_b.sql") {
		t.Fatalf("err = %v, want one naming 0002_b.sql", err)
	}
	if len(applied) != 1 || applied[0] != "0001_a.sql" {
		t.Fatalf("applied %v", applied)
	}
	var a, b bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass('a') IS NOT NULL, to_regclass('b') IS NOT NULL").Scan(&a, &b); err != nil {
		t.Fatal(err)
	}
	if !a || b {
		t.Fatalf("table a exists %v, table b exists %v; want true, false", a, b)
	}
	// The failed run released its lock: a fixed migration now applies.
	files["0002_b.sql"] = &fstest.MapFile{Data: []byte("CREATE TABLE b (id int);")}
	if applied, err := store.Migrate(ctx, pool, files); err != nil || len(applied) != 1 {
		t.Fatalf("rerun applied %v, %v", applied, err)
	}
}

func TestMigrateUnknownVersion(t *testing.T) {
	ctx := context.Background()
	pool := emptyPool(t)
	two := fstest.MapFS{
		"0001_a.sql": {Data: []byte("SELECT 1;")},
		"0002_b.sql": {Data: []byte("SELECT 1;")},
	}
	if _, err := store.Migrate(ctx, pool, two); err != nil {
		t.Fatal(err)
	}
	delete(two, "0002_b.sql")
	_, err := store.Migrate(ctx, pool, two)
	if err == nil || !strings.Contains(err.Error(), "0002") {
		t.Fatalf("err = %v, want one naming migration 0002", err)
	}
}

func TestMigrateBadFiles(t *testing.T) {
	for name, files := range map[string]fstest.MapFS{
		"gap":       {"0001_a.sql": {}, "0003_c.sql": {}},
		"duplicate": {"0001_a.sql": {}, "0001_b.sql": {}},
		"start":     {"0002_a.sql": {}},
		"name":      {"0001_Bad-Name.sql": {}},
	} {
		// The files are checked before the database is touched, so no pool is needed.
		if _, err := store.Migrate(context.Background(), nil, files); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// TestMigrateChecks covers U1: migration 0007 restricts the queued dispatches of fork runs that
// M7 created, and a stage names an environment exactly when it waits for an approval or a lock.
func TestMigrateChecks(t *testing.T) {
	pool := emptyPool(t)
	upTo6 := fstest.MapFS{}
	for _, name := range mustList(t) {
		if name < "0007" {
			b, err := migrations.FS.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			upTo6[name] = &fstest.MapFile{Data: b}
		}
	}
	if _, err := store.Migrate(ctx, pool, upTo6); err != nil {
		t.Fatal(err)
	}
	pl := runPipeline(t, pool)
	p, err := store.CreatePool(ctx, pool, "linux", "", false)
	if err != nil {
		t.Fatal(err)
	}
	dispatch := func(pr any, status string) int64 {
		t.Helper()
		r, err := createRun(t, pool, store.NewRun{PipelineID: pl.ID, Reason: "PullRequest", SourceBranch: "refs/pull/7/head", PullRequest: pr})
		if err != nil {
			t.Fatal(err)
		}
		var id int64
		if err := pool.QueryRow(ctx, "INSERT INTO dispatches (pool_id, run_id, status) VALUES ($1, $2, $3) RETURNING id",
			p.ID, r.ID, status).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	fork := map[string]any{"number": 7, "isFork": true}
	queuedFork, runningFork, queuedOwn := dispatch(fork, "queued"), dispatch(fork, "running"), dispatch(map[string]any{"number": 8}, "queued")
	if applied, err := store.Migrate(ctx, pool, migrations.FS); err != nil || len(applied) != len(mustList(t))-len(upTo6) {
		t.Fatalf("applied %v, %v", applied, err)
	}
	for id, want := range map[int64]string{queuedFork: "{}", runningFork: "", queuedOwn: ""} {
		var got *string
		if err := pool.QueryRow(ctx, "SELECT fork_environments::text FROM dispatches WHERE id = $1", id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if (got == nil) != (want == "") || got != nil && *got != want {
			t.Errorf("dispatch %d: fork_environments %v, want %q", id, got, want)
		}
	}

	env, err := store.CreateEnvironment(ctx, pool, "platform", "production")
	if err != nil {
		t.Fatal(err)
	}
	var run int64
	pool.QueryRow(ctx, "SELECT run_id FROM dispatches WHERE id = $1", queuedOwn).Scan(&run)
	for i, c := range []struct {
		reason string
		env    *int64
		ok     bool
	}{
		{"", nil, true}, {"manual", nil, true}, {"approval", &env.ID, true}, {"lock", &env.ID, true},
		{"lock", nil, false}, {"approval", nil, false}, {"manual", &env.ID, false}, {"", &env.ID, false},
	} {
		_, err := pool.Exec(ctx, `INSERT INTO run_stages (run_id, name, position, status, waiting_reason, waiting_environment_id)
			VALUES ($1, $2, $3, 'waiting', nullif($4, ''), $5)`, run, fmt.Sprint("S", i), i, c.reason, c.env)
		if (err == nil) != c.ok {
			t.Errorf("stage waiting for %q on %v: err %v, want ok %v", c.reason, c.env, err, c.ok)
		}
	}
}

// TestMigrateWeb covers U4: migration 0010 gives each deployment job instance of an earlier run the
// environment its Plan job names, on every matrix leg and per stage, and leaves plain jobs NULL.
func TestMigrateWeb(t *testing.T) {
	pool := emptyPool(t)
	upTo9 := fstest.MapFS{}
	for _, name := range mustList(t) {
		if name < "0010" {
			b, err := migrations.FS.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			upTo9[name] = &fstest.MapFile{Data: b}
		}
	}
	if _, err := store.Migrate(ctx, pool, upTo9); err != nil {
		t.Fatal(err)
	}
	ship := func(env string) map[string]any {
		return map[string]any{"name": "Ship", "kind": "deployment", "environment": map[string]any{"name": env}}
	}
	r, err := createRun(t, pool, store.NewRun{PipelineID: runPipeline(t, pool).ID, Reason: "Manual", SourceBranch: "refs/heads/main",
		Plan: map[string]any{"stages": []any{
			map[string]any{"name": "Staging", "jobs": []any{map[string]any{"name": "Compile", "kind": "job"}, ship("staging")}},
			map[string]any{"name": "Prod", "jobs": []any{ship("production")}},
		}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateStages(ctx, pool, r.ID, []string{"Staging", "Prod"}); err != nil {
		t.Fatal(err)
	}
	// The rows the scheduler wrote before 0010: Ship in Staging is a matrix of two legs.
	if _, err := pool.Exec(ctx, `INSERT INTO run_jobs (run_id, stage_id, name, instance, position, total, kind)
		SELECT $1, s.id, j.name, j.instance, 1, 1, j.kind FROM run_stages s JOIN (VALUES
			('Staging', 'Compile', '', 'job'), ('Staging', 'Ship', 'eu', 'deployment'), ('Staging', 'Ship', 'us', 'deployment'),
			('Prod', 'Ship', '', 'deployment')) AS j(stage, name, instance, kind) ON j.stage = s.name
		WHERE s.run_id = $1`, r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Migrate(ctx, pool, migrations.FS); err != nil {
		t.Fatal(err)
	}
	rows, _ := pool.Query(ctx, `SELECT s.name || '/' || j.name || '/' || j.instance || '=' || coalesce(j.environment, 'NULL')
		FROM run_jobs j JOIN run_stages s ON s.id = j.stage_id WHERE j.run_id = $1 ORDER BY j.id`, r.ID)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	want := []string{"Staging/Compile/=NULL", "Staging/Ship/eu=staging", "Staging/Ship/us=staging", "Prod/Ship/=production"}
	if err != nil || strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("jobs %v, %v; want %v", got, err, want)
	}
	for _, index := range []string{"runs_pipeline_id_idx", "run_jobs_environment_idx", "dispatches_lifecycle_succeeded_idx"} {
		var ok bool
		if err := pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", index).Scan(&ok); err != nil || !ok {
			t.Errorf("index %s missing (%v)", index, err)
		}
	}
}

func mustList(t *testing.T) []string {
	t.Helper()
	entries, err := migrations.FS.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	return names
}
