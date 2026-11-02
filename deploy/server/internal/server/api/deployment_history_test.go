// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5/pgxpool"
)

// historyRun creates a redeployable run (Succeeded, artifact drop) of pipeline that deployed to
// environment env (id envID) with one passed job, as build requested by requester (0: none). When
// approver is set, the stage's environment approval was approved by that user. Later calls make
// later (higher id) deployments.
func historyRun(t *testing.T, pool *pgxpool.Pool, pipeline int64, build, env string, envID, requester, approver int64) int64 {
	t.Helper()
	run := redeploySource(t, pool, pipeline)
	if _, err := pool.Exec(ctx, "UPDATE runs SET build_number = $2, source_message = 'Ship it', requested_by_user_id = nullif($3, 0::bigint) WHERE id = $1",
		run, build, requester); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateStages(ctx, pool, run, []string{"Deploy"}); err != nil {
		t.Fatal(err)
	}
	var stage int64
	if err := pool.QueryRow(ctx, `INSERT INTO run_jobs (run_id, stage_id, name, position, total, kind, environment, status, result, started_at, finished_at)
		SELECT $1, id, 'Web', 1, 1, 'deployment', $2, 'completed', 'Succeeded', now() - interval '3 minutes', now() - interval '1 minute'
		FROM run_stages WHERE run_id = $1 RETURNING stage_id`, run, env).Scan(&stage); err != nil {
		t.Fatal(err)
	}
	if approver != 0 {
		var a int64
		if err := pool.QueryRow(ctx, `INSERT INTO approvals (run_id, stage_id, kind, environment_id, status, config, expires_at)
			VALUES ($1, $2, 'environment', $3, 'approved', '{}', now() + interval '1 hour') RETURNING id`, run, stage, envID).Scan(&a); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, "INSERT INTO approval_decisions (approval_id, user_id, decision) VALUES ($1, $2, 'approve')", a, approver); err != nil {
			t.Fatal(err)
		}
	}
	return run
}

type historyPage struct {
	Items      []map[string]any
	NextCursor *string
}

