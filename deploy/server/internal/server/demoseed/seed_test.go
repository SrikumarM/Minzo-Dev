// SPDX-License-Identifier: Apache-2.0

package demoseed

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ctx = context.Background()

// seeded returns a migrated database that holds the demo data.
func seeded(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := storetest.New(t)
	res, err := Seed(ctx, pool, Options{MasterKey: []byte(strings.Repeat("k", 32)), Password: "demo-password-for-the-test"})
	if err != nil || res.Created == 0 {
		t.Fatalf("Seed: %+v, %v", res, err)
	}
	return pool
}

func count(t *testing.T, db store.DB, q string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(ctx, "SELECT count(*) FROM ("+q+") x", args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}

// TestSeededTimelineAndLogs: every dispatch has the init record, a finished one the finalize
// record after its last step, kinds and masked inputs are stored, a header is snapshotted, and the
// logs have the groups, sections, commands, statistics and the failing step of the design.
func TestSeededTimelineAndLogs(t *testing.T) {
	db := seeded(t)
	if n := count(t, db, `SELECT 1 FROM dispatches d WHERE NOT EXISTS (SELECT 1 FROM timeline t WHERE t.dispatch_id = d.id AND t.seq = 0
		AND t.name = 'Initialize job' AND t.kind = 'init' AND t.status = 'completed')`); n != 0 {
		t.Errorf("%d dispatches have no Initialize job record", n)
	}
	if n := count(t, db, `SELECT 1 FROM dispatches d WHERE d.status = 'finished' AND NOT EXISTS (SELECT 1 FROM timeline t
		WHERE t.dispatch_id = d.id AND t.seq = jsonb_array_length(d.message -> 'steps') + 1 AND t.name = 'Finalize job' AND t.kind = 'finalize')`); n != 0 {
		t.Errorf("%d finished dispatches have no Finalize job record", n)
	}
	if n := count(t, db, `SELECT 1 FROM dispatches d WHERE d.status = 'running' AND EXISTS (SELECT 1 FROM timeline t
		WHERE t.dispatch_id = d.id AND t.kind = 'finalize')`); n != 0 {
		t.Errorf("%d running dispatches have a Finalize record", n)
	}
	for _, kind := range []string{"init", "checkout", "task", "finalize"} {
		if count(t, db, "SELECT 1 FROM timeline WHERE kind = $1", kind) == 0 {
			t.Errorf("no record of kind %q", kind)
		}
	}
	// Inputs: the secret-named ones read ***, and nothing else secret-looking leaks.
	if count(t, db, "SELECT 1 FROM timeline WHERE inputs ->> 'env.REGISTRY_TOKEN' = '***'") == 0 ||
		count(t, db, "SELECT 1 FROM timeline WHERE inputs ->> 'env.DEPLOY_TOKEN' = '***'") == 0 {
		t.Error("no step stores a secret-named input as ***")
	}
	if n := count(t, db, `SELECT 1 FROM timeline t, jsonb_each_text(t.inputs) i WHERE i.key ~* '(token|secret|password|key)' AND i.value <> '***'`); n != 0 {
		t.Errorf("%d secret-named inputs are not masked", n)
	}
	if n := count(t, db, `SELECT 1 FROM dispatches WHERE header IS NULL OR header ->> 'pool' IS NULL OR header ->> 'agent' IS NULL OR header ->> 'os' IS NULL
		OR header ->> 'arch' IS NULL OR header ->> 'agentVersion' IS NULL OR (header ->> 'capabilities')::int < 1`); n != 0 {
		t.Errorf("%d dispatches have an incomplete header", n)
	}

	text := func(where string) int { return count(t, db, "SELECT 1 FROM log_lines WHERE "+where) }
	for _, w := range []string{"step_seq = 0 AND text = '##[group]Job preparation'", "step_seq = 0 AND text = '##[group]Job preparation parameters'",
		"text LIKE '##[section]Starting: %'", "text LIKE '##[section]Finishing: %'", "text LIKE '##[command]%'", "text LIKE '##[error]%'",
		"text LIKE 'Files extracted: %'", "text LIKE 'SHA-256 verified: %'", "text LIKE 'Bytes after packing: %'", "text = 'Issues: 1 errors, 0 warnings'",
		"text LIKE 'Duration: %'", "text = '##[group]Copy files'"} {
		if text(w) == 0 {
			t.Errorf("no log line where %s", w)
		}
	}
	// The failing step: an error line after a group of 40 lines.
	if n := count(t, db, `SELECT 1 FROM log_lines g JOIN log_lines e ON e.dispatch_id = g.dispatch_id AND e.step_seq = g.step_seq
		AND e.text = '##[endgroup]' AND e.line_no - g.line_no = 41 AND g.text = '##[group]Unit test output'
		JOIN log_lines x ON x.dispatch_id = g.dispatch_id AND x.step_seq = g.step_seq AND x.line_no = e.line_no + 1 AND x.text LIKE '##[error]%'`); n == 0 {
		t.Error("no failing step with a 40-line group and an error line")
	}
	// The scroll test: one step log of exactly 600 lines, and no longer one.
	if n := count(t, db, "SELECT 1 FROM log_lines GROUP BY dispatch_id, step_seq HAVING count(*) = 600"); n != 1 {
		t.Errorf("%d step logs of 600 lines, want 1", n)
	}
	if n := count(t, db, "SELECT 1 FROM log_lines GROUP BY dispatch_id, step_seq HAVING count(*) > 600"); n != 0 {
		t.Errorf("%d step logs are longer than 600 lines", n)
	}
}

// TestSeededDeployJobReadsLikeTheSample: the Production deployment job lists its steps in order,
// each with a duration, and Deploy takes the longest.
func TestSeededDeployJobReadsLikeTheSample(t *testing.T) {
	db := seeded(t)
	var id int64
	if err := db.QueryRow(ctx, `SELECT d.id FROM dispatches d JOIN run_jobs j ON j.id = d.job_id WHERE j.environment = 'Production'
		AND d.status = 'finished' ORDER BY d.id LIMIT 1`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Query(ctx, "SELECT name, kind, finished_at - started_at FROM timeline WHERE dispatch_id = $1 ORDER BY seq", id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var names []string
	var longest string
	var most time.Duration
	for rows.Next() {
		var name, kind string
		var d time.Duration
		if err := rows.Scan(&name, &kind, &d); err != nil {
			t.Fatal(err)
		}
		if d <= 0 {
			t.Errorf("step %q has duration %v", name, d)
		}
		if d > most {
			longest, most = name, d
		}
		names = append(names, name)
	}
	want := []string{"Initialize job", "Download artifacts", "Validate Parameters", "Compute release label", "Upload Artifact", "Deploy to production", "Finalize job"}
	if !slices.Equal(names, want) || longest != "Deploy to production" {
		t.Errorf("steps %v, longest %q; want %v", names, longest, want)
	}
	if count(t, db, "SELECT 1 FROM artifacts a JOIN dispatches d ON d.id = a.dispatch_id WHERE d.id = $1 AND a.name = 'plan-production'", id) != 1 {
		t.Error("the Upload Artifact step left no artifact row")
	}
}

// TestSeededRerunsRetentionFavouritesFolders covers attempt 2 of a Test and a Build stage, the
// pins, the derived leases, the stars and the nested folders.
func TestSeededRerunsRetentionFavouritesFolders(t *testing.T) {
	db := seeded(t)
	// Test stage: attempt 1 superseded, attempt 2 Succeeded with two carried jobs and one rerun job.
	var run int64
	var attempt int
	if err := db.QueryRow(ctx, `SELECT r.id, r.attempt FROM runs r JOIN pipelines p ON p.id = r.pipeline_id JOIN run_stages s ON s.run_id = r.id
		WHERE p.name = 'web-ci' AND s.name = 'Test' AND s.attempt = 2`).Scan(&run, &attempt); err != nil || attempt != 2 {
		t.Fatalf("no web-ci run with Test attempt 2: %v (run attempt %d)", err, attempt)
	}
	if n := count(t, db, `SELECT 1 FROM runs WHERE id = $1 AND status = 'completed' AND result = 'Succeeded' AND first_finished_at IS NOT NULL
		AND finished_at > first_finished_at AND NOT status_stale`, run); n != 1 {
		t.Error("the rerun run is not completed again with first_finished_at set")
	}
	if n := count(t, db, `SELECT 1 FROM run_stages WHERE run_id = $1 AND name = 'Test' AND attempt = 1 AND superseded_at IS NOT NULL AND result = 'Failed'`, run); n != 1 {
		t.Error("attempt 1 of the Test stage is not superseded and Failed")
	}
	if n := count(t, db, `SELECT 1 FROM run_stages WHERE run_id = $1 AND name = 'Test' AND attempt = 2 AND superseded_at IS NULL AND result = 'Succeeded'`, run); n != 1 {
		t.Error("attempt 2 of the Test stage is not current and Succeeded")
	}
	if n := count(t, db, "SELECT 1 FROM run_jobs WHERE run_id = $1 AND attempt = 2 AND carried_from_job_id IS NOT NULL AND result = 'Succeeded'", run); n != 2 {
		t.Errorf("%d carried jobs, want 2", n)
	}
	if n := count(t, db, "SELECT 1 FROM run_jobs WHERE run_id = $1 AND attempt = 2 AND carried_from_job_id IS NULL AND superseded_at IS NULL", run); n != 1 {
		t.Errorf("%d rerun jobs of attempt 2, want 1", n)
	}
	if n := count(t, db, "SELECT 1 FROM run_jobs WHERE run_id = $1 AND attempt = 1 AND superseded_at IS NOT NULL", run); n != 3 {
		t.Errorf("%d superseded jobs of attempt 1, want 3", n)
	}
	// Build stage: a second drop artifact.
	if err := db.QueryRow(ctx, `SELECT r.id FROM runs r JOIN run_stages s ON s.run_id = r.id WHERE s.name = 'Build' AND s.attempt = 2`).Scan(&run); err != nil {
		t.Fatalf("no run with Build attempt 2: %v", err)
	}
	if n := count(t, db, "SELECT 1 FROM artifacts WHERE run_id = $1 AND name = 'drop' AND attempt IN (1, 2) GROUP BY name HAVING count(*) = 2", run); n != 1 {
		t.Error("the rerun Build run does not hold drop in attempts 1 and 2")
	}

	// Pins, one by Alice and one by the admin, and the derived leases.
	if n := count(t, db, `SELECT 1 FROM run_leases l JOIN users u ON u.id = l.created_by_user_id WHERE u.username IN ('demo.alice', 'demo.admin')`); n != 2 {
		t.Errorf("%d pins, want 2", n)
	}
	kinds := map[string]bool{}
	rows, err := db.Query(ctx, "SELECT id FROM runs")
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		leases, err := store.RunLeases(ctx, db, id, 1)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range leases {
			kinds[l.Kind] = true
			if l.Kind == store.LeaseEnvironment && l.Ref == "Production" {
				kinds["production"] = true
			}
		}
	}
	for _, k := range []string{store.LeasePin, store.LeaseRedeploySource, "production"} {
		if !kinds[k] {
			t.Errorf("no run holds a %s lease", k)
		}
	}

	// Stars: two for the admin, one for Alice.
	for user, want := range map[string]int{"demo.admin": 2, "demo.alice": 1} {
		if n := count(t, db, "SELECT 1 FROM pipeline_favourites f JOIN users u ON u.id = f.user_id WHERE u.username = $1", user); n != want {
			t.Errorf("%s stars %d pipelines, want %d", user, n, want)
		}
	}

	// Folders: nested records, with pipelines in them.
	for _, path := range []string{"shop/api", "shop/web"} {
		if _, err := store.FolderByPath(ctx, db, "Demo-Shop", path); err != nil {
			t.Errorf("folder %s: %v", path, err)
		}
		if n := count(t, db, "SELECT 1 FROM pipelines WHERE folder = $1", path); n != 2 {
			t.Errorf("%d pipelines in %s, want 2", n, path)
		}
	}

	// The queued fork run stays (TD-125).
	if count(t, db, "SELECT 1 FROM runs WHERE status = 'queued' AND waiting_reason = 'fork'") != 1 {
		t.Error("the queued fork run is gone")
	}
}

// TestSeedTwiceChangesNothing: a second Seed writes no record and no row of the tables this wave added.
func TestSeedTwiceChangesNothing(t *testing.T) {
	db := seeded(t)
	tables := []string{"runs", "run_stages", "run_jobs", "dispatches", "timeline", "log_lines", "artifacts", "run_leases", "pipeline_favourites",
		"pipeline_folders", "pipelines", "approvals", "users", "audit_log"}
	before := rowCounts(t, db, tables)
	res, err := Seed(ctx, db, Options{MasterKey: []byte(strings.Repeat("k", 32)), Password: "another-password"})
	if err != nil || res.Created != 0 {
		t.Fatalf("second Seed: %+v, %v", res, err)
	}
	if after := rowCounts(t, db, tables); !slices.Equal(before, after) {
		t.Errorf("the second Seed changed the rows:\nbefore %v\nafter  %v", before, after)
	}
	for i, tbl := range tables {
		t.Logf("%s=%d", tbl, before[i])
	}
	t.Logf("stages attempt 1=%d attempt 2=%d", count(t, db, "SELECT 1 FROM run_stages WHERE attempt = 1"), count(t, db, "SELECT 1 FROM run_stages WHERE attempt = 2"))
}

func rowCounts(t *testing.T, db store.DB, tables []string) []int {
	out := make([]int, len(tables))
	for i, tbl := range tables {
		out[i] = count(t, db, "SELECT 1 FROM "+tbl)
	}
	return out
}

// TestGuardsStillHold: the seeded database is demo data to the guards, and a project of someone
// else's still refuses.
func TestGuardsStillHold(t *testing.T) {
	db := seeded(t)
	if got, err := Check(ctx, db, true, "http://localhost:8080"); err != nil || len(got) != 0 {
		t.Fatalf("Check of the seeded database: %v, %v", got, err)
	}
	if _, err := store.CreateProject(ctx, db, "real-work"); err != nil {
		t.Fatal(err)
	}
	if got, err := Check(ctx, db, true, ""); err != nil || len(got) != 1 || !strings.Contains(got[0], "not demo data") {
		t.Fatalf("Check with a foreign project: %v, %v", got, err)
	}
}

// TestWizardFallbackConnections: the demo connections are of a kind that lists repositories and
// point at a host that never answers, so the wizard's list answers host_unreachable (502) and the
// typed-path field shows (design 10).
func TestWizardFallbackConnections(t *testing.T) {
	db := seeded(t)
	conn, err := store.ConnectionByName(ctx, db, "Demo-Shop", "shop-github")
	if err != nil {
		t.Fatal(err)
	}
	if !gitprovider.Listable(conn.Kind) {
		t.Fatalf("kind %q is not listable, so the wizard would show the generic answer, not the fallback", conn.Kind)
	}
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	_, err = gitprovider.ListRepositories(c, &http.Client{Timeout: 10 * time.Second}, conn.Kind, conn.URL, gitprovider.Auth{Token: "demo-not-a-token"}, "", "", 25)
	var rl *gitprovider.RateLimitError
	if err == nil || errors.As(err, &rl) {
		t.Fatalf("ListRepositories of %s: %v, want a plain failure that the API answers as host_unreachable", conn.URL, err)
	}
}
