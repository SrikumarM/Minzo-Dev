// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/store"
)

// richRun creates a Succeeded run of pipeline with every kind of row that hangs off a run: a
// deployment job to environment env with a dispatch, its logs, timeline, variables and test
// results, an artifact, an approval with a decision, a counter value, a server result, a
// handled run_finished event and the schedule state that names it. It returns the run and its dispatch.
func richRun(t *testing.T, e *gitEnv, pipeline, env int64, envName string) (run, dispatch int64) {
	t.Helper()
	run = redeploySource(t, e.pool, pipeline)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	if err := e.pool.QueryRow(ctx, "SELECT id FROM dispatches WHERE run_id = $1", run).Scan(&dispatch); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateStages(ctx, e.pool, run, []string{"Deploy"}); err != nil {
		t.Fatal(err)
	}
	st, err := store.StagesOfRun(ctx, e.pool, run)
	if err != nil {
		t.Fatal(err)
	}
	var job int64
	if err := e.pool.QueryRow(ctx, `INSERT INTO run_jobs (run_id, stage_id, name, position, total, kind, environment, status, result,
		started_at, finished_at) VALUES ($1, $2, 'Web', 1, 1, 'deployment', $3, 'completed', 'Succeeded', now(), now()) RETURNING id`,
		run, st[0].ID, envName).Scan(&job); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE dispatches SET job_id = $2, status = 'finished', result = 'Succeeded', finished_at = now() WHERE id = $1`, dispatch, job)
	exec(`INSERT INTO log_lines (dispatch_id, step_seq, line_no, ts, text) VALUES ($1, 1, 1, now(), 'hello')`, dispatch)
	exec(`INSERT INTO timeline (dispatch_id, seq, name, status) VALUES ($1, 1, 'step', 'running')`, dispatch)
	exec(`INSERT INTO run_variables (dispatch_id, step_name, name, run_id, is_output, sealed) VALUES ($1, 's', 'v', $2, true, '\x00')`, dispatch, run)
	exec(`INSERT INTO test_runs (dispatch_id, key, step_seq, title, format, passed, failed, skipped, duration_ms)
		VALUES ($1, 'k', 1, 't', 'JUnit', 1, 0, 0, 0)`, dispatch)
	exec(`INSERT INTO test_coverage (dispatch_id, key, step_seq, format, files, lines_covered, lines_total, branches_covered, branches_total)
		VALUES ($1, 'k', 1, 'Cobertura', 1, 1, 2, 0, 0)`, dispatch)
	exec(`INSERT INTO run_counter_values (run_id, prefix, value) VALUES ($1, 'p', 1)`, run)
	exec(`INSERT INTO run_server_results (run_job_id, step, attempt, status, passed) VALUES ($1, 0, 0, 200, true)`, job)
	a, err := store.CreateApproval(ctx, e.pool, store.NewApproval{RunID: run, StageID: st[0].ID, Kind: "environment", EnvironmentID: env,
		Config: json.RawMessage(`{}`), ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO approval_decisions (approval_id, user_id, decision) VALUES ($1, $2, 'approve')`, a, e.userID("admin"))
	exec(`INSERT INTO environment_locks (environment_id, stage_id, run_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, env, st[0].ID, run)
	exec(`INSERT INTO trigger_events (kind, run_id, processed_at) VALUES ('run_finished', $1, now())`, run)
	exec(`INSERT INTO schedule_state (pipeline_id, schedule_key, branch, last_sha, last_run_id) VALUES ($1, $2, 'main', 'x', $3)`,
		pipeline, fmt.Sprint(run), run)
	return run, dispatch
}

// customRole creates role id with grants (permission to scope) and makes the role matrix reload.
func customRole(t *testing.T, e *env, id string, grants map[string]string) {
	t.Helper()
	if _, err := e.pool.Exec(ctx, "INSERT INTO roles (id, name) VALUES ($1, $1)", id); err != nil {
		t.Fatal(err)
	}
	for perm, scope := range grants {
		if _, err := e.pool.Exec(ctx, "INSERT INTO role_grants (role_id, permission, scope) VALUES ($1, $2, $3)", id, perm, scope); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.pool.Exec(ctx, "UPDATE rbac_state SET version = version + 1"); err != nil {
		t.Fatal(err)
	}
}

// runRows counts, per table, the rows that still name one of runs (or their dispatches).
func runRows(e *gitEnv, runs []int64, dispatches []int64) map[string]int {
	out := map[string]int{}
	for table, sql := range map[string]string{
		"runs":               "SELECT count(*) FROM runs WHERE id = ANY($1)",
		"run_stages":         "SELECT count(*) FROM run_stages WHERE run_id = ANY($1)",
		"run_jobs":           "SELECT count(*) FROM run_jobs WHERE run_id = ANY($1)",
		"dispatches":         "SELECT count(*) FROM dispatches WHERE run_id = ANY($1)",
		"artifacts":          "SELECT count(*) FROM artifacts WHERE run_id = ANY($1)",
		"approvals":          "SELECT count(*) FROM approvals WHERE run_id = ANY($1)",
		"environment_locks":  "SELECT count(*) FROM environment_locks WHERE run_id = ANY($1)",
		"run_leases":         "SELECT count(*) FROM run_leases WHERE run_id = ANY($1)",
		"run_counter_values": "SELECT count(*) FROM run_counter_values WHERE run_id = ANY($1)",
		"run_variables":      "SELECT count(*) FROM run_variables WHERE run_id = ANY($1)",
		"trigger_events":     "SELECT count(*) FROM trigger_events WHERE run_id = ANY($1)",
		"schedule_state":     "SELECT count(*) FROM schedule_state WHERE last_run_id = ANY($1)",
	} {
		out[table] = e.count(sql, runs)
	}
	for table, sql := range map[string]string{
		"log_lines":     "SELECT count(*) FROM log_lines WHERE dispatch_id = ANY($1)",
		"timeline":      "SELECT count(*) FROM timeline WHERE dispatch_id = ANY($1)",
		"test_runs":     "SELECT count(*) FROM test_runs WHERE dispatch_id = ANY($1)",
		"test_coverage": "SELECT count(*) FROM test_coverage WHERE dispatch_id = ANY($1)",
	} {
		out[table] = e.count(sql, dispatches)
	}
	out["approval_decisions"] = e.count(`SELECT count(*) FROM approval_decisions d WHERE NOT EXISTS
		(SELECT 1 FROM approvals a WHERE a.id = d.approval_id)`)
	out["run_server_results"] = e.count(`SELECT count(*) FROM run_server_results s WHERE NOT EXISTS
		(SELECT 1 FROM run_jobs j WHERE j.id = s.run_job_id)`)
	return out
}

func wantNoRows(t *testing.T, got map[string]int) {
	t.Helper()
	for table, n := range got {
		if n != 0 {
			t.Errorf("%d rows of %s remain", n, table)
		}
	}
}

// TestPipelineForceDelete: the preview counts what goes; a force delete needs the exact name,
// refuses while a run is unfinished, then removes the pipeline with every row of its runs and
// queues the objects of its artifacts and cache entries; a downstream run that pinned one of its
// runs can no longer be redeployed, with a clear 409.
func TestPipelineForceDelete(t *testing.T) {
	e, _, _ := queueEnv(t)
	app, err := store.PipelineByName(ctx, e.pool, "platform", "app")
	if err != nil {
		t.Fatal(err)
	}
	env, err := store.CreateEnvironment(ctx, e.pool, "platform", "production")
	if err != nil {
		t.Fatal(err)
	}
	r1, d1 := richRun(t, e, app.ID, env.ID, "production")
	r2, d2 := richRun(t, e, app.ID, env.ID, "production")
	e.pool.Exec(ctx, "INSERT INTO run_leases (run_id, kind, created_by_user_id) VALUES ($1, 'pin', $2)", r2, e.userID("admin"))
	redeploy := createRun(t, e.pool, app.ID, nil, false) // a redeploy of r1 in the same pipeline
	e.pool.Exec(ctx, "UPDATE runs SET reason = 'Redeploy', redeploy_of_run_id = $2, status = 'completed', result = 'Succeeded', finished_at = now() WHERE id = $1",
		redeploy.ID, r1)
	e.pool.Exec(ctx, `INSERT INTO cache_entries (pipeline_id, scope, key, object_key, size) VALUES ($1, 'refs/heads/main', 'k', 'cache/app', 5)`, app.ID)

	consumer, err := store.CreatePipeline(ctx, e.pool, store.NewPipeline{Project: "platform", Name: "consumer", RepositoryID: app.RepositoryID,
		DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: "consumer"})
	if err != nil {
		t.Fatal(err)
	}
	down := redeploySource(t, e.pool, consumer.ID)
	e.pool.Exec(ctx, "UPDATE runs SET resources = $2 WHERE id = $1", down, fmt.Sprintf(`{"build": {"pipeline": %d, "run": %d}}`, app.ID, r1))

	base := "/api/projects/platform/pipelines/" + itoa(app.ID)
	got := e.call("GET", base+"/delete-preview", nil).want(http.StatusOK).json()
	if got["runs"] != float64(3) || got["activeRuns"] != float64(0) || got["artifacts"] != float64(2) || got["artifactBytes"] != float64(6) ||
		got["retainedRuns"] != float64(1) {
		t.Fatalf("preview %v", got)
	}
	if d, _ := got["deployments"].([]any); len(d) != 1 || d[0].(map[string]any)["environment"] != "production" || d[0].(map[string]any)["runs"] != float64(2) {
		t.Errorf("deployments %v", got["deployments"])
	}
	if d, _ := got["downstreamPipelines"].([]any); len(d) != 1 || d[0].(map[string]any)["name"] != "consumer" || d[0].(map[string]any)["runs"] != float64(1) {
		t.Errorf("downstream %v", got["downstreamPipelines"])
	}

	// Without force: 409 naming the count.
	if r := e.call("DELETE", base, nil).want(http.StatusConflict); !strings.Contains(r.Body.String(), "has 3 runs") || r.code() != "conflict" {
		t.Errorf("plain delete: %s", r.Body)
	}
	for _, confirm := range []string{"", "APP", "app "} {
		if c := e.call("DELETE", base+"?force=true", map[string]string{"confirm": confirm}).want(http.StatusBadRequest).code(); c != "confirm_mismatch" {
			t.Errorf("confirm %q: code %q", confirm, c)
		}
	}
	active := createRun(t, e.pool, app.ID, nil, true)
	if c := e.call("DELETE", base+"?force=true", map[string]string{"confirm": "app"}).want(http.StatusConflict).code(); c != "active_runs" {
		t.Errorf("active: code %q", c)
	}
	e.pool.Exec(ctx, "UPDATE runs SET status = 'completed', result = 'Canceled', finished_at = now() WHERE id = $1", active.ID)
	// A downstream run still reading its artifacts blocks it, and so does an unhandled run_finished event.
	e.pool.Exec(ctx, "UPDATE runs SET status = 'running', result = NULL, finished_at = NULL WHERE id = $1", down)
	if c := e.call("DELETE", base+"?force=true", map[string]string{"confirm": "app"}).want(http.StatusConflict).code(); c != "downstream_active" {
		t.Errorf("downstream running: code %q", c)
	}
	if got := e.call("GET", base+"/delete-preview", nil).want(http.StatusOK).json(); got["downstreamActive"] != float64(1) {
		t.Errorf("preview downstreamActive %v", got["downstreamActive"])
	}
	e.pool.Exec(ctx, "UPDATE runs SET status = 'completed', result = 'Succeeded', finished_at = now() WHERE id = $1", down)
	var ev int64
	e.pool.QueryRow(ctx, "INSERT INTO trigger_events (kind, run_id) VALUES ('run_finished', $1) RETURNING id", active.ID).Scan(&ev)
	if c := e.call("DELETE", base+"?force=true", map[string]string{"confirm": "app"}).want(http.StatusConflict).code(); c != "run_finishing" {
		t.Errorf("unhandled event: code %q", c)
	}
	e.pool.Exec(ctx, "UPDATE trigger_events SET processed_at = now() WHERE id = $1", ev)
	// pipelines.delete alone (role user, at All) cannot delete history: that takes runs.delete at All.
	user := e.token(e.user("u.lim", store.Assignment{Role: "user", Project: "platform"}))
	e.do(req{method: "DELETE", path: base + "?force=true", body: map[string]string{"confirm": "app"}, bearer: user}).want(http.StatusForbidden)
	customRole(t, e.env, "own-deleter", map[string]string{"pipelines.view": "all", "pipelines.delete": "all", "runs.view": "all", "runs.delete": "own"})
	ownDeleter := e.token(e.user("o.del", store.Assignment{Role: "own-deleter", Project: "platform"}))
	e.do(req{method: "DELETE", path: base + "?force=true", body: map[string]string{"confirm": "app"}, bearer: ownDeleter}).want(http.StatusForbidden)

	e.call("DELETE", base+"?force=true", map[string]string{"confirm": "app"}).want(http.StatusNoContent)
	wantNoRows(t, runRows(e, []int64{r1, r2, redeploy.ID, active.ID}, []int64{d1, d2}))
	if n := e.count("SELECT count(*) FROM pipelines WHERE id = $1", app.ID) + e.count("SELECT count(*) FROM cache_entries WHERE pipeline_id = $1", app.ID); n != 0 {
		t.Errorf("%d pipeline or cache rows remain", n)
	}
	if n := e.count("SELECT count(*) FROM object_deletions WHERE object_key = ANY($1) AND due_at <= now()",
		[]string{fmt.Sprint("k/", r1), fmt.Sprint("k/", r2), "cache/app"}); n != 3 {
		t.Errorf("%d objects queued for deletion, want 3", n)
	}
	a := e.audits("pipeline.delete")
	if len(a) != 1 || a[0].Data["force"] != true || a[0].Data["runs"] != float64(4) || a[0].Data["artifacts"] != float64(2) {
		t.Errorf("audit %+v", a)
	}
	// The consumer and its run stay; its redeploy now fails cleanly.
	r := e.call("POST", fmt.Sprintf("/api/runs/%d/redeploy", down), nil).want(http.StatusConflict)
	if !strings.Contains(r.Body.String(), fmt.Sprintf("run %d, which its pipeline resources pinned, was deleted with its pipeline", r1)) {
		t.Errorf("downstream redeploy: %s", r.Body)
	}
}

// TestRunDelete: the preview names its artifacts, deployments (current or not) and downstream
// runs; an unfinished, a pinned and a redeploy-source run are refused; a delete removes every row
// of the run, queues its object, keeps the run counter, and the environment's current deployment
// falls back to the previous run. Own reaches only the caller's runs.
func TestRunDelete(t *testing.T) {
	e, _, _ := queueEnv(t)
	app, err := store.PipelineByName(ctx, e.pool, "platform", "app")
	if err != nil {
		t.Fatal(err)
	}
	env, err := store.CreateEnvironment(ctx, e.pool, "platform", "production")
	if err != nil {
		t.Fatal(err)
	}
	older, _ := richRun(t, e, app.ID, env.ID, "production")
	newer, dn := richRun(t, e, app.ID, env.ID, "production")
	consumer, err := store.CreatePipeline(ctx, e.pool, store.NewPipeline{Project: "platform", Name: "consumer", RepositoryID: app.RepositoryID,
		DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: "consumer"})
	if err != nil {
		t.Fatal(err)
	}
	down := redeploySource(t, e.pool, consumer.ID)
	e.pool.Exec(ctx, "UPDATE runs SET resources = $2 WHERE id = $1", down, fmt.Sprintf(`{"build": {"pipeline": %d, "run": %d}}`, app.ID, newer))

	path := func(id int64) string { return "/api/runs/" + itoa(id) }
	got := e.call("GET", path(newer)+"/delete-preview", nil).want(http.StatusOK).json()
	if got["active"] != false || got["retained"] != false || got["artifacts"] != float64(1) || got["artifactBytes"] != float64(3) {
		t.Fatalf("preview %v", got)
	}
	if d, _ := got["deployments"].([]any); len(d) != 1 || d[0].(map[string]any)["environment"] != "production" || d[0].(map[string]any)["current"] != true {
		t.Errorf("deployments %v", got["deployments"])
	}
	if d, _ := got["downstreamRuns"].([]any); len(d) != 1 || d[0].(map[string]any)["id"] != float64(down) || d[0].(map[string]any)["pipeline"] != "consumer" {
		t.Errorf("downstream %v", got["downstreamRuns"])
	}
	if d, _ := e.call("GET", path(older)+"/delete-preview", nil).want(http.StatusOK).json()["deployments"].([]any); len(d) != 1 ||
		d[0].(map[string]any)["current"] != false {
		t.Errorf("older deployments %v", d)
	}

	active := createRun(t, e.pool, app.ID, nil, true)
	if c := e.call("DELETE", path(active.ID), nil).want(http.StatusConflict).code(); c != "active_run" {
		t.Errorf("active: %q", c)
	}
	e.pool.Exec(ctx, "INSERT INTO run_leases (run_id, kind, created_by_user_id) VALUES ($1, 'pin', $2)", older, e.userID("admin"))
	if c := e.call("DELETE", path(older), nil).want(http.StatusConflict).code(); c != "retained" {
		t.Errorf("pinned: %q", c)
	}
	src := redeploySource(t, e.pool, app.ID)
	re := createRun(t, e.pool, app.ID, nil, false)
	e.pool.Exec(ctx, "UPDATE runs SET reason = 'Redeploy', redeploy_of_run_id = $2, status = 'completed', result = 'Succeeded', finished_at = now() WHERE id = $1",
		re.ID, src)
	if c := e.call("DELETE", path(src), nil).want(http.StatusConflict).code(); c != "redeploy_source" {
		t.Errorf("redeploy source: %q", c)
	}

	e.pool.Exec(ctx, "UPDATE runs SET status = 'running', result = NULL, finished_at = NULL WHERE id = $1", down)
	if c := e.call("DELETE", path(newer), nil).want(http.StatusConflict).code(); c != "downstream_active" {
		t.Errorf("downstream running: %q", c)
	}
	e.pool.Exec(ctx, "UPDATE runs SET status = 'completed', result = 'Succeeded', finished_at = now() WHERE id = $1", down)
	var ev int64
	e.pool.QueryRow(ctx, "INSERT INTO trigger_events (kind, run_id) VALUES ('run_finished', $1) RETURNING id", newer).Scan(&ev)
	if got := e.call("GET", path(newer)+"/delete-preview", nil).want(http.StatusOK).json(); got["finishing"] != true {
		t.Errorf("preview finishing %v", got["finishing"])
	}
	if c := e.call("DELETE", path(newer), nil).want(http.StatusConflict).code(); c != "run_finishing" {
		t.Errorf("unhandled event: %q", c)
	}
	e.pool.Exec(ctx, "UPDATE trigger_events SET processed_at = now() WHERE id = $1", ev)

	var counter int64
	e.pool.QueryRow(ctx, "SELECT run_counter FROM pipelines WHERE id = $1", app.ID).Scan(&counter)
	e.call("DELETE", path(newer), nil).want(http.StatusNoContent)
	// The schedule state that named it moves to the pipeline's newest other run, keeping its commit.
	var moved int64
	var sha string
	if err := e.pool.QueryRow(ctx, "SELECT last_run_id, last_sha FROM schedule_state WHERE schedule_key = $1", fmt.Sprint(newer)).Scan(&moved, &sha); err != nil ||
		moved == newer || sha != "x" {
		t.Errorf("schedule state of the deleted run: run %d, sha %q, %v", moved, sha, err)
	}
	wantNoRows(t, runRows(e, []int64{newer}, []int64{dn}))
	if n := e.count("SELECT count(*) FROM object_deletions WHERE object_key = $1 AND due_at <= now()", fmt.Sprint("k/", newer)); n != 1 {
		t.Errorf("artifact object not queued")
	}
	var after int64
	e.pool.QueryRow(ctx, "SELECT run_counter FROM pipelines WHERE id = $1", app.ID).Scan(&after)
	if after != counter {
		t.Errorf("run counter %d, was %d", after, counter)
	}
	if n := e.count("SELECT count(*) FROM runs WHERE id = ANY($1)", []int64{older, down}); n != 2 {
		t.Errorf("%d of the other runs remain, want 2", n)
	}
	// The older run is the environment's current deployment again.
	if d, _ := e.call("GET", path(older)+"/delete-preview", nil).want(http.StatusOK).json()["deployments"].([]any); len(d) != 1 ||
		d[0].(map[string]any)["current"] != true {
		t.Errorf("older run after the delete: %v", d)
	}
	a := e.audits("run.delete")
	if len(a) != 1 || a[0].TargetID != itoa(newer) || a[0].Data["pipeline"] != "app" || a[0].Data["artifacts"] != float64(1) {
		t.Errorf("audit %+v", a)
	}
	r := e.call("POST", fmt.Sprintf("/api/runs/%d/redeploy", down), nil).want(http.StatusConflict)
	if !strings.Contains(r.Body.String(), "was deleted") {
		t.Errorf("downstream redeploy: %s", r.Body)
	}
	e.call("DELETE", path(newer), nil).want(http.StatusNotFound)

	// runs.delete is the admin's only by default; at Own a run the caller requested goes and
	// another's is hidden.
	user := e.token(e.user("u.lim", store.Assignment{Role: "user", Project: "platform"}))
	e.do(req{method: "DELETE", path: path(older), bearer: user}).want(http.StatusForbidden)
	customRole(t, e.env, "own-deleter", map[string]string{"runs.view": "own", "runs.delete": "own"})
	own := e.user("dev.tan", store.Assignment{Role: "own-deleter", Project: "platform"})
	tok := e.token(own)
	mine := finishedRun(t, e.pool, app.ID, own.ID, "Succeeded", "Succeeded", "Succeeded", nil)
	e.do(req{method: "DELETE", path: path(mine), bearer: tok}).want(http.StatusNoContent)
	other := finishedRun(t, e.pool, app.ID, 0, "Succeeded", "Succeeded", "Succeeded", nil)
	e.do(req{method: "DELETE", path: path(other), bearer: tok}).want(http.StatusNotFound)
}

// TestPipelineDisable: a disabled pipeline refuses a queue and a redeploy with 409
// pipeline_disabled, still reruns an existing run, and queues again once resumed; both actions are
// idempotent and audited once per change; Own reaches only the caller's pipelines.
func TestPipelineDisable(t *testing.T) {
	e, queue, _ := queueEnv(t)
	app, err := store.PipelineByName(ctx, e.pool, "platform", "app")
	if err != nil {
		t.Fatal(err)
	}
	base := "/api/projects/platform/pipelines/" + itoa(app.ID)
	src := redeploySource(t, e.pool, app.ID)
	failed := finishedRun(t, e.pool, app.ID, 0, "Failed", "Skipped", "Failed", nil)

	if got := e.call("POST", base+"/disable", nil).want(http.StatusOK).json(); got["enabled"] != false {
		t.Fatalf("disable %v", got)
	}
	e.call("POST", base+"/disable", nil).want(http.StatusOK)
	if got := e.call("GET", "/api/projects/platform/pipelines", nil).want(http.StatusOK).json(); got["items"].([]any)[0].(map[string]any)["enabled"] != false {
		t.Errorf("list %v", got)
	}
	r := e.call("POST", queue, map[string]any{}).want(http.StatusConflict)
	if r.code() != "pipeline_disabled" || !strings.Contains(r.Body.String(), "pipeline app is disabled; resume it to queue runs") {
		t.Errorf("queue: %s", r.Body)
	}
	if c := e.call("POST", fmt.Sprintf("/api/runs/%d/redeploy", src), nil).want(http.StatusConflict).code(); c != "pipeline_disabled" {
		t.Errorf("redeploy: %q", c)
	}
	e.call("POST", rerunPath(failed, "Build"), nil).want(http.StatusAccepted)

	if got := e.call("POST", base+"/resume", nil).want(http.StatusOK).json(); got["enabled"] != true {
		t.Fatalf("resume %v", got)
	}
	e.call("POST", base+"/resume", nil).want(http.StatusOK)
	e.call("POST", queue, map[string]any{}).want(http.StatusCreated)
	if d, r := len(e.audits("pipeline.disable")), len(e.audits("pipeline.resume")); d != 1 || r != 1 {
		t.Errorf("%d disable and %d resume audit rows, want 1 each", d, r)
	}

	// Own: the admin created app, so it is hidden from an Own caller; their own pipeline is not.
	own := e.user("dev.tan", store.Assignment{Role: "own", Project: "platform"})
	tok := e.token(own)
	e.do(req{method: "POST", path: base + "/disable", bearer: tok}).want(http.StatusNotFound)
	mine, err := store.CreatePipeline(ctx, e.pool, store.NewPipeline{Project: "platform", Name: "mine", RepositoryID: app.RepositoryID,
		DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: "mine", CreatedByUserID: own.ID})
	if err != nil {
		t.Fatal(err)
	}
	e.do(req{method: "POST", path: "/api/projects/platform/pipelines/" + itoa(mine.ID) + "/disable", bearer: tok}).want(http.StatusOK)
}

// TestPoolDelete: an unused pool goes; one in use is refused with what uses it; a force delete
// needs the exact name, refuses while jobs are queued for the pool, then deletes its agents (their
// secrets stop working), takes it out of the tokens naming it (deleting one left with no pool), keeps
// finished dispatches without a pool, and is audited.
func TestPoolDelete(t *testing.T) {
	e := newEnv(t)
	admin := e.token(e.user("admin", global("admin")))
	call := func(method, path string, body any) resp {
		return e.do(req{method: method, path: path, body: body, bearer: admin})
	}
	g := &gitEnv{env: e} // for its count helper
	empty, _ := store.CreatePool(ctx, e.pool, "empty", "", false)
	call("DELETE", "/api/pools/"+itoa(empty.ID), nil).want(http.StatusNoContent)
	call("DELETE", "/api/pools/"+itoa(empty.ID), nil).want(http.StatusNotFound)

	build, _ := store.CreatePool(ctx, e.pool, "build", "", false)
	store.CreatePool(ctx, e.pool, "other", "", false)
	only := e.regToken(store.RegToken{Name: "only-build", AllowedPools: []string{"Build"}})
	e.regToken(store.RegToken{Name: "both", AllowedPools: []string{"build", "other"}})
	e.regToken(store.RegToken{Name: "bot", AllowedPools: []string{"build"}, OwnAgentsOnly: true})
	e.regToken(store.RegToken{Name: "old-build", AllowedPools: []string{"build"}})
	e.pool.Exec(ctx, "UPDATE registration_tokens SET revoked_at = now() WHERE name = 'old-build'")
	agent, secret := e.agent(only, "a1", "build")
	both := e.regToken(store.RegToken{Name: "both2", AllowedPools: []string{"other"}})
	elsewhere, _ := e.agent(both, "a2", "other")
	// An agent of another pool whose owner is only-build: that token is revoked, not deleted.
	e.pool.Exec(ctx, "UPDATE agents SET registration_token_id = (SELECT id FROM registration_tokens WHERE name = 'only-build') WHERE id = $1", elsewhere)
	store.CreateProject(ctx, e.pool, "platform")
	env, err := store.CreateEnvironment(ctx, e.pool, "platform", "production")
	if err != nil {
		t.Fatal(err)
	}
	e.pool.Exec(ctx, "INSERT INTO environment_resources (environment_id, agent_id, name) VALUES ($1, $2, 'a1')", env.ID, agent)
	var finished int64
	if err := e.pool.QueryRow(ctx, `INSERT INTO dispatches (pool_id, status, result, finished_at) VALUES ($1, 'finished', 'Succeeded', now())
		RETURNING id`, build.ID).Scan(&finished); err != nil {
		t.Fatal(err)
	}

	path := "/api/pools/" + itoa(build.ID)
	got := call("GET", path+"/delete-preview", nil).want(http.StatusOK).json()
	if got["agents"] != float64(1) || fmt.Sprint(got["tokens"]) != "[only-build both bot]" ||
		fmt.Sprint(got["deletedTokens"]) != "[only-build bot old-build]" ||
		fmt.Sprint(got["resources"]) != "[map[environment:production name:a1 project:platform]]" || got["activeDispatches"] != float64(0) {
		t.Fatalf("preview %v", got)
	}
	// A revoked or expired token alone does not block a plain delete.
	quiet, _ := store.CreatePool(ctx, e.pool, "quiet", "", false)
	e.regToken(store.RegToken{Name: "old-quiet", AllowedPools: []string{"quiet"}})
	e.pool.Exec(ctx, "UPDATE registration_tokens SET revoked_at = now() WHERE name = 'old-quiet'")
	call("DELETE", "/api/pools/"+itoa(quiet.ID), nil).want(http.StatusNoContent)
	if n := g.count("SELECT count(*) FROM registration_tokens WHERE name = 'old-quiet'"); n != 0 {
		t.Errorf("the revoked token left with no pool remains")
	}
	// pools.delete alone cannot delete agents or tokens.
	customRole(t, e, "pooler", map[string]string{"pools.view": "all", "pools.delete": "all"})
	pooler := e.token(e.user("p.ong", global("pooler")))
	e.do(req{method: "DELETE", path: "/api/pools/" + itoa(build.ID) + "?force=true", body: map[string]string{"confirm": "build"},
		bearer: pooler}).want(http.StatusForbidden)
	r := call("DELETE", path, nil).want(http.StatusConflict)
	if r.code() != "pool_in_use" || !strings.Contains(r.Body.String(), "1 agents") ||
		!strings.Contains(r.Body.String(), "only-build, both, bot") {
		t.Errorf("in use: %s", r.Body)
	}
	if c := call("DELETE", path+"?force=true", map[string]string{"confirm": "Build"}).want(http.StatusBadRequest).code(); c != "confirm_mismatch" {
		t.Errorf("confirm: %q", c)
	}
	var queued int64
	e.pool.QueryRow(ctx, "INSERT INTO dispatches (pool_id) VALUES ($1) RETURNING id", build.ID).Scan(&queued)
	if c := call("DELETE", path+"?force=true", map[string]string{"confirm": "build"}).want(http.StatusConflict).code(); c != "active_dispatches" {
		t.Errorf("queued job: %q", c)
	}
	e.pool.Exec(ctx, "DELETE FROM dispatches WHERE id = $1", queued)

	call("DELETE", path+"?force=true", map[string]string{"confirm": "build"}).want(http.StatusNoContent)
	if n := g.count("SELECT count(*) FROM pools WHERE id = $1", build.ID) + g.count("SELECT count(*) FROM agents WHERE id = $1", agent); n != 0 {
		t.Errorf("%d pool or agent rows remain", n)
	}
	e.heartbeat(secret, protocol.HeartbeatRequest{}).want(http.StatusUnauthorized)
	var pools []string
	e.pool.QueryRow(ctx, "SELECT allowed_pools FROM registration_tokens WHERE name = 'both'").Scan(&pools)
	if fmt.Sprint(pools) != "[other]" {
		t.Errorf("token both has pools %v", pools)
	}
	if n := g.count("SELECT count(*) FROM registration_tokens WHERE name IN ('old-build', 'bot')"); n != 0 {
		t.Errorf("%d emptied tokens remain", n)
	}
	if n := g.count("SELECT count(*) FROM registration_tokens WHERE name = 'only-build' AND revoked_at IS NOT NULL"); n != 1 {
		t.Errorf("only-build, which owns an agent of another pool, was not kept revoked")
	}
	if n := g.count("SELECT count(*) FROM agents WHERE id = $1 AND registration_token_id IS NOT NULL", elsewhere); n != 1 {
		t.Errorf("the agent of another pool lost its owner")
	}
	if n := g.count("SELECT count(*) FROM environment_resources WHERE agent_id = $1", agent); n != 0 {
		t.Errorf("the deleted agent's resource remains")
	}
	if n := g.count("SELECT count(*) FROM dispatches WHERE id = $1 AND pool_id IS NULL", finished); n != 1 {
		t.Errorf("the finished dispatch did not keep its row without a pool")
	}
	a := e.audits("pool.delete")
	if len(a) != 3 || a[2].Data["force"] != true || a[2].Data["agents"] != float64(1) {
		t.Errorf("audit %+v", a)
	}

	// pools.delete is Admin only by default.
	dev := e.token(e.user("dev", global("developer")))
	p, _ := store.CreatePool(ctx, e.pool, "kept", "", false)
	e.do(req{method: "DELETE", path: "/api/pools/" + itoa(p.ID), bearer: dev}).want(http.StatusForbidden)
}

// TestEnvironmentDelete: an empty environment goes with a plain delete; one with resources is
// refused until a force delete names it, which detaches the resources (their agents stay) and
// removes its checks; an environment with a live deployment (a held lock) or with approval history
// is refused even with force, and the run history is left intact; the action is Admin-only by
// default and audited.
func TestEnvironmentDelete(t *testing.T) {
	e, _, _ := queueEnv(t)
	app, err := store.PipelineByName(ctx, e.pool, "platform", "app")
	if err != nil {
		t.Fatal(err)
	}

	// An empty environment: a plain delete removes it, and a second is 404.
	empty, err := store.CreateEnvironment(ctx, e.pool, "platform", "sandbox")
	if err != nil {
		t.Fatal(err)
	}
	e.call("DELETE", "/api/environments/"+itoa(empty.ID), nil).want(http.StatusNoContent)
	e.call("DELETE", "/api/environments/"+itoa(empty.ID), nil).want(http.StatusNotFound)

	// An environment with a resource and a check: a plain delete is refused, a force delete needs
	// the exact name, then detaches the resource and drops the check.
	staging, err := store.CreateEnvironment(ctx, e.pool, "platform", "staging")
	if err != nil {
		t.Fatal(err)
	}
	var agent int64
	if err := e.pool.QueryRow(ctx, `INSERT INTO agents (pool_id, name, enabled, secret_hash)
		SELECT id, 'stg-01', true, '\x00'::bytea FROM pools WHERE name = 'linux' RETURNING id`).Scan(&agent); err != nil {
		t.Fatal(err)
	}
	e.pool.Exec(ctx, `INSERT INTO environment_resources (environment_id, agent_id, name) VALUES ($1, $2, 'stg-01')`, staging.ID, agent)
	e.pool.Exec(ctx, `INSERT INTO environment_checks (environment_id, ordinal, kind, config) VALUES ($1, 1, 'approval', '{}')`, staging.ID)

	base := "/api/environments/" + itoa(staging.ID)
	if r := e.call("DELETE", base, nil).want(http.StatusConflict); r.code() != "environment_in_use" || !strings.Contains(r.Body.String(), "1 resources") {
		t.Errorf("plain delete: %s", r.Body)
	}
	for _, confirm := range []string{"", "STAGING", "staging "} {
		if c := e.call("DELETE", base+"?force=true", map[string]string{"confirm": confirm}).want(http.StatusBadRequest).code(); c != "confirm_mismatch" {
			t.Errorf("confirm %q: code %q", confirm, c)
		}
	}
	e.call("DELETE", base+"?force=true", map[string]string{"confirm": "staging"}).want(http.StatusNoContent)
	if n := e.count("SELECT count(*) FROM environments WHERE id = $1", staging.ID) +
		e.count("SELECT count(*) FROM environment_resources WHERE environment_id = $1", staging.ID) +
		e.count("SELECT count(*) FROM environment_checks WHERE environment_id = $1", staging.ID); n != 0 {
		t.Errorf("%d environment, resource or check rows remain", n)
	}
	if n := e.count("SELECT count(*) FROM agents WHERE id = $1", agent); n != 1 {
		t.Error("the detached resource's agent was deleted")
	}

	// An environment with a past deployment that holds its lock and left an approval: a force delete
	// is refused, and the run keeps every one of its rows.
	prod, err := store.CreateEnvironment(ctx, e.pool, "platform", "production")
	if err != nil {
		t.Fatal(err)
	}
	run, dispatch := richRun(t, e, app.ID, prod.ID, "production")
	pbase := "/api/environments/" + itoa(prod.ID)
	if c := e.call("DELETE", pbase+"?force=true", map[string]string{"confirm": "production"}).want(http.StatusConflict).code(); c != "environment_locked" {
		t.Errorf("held lock: code %q", c)
	}
	// With the lock gone the approval history still refuses it.
	e.pool.Exec(ctx, "DELETE FROM environment_locks WHERE environment_id = $1", prod.ID)
	if c := e.call("DELETE", pbase+"?force=true", map[string]string{"confirm": "production"}).want(http.StatusConflict).code(); c != "approval_history" {
		t.Errorf("approval history: code %q", c)
	}
	if n := e.count("SELECT count(*) FROM runs WHERE id = $1", run) + e.count("SELECT count(*) FROM approvals WHERE run_id = $1", run); n != 2 {
		t.Errorf("the refused delete lost run or approval rows: %d of 2 remain", n)
	}
	_ = dispatch

	// An environment with a queued or running deployment job is refused even with force.
	qa, err := store.CreateEnvironment(ctx, e.pool, "platform", "qa")
	if err != nil {
		t.Fatal(err)
	}
	active := createRun(t, e.pool, app.ID, nil, true)
	if err := store.CreateStages(ctx, e.pool, active.ID, []string{"Deploy"}); err != nil {
		t.Fatal(err)
	}
	st, err := store.StagesOfRun(ctx, e.pool, active.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.pool.Exec(ctx, `INSERT INTO run_jobs (run_id, stage_id, name, position, total, kind, environment, status)
		VALUES ($1, $2, 'Web', 1, 1, 'deployment', 'qa', 'running')`, active.ID, st[0].ID)
	if c := e.call("DELETE", "/api/environments/"+itoa(qa.ID)+"?force=true", map[string]string{"confirm": "qa"}).want(http.StatusConflict).code(); c != "active_deployment" {
		t.Errorf("running deployment: code %q", c)
	}

	// environments.delete is Admin only by default; a developer in the project is refused.
	dev := e.token(e.user("e.dev", store.Assignment{Role: "developer", Project: "platform"}))
	e.do(req{method: "DELETE", path: pbase, bearer: dev}).want(http.StatusForbidden)

	a := e.audits("environment.delete")
	if len(a) != 2 || a[1].Data["force"] != true || a[1].Data["resources"] != float64(1) || a[1].Data["name"] != "staging" {
		t.Errorf("audit %+v", a)
	}
}

// TestProjectDelete: the preview counts one of every child a project can hold; a plain delete of a
// project that holds anything is refused with what it holds; a force delete needs the exact name,
// the permission that guards each kind of child at All in that project, and no unfinished or
// downstream-read run; then the project goes with everything inside it, its artifact and cache
// objects are queued for the sweeper, its SSO group mappings are stripped, and a sibling project
// and the detached agent are left alone.
func TestProjectDelete(t *testing.T) {
	e, _, _ := queueEnv(t)
	app, err := store.PipelineByName(ctx, e.pool, "platform", "app")
	if err != nil {
		t.Fatal(err)
	}
	env, err := store.CreateEnvironment(ctx, e.pool, "platform", "production")
	if err != nil {
		t.Fatal(err)
	}
	r1, d1 := richRun(t, e, app.ID, env.ID, "production")
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	exec(`INSERT INTO cache_entries (pipeline_id, scope, key, object_key, size) VALUES ($1, 'refs/heads/main', 'k', 'cache/app', 5)`, app.ID)
	group := func(project, name string) {
		t.Helper()
		if _, err := store.CreateVariableGroup(ctx, e.pool, store.VariableGroup{Project: project, Name: name,
			Variables: map[string]store.GroupVariable{}, Secrets: []byte{0}}); err != nil {
			t.Fatal(err)
		}
	}
	group("platform", "shared")
	if err := store.InTx(ctx, e.pool, func(tx pgx.Tx) error {
		for _, path := range []string{"Web", "Web/Frontend"} { // nested: the child goes too
			if _, err := store.CreateFolder(ctx, tx, "platform", path, 0); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateSecureFile(ctx, e.pool, store.SecureFile{Project: "platform", Name: "cert.pem", Size: 1,
		Content: []byte{0}}, e.userID("admin")); err != nil {
		t.Fatal(err)
	}
	ch, err := store.CreateChannel(ctx, e.pool, store.NotificationChannel{Project: "platform", Name: "team", Kind: "webhook",
		URLEnc: []byte{1}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO notification_subscriptions (channel_id, pipeline_id, events) VALUES ($1, $2, '{run.failed}')`, ch.ID, app.ID)
	// An agent of the global pool with a resource in the project's environment: it is detached, not deleted.
	var agent int64
	if err := e.pool.QueryRow(ctx, `INSERT INTO agents (pool_id, name, enabled, secret_hash)
		SELECT id, 'web-01', true, '\x00'::bytea FROM pools WHERE name = 'linux' RETURNING id`).Scan(&agent); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO environment_resources (environment_id, agent_id, name) VALUES ($1, $2, 'web-01')`, env.ID, agent)
	// A sibling project with the same kinds of rows: nothing below may touch it.
	store.CreateProject(ctx, e.pool, "payments")
	if _, err := store.CreateEnvironment(ctx, e.pool, "payments", "production"); err != nil {
		t.Fatal(err)
	}
	group("payments", "shared")
	// A library applied to both projects, syncing from a connection of platform: it keeps its row,
	// loses the link to the deleted project and loses its sync.
	var lib int64
	if err := store.InTx(ctx, e.pool, func(tx pgx.Tx) error {
		l, err := store.CreateTemplateLibrary(ctx, tx, store.TemplateLibrary{Name: "shared-templates",
			Projects: []string{"platform", "payments"}})
		lib = l.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE template_libraries SET sync_connection_id = (SELECT c.id FROM connections c JOIN projects p ON p.id = c.project_id
		WHERE p.name = 'platform') WHERE id = $1`, lib)
	exec(`INSERT INTO oidc_providers (name, issuer, client_id, client_secret, group_claim, group_roles)
		VALUES ('idp', 'https://idp', 'c', '\x00', 'groups', $1::jsonb)`, `[{"group":"g1","role":"user","project":"PLATFORM"},
			{"group":"g2","role":"user","project":"payments"}]`)
	// c.tan holds a role only here, so the delete leaves them with no access at all.
	e.user("c.tan", store.Assignment{Role: "user", Project: "platform"})

	id := int64(e.count("SELECT id FROM projects WHERE name = 'platform'"))
	base := "/api/projects/" + itoa(id)
	got := e.call("GET", base+"/delete-preview", nil).want(http.StatusOK).json()
	if got["pipelines"] != float64(1) || got["runs"] != float64(1) || got["environments"] != float64(1) ||
		got["connections"] != float64(1) || got["variableGroups"] != float64(1) || got["secureFiles"] != float64(1) ||
		got["folders"] != float64(2) || got["roleUsers"] != float64(1) ||
		got["channels"] != float64(1) || got["libraries"] != float64(1) || got["ssoMappings"] != float64(1) ||
		got["artifactBytes"] != float64(3) || got["cacheBytes"] != float64(5) {
		t.Fatalf("preview %v", got)
	}
	if fmt.Sprint(got["resources"]) != "[map[agent:web-01 environment:production name:web-01]]" ||
		fmt.Sprint(got["onlyHereUsers"]) != "[c.tan]" || fmt.Sprint(got["syncConnections"]) != "[shared-templates]" {
		t.Fatalf("preview lists %v %v %v", got["resources"], got["onlyHereUsers"], got["syncConnections"])
	}
	if got["activeRuns"] != float64(0) || got["downstreamActive"] != float64(0) || got["finishing"] != float64(0) {
		t.Errorf("blockers %v", got)
	}

	// Without force: 409 listing what it holds.
	r := e.call("DELETE", base, nil).want(http.StatusConflict)
	if r.code() != "project_in_use" || !strings.Contains(r.Body.String(), "1 pipelines") ||
		!strings.Contains(r.Body.String(), "1 SSO group mappings") {
		t.Errorf("in use: %s", r.Body)
	}
	for _, confirm := range []string{"", "PLATFORM", "platform "} {
		if c := e.call("DELETE", base+"?force=true", map[string]string{"confirm": confirm}).want(http.StatusBadRequest).code(); c != "confirm_mismatch" {
			t.Errorf("confirm %q: code %q", confirm, c)
		}
	}
	// The three run blockers refuse a forced delete too.
	active := createRun(t, e.pool, app.ID, nil, true)
	if c := e.call("DELETE", base+"?force=true", map[string]string{"confirm": "platform"}).want(http.StatusConflict).code(); c != "active_runs" {
		t.Errorf("active run: code %q", c)
	}
	exec("UPDATE runs SET status = 'completed', result = 'Canceled', finished_at = now() WHERE id = $1", active.ID)
	// A run of the sibling project that pinned one of this project's runs and is still running.
	down := redeploySource(t, e.pool, consumerPipeline(t, e, "payments").ID)
	exec("UPDATE runs SET resources = $2, status = 'running', result = NULL, finished_at = NULL WHERE id = $1", down,
		fmt.Sprintf(`{"build": {"pipeline": %d, "run": %d}}`, app.ID, r1))
	if c := e.call("DELETE", base+"?force=true", map[string]string{"confirm": "platform"}).want(http.StatusConflict).code(); c != "downstream_active" {
		t.Errorf("downstream running: code %q", c)
	}
	exec("UPDATE runs SET status = 'completed', result = 'Succeeded', finished_at = now() WHERE id = $1", down)
	var ev int64
	e.pool.QueryRow(ctx, "INSERT INTO trigger_events (kind, run_id) VALUES ('run_finished', $1) RETURNING id", active.ID).Scan(&ev)
	if c := e.call("DELETE", base+"?force=true", map[string]string{"confirm": "platform"}).want(http.StatusConflict).code(); c != "run_finishing" {
		t.Errorf("unhandled event: code %q", c)
	}
	exec("UPDATE trigger_events SET processed_at = now() WHERE id = $1", ev)

	// projects.delete alone does not reach the children: each kind needs its permission at All.
	customRole(t, e.env, "project-deleter", map[string]string{"projects.view": "all", "projects.delete": "all", "runs.view": "all",
		"runs.delete": "own", "pipelines.view": "all", "pipelines.delete": "all"})
	deleter := e.token(e.user("p.del", global("project-deleter")))
	r = e.do(req{method: "DELETE", path: base + "?force=true", body: map[string]string{"confirm": "platform"},
		bearer: deleter}).want(http.StatusForbidden)
	if !strings.Contains(r.Body.String(), "runs.delete") {
		t.Errorf("own-scope runs.delete: %s", r.Body)
	}
	// A project role replaces the global one even when it is lower (rbac/principal.go), so a global
	// Admin who is only a Viewer in this project is refused.
	lowered := e.token(e.user("v.wong", global("admin"), store.Assignment{Role: "viewer", Project: "platform"}))
	e.do(req{method: "DELETE", path: base + "?force=true", body: map[string]string{"confirm": "platform"},
		bearer: lowered}).want(http.StatusForbidden)

	e.call("DELETE", base+"?force=true", map[string]string{"confirm": "platform"}).want(http.StatusNoContent)
	wantNoRows(t, runRows(e, []int64{r1, active.ID}, []int64{d1}))
	for table, sql := range map[string]string{
		"projects":                  "SELECT count(*) FROM projects WHERE id = $1",
		"pipelines":                 "SELECT count(*) FROM pipelines WHERE project_id = $1",
		"pipeline_folders":          "SELECT count(*) FROM pipeline_folders WHERE project_id = $1",
		"connections":               "SELECT count(*) FROM connections WHERE project_id = $1",
		"variable_groups":           "SELECT count(*) FROM variable_groups WHERE project_id = $1",
		"secure_files":              "SELECT count(*) FROM secure_files WHERE project_id = $1",
		"notification_channels":     "SELECT count(*) FROM notification_channels WHERE project_id = $1",
		"user_roles":                "SELECT count(*) FROM user_roles WHERE project_id = $1",
		"environments":              "SELECT count(*) FROM environments WHERE project_id = $1",
		"retention_policies":        "SELECT count(*) FROM retention_policies WHERE project_id = $1",
		"template_library_projects": "SELECT count(*) FROM template_library_projects WHERE project_id = $1",
		"cache_entries":             "SELECT count(*) FROM cache_entries c JOIN pipelines p ON p.id = c.pipeline_id WHERE p.project_id = $1",
		"repositories":              "SELECT count(*) FROM repositories r JOIN connections c ON c.id = r.connection_id WHERE c.project_id = $1",
	} {
		if n := e.count(sql, id); n != 0 {
			t.Errorf("%d rows of %s remain", n, table)
		}
	}
	// The environments are gone, so their children are counted by the id the test kept: a subquery
	// over environments would be empty and would pass whatever rows those tables still hold.
	for _, table := range []string{"environment_resources", "environment_checks", "environment_locks"} {
		if n := e.count("SELECT count(*) FROM "+table+" WHERE environment_id = $1", env.ID); n != 0 {
			t.Errorf("%d rows of %s remain", n, table)
		}
	}
	if n := e.count("SELECT count(*) FROM object_deletions WHERE object_key = ANY($1) AND due_at <= now()",
		[]string{fmt.Sprint("k/", r1), "cache/app"}); n != 2 {
		t.Errorf("%d objects queued for deletion, want 2", n)
	}
	// The sibling project, the detached agent and the personal channel are untouched; the library
	// keeps its row and loses only the project link and the sync.
	sibling := int64(e.count("SELECT id FROM projects WHERE name = 'payments'"))
	if n := e.count("SELECT count(*) FROM environments WHERE project_id = $1", sibling) +
		e.count("SELECT count(*) FROM variable_groups WHERE project_id = $1", sibling) +
		e.count("SELECT count(*) FROM template_library_projects WHERE project_id = $1", sibling); n != 3 {
		t.Errorf("the sibling project lost rows: %d of 3 remain", n)
	}
	if n := e.count("SELECT count(*) FROM agents WHERE id = $1", agent); n != 1 {
		t.Error("the agent went with the environment resource it held")
	}
	if n := e.count("SELECT count(*) FROM template_libraries WHERE id = $1 AND sync_connection_id IS NULL",
		lib); n != 1 {
		t.Error("the library went, or kept a sync connection of the deleted project")
	}
	var mappings []store.GroupRole
	var raw []byte
	if err := e.pool.QueryRow(ctx, "SELECT group_roles FROM oidc_providers WHERE name = 'idp'").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &mappings); err != nil {
		t.Fatal(err)
	}
	if len(mappings) != 1 || mappings[0].Project != "payments" {
		t.Errorf("group_roles %v: the PLATFORM mapping was not stripped, or payments was", mappings)
	}
	if n := e.count("SELECT count(*) FROM user_roles ur JOIN users u ON u.id = ur.user_id WHERE u.username = 'c.tan'"); n != 0 {
		t.Error("c.tan kept a role in the deleted project")
	}
	a := e.audits("project.delete")
	// Two runs by now: the rich one and the cancelled one the active_runs case added.
	if len(a) != 1 || a[0].Data["force"] != true || a[0].Data["pipelines"] != float64(1) || a[0].Data["runs"] != float64(2) ||
		fmt.Sprint(a[0].Data["onlyHereUsers"]) != "[c.tan]" {
		t.Errorf("audit %+v", a)
	}
	// An empty project needs nothing but projects.delete, and a second delete is 404.
	fresh := e.call("POST", "/api/projects", map[string]string{"name": "fresh"}).want(http.StatusCreated).json()
	path := "/api/projects/" + itoa(int64(fresh["id"].(float64)))
	e.call("DELETE", path, nil).want(http.StatusNoContent)
	e.call("DELETE", path, nil).want(http.StatusNotFound)
	e.call("GET", path+"/delete-preview", nil).want(http.StatusNotFound)

	// projects.delete is Admin only by default (migration 0057 gives it to the projects.create holders).
	kept, _ := store.CreateProject(ctx, e.pool, "kept")
	dev := e.token(e.user("w.chong", global("developer")))
	e.do(req{method: "DELETE", path: "/api/projects/" + itoa(kept.ID), bearer: dev}).want(http.StatusForbidden)
}

// consumerPipeline creates a pipeline in project, on a connection and repository of its own, so a
// run of it can pin a run of another project. The repository must be the project's own: a pipeline
// names a repository by foreign key, and a connection delete is refused while a pipeline is on one
// of its repositories, which is what keeps a project delete from reaching across projects.
func consumerPipeline(t *testing.T, e *gitEnv, project string) store.Pipeline {
	t.Helper()
	conn, err := store.CreateConnection(ctx, e.pool, store.Connection{Project: project, Name: "repos", Kind: "generic-git",
		URL: e.host.URL, Auth: []byte{0}, TriggerMode: "poll", PollIntervalSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	repo, err := store.UpsertRepository(ctx, e.pool, conn.ID, "team/app")
	if err != nil {
		t.Fatal(err)
	}
	p, err := store.CreatePipeline(ctx, e.pool, store.NewPipeline{Project: project, Name: "consumer", RepositoryID: repo.ID,
		DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: "consumer"})
	if err != nil {
		t.Fatal(err)
	}
	return p
}