// TestDeploymentHistory covers ADR 0038: the current version of an environment per pipeline with
// its commit, artifacts and approvers, the timeline's approvers and artifacts, and the per-resource
// history of lifecycle dispatches, with Own scope hiding the runs of others.
func TestDeploymentHistory(t *testing.T) {
	e, _, _ := queueEnv(t)
	var app int64
	e.pool.QueryRow(ctx, "SELECT id FROM pipelines WHERE name = 'app'").Scan(&app)
	staging, _ := store.CreateEnvironment(ctx, e.pool, "platform", "staging")
	lena := e.user("lena", global("viewer"))
	e.scopedRole("runsown", "environments.view all", "runs.view own")
	wong := e.user("ops.wong", global("runsown"))
	wongTok := e.token(wong)

	older := historyRun(t, e.pool, app, "20261022.1", "staging", staging.ID, wong.ID, lena.ID)
	current := historyRun(t, e.pool, app, "20261023.1", "staging", staging.ID, 0, lena.ID)
	// A later run that failed does not displace the live version.
	failed := historyRun(t, e.pool, app, "20261024.1", "staging", staging.ID, 0, 0)
	e.pool.Exec(ctx, "UPDATE run_jobs SET result = 'Failed' WHERE run_id = $1", failed)
	e.pool.Exec(ctx, "UPDATE runs SET result = 'Failed' WHERE id = $1", failed)

	path := "/api/environments/" + itoa(staging.ID)
	var cur struct{ Items []map[string]any }
	json.Unmarshal(e.call("GET", path+"/current", nil).want(http.StatusOK).Body.Bytes(), &cur)
	if len(cur.Items) != 1 {
		t.Fatalf("current %v", cur.Items)
	}
	it := cur.Items[0]
	live, _ := it["live"].(map[string]any)
	rb, _ := it["rollbackTo"].(map[string]any)
	if it["pipeline"] != "app" || live["runId"] != float64(current) || live["buildNumber"] != "20261023.1" || len(live["sourceSha"].(string)) != 40 ||
		fmt.Sprint(it["artifacts"]) != "[drop]" || fmt.Sprint(it["approvers"]) != "[lena]" || it["mixed"] != nil ||
		rb["runId"] != float64(older) || rb["buildNumber"] != "20261022.1" {
		t.Fatalf("current item %v", it)
	}

	var p historyPage
	json.Unmarshal(e.call("GET", path+"/deployments", nil).want(http.StatusOK).Body.Bytes(), &p)
	if len(p.Items) != 3 || p.Items[0]["runId"] != float64(failed) || p.Items[1]["runId"] != float64(current) {
		t.Fatalf("deployments %v", p.Items)
	}
	if d := p.Items[1]; fmt.Sprint(d["approvers"]) != "[lena]" || fmt.Sprint(d["artifacts"]) != "[drop]" || len(d["sourceSha"].(string)) != 40 ||
		d["sourceBranch"] != "refs/heads/main" || d["redeployOfRunId"] != nil || d["startedAt"] == nil || d["finishedAt"] == nil {
		t.Fatalf("deployment %v", d)
	}
	if d := p.Items[0]; fmt.Sprint(d["approvers"]) != "[]" || d["result"] != "Failed" {
		t.Fatalf("failed deployment %v", d)
	}

	// Own scope: ops.wong sees only the run they requested.
	json.Unmarshal(e.do(req{method: "GET", path: path + "/current", bearer: wongTok}).want(http.StatusOK).Body.Bytes(), &cur)
	if len(cur.Items) != 0 {
		t.Fatalf("wong sees current %v", cur.Items)
	}
	json.Unmarshal(e.do(req{method: "GET", path: path + "/deployments", bearer: wongTok}).want(http.StatusOK).Body.Bytes(), &p)
	if len(p.Items) != 1 || p.Items[0]["runId"] != float64(older) {
		t.Fatalf("wong deployments %v", p.Items)
	}

	// Per resource: the lifecycle dispatches that reached it, newest first, of the visible runs.
	store.CreatePool(ctx, e.pool, "linux", "", false)
	tok := e.regToken(store.RegToken{Name: "t", AllowedPools: []string{"linux"}, AllowedEnvironments: []string{"platform/staging"}})
	var reg protocol.RegisterResponse
	json.Unmarshal(e.register(tok, "web-01", "linux", protocol.EnvironmentRequest{Name: "platform/staging"}).want(http.StatusOK).Body.Bytes(), &reg)
	var res, pool int64
	e.pool.QueryRow(ctx, "SELECT id FROM environment_resources WHERE agent_id = $1", reg.AgentID).Scan(&res)
	e.pool.QueryRow(ctx, "SELECT id FROM pools WHERE name = 'linux'").Scan(&pool)
	for _, run := range []int64{older, current, failed} {
		var job int64
		e.pool.QueryRow(ctx, "SELECT id FROM run_jobs WHERE run_id = $1 AND kind = 'deployment'", run).Scan(&job)
		d, err := store.CreateDispatch(ctx, e.pool, store.NewDispatch{PoolID: pool, RunID: &run, JobID: &job, Hook: "lifecycle",
			EnvironmentResourceID: &res, TargetName: "web-01"})
		if err != nil {
			t.Fatal(err)
		}
		result := "Succeeded"
		if run == failed {
			result = "Failed"
		}
		if _, err := e.pool.Exec(ctx, "UPDATE dispatches SET status = 'finished', result = $2, started_at = now() - interval '2 minutes', finished_at = now() WHERE id = $1",
			d, result); err != nil {
			t.Fatal(err)
		}
	}
	rpath := path + "/resources/" + itoa(res) + "/deployments"
	json.Unmarshal(e.call("GET", rpath, nil).want(http.StatusOK).Body.Bytes(), &p)
	if len(p.Items) != 3 || p.Items[0]["runId"] != float64(failed) || p.Items[0]["result"] != "Failed" || p.Items[1]["runId"] != float64(current) ||
		p.Items[1]["result"] != "Succeeded" || p.Items[1]["status"] != "completed" || fmt.Sprint(p.Items[1]["approvers"]) != "[lena]" {
		t.Fatalf("resource deployments %v", p.Items)
	}
	json.Unmarshal(e.call("GET", rpath+"?limit=1", nil).want(http.StatusOK).Body.Bytes(), &p)
	if len(p.Items) != 1 || p.NextCursor == nil {
		t.Fatalf("resource page %v", p)
	}
	json.Unmarshal(e.do(req{method: "GET", path: rpath, bearer: wongTok}).want(http.StatusOK).Body.Bytes(), &p)
	if len(p.Items) != 1 || p.Items[0]["runId"] != float64(older) {
		t.Fatalf("wong resource deployments %v", p.Items)
	}
	// A resource of another environment has no history in this one.
	other, _ := store.CreateEnvironment(ctx, e.pool, "platform", "qa")
	p = historyPage{}
	json.Unmarshal(e.call("GET", "/api/environments/"+itoa(other.ID)+"/resources/"+itoa(res)+"/deployments", nil).want(http.StatusOK).Body.Bytes(), &p)
	if len(p.Items) != 0 {
		t.Fatalf("other environment %v", p.Items)
	}
	e.call("GET", path+"/resources/x/deployments", nil).want(http.StatusNotFound)
}

