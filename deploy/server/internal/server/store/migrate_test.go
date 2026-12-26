// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
	"minzo.dev/minzo/migrations"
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
	for _, table := range []string{"users", "projects", "roles", "role_grants", "rbac_state",
		"user_roles", "sessions", "api_tokens", "login_attempts", "audit_log", "audit_chain_state",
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
	// Migration 0011 replaces the permission tables with role_grants and the catalogue (R32).
	for _, table := range []string{"permissions", "role_permissions"} {
		var gone bool
		if err := pool.QueryRow(ctx, "SELECT to_regclass($1) IS NULL", table).Scan(&gone); err != nil || !gone {
			t.Errorf("table %s still exists (%v)", table, err)
		}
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
	pool, upTo6 := migratedBefore(t, "0007")
	pl := oldPipeline(t, pool)
	p := insertID(t, pool, "INSERT INTO pools (name) VALUES ('linux') RETURNING id")
	dispatch := func(pr any, status string) int64 {
		t.Helper()
		r := oldRun(t, pool, pl, "1", "1", nil, pr)
		return insertID(t, pool, "INSERT INTO dispatches (pool_id, run_id, status) VALUES ($1, $2, $3) RETURNING id", p, r, status)
	}
	fork := map[string]any{"number": 7, "isFork": true}
	queuedFork, runningFork, queuedOwn := dispatch(fork, "queued"), dispatch(fork, "running"), dispatch(map[string]any{"number": 8}, "queued")
	if applied, err := store.Migrate(ctx, pool, migrations.FS); err != nil || len(applied) != len(mustList(t))-upTo6 {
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

	env := insertID(t, pool, "INSERT INTO environments (project_id, name) SELECT project_id, 'production' FROM pipelines WHERE id = $1 RETURNING id", pl)
	var run int64
	pool.QueryRow(ctx, "SELECT run_id FROM dispatches WHERE id = $1", queuedOwn).Scan(&run)
	for i, c := range []struct {
		reason string
		env    *int64
		ok     bool
	}{
		{"", nil, true}, {"manual", nil, true}, {"approval", &env, true}, {"lock", &env, true},
		{"lock", nil, false}, {"approval", nil, false}, {"manual", &env, false}, {"", &env, false},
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
	pool, _ := migratedBefore(t, "0010")
	ship := func(env string) map[string]any {
		return map[string]any{"name": "Ship", "kind": "deployment", "environment": map[string]any{"name": env}}
	}
	r := oldRun(t, pool, oldPipeline(t, pool), "1", "1", map[string]any{"stages": []any{
		map[string]any{"name": "Staging", "jobs": []any{map[string]any{"name": "Compile", "kind": "job"}, ship("staging")}},
		map[string]any{"name": "Prod", "jobs": []any{ship("production")}},
	}}, nil)
	// The rows the scheduler wrote before 0010: Ship in Staging is a matrix of two legs.
	if _, err := pool.Exec(ctx, `WITH s AS (INSERT INTO run_stages (run_id, name, position)
			VALUES ($1, 'Staging', 0), ($1, 'Prod', 1) RETURNING id, name)
		INSERT INTO run_jobs (run_id, stage_id, name, instance, position, total, kind)
		SELECT $1, s.id, j.name, j.instance, 1, 1, j.kind FROM s JOIN (VALUES
			('Staging', 'Compile', '', 'job'), ('Staging', 'Ship', 'eu', 'deployment'), ('Staging', 'Ship', 'us', 'deployment'),
			('Prod', 'Ship', '', 'deployment')) AS j(stage, name, instance, kind) ON j.stage = s.name`, r); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Migrate(ctx, pool, migrations.FS); err != nil {
		t.Fatal(err)
	}
	rows, _ := pool.Query(ctx, `SELECT s.name || '/' || j.name || '/' || j.instance || '=' || coalesce(j.environment, 'NULL')
		FROM run_jobs j JOIN run_stages s ON s.id = j.stage_id WHERE j.run_id = $1 ORDER BY j.id`, r)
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

// TestMigrateAccess covers U1: migration 0011 maps the seeded permissions to catalogue grants
// (R32) and adds the User and Own roles (R21), keeps every assignment, backfills creators from the
// audit log (R19), each agent's registering token and each run's commit subject (R66, AE17), and
// checks that a token expires and a robot neither expires nor auto-creates pools (R35, R36).
func TestMigrateAccess(t *testing.T) {
	pool, _ := migratedBefore(t, "0011")
	tan := insertID(t, pool, "INSERT INTO users (username, password_hash) VALUES ('dev.tan', '') RETURNING id")
	if _, err := pool.Exec(ctx, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, 'developer')", tan); err != nil {
		t.Fatal(err)
	}
	pl := oldPipeline(t, pool)
	other := insertID(t, pool, `INSERT INTO pipelines (project_id, name, repository_id, default_branch, yaml_path, status_name)
		SELECT project_id, 'other', repository_id, 'main', 'ci.yml', 'other' FROM pipelines WHERE id = $1 RETURNING id`, pl)
	env := insertID(t, pool, "INSERT INTO environments (project_id, name) SELECT project_id, 'staging' FROM pipelines WHERE id = $1 RETURNING id", pl)
	conn := insertID(t, pool, "SELECT id FROM connections")
	group := insertID(t, pool, `INSERT INTO variable_groups (project_id, name, variables)
		SELECT project_id, 'shared', '{}' FROM pipelines WHERE id = $1 RETURNING id`, pl)
	linux := insertID(t, pool, "INSERT INTO pools (name) VALUES ('linux') RETURNING id")
	token := func(name string) int64 {
		return insertID(t, pool, `INSERT INTO registration_tokens (name, token_hash, allowed_pools, expires_at)
			VALUES ($1::text, sha256($1::text::bytea), '{linux}', now() + interval '7 days') RETURNING id`, name)
	}
	t5, t6 := token("fleet-5"), token("fleet-6")
	agent := insertID(t, pool, `INSERT INTO agents (pool_id, name, secret_hash, enabled) VALUES ($1, 'vm-7', '\x01', true) RETURNING id`, linux)
	for _, a := range []struct {
		actor          any
		action, target string
		id             int64
		data           string
	}{
		{tan, "pipeline.create", "pipeline", pl, `{}`},
		{tan, "environment.create", "environment", env, `{}`},
		{tan, "connection.create", "connection", conn, `{}`},
		{tan, "variablegroup.create", "variablegroup", group, `{}`},
		{nil, "agent.register", "agent", agent, fmt.Sprintf(`{"registrationTokenId": %d}`, t5)},
		{nil, "agent.reregister", "agent", agent, fmt.Sprintf(`{"registrationTokenId": %d}`, t6)},
	} {
		if _, err := pool.Exec(ctx, `INSERT INTO audit_log (actor_user_id, action, target_type, target_id, data)
			VALUES ($1, $2, $3, $4, $5::jsonb)`, a.actor, a.action, a.target, fmt.Sprint(a.id), a.data); err != nil {
			t.Fatal(err)
		}
	}
	oldRun(t, pool, pl, "20261023.2", "20261023.2 Fix the build", nil, nil)
	oldRun(t, pool, pl, "20261023.3", "20261023.3", nil, nil)

	// Only 0011: later migrations add permissions and bump rbac_state (names_migrate_test.go).
	migrateBefore(t, pool, "0012")

	for _, c := range []struct {
		table string
		id    int64
		want  *int64
	}{
		{"pipelines", pl, &tan}, {"pipelines", other, nil}, {"environments", env, &tan},
		{"connections", conn, &tan}, {"variable_groups", group, &tan},
	} {
		var got *int64
		if err := pool.QueryRow(ctx, "SELECT created_by_user_id FROM "+c.table+" WHERE id = $1", c.id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
			t.Errorf("%s %d: created_by_user_id %v, want %v", c.table, c.id, got, c.want)
		}
	}
	var regToken int64
	if err := pool.QueryRow(ctx, "SELECT registration_token_id FROM agents WHERE id = $1", agent).Scan(&regToken); err != nil || regToken != t6 {
		t.Errorf("agent registration_token_id %d, %v; want %d", regToken, err, t6)
	}
	rows, _ := pool.Query(ctx, "SELECT build_number || '=' || source_message || '|' || folder FROM runs JOIN pipelines p ON p.id = pipeline_id ORDER BY runs.id")
	if got, err := pgx.CollectRows(rows, pgx.RowTo[string]); err != nil || strings.Join(got, " ") != "20261023.2=Fix the build| 20261023.3=|" {
		t.Errorf("runs %q, %v", got, err)
	}
	var version, assignments int
	if err := pool.QueryRow(ctx, "SELECT (SELECT version FROM rbac_state), (SELECT count(*) FROM user_roles WHERE user_id = $1 AND role_id = 'developer')",
		tan).Scan(&version, &assignments); err != nil || version != 1 || assignments != 1 {
		t.Errorf("rbac_state version %d, developer assignments %d, %v; want 1, 1", version, assignments, err)
	}

	// The R32 table, written out: `*.read` is every .view but regtokens.view and robots.view, plus
	// audit.verify. admin has no rows: the checker grants it everything.
	all := func(perms ...string) []string {
		var out []string
		for _, p := range perms {
			out = append(out, p+":all")
		}
		return out
	}
	read := all("dashboard.view", "pipelines.view", "runs.view", "approvals.view", "environments.view", "connections.view",
		"variablegroups.view", "securefiles.view", "pools.view", "agents.view", "tasks.view", "guide.view", "users.view",
		"roles.view", "projects.view", "audit.view", "audit.verify")
	developer := append(all("pipelines.create", "pipelines.move", "runs.queue", "runs.authorize", "runs.stage.start", "runs.cancel"), read...)
	want := map[string][]string{
		"admin/Admin":                     nil,
		"release_manager/Release Manager": append(all("runs.queue", "runs.authorize", "runs.stage.start", "runs.cancel", "approvals.decide", "runs.redeploy"), read...),
		"developer/Developer":             developer,
		"viewer/Viewer":                   read,
		"user/User":                       developer,
		"own/Own": append(all("pipelines.create", "tasks.view", "guide.view"), "dashboard.view:own", "pipelines.view:own",
			"pipelines.move:own", "runs.view:own", "runs.queue:own", "runs.cancel:own", "runs.stage.start:own", "approvals.view:own"),
	}
	rows, _ = pool.Query(ctx, `SELECT r.id || '/' || r.name, coalesce(array_agg(g.permission || ':' || g.scope)
			FILTER (WHERE g.role_id IS NOT NULL), '{}')
		FROM roles r LEFT JOIN role_grants g ON g.role_id = r.id GROUP BY r.id`)
	got := map[string][]string{}
	var role string
	var grants []string
	if _, err := pgx.ForEachRow(rows, []any{&role, &grants}, func() error {
		slices.Sort(grants)
		got[role] = grants
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Errorf("roles %v, want %d roles", slices.Sorted(maps.Keys(got)), len(want))
	}
	for r, w := range want {
		slices.Sort(w)
		if g, ok := got[r]; !ok || !slices.Equal(g, w) {
			t.Errorf("%s grants\n got %v\nwant %v", r, g, w)
		}
	}

	for i, c := range []struct {
		kind                string
		expires, autoCreate bool
		ok                  bool
	}{
		{"token", true, false, true}, {"token", true, true, true}, {"robot", false, false, true},
		{"robot", true, false, false}, {"token", false, false, false}, {"robot", false, true, false},
	} {
		_, err := pool.Exec(ctx, `INSERT INTO registration_tokens (name, token_hash, allowed_pools, kind, expires_at, auto_create)
			VALUES ($1::text, sha256($1::text::bytea), '{linux}', $2, CASE WHEN $3 THEN now() + interval '7 days' END, $4)`,
			fmt.Sprint("check-", i), c.kind, c.expires, c.autoCreate)
		if (err == nil) != c.ok {
			t.Errorf("%s with expiry %v, auto-create %v: err %v, want ok %v", c.kind, c.expires, c.autoCreate, err, c.ok)
		}
	}
}

// migratedBefore returns a database with the migrations before version applied, and their count.
func migratedBefore(t *testing.T, version string) (*pgxpool.Pool, int) {
	t.Helper()
	pool := emptyPool(t)
	return pool, migrateBefore(t, pool, version)
}

// migrateBefore applies the migrations before version to pool and returns their count.
func migrateBefore(t *testing.T, pool *pgxpool.Pool, version string) int {
	t.Helper()
	files := fstest.MapFS{}
	for _, name := range mustList(t) {
		if name < version {
			b, err := migrations.FS.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			files[name] = &fstest.MapFile{Data: b}
		}
	}
	if _, err := store.Migrate(ctx, pool, files); err != nil {
		t.Fatal(err)
	}
	return len(files)
}

// insertID runs sql, which returns one id.
func insertID(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(ctx, sql, args...).Scan(&id); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return id
}

// oldPipeline inserts project platform with a connection, a repository and pipeline app, and
// oldRun a run of a pipeline. Migration tests build on old schemas, so these name only the columns
// of migration 0003, never the store's current INSERTs.
func oldPipeline(t *testing.T, pool *pgxpool.Pool) int64 {
	t.Helper()
	return insertID(t, pool, `WITH p AS (INSERT INTO projects (name) VALUES ('platform') RETURNING id),
		c AS (INSERT INTO connections (project_id, name, kind, url, auth_enc, trigger_mode, poll_interval_seconds, report_status)
			SELECT id, 'repos', 'github', 'https://git.example', '', 'webhook', 60, false FROM p RETURNING id, project_id),
		r AS (INSERT INTO repositories (connection_id, path, path_key) SELECT id, 'platform/app', 'platform/app' FROM c RETURNING id)
		INSERT INTO pipelines (project_id, name, repository_id, default_branch, yaml_path, status_name)
		SELECT c.project_id, 'app', r.id, 'main', 'ci.yml', 'app' FROM c, r RETURNING id`)
}

func oldRun(t *testing.T, pool *pgxpool.Pool, pipeline int64, buildNumber, name string, plan, pullRequest any) int64 {
	t.Helper()
	return insertID(t, pool, `INSERT INTO runs (pipeline_id, number, build_number, name, status, reason, source_branch, source_sha,
			plan, pull_request)
		VALUES ($1, (SELECT count(*) + 1 FROM runs WHERE pipeline_id = $1), $2, $3, 'queued', 'Manual', 'refs/heads/main', '', $4, $5)
		RETURNING id`, pipeline, buildNumber, name, plan, pullRequest)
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

// TestMigrateAttempts covers migration 0013 (ADR 0026) on a 0012 database with data: old rows get
// attempt 1 and are current, one current row per stage is enforced while a superseded row and a
// new attempt may share the name, artifacts take a second attempt of one name, the new tables
// exist, and runs.rerun and runs.retain follow runs.queue at its scope.
func TestMigrateAttempts(t *testing.T) {
	pool, _ := migratedBefore(t, "0013")
	if _, err := pool.Exec(ctx, "INSERT INTO roles (id, name) VALUES ('custom', 'Custom')"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO role_grants VALUES ('custom', 'runs.queue', 'own'), ('custom', 'runs.view', 'all')"); err != nil {
		t.Fatal(err)
	}
	pl := oldPipeline(t, pool)
	run := oldRun(t, pool, pl, "20261024.1", "20261024.1", nil, nil)
	stage := insertID(t, pool, "INSERT INTO run_stages (run_id, name, position) VALUES ($1, 'Build', 0) RETURNING id", run)
	job := insertID(t, pool, "INSERT INTO run_jobs (run_id, stage_id, name, position, total, kind) VALUES ($1, $2, 'b', 0, 1, 'job') RETURNING id", run, stage)
	var version int64
	pool.QueryRow(ctx, "SELECT version FROM rbac_state").Scan(&version)

	if _, err := store.Migrate(ctx, pool, migrations.FS); err != nil {
		t.Fatal(err)
	}
	var stageAttempt, jobAttempt, runAttempt int
	var stageOld, jobOld *time.Time
	var carried *int64
	if err := pool.QueryRow(ctx, `SELECT s.attempt, s.superseded_at, j.attempt, j.superseded_at, j.carried_from_job_id, r.attempt
		FROM run_stages s, run_jobs j, runs r WHERE s.id = $1 AND j.id = $2 AND r.id = $3`, stage, job, run).
		Scan(&stageAttempt, &stageOld, &jobAttempt, &jobOld, &carried, &runAttempt); err != nil {
		t.Fatal(err)
	}
	if stageAttempt != 1 || jobAttempt != 1 || runAttempt != 1 || stageOld != nil || jobOld != nil || carried != nil {
		t.Errorf("old rows: attempts %d %d %d, superseded %v %v, carried %v", stageAttempt, jobAttempt, runAttempt, stageOld, jobOld, carried)
	}

	// A second current row of one stage is refused; a superseded one and its next attempt may coexist.
	if _, err := pool.Exec(ctx, "INSERT INTO run_stages (run_id, name, position, attempt) VALUES ($1, 'Build', 0, 2)", run); err == nil {
		t.Error("a second current row of stage Build was accepted")
	}
	if _, err := pool.Exec(ctx, "UPDATE run_stages SET superseded_at = now() WHERE id = $1", stage); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO run_stages (run_id, name, position, attempt) VALUES ($1, 'Build', 0, 2)", run); err != nil {
		t.Errorf("attempt 2 beside a superseded attempt 1: %v", err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO run_stages (run_id, name, position, attempt, superseded_at) VALUES ($1, 'Build', 0, 2, now())", run); err == nil {
		t.Error("attempt 2 of one stage twice was accepted")
	}

	// Artifacts: a name may repeat in another attempt, not inside one.
	linux := insertID(t, pool, "INSERT INTO pools (name) VALUES ('linux') RETURNING id")
	disp := insertID(t, pool, "INSERT INTO dispatches (pool_id, run_id) VALUES ($1, $2) RETURNING id", linux, run)
	sha := strings.Repeat("a", 64)
	artifact := func(key string, attempt int) error {
		_, err := pool.Exec(ctx, `INSERT INTO artifacts (run_id, dispatch_id, name, object_key, sha256, size, attempt)
			VALUES ($1, $2, 'Drop', $3, $4, 1, $5)`, run, disp, key, sha, attempt)
		return err
	}
	if err := artifact("k1", 1); err != nil {
		t.Fatal(err)
	}
	if err := artifact("k2", 2); err != nil {
		t.Errorf("the same artifact name in attempt 2: %v", err)
	}
	if err := artifact("k3", 2); err == nil {
		t.Error("the same artifact name twice in one attempt was accepted")
	}

	var kind string
	if _, err := pool.Exec(ctx, "INSERT INTO timeline (dispatch_id, seq, name, status) VALUES ($1, 0, 'Initialize job', 'running')", disp); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT kind FROM timeline WHERE dispatch_id = $1", disp).Scan(&kind); err != nil || kind != "task" {
		t.Errorf("timeline kind %q, %v; want the default task", kind, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE timeline SET kind = 'bogus'"); err == nil {
		t.Error("an unknown timeline kind was accepted")
	}

	user := insertID(t, pool, "INSERT INTO users (username, password_hash) VALUES ('alice', '') RETURNING id")
	if _, err := pool.Exec(ctx, "INSERT INTO run_leases (run_id, kind, created_by_user_id) VALUES ($1, 'pin', $2)", run, user); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO run_leases (run_id, kind, created_by_user_id) VALUES ($1, 'pin', $2)", run, user); err == nil {
		t.Error("a second pin of one user on one run was accepted")
	}
	if _, err := pool.Exec(ctx, "INSERT INTO run_leases (run_id, kind, created_by_user_id) VALUES ($1, 'recent', $2)", run, user); err == nil {
		t.Error("a stored lease of a derived kind was accepted")
	}
	if _, err := pool.Exec(ctx, "INSERT INTO pipeline_favourites (user_id, pipeline_id) VALUES ($1, $2)", user, pl); err != nil {
		t.Fatal(err)
	}

	var grants string
	if err := pool.QueryRow(ctx, `SELECT string_agg(permission || ' ' || scope, ', ' ORDER BY permission) FROM role_grants
		WHERE role_id = 'custom' AND permission IN ('runs.rerun', 'runs.retain')`).Scan(&grants); err != nil || grants != "runs.rerun own, runs.retain own" {
		t.Errorf("custom role holds %q, %v", grants, err)
	}
	var after int64
	pool.QueryRow(ctx, "SELECT version FROM rbac_state").Scan(&after)
	if after != version+19 { // 0013, 0014, 0015, 0021, 0023, 0024, 0025, 0035, 0037, 0041, 0055, 0057, 0059, 0061, 0062, 0071, 0076, 0082 and 0087 each bump it
		t.Errorf("rbac_state version %d, was %d", after, version)
	}
}

// TestMigrateChatKinds covers migration 0031 (ADR 0049): a webhook's format becomes its kind, the
// URL stays, and saved notify preferences become a personal email channel and leave the document.
func TestMigrateChatKinds(t *testing.T) {
	pool, _ := migratedBefore(t, "0031")
	oldPipeline(t, pool)
	for _, f := range []string{"json", "slack", "teams"} {
		if _, err := pool.Exec(ctx, `INSERT INTO notification_channels (project_id, name, kind, format, url_enc)
			SELECT id, $1, 'webhook', $1, 'sealed' FROM projects`, f); err != nil {
			t.Fatal(err)
		}
	}
	alice := insertID(t, pool, "INSERT INTO users (username, password_hash) VALUES ('alice', '') RETURNING id")
	bob := insertID(t, pool, "INSERT INTO users (username, password_hash) VALUES ('bob', '') RETURNING id")
	if _, err := pool.Exec(ctx, `INSERT INTO user_preferences (user_id, data) VALUES
		($1, '{"theme": "dark", "notifyRunFailed": true, "notifyEmail": "alice@example.com"}'),
		($2, '{"notifyRunFailed": false, "notifyRunSucceeded": false, "notifyEmail": "bob@example.com"}')`, alice, bob); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Migrate(ctx, pool, migrations.FS); err != nil {
		t.Fatal(err)
	}
	var kinds []string
	if err := pool.QueryRow(ctx, `SELECT array_agg(kind || ':' || convert_from(url_enc, 'UTF8') ORDER BY name)
		FROM notification_channels WHERE project_id IS NOT NULL`).Scan(&kinds); err != nil {
		t.Fatal(err)
	}
	if strings.Join(kinds, ",") != "webhook:sealed,slack:sealed,teams:sealed" {
		t.Errorf("converted channels %v", kinds)
	}
	var user int64
	var recipients, events []string
	if err := pool.QueryRow(ctx, `SELECT c.user_id, c.recipients, s.events FROM notification_channels c
		JOIN notification_subscriptions s ON s.channel_id = c.id WHERE c.user_id IS NOT NULL`).Scan(&user, &recipients, &events); err != nil {
		t.Fatal(err) // bob chose no event, so he has no channel: one row only
	}
	if user != alice || recipients[0] != "alice@example.com" || len(events) != 1 || events[0] != store.EventRunFailed {
		t.Errorf("personal channel of %d to %v for %v", user, recipients, events)
	}
	var left int
	pool.QueryRow(ctx, "SELECT count(*) FROM user_preferences WHERE data ? 'notifyEmail' OR data ? 'notifyRunFailed'").Scan(&left)
	var theme string
	pool.QueryRow(ctx, "SELECT data->>'theme' FROM user_preferences WHERE user_id = $1", alice).Scan(&theme)
	if left != 0 || theme != "dark" {
		t.Errorf("%d documents keep notify fields; theme %q", left, theme)
	}
}

// TestMigrateTokensMerge covers migration 0035 (ADR 0056): a robot becomes a registration token
// with a 365-day expiry and the own-agents-only flag, a token keeps its expiry and gets the flag
// off, the robots.* grants become their Tokens equivalents at the narrower of the two scopes, no
// robots.* grant is left to make a role unsaveable, and the historical robot.* audit rows are
// untouched.
func TestMigrateTokensMerge(t *testing.T) {
	pool, _ := migratedBefore(t, "0035")
	mk := func(name, kind string, expires bool) int64 {
		return insertID(t, pool, `INSERT INTO registration_tokens (name, token_hash, allowed_pools, kind, expires_at)
			VALUES ($1::text, sha256($1::text::bytea), '{linux}', $2, CASE WHEN $3 THEN now() + interval '7 days' END)
			RETURNING id`, name, kind, expires)
	}
	robot, token := mk("scaler", "robot", false), mk("fleet", "token", true)
	if _, err := pool.Exec(ctx, `INSERT INTO roles (id, name) VALUES ('botsonly', 'Bots only'), ('mixed', 'Mixed');
		INSERT INTO role_grants VALUES
			('botsonly', 'robots.view', 'own'), ('botsonly', 'robots.create', 'all'),
			('botsonly', 'robots.rotate', 'all'), ('botsonly', 'robots.revoke', 'own'),
			-- mixed already holds regtokens.view at Own, so the All robots.view must not widen it.
			('mixed', 'regtokens.view', 'own'), ('mixed', 'robots.view', 'all');
		INSERT INTO audit_log (action, target_type, target_id, data)
			VALUES ('robot.create', 'robot', '1', '{"name": "scaler"}')`); err != nil {
		t.Fatal(err)
	}
	var version int64
	pool.QueryRow(ctx, "SELECT version FROM rbac_state").Scan(&version)

	if _, err := store.Migrate(ctx, pool, migrations.FS); err != nil {
		t.Fatal(err)
	}

	rows, _ := pool.Query(ctx, `SELECT name || ' ' || own_agents_only || ' ' ||
		round(extract(epoch FROM expires_at - now()) / 86400) FROM registration_tokens ORDER BY id`)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || strings.Join(got, ", ") != "scaler true 365, fleet false 7" {
		t.Errorf("tokens %q, %v", got, err)
	}
	// Both rows are reachable by id now: there is no kind to ask for.
	for _, id := range []int64{robot, token} {
		if _, err := store.RegTokenByID(ctx, pool, id); err != nil {
			t.Errorf("token %d after the merge: %v", id, err)
		}
	}
	rows, _ = pool.Query(ctx, `SELECT role_id || ' ' || permission || ' ' || scope FROM role_grants
		WHERE role_id IN ('botsonly', 'mixed') ORDER BY role_id, permission`)
	got, err = pgx.CollectRows(rows, pgx.RowTo[string])
	want := "botsonly regtokens.create all, botsonly regtokens.renew own, botsonly regtokens.revoke own, " +
		"botsonly regtokens.rotate all, botsonly regtokens.view own, botsonly requests.view own, mixed regtokens.view own"
	if err != nil || strings.Join(got, ", ") != want {
		t.Errorf("grants\n got %q, %v\nwant %q", got, err, want)
	}
	var after int64
	var audits int
	pool.QueryRow(ctx, `SELECT (SELECT version FROM rbac_state),
		(SELECT count(*) FROM audit_log WHERE action = 'robot.create' AND target_type = 'robot')`).Scan(&after, &audits)
	if after != version+12 || audits != 1 { // 0035, 0037, 0041, 0055, 0057, 0059, 0061, 0062, 0071, 0076, 0082 and 0087 each bump it
		t.Errorf("rbac_state version %d, was %d; %d robot.create rows kept", after, version, audits)
	}
}

// TestMigrateAgentVersionsGrant covers migration 0037's only grant path (ADR 0058): the upload
// permission goes to every role that holds tasks.import, because both ship code that agents
// execute as their service account. Admin needs no row; it holds the whole catalogue. 0055 later
// renames that permission agents.versions -> binaries.manage, so the end state names the new id.
func TestMigrateAgentVersionsGrant(t *testing.T) {
	pool, _ := migratedBefore(t, "0037")
	if _, err := pool.Exec(ctx, `INSERT INTO roles (id, name) VALUES ('publisher', 'Publisher'), ('other', 'Other');
		INSERT INTO role_grants VALUES ('publisher', 'tasks.import', 'all'), ('other', 'agents.update', 'all')`); err != nil {
		t.Fatal(err)
	}
	var before int64
	pool.QueryRow(ctx, "SELECT version FROM rbac_state").Scan(&before)
	if _, err := store.Migrate(ctx, pool, migrations.FS); err != nil {
		t.Fatal(err)
	}
	rows, _ := pool.Query(ctx, `SELECT role_id || ' ' || scope FROM role_grants
		WHERE permission = 'binaries.manage' ORDER BY role_id`)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || strings.Join(got, ", ") != "publisher all" {
		t.Errorf("binaries.manage grants %q, %v; want only publisher all", got, err)
	}
	var after int64
	pool.QueryRow(ctx, "SELECT version FROM rbac_state").Scan(&after)
	if after != before+11 { // 0037, 0041, 0055, 0057, 0059, 0061, 0062, 0071, 0076, 0082 and 0087 each bump it
		t.Errorf("rbac_state version %d, was %d; a new permission must bump it so replicas reload", after, before)
	}
}

// TestMigrateTasksDeleteGrant covers migration 0087: tasks.delete goes to every role that holds
// tasks.import, at the same scope, so whoever could import a bundle can take a bad one back.
func TestMigrateTasksDeleteGrant(t *testing.T) {
	pool, _ := migratedBefore(t, "0087")
	if _, err := pool.Exec(ctx, `INSERT INTO roles (id, name) VALUES ('importer', 'Importer'), ('reader', 'Reader');
		INSERT INTO role_grants VALUES ('importer', 'tasks.import', 'all'), ('reader', 'tasks.view', 'all')`); err != nil {
		t.Fatal(err)
	}
	var before int64
	pool.QueryRow(ctx, "SELECT version FROM rbac_state").Scan(&before)
	if _, err := store.Migrate(ctx, pool, migrations.FS); err != nil {
		t.Fatal(err)
	}
	rows, _ := pool.Query(ctx, "SELECT role_id || ' ' || scope FROM role_grants WHERE permission = 'tasks.delete' ORDER BY role_id")
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || strings.Join(got, ", ") != "importer all" {
		t.Errorf("tasks.delete grants %q, %v; want only importer all", got, err)
	}
	var after int64
	pool.QueryRow(ctx, "SELECT version FROM rbac_state").Scan(&after)
	if after != before+1 {
		t.Errorf("rbac_state version %d, was %d; a new permission must bump it so replicas reload", after, before)
	}
}

// TestMigrateEnvironmentsEditGrant covers migration 0041's grant path: environments.edit goes to
// every role that holds environments.create, at the same scope, because whoever may add an
// environment to a project's delivery path may also place it and flag it production. Admin needs
// no row; it holds the whole catalogue.
func TestMigrateEnvironmentsEditGrant(t *testing.T) {
	pool, _ := migratedBefore(t, "0041")
	if _, err := pool.Exec(ctx, `INSERT INTO roles (id, name) VALUES ('envs', 'Envs'), ('checks', 'Checks');
		INSERT INTO role_grants VALUES ('envs', 'environments.create', 'own'),
			('checks', 'environments.checks.edit', 'all')`); err != nil {
		t.Fatal(err)
	}
	var before int64
	pool.QueryRow(ctx, "SELECT version FROM rbac_state").Scan(&before)
	if _, err := store.Migrate(ctx, pool, migrations.FS); err != nil {
		t.Fatal(err)
	}
	rows, _ := pool.Query(ctx, `SELECT role_id || ' ' || scope FROM role_grants
		WHERE permission = 'environments.edit' ORDER BY role_id`)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || strings.Join(got, ", ") != "envs own" {
		t.Errorf("environments.edit grants %q, %v; want only envs own", got, err)
	}
	var after int64
	pool.QueryRow(ctx, "SELECT version FROM rbac_state").Scan(&after)
	if after != before+10 { // 0041, 0055, 0057, 0059, 0061, 0062, 0071, 0076, 0082 and 0087 each bump it
		t.Errorf("rbac_state version %d, was %d; a new permission must bump it so replicas reload", after, before)
	}
}

// TestMigrateEnvironmentsDeleteGrant covers migration 0061's grant path: environments.delete goes
// to every role that holds environments.edit, at the same scope, because whoever may edit a
// project's environments may also remove one. A role that only creates environments gets nothing.
// Admin needs no row; it holds the whole catalogue.
func TestMigrateEnvironmentsDeleteGrant(t *testing.T) {
	pool, _ := migratedBefore(t, "0061")
	if _, err := pool.Exec(ctx, `INSERT INTO roles (id, name) VALUES ('editor', 'Editor'), ('creator', 'Creator');
		INSERT INTO role_grants VALUES ('editor', 'environments.edit', 'own'),
			('creator', 'environments.create', 'all')`); err != nil {
		t.Fatal(err)
	}
	var before int64
	pool.QueryRow(ctx, "SELECT version FROM rbac_state").Scan(&before)
	if _, err := store.Migrate(ctx, pool, migrations.FS); err != nil {
		t.Fatal(err)
	}
	rows, _ := pool.Query(ctx, `SELECT role_id || ' ' || scope FROM role_grants
		WHERE permission = 'environments.delete' ORDER BY role_id`)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || strings.Join(got, ", ") != "editor own" {
		t.Errorf("environments.delete grants %q, %v; want only editor own", got, err)
	}
	var after int64
	pool.QueryRow(ctx, "SELECT version FROM rbac_state").Scan(&after)
	if after != before+6 { // 0061, 0062, 0071, 0076, 0082 and 0087 run after 0060
		t.Errorf("rbac_state version %d, was %d; a new permission must bump it so replicas reload", after, before)
	}
}

// TestMigrateDropRunsRedeploy covers migration 0062: the runs.redeploy grants go with the
// permission, so a role that held it saves again in the role editor, and the version bumps so
// replicas reload. Other grants of the role stay.
func TestMigrateDropRunsRedeploy(t *testing.T) {
	pool, _ := migratedBefore(t, "0062")
	if _, err := pool.Exec(ctx, `INSERT INTO roles (id, name) VALUES ('deployer', 'Deployer');
		INSERT INTO role_grants VALUES ('deployer', 'runs.redeploy', 'own'), ('deployer', 'runs.rerun', 'own')`); err != nil {
		t.Fatal(err)
	}
	var before int64
	pool.QueryRow(ctx, "SELECT version FROM rbac_state").Scan(&before)
	if _, err := store.Migrate(ctx, pool, migrations.FS); err != nil {
		t.Fatal(err)
	}
	rows, _ := pool.Query(ctx, `SELECT role_id || ' ' || permission FROM role_grants
		WHERE role_id = 'deployer' ORDER BY permission`)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || strings.Join(got, ", ") != "deployer runs.rerun" {
		t.Errorf("grants %q, %v; want only deployer runs.rerun", got, err)
	}
	var after int64
	pool.QueryRow(ctx, "SELECT version FROM rbac_state").Scan(&after)
	if after != before+5 {
		t.Errorf("rbac_state version %d, was %d; want a bump by 0062, 0071, 0076, 0082 and 0087", after, before)
	}
}

// TestMigrateDeleteRequestsGrants covers migration 0071 (ADR 0069): a role that can delete one of the
// kinds sees its own delete requests, and a role that could add a pool to an environment still can.
func TestMigrateDeleteRequestsGrants(t *testing.T) {
	pool, _ := migratedBefore(t, "0071")
	if _, err := pool.Exec(ctx, `INSERT INTO roles (id, name) VALUES ('keeper', 'Keeper'), ('editor', 'Editor');
		INSERT INTO role_grants VALUES ('keeper', 'environments.resources.edit', 'own'), ('keeper', 'pools.create', 'all'),
			('keeper', 'connections.delete', 'own'), ('editor', 'environments.resources.edit', 'all')`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Migrate(ctx, pool, migrations.FS); err != nil {
		t.Fatal(err)
	}
	rows, _ := pool.Query(ctx, `SELECT role_id || ' ' || permission || ' ' || scope FROM role_grants
		WHERE role_id IN ('keeper', 'editor') AND permission IN ('requests.view', 'requests.approve', 'environments.pools.add') ORDER BY 1`)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if want := "editor requests.view own, keeper environments.pools.add all, keeper requests.view own"; err != nil || strings.Join(got, ", ") != want {
		t.Errorf("grants %q, %v; want %s", got, err, want)
	}
}

// TestMigrateApprovalRequests covers migration 0076 (ADR 0071): the delete requests stay as history, one
// that waits must be asked for again, and the chosen kinds stay chosen beside the new ones.
func TestMigrateApprovalRequests(t *testing.T) {
	pool, _ := migratedBefore(t, "0076")
	if _, err := pool.Exec(ctx, `INSERT INTO users (username, password_hash) VALUES ('ann', 'h');
		INSERT INTO delete_requests (kind, target_id, name, project, force, body, details, min_approvals, status, requested_by_user_id)
			SELECT 'pool', 7, s, '', false, '', '{"agents": 2}', 1, s, id FROM users, unnest(ARRAY['pending', 'deleted']) s WHERE username = 'ann';
		UPDATE org_settings SET delete_approvals = 2, delete_approval_kinds = '{pool}';
		INSERT INTO roles (id, name) VALUES ('boss', 'Boss'), ('hr', 'HR');
		INSERT INTO role_grants VALUES ('boss', 'deletions.approve', 'all'), ('boss', 'deletions.view', 'all'), ('boss', 'users.edit', 'all'), ('hr', 'users.create', 'all')`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Migrate(ctx, pool, migrations.FS); err != nil {
		t.Fatal(err)
	}
	list := func(sql string) string {
		rows, _ := pool.Query(ctx, sql)
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(got, ", ")
	}
	for sql, want := range map[string]string{
		"SELECT name || ' ' || status || ' ' || kind || ' ' || (events->0->'data'->>'agents') FROM approval_requests ORDER BY id":                          "pending canceled pool.delete 2, deleted done pool.delete 2",
		"SELECT approvals_needed || ' ' || k FROM org_settings, unnest(approval_kinds) k":                                                                  "2 pool.delete, 2 user.create, 2 user.delete, 2 user.roles",
		"SELECT role_id || ' ' || permission || ' ' || scope FROM role_grants WHERE permission LIKE 'requests.%' AND role_id IN ('boss', 'hr') ORDER BY 1": "boss requests.approve all, boss requests.view all, hr requests.view own",
		"SELECT permission FROM role_grants WHERE permission LIKE 'deletions.%'":                                                                           "",
	} {
		if got := list(sql); got != want {
			t.Errorf("%s:\n got %s\nwant %s", sql, got, want)
		}
	}
}

// TestMigrateUserLogins covers 0072 and 0073: a waiting one-time password gets an expiry, unless its
// user is already in through single sign-on, who loses it; and the last login comes from the audit log.
func TestMigrateUserLogins(t *testing.T) {
	pool, _ := migratedBefore(t, "0072")
	user := func(name string, mustChange bool) int64 {
		return insertID(t, pool, "INSERT INTO users (username, password_hash, must_change_password) VALUES ($1, 'h', $2) RETURNING id", name, mustChange)
	}
	waiting, sso, chosen := user("waiting", true), user("sso", true), user("chosen", false)
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{"INSERT INTO sessions (id_hash, user_id, expires_at, via) VALUES ('a', $1, now() + interval '1 day', 'oidc'), ('b', $1, now() + interval '1 day', 'password')", []any{sso}},
		{"INSERT INTO sessions (id_hash, user_id, expires_at, via) VALUES ('c', $1, now() + interval '1 day', 'oidc'), ('d', $1, now() + interval '1 day', 'password')", []any{chosen}},
		{`INSERT INTO audit_log (at, actor_user_id, action, data) VALUES ('2026-12-01', $1, 'auth.login', '{}'),
			('2026-12-02', $1, 'auth.login', '{"via": "oidc"}'), ('2026-12-03', $1, 'auth.logout', '{}'), ('2026-12-04', $2, 'auth.setup_admin', '{}')`, []any{sso, chosen}},
	} {
		if _, err := pool.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	migrateBefore(t, pool, "0074")

	for _, c := range []struct {
		id   int64
		want string
	}{
		{waiting, "hash=h must=true expires=true sessions=0 login=- via=-"},
		{sso, "hash=h must=true expires=true sessions=2 login=2026-12-02 via=oidc"},
		{chosen, "hash=h must=false expires=false sessions=2 login=2026-12-04 via=password"},
	} {
		var got string
		if err := pool.QueryRow(ctx, `SELECT format('hash=%s must=%s expires=%s sessions=%s login=%s via=%s', password_hash, must_change_password::text,
			(otp_expires_at > now() + interval '71 hours') IS TRUE, (SELECT count(*) FROM sessions WHERE user_id = u.id),
			coalesce(to_char(last_login_at, 'YYYY-MM-DD'), '-'), coalesce(last_login_via, '-')) FROM users u WHERE id = $1`, c.id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		got = strings.NewReplacer("expires=t ", "expires=true ", "expires=f ", "expires=false ").Replace(got)
		if got != c.want {
			t.Errorf("user %d:\n got %s\nwant %s", c.id, got, c.want)
		}
	}
}

// TestMigrateSignInMethods: 0074 gives every user the ways in they had: the single sign-on setting and
// the rules for linking by email become options of each user.
func TestMigrateSignInMethods(t *testing.T) {
	for _, c := range []struct {
		name, settings string
		want           map[string]string
	}{
		{"no provider", "", map[string]string{"plain": "local", "waiting": "local must", "linked": "local sso", "made": "sso", "admin": "local", "twostep": "local"}},
		{"links by email", "INSERT INTO oidc_providers (name, issuer, client_id, client_secret, link_by_email) VALUES ('P', 'https://idp.example', 'c', '', true)",
			map[string]string{"plain": "local sso", "waiting": "local sso must", "linked": "local sso", "made": "sso", "admin": "local", "twostep": "local"}},
		{"single sign-on required", `INSERT INTO oidc_providers (name, issuer, client_id, client_secret) VALUES ('P', 'https://idp.example', 'c', '');
			UPDATE auth_settings SET require_sso = true`,
			map[string]string{"plain": "sso", "waiting": "sso", "linked": "sso", "made": "sso", "admin": "local", "twostep": "sso"}},
		{"required, but the provider is off", `INSERT INTO oidc_providers (name, issuer, client_id, client_secret, enabled) VALUES ('P', 'https://idp.example', 'c', '', false);
			UPDATE auth_settings SET require_sso = true`,
			map[string]string{"plain": "local", "waiting": "local must", "linked": "local sso", "made": "sso", "admin": "local", "twostep": "local"}},
	} {
		pool, _ := migratedBefore(t, "0074")
		ids := map[string]int64{}
		for name, hash := range map[string]string{"plain": "h", "waiting": "h", "linked": "h", "made": "", "admin": "h", "twostep": "h"} {
			ids[name] = insertID(t, pool, "INSERT INTO users (username, password_hash, must_change_password) VALUES ($1, $2, $1 = 'waiting') RETURNING id", name, hash)
		}
		for _, q := range []string{
			"INSERT INTO user_identities (issuer, subject, user_id) SELECT 'https://idp.example', username, id FROM users WHERE username IN ('linked', 'made')",
			"INSERT INTO user_roles (user_id, role_id) SELECT id, 'admin' FROM users WHERE username = 'admin'",
			"INSERT INTO user_mfa (user_id, secret, confirmed_at) SELECT id, '', now() FROM users WHERE username = 'twostep'",
			c.settings,
		} {
			if _, err := pool.Exec(ctx, q); err != nil {
				t.Fatal(err)
			}
		}
		migrateBefore(t, pool, "0075")
		for name, id := range ids {
			var got, hash string
			if err := pool.QueryRow(ctx, `SELECT concat_ws(' ', CASE WHEN local_login THEN 'local' END, CASE WHEN sso_login THEN 'sso' END,
				CASE WHEN must_change_password THEN 'must' END), password_hash FROM users WHERE id = $1`, id).Scan(&got, &hash); err != nil {
				t.Fatal(err)
			}
			if got != c.want[name] || (hash == "") != (name == "made") {
				t.Errorf("%s: %s: got %q with password %q, want %q and no password lost", c.name, name, got, hash, c.want[name])
			}
		}
	}
}

// TestMigrateOAuth2SubjectNamespace: 0075 moves linked accounts into the namespace that names their
// subject field, and leaves behind those no single field explains.
func TestMigrateOAuth2SubjectNamespace(t *testing.T) {
	pool, _ := migratedBefore(t, "0075")
	insertID(t, pool, "INSERT INTO users (username, password_hash) VALUES ('ana', 'h') RETURNING id")
	for _, q := range []string{
		"INSERT INTO oidc_providers (kind, name, issuer, client_id, client_secret) VALUES ('oidc', 'O', 'https://idp.example', 'c', '')",
		`INSERT INTO oidc_providers (kind, name, issuer, client_id, client_secret, auth_url, token_url, userinfo_url, sub_claim)
			SELECT 'oauth2', name, 'oauth2:' || me, 'c', '', me, me, me, claim FROM (VALUES ('A', 'https://a.example/me', 'id'),
				('B1', 'https://b.example/me', 'id'), ('B2', 'https://b.example/me', 'login')) v (name, me, claim)`,
		`INSERT INTO user_identities (issuer, subject, user_id) SELECT i, '1', id FROM users,
			unnest(ARRAY['https://idp.example', 'oauth2:https://a.example/me', 'oauth2:https://b.example/me', 'oauth2:https://gone.example/me']) i`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	migrateBefore(t, pool, "0076")
	var providers, identities string
	if err := pool.QueryRow(ctx, `SELECT (SELECT string_agg(issuer, ' ' ORDER BY name) FROM oidc_providers),
		(SELECT string_agg(issuer, ' ' ORDER BY issuer) FROM user_identities)`).Scan(&providers, &identities); err != nil {
		t.Fatal(err)
	}
	if want := store.OAuth2Issuer("https://a.example/me", "id") + " " + store.OAuth2Issuer("https://b.example/me", "id") + " " +
		store.OAuth2Issuer("https://b.example/me", "login") + " https://idp.example"; providers != want {
		t.Errorf("providers %s, want %s", providers, want)
	}
	for _, want := range []string{store.OAuth2Issuer("https://a.example/me", "id"), "oauth2:https://b.example/me", "oauth2:https://gone.example/me", "https://idp.example"} {
		if !slices.Contains(strings.Fields(identities), want) {
			t.Errorf("identities %s, want %s among them", identities, want)
		}
	}
}

// TestMigrateSeveralRoles: 0077 keeps every assignment and lets a user hold more roles in a place, each
// once (ADR 0072).
func TestMigrateSeveralRoles(t *testing.T) {
	pool, _ := migratedBefore(t, "0077")
	ana := insertID(t, pool, "INSERT INTO users (username, password_hash) VALUES ('ana', 'h') RETURNING id")
	web := insertID(t, pool, "INSERT INTO projects (name) VALUES ('web') RETURNING id")
	add := func(role string, project *int64) error {
		_, err := pool.Exec(ctx, "INSERT INTO user_roles (user_id, role_id, project_id) VALUES ($1, $2, $3)", ana, role, project)
		return err
	}
	if err := errors.Join(add("viewer", nil), add("developer", &web)); err != nil {
		t.Fatal(err)
	}
	if add("developer", nil) == nil {
		t.Fatal("two global roles before 0077")
	}
	migrateBefore(t, pool, "0078")
	if err := errors.Join(add("developer", nil), add("viewer", &web)); err != nil {
		t.Fatal(err)
	}
	if add("viewer", nil) == nil || add("developer", &web) == nil {
		t.Error("the same role twice in one place")
	}
	var n int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM user_roles").Scan(&n); err != nil || n != 4 {
		t.Errorf("%d assignments, want 4: %v", n, err)
	}
}

// TestMigrateRolePlaces: after 0078 every role can still be given everywhere (ADR 0073).
func TestMigrateRolePlaces(t *testing.T) {
	pool, _ := migratedBefore(t, "0078")
	if _, err := pool.Exec(ctx, "INSERT INTO roles (id, name) VALUES ('custom', 'Custom')"); err != nil {
		t.Fatal(err)
	}
	migrateBefore(t, pool, "0079")
	var all, both int
	if err := pool.QueryRow(ctx, "SELECT count(*), count(*) FILTER (WHERE assignable = 'both') FROM roles").Scan(&all, &both); err != nil || all < 2 || both != all {
		t.Errorf("%d of %d roles are both: %v", both, all, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE roles SET assignable = 'nowhere'"); err == nil {
		t.Error("an unknown place was stored")
	}
}

// TestMigrateDropRemoteLoginConnections: 0085 deletes the ssh and winrm connections, keeps the
// others, and no new one of those kinds can be stored.
func TestMigrateDropRemoteLoginConnections(t *testing.T) {
	pool, _ := migratedBefore(t, "0085")
	web := insertID(t, pool, "INSERT INTO projects (name) VALUES ('web') RETURNING id")
	if _, err := pool.Exec(ctx, `INSERT INTO connections (project_id, name, kind, url, auth_enc, trigger_mode, poll_interval_seconds, report_status)
		SELECT $1, k, k, 'x', '', 'webhook', 60, false FROM unnest(ARRAY['ssh', 'winrm', 'registry']) k`, web); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Migrate(ctx, pool, migrations.FS); err != nil {
		t.Fatal(err)
	}
	rows, _ := pool.Query(ctx, "SELECT kind FROM connections ORDER BY kind")
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || strings.Join(got, ", ") != "registry" {
		t.Errorf("kinds %q, %v; want only registry", got, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO connections (project_id, name, kind, url, auth_enc, trigger_mode, poll_interval_seconds, report_status)
		VALUES ($1, 'again', 'ssh', 'x', '', 'webhook', 60, false)`, web); err == nil {
		t.Error("an ssh connection was stored after 0085")
	}
}