// TestRollback covers ADR 0039: the rollback redeploys the newest earlier successful deployment, or
// the run asked for, through the redeploy guard, audits environment.rollback, needs runs.redeploy,
// and refuses a run that did not deploy successfully to the environment.
func TestRollback(t *testing.T) {
	e, _, _ := queueEnv(t)
	var app int64
	e.pool.QueryRow(ctx, "SELECT id FROM pipelines WHERE name = 'app'").Scan(&app)
	staging, _ := store.CreateEnvironment(ctx, e.pool, "platform", "staging")
	prod, _ := store.CreateEnvironment(ctx, e.pool, "platform", "production")
	first := historyRun(t, e.pool, app, "20261022.1", "staging", staging.ID, 0, 0)
	second := historyRun(t, e.pool, app, "20261023.1", "staging", staging.ID, 0, 0)
	third := historyRun(t, e.pool, app, "20261024.1", "staging", staging.ID, 0, 0)
	elsewhere := historyRun(t, e.pool, app, "20261025.1", "production", prod.ID, 0, 0) // deployed to another environment
	path := "/api/environments/" + itoa(staging.ID) + "/rollback"

	e.scopedRole("viewonly", "environments.view all", "runs.view all")
	e.scopedRole("redeployown", "environments.view all", "runs.view all", "runs.redeploy own")
	viewer, own := e.user("view.only", global("viewonly")), e.user("redeploy.own", global("redeployown"))
	e.do(req{method: "POST", path: path, body: map[string]any{"pipelineId": app}, bearer: e.token(viewer)}).want(http.StatusForbidden)
	if got := e.do(req{method: "POST", path: path, body: map[string]any{"pipelineId": app}, bearer: e.token(own)}).want(http.StatusForbidden); got.code() != "own_scope" {
		t.Fatalf("own-scope code %q", got.code())
	}
	e.call("POST", path, map[string]any{"pipelineId": app, "runId": elsewhere}).want(http.StatusUnprocessableEntity)
	e.call("POST", path, map[string]any{"pipelineId": app, "runId": 999999}).want(http.StatusUnprocessableEntity)
	e.call("POST", path, map[string]any{"pipelineId": app, "runId": third}).want(http.StatusConflict) // the live version
	e.call("POST", path, map[string]any{"pipelineId": 999999}).want(http.StatusConflict)
	e.call("POST", "/api/environments/999999/rollback", map[string]any{"pipelineId": app}).want(http.StatusNotFound)
	if n := e.count("SELECT count(*) FROM runs WHERE reason = 'Redeploy'"); n != 0 {
		t.Fatalf("%d redeploy runs after refused rollbacks", n)
	}

	// Default target: the newest earlier successful deployment.
	got := e.call("POST", path, map[string]any{"pipelineId": app}).want(http.StatusCreated).json()
	if got["isRedeploy"] != true || got["redeployOfRunId"] != float64(second) || got["reason"] != "Redeploy" {
		t.Fatalf("rollback run %v", got)
	}
	a := e.audits("environment.rollback")
	if len(a) != 1 || a[0].TargetType != "environment" || a[0].TargetID != itoa(staging.ID) || a[0].Data["environment"] != "staging" ||
		a[0].Data["fromRunId"] != float64(third) || a[0].Data["toRunId"] != float64(second) || a[0].Data["runId"] != got["id"] ||
		a[0].Data["project"] != "platform" {
		t.Fatalf("audit %+v", a)
	}
	if r := e.audits("run.redeploy"); len(r) != 1 {
		t.Fatalf("run.redeploy audits %d", len(r))
	}

	// A chosen older run.
	got = e.call("POST", path, map[string]any{"pipelineId": app, "runId": first}).want(http.StatusCreated).json()
	if got["redeployOfRunId"] != float64(first) {
		t.Fatalf("rollback run %v", got)
	}
	// The guard still applies: pruned artifacts refuse the rollback.
	e.pool.Exec(ctx, "SELECT admin_prune($1)", second)
	if r := e.call("POST", path, map[string]any{"pipelineId": app, "runId": second}).want(http.StatusConflict); r.code() != "conflict" {
		t.Fatalf("code %q", r.code())
	}
	// A disabled pipeline refuses it too.
	e.pool.Exec(ctx, "UPDATE pipelines SET enabled = false WHERE id = $1", app)
	e.call("POST", path, map[string]any{"pipelineId": app, "runId": first}).want(http.StatusConflict)
}

// TestRollbackFromRedeploy: after a rollback has deployed, the redeploy run is the live version, and
// the next rollback target is the run it replaced, not the redeploy's own source.
func TestRollbackFromRedeploy(t *testing.T) {
	e, _, _ := queueEnv(t)
	var app int64
	e.pool.QueryRow(ctx, "SELECT id FROM pipelines WHERE name = 'app'").Scan(&app)
	staging, _ := store.CreateEnvironment(ctx, e.pool, "platform", "staging")
	first := historyRun(t, e.pool, app, "20261022.1", "staging", staging.ID, 0, 0)
	second := historyRun(t, e.pool, app, "20261023.1", "staging", staging.ID, 0, 0)
	path := "/api/environments/" + itoa(staging.ID)
	got := e.call("POST", path+"/rollback", map[string]any{"pipelineId": app}).want(http.StatusCreated).json()
	if got["redeployOfRunId"] != float64(first) {
		t.Fatalf("rollback %v", got)
	}
	// The redeploy run deploys to staging and passes.
	redeploy := int64(got["id"].(float64))
	e.pool.Exec(ctx, "UPDATE runs SET status = 'completed', result = 'Succeeded', finished_at = now() WHERE id = $1", redeploy)
	if err := store.CreateStages(ctx, e.pool, redeploy, []string{"Deploy"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO run_jobs (run_id, stage_id, name, position, total, kind, environment, status, result, started_at, finished_at)
		SELECT $1, id, 'Web', 1, 1, 'deployment', 'staging', 'completed', 'Succeeded', now(), now() FROM run_stages WHERE run_id = $1`, redeploy); err != nil {
		t.Fatal(err)
	}
	var cur struct{ Items []map[string]any }
	json.Unmarshal(e.call("GET", path+"/current", nil).want(http.StatusOK).Body.Bytes(), &cur)
	live, _ := cur.Items[0]["live"].(map[string]any)
	rb, _ := cur.Items[0]["rollbackTo"].(map[string]any)
	if live["runId"] != got["id"] || live["isRedeploy"] != true || fmt.Sprint(cur.Items[0]["artifacts"]) != "[drop]" || rb["runId"] != float64(second) {
		t.Fatalf("current after rollback %v", cur.Items[0])
	}
	// Rolling back again goes to the run the first rollback replaced, as a redeploy of it.
	again := e.call("POST", path+"/rollback", map[string]any{"pipelineId": app}).want(http.StatusCreated).json()
	if again["redeployOfRunId"] != float64(second) {
		t.Fatalf("second rollback %v", again)
	}
}
