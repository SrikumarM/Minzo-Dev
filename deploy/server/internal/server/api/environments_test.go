// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/store"
)

// environmentMatrixRows are the matrix rows of environmentRoutes; matrixRows appends them (plan KTD3).
func environmentMatrixRows() []matrixRow {
	return []matrixRow{
		{"GET", "/api/environments/{id}/deployments", "yyyynhyn", func(f *fixtures, _ store.User) (string, any) {
			_, env := f.agent()
			return "/api/environments/" + itoa(env) + "/deployments", nil
		}},
		{"GET", "/api/environments/{id}/current", "yyyynhyn", func(f *fixtures, _ store.User) (string, any) {
			_, env := f.agent()
			return "/api/environments/" + itoa(env) + "/current", nil
		}},
		{"GET", "/api/environments/{id}/resources/{resourceId}/deployments", "yyyynhyn", func(f *fixtures, _ store.User) (string, any) {
			return f.resource() + "/deployments", nil
		}},
		{"POST", "/api/environments/{id}/rollback", "yynnnhnn", func(f *fixtures, _ store.User) (string, any) {
			_, env := f.agent()
			p := f.app().ID
			historyRun(f.e.t, f.e.pool, p, "20261022."+f.next(), "production", env, 0, 0)
			historyRun(f.e.t, f.e.pool, p, "20261023."+f.next(), "production", env, 0, 0)
			return "/api/environments/" + itoa(env) + "/rollback", map[string]any{"pipelineId": p}
		}},
	}
}

// scopedRole adds role id with grants, each "permission scope", and bumps rbac_state so the
// server reloads its matrix on the next request (plan R25).
func (e *env) scopedRole(id string, grants ...string) {
	e.t.Helper()
	if _, err := e.pool.Exec(ctx, "INSERT INTO roles (id, name) VALUES ($1, $1)", id); err != nil {
		e.t.Fatal(err)
	}
	for _, g := range grants {
		perm, scope, _ := strings.Cut(g, " ")
		if _, err := e.pool.Exec(ctx, "INSERT INTO role_grants VALUES ($1, $2, $3)", id, perm, scope); err != nil {
			e.t.Fatal(err)
		}
	}
	if _, err := e.pool.Exec(ctx, "UPDATE rbac_state SET version = version + 1"); err != nil {
		e.t.Fatal(err)
	}
}

// creator returns the created_by_user_id of row id of table; 0: none.
func (e *env) creator(table string, id int64) int64 {
	e.t.Helper()
	var by *int64
	if err := e.pool.QueryRow(ctx, "SELECT created_by_user_id FROM "+table+" WHERE id = $1", id).Scan(&by); err != nil {
		e.t.Fatal(err)
	}
	if by == nil {
		return 0
	}
	return *by
}

// deployRun creates run build of pipeline, requested by requester (0: none), whose stage Deploy
// has one completed instance of deployment job Web to environment env per result.
func deployRun(t *testing.T, e *env, pipeline int64, build, env string, requester int64, results ...string) int64 {
	t.Helper()
	var run int64
	err := store.InTx(ctx, e.pool, func(tx pgx.Tx) error {
		r, err := store.CreateRun(ctx, tx, store.NewRun{PipelineID: pipeline, BuildNumber: build, Name: build + " Fix inbox",
			Reason: "Manual", SourceBranch: "refs/heads/main", SourceSHA: strings.Repeat("a", 40), RequestedByUserID: requester})
		if err != nil {
			return err
		}
		run = r.ID
		if _, err := tx.Exec(ctx, "UPDATE runs SET source_message = 'Fix inbox' WHERE id = $1", run); err != nil {
			return err
		}
		if err := store.CreateStages(ctx, tx, run, []string{"Deploy"}); err != nil {
			return err
		}
		for i, result := range results {
			if _, err := tx.Exec(ctx, `INSERT INTO run_jobs (run_id, stage_id, name, instance, position, total, kind, environment,
					status, result, started_at, finished_at)
				SELECT $1, id, 'Web', $2, 1, 1, 'deployment', $3, 'completed', $4, now() - interval '2 minutes', now()
				FROM run_stages WHERE run_id = $1`, run, "i"+itoa(int64(i)), env, result); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return run
}

// TestEnvironmentDeployments covers plan AE24, R87 and R89: each environment carries its latest
// deployment, and its deployments page newest first, one row per job with the worst result of its
// instances, holding only the runs the caller may see.
func TestEnvironmentDeployments(t *testing.T) {
	e, _, _ := queueEnv(t)
	var app, repo int64
	e.pool.QueryRow(ctx, "SELECT id, repository_id FROM pipelines WHERE name = 'app'").Scan(&app, &repo)
	inbox, err := store.CreatePipeline(ctx, e.pool, store.NewPipeline{Project: "platform", Name: "inbox", RepositoryID: repo,
		DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: "inbox"})
	if err != nil {
		t.Fatal(err)
	}
	staging, _ := store.CreateEnvironment(ctx, e.pool, "platform", "staging")
	qa, _ := store.CreateEnvironment(ctx, e.pool, "platform", "qa")
	// ops.wong sees every environment but only their own runs.
	e.scopedRole("runsown", "environments.view all", "runs.view own")
	wong := e.user("ops.wong", global("runsown"))
	wongTok := e.token(wong)

	old := deployRun(t, e.env, app, "20261022.4", "staging", 0, "Failed")
	build := deployRun(t, e.env, inbox.ID, "20261023.1", "staging", wong.ID, "Succeeded")
	deployRun(t, e.env, app, "20261022.5", "production", 0, "Succeeded") // another environment

	last := func(tok string) map[string]map[string]any {
		t.Helper()
		var l struct{ Items []map[string]any }
		json.Unmarshal(e.do(req{method: "GET", path: "/api/environments?project=platform", bearer: tok}).want(http.StatusOK).Body.Bytes(), &l)
		out := map[string]map[string]any{}
		for _, it := range l.Items {
			d, _ := it["lastDeployment"].(map[string]any)
			out[it["name"].(string)] = d
		}
		return out
	}
	got := last(e.admin)
	if d := got["staging"]; d == nil || d["buildNumber"] != "20261023.1" || d["pipeline"] != "inbox" || d["result"] != "Succeeded" ||
		d["runId"] != float64(build) {
		t.Fatalf("staging lastDeployment %v", d)
	}
	if d, ok := got["qa"]; !ok || d != nil {
		t.Fatalf("qa lastDeployment %v (listed %v)", d, ok)
	}

	type page struct {
		Items      []map[string]any
		NextCursor *string
	}
	deployments := func(tok, query string) page {
		t.Helper()
		var p page
		json.Unmarshal(e.do(req{method: "GET", path: "/api/environments/" + itoa(staging.ID) + "/deployments" + query, bearer: tok}).
			want(http.StatusOK).Body.Bytes(), &p)
		return p
	}
	p := deployments(e.admin, "")
	if len(p.Items) != 2 || p.Items[0]["runId"] != float64(build) || p.Items[1]["runId"] != float64(old) || p.NextCursor != nil {
		t.Fatalf("staging deployments %v", p)
	}
	if d := p.Items[0]; d["buildNumber"] != "20261023.1" || d["sourceMessage"] != "Fix inbox" || d["pipeline"] != "inbox" ||
		d["stage"] != "Deploy" || d["job"] != "Web" || d["requestedBy"] != "ops.wong" || d["status"] != "completed" ||
		d["startedAt"] == nil || d["finishedAt"] == nil {
		t.Fatalf("deployment %v", d)
	}

	// Two instances, one failed: one row, Failed. Paged with a cursor.
	worst := deployRun(t, e.env, app, "20261023.2", "staging", 0, "Succeeded", "Failed")
	p = deployments(e.admin, "?limit=2")
	if len(p.Items) != 2 || p.Items[0]["runId"] != float64(worst) || p.Items[0]["result"] != "Failed" || p.NextCursor == nil {
		t.Fatalf("page 1 %v", p)
	}
	p = deployments(e.admin, "?limit=2&cursor="+*p.NextCursor)
	if len(p.Items) != 1 || p.Items[0]["runId"] != float64(old) {
		t.Fatalf("page 2 %v", p)
	}

	// Under runs.view at Own, ops.wong's run only, in the tab and as the latest deployment.
	if p := deployments(wongTok, ""); len(p.Items) != 1 || p.Items[0]["runId"] != float64(build) {
		t.Fatalf("ops.wong's deployments %v", p.Items)
	}
	if d := last(wongTok)["staging"]; d == nil || d["runId"] != float64(build) {
		t.Fatalf("ops.wong's staging lastDeployment %v", d)
	}
	e.do(req{method: "GET", path: "/api/environments/" + itoa(qa.ID+1000) + "/deployments", bearer: e.admin}).want(http.StatusNotFound)
}

// TestEnvironmentDeliveryPath covers the delivery path fields of migration 0039: create appends a
// position inside the project, production comes from the body, the list reads both back, and a
// client-chosen position is refused.
func TestEnvironmentDeliveryPath(t *testing.T) {
	e := newEnv(t)
	tok := e.token(e.user("admin", global("admin")))
	store.CreateProject(ctx, e.pool, "platform")
	store.CreateProject(ctx, e.pool, "payments")
	create := func(body map[string]any) resp {
		t.Helper()
		return e.do(req{method: "POST", path: "/api/environments", body: body, bearer: tok})
	}
	staging := create(map[string]any{"project": "platform", "name": "staging"}).want(http.StatusCreated).json()
	if staging["position"] != float64(1) || staging["production"] != false {
		t.Fatalf("staging %v", staging)
	}
	// A production environment named neither production nor prod: the flag says so, not the name.
	live := create(map[string]any{"project": "platform", "name": "live", "production": true}).want(http.StatusCreated).json()
	if live["position"] != float64(2) || live["production"] != true {
		t.Fatalf("live %v", live)
	}
	// The path is per project, so payments starts at 1 again, and a second production environment
	// of one project is allowed (regional production).
	eu := create(map[string]any{"project": "payments", "name": "prod-eu", "production": true}).want(http.StatusCreated).json()
	us := create(map[string]any{"project": "payments", "name": "prod-us", "production": true}).want(http.StatusCreated).json()
	if eu["position"] != float64(1) || us["position"] != float64(2) || us["production"] != true {
		t.Fatalf("payments %v %v", eu, us)
	}
	// The server appends; a position in the body is an unknown field.
	if r := create(map[string]any{"project": "platform", "name": "qa", "position": 1}); r.want(http.StatusBadRequest).code() != "bad_request" {
		t.Fatalf("a body with a position: %s", r.Body.String())
	}
	if r := create(map[string]any{"project": "platform", "name": "qa", "production": "yes"}); r.want(http.StatusBadRequest).code() != "bad_request" {
		t.Fatalf("a production that is not a boolean: %s", r.Body.String())
	}

	var l struct{ Items []map[string]any }
	json.Unmarshal(e.do(req{method: "GET", path: "/api/environments?project=platform", bearer: tok}).want(http.StatusOK).Body.Bytes(), &l)
	var path []string
	for _, it := range l.Items {
		path = append(path, fmt.Sprintf("%s:%v:%v", it["name"], it["position"], it["production"]))
	}
	if got := fmt.Sprint(path); got != "[staging:1:false live:2:true]" {
		t.Fatalf("platform delivery path %s", got)
	}
}

// TestEnvironmentEdit covers the two routes that change an environment after it was created: the
// production flag of one environment, and a project's whole delivery path in one request. A
// reorder is all or nothing, so every list that is not exactly the project's environments is
// refused before a row is written.
func TestEnvironmentEdit(t *testing.T) {
	e := newEnv(t)
	tok := e.token(e.user("admin", global("admin")))
	store.CreateProject(ctx, e.pool, "platform")
	store.CreateProject(ctx, e.pool, "payments")
	create := func(project, name string) int64 {
		t.Helper()
		got := e.do(req{method: "POST", path: "/api/environments", body: map[string]any{"project": project, "name": name},
			bearer: tok}).want(http.StatusCreated).json()
		return int64(got["id"].(float64))
	}
	staging, release, qa := create("platform", "staging"), create("platform", "release"), create("platform", "qa")
	other := create("payments", "prod-eu")

	// The flag, on an environment whose name no backfill would have matched.
	patch := func(id int64, body any) resp {
		t.Helper()
		return e.do(req{method: "PATCH", path: "/api/environments/" + itoa(id), body: body, bearer: tok})
	}
	if got := patch(release, map[string]any{"production": true}).want(http.StatusOK).json(); got["production"] != true ||
		got["name"] != "release" || got["position"] != float64(2) {
		t.Fatalf("release after the patch: %v", got)
	}
	// Setting one environment's flag leaves the project's others alone: a project may flag several.
	if got := patch(qa, map[string]any{"production": true}).want(http.StatusOK).json(); got["production"] != true {
		t.Fatalf("qa after the patch: %v", got)
	}
	if got := patch(release, map[string]any{"production": false}).want(http.StatusOK).json(); got["production"] != false {
		t.Fatalf("release after clearing the flag: %v", got)
	}
	if r := patch(release, map[string]any{}); r.want(http.StatusBadRequest).code() != "bad_request" {
		t.Fatalf("a patch with no production: %s", r.Body.String())
	}
	for _, body := range []any{map[string]any{"name": "renamed"}, map[string]any{"position": 1},
		map[string]any{"production": "yes"}} {
		if r := patch(release, body); r.want(http.StatusBadRequest).code() != "bad_request" {
			t.Fatalf("patch %v: %s", body, r.Body.String())
		}
	}
	e.do(req{method: "PATCH", path: "/api/environments/" + itoa(qa+1000), body: map[string]any{"production": true},
		bearer: tok}).want(http.StatusNotFound)

	// The reorder. The path was staging, release, qa; it becomes qa, staging, release.
	order := func(ids ...int64) resp {
		t.Helper()
		return e.do(req{method: "PUT", path: "/api/projects/platform/environments/order",
			body: map[string]any{"ids": ids}, bearer: tok})
	}
	order(qa, staging, release).want(http.StatusNoContent)
	positions := func(project string) string {
		t.Helper()
		var l struct{ Items []map[string]any }
		json.Unmarshal(e.do(req{method: "GET", path: "/api/environments?project=" + project, bearer: tok}).
			want(http.StatusOK).Body.Bytes(), &l)
		var out []string
		for _, it := range l.Items {
			out = append(out, fmt.Sprintf("%s:%v", it["name"], it["position"]))
		}
		return fmt.Sprint(out)
	}
	// The list stays in id order, because its page cursor is the id; the positions are the path.
	if got := positions("platform"); got != "[staging:2 release:3 qa:1]" {
		t.Fatalf("platform after the reorder: %s", got)
	}
	// Every refused list: a partial one, a duplicate, an id of another project, an empty list and
	// a body with no ids at all. None of them moves a position.
	for _, bad := range [][]int64{{staging, release}, {staging, release, release}, {staging, release, other},
		{staging, release, qa, other}, {}} {
		if r := order(bad...); r.want(http.StatusBadRequest).code() != "bad_request" {
			t.Fatalf("order %v: %s", bad, r.Body.String())
		}
	}
	if r := e.do(req{method: "PUT", path: "/api/projects/platform/environments/order", body: map[string]any{},
		bearer: tok}); r.want(http.StatusBadRequest).code() != "bad_request" {
		t.Fatalf("an order with no ids: %s", r.Body.String())
	}
	if got := positions("platform"); got != "[staging:2 release:3 qa:1]" {
		t.Fatalf("a refused reorder moved a position: %s", got)
	}
	// A project with no environment has nothing to order, and the other project is untouched.
	store.CreateProject(ctx, e.pool, "empty")
	if r := e.do(req{method: "PUT", path: "/api/projects/empty/environments/order", body: map[string]any{"ids": []int64{}},
		bearer: tok}); r.want(http.StatusBadRequest).code() != "bad_request" {
		t.Fatalf("a project with no environment: %s", r.Body.String())
	}
	if got := positions("payments"); got != "[prod-eu:1]" {
		t.Fatalf("payments after platform was reordered: %s", got)
	}

	// At Own there is no single environment to own: the whole path moves at once, so the reorder
	// is refused, while the flag of an environment the caller created is theirs to set.
	e.scopedRole("envedit", "environments.view all", "environments.create own", "environments.edit own")
	own := e.token(e.user("ops.own", global("envedit")))
	mine := e.do(req{method: "POST", path: "/api/environments", body: map[string]any{"project": "payments", "name": "prod-us"},
		bearer: own}).want(http.StatusCreated).json()
	if r := e.do(req{method: "PUT", path: "/api/projects/payments/environments/order",
		body: map[string]any{"ids": []int64{other, int64(mine["id"].(float64))}}, bearer: own}); r.want(http.StatusForbidden).code() != "own_scope" {
		t.Fatalf("a reorder at Own: %s", r.Body.String())
	}
	e.do(req{method: "PATCH", path: "/api/environments/" + itoa(int64(mine["id"].(float64))),
		body: map[string]any{"production": true}, bearer: own}).want(http.StatusOK)
	e.do(req{method: "PATCH", path: "/api/environments/" + itoa(other), body: map[string]any{"production": true},
		bearer: own}).want(http.StatusForbidden)
}

// TestEnvironmentOwnership covers plan R18, R19 and R20 for environments: create records the
// creator, and under environments.view at Own the list and reads hold only the caller's own.
func TestEnvironmentOwnership(t *testing.T) {
	e := newGitEnv(t, "")
	store.CreateProject(ctx, e.pool, "platform")
	store.CreateProject(ctx, e.pool, "payments")
	e.scopedRole("envown", "environments.view own", "environments.create own")
	ng := e.user("ops.ng", global("envown"))
	ngTok := e.token(ng)

	mine := e.do(req{method: "POST", path: "/api/environments", body: map[string]string{"project": "platform", "name": "dev"},
		bearer: ngTok}).want(http.StatusCreated).json()
	prod := e.call("POST", "/api/environments", map[string]string{"project": "platform", "name": "production"}).want(http.StatusCreated).json()
	e.call("POST", "/api/environments", map[string]string{"project": "payments", "name": "production"}).want(http.StatusCreated)
	if by := e.creator("environments", int64(mine["id"].(float64))); by != ng.ID {
		t.Fatalf("dev created by %d, want %d", by, ng.ID)
	}
	if by := e.creator("environments", int64(prod["id"].(float64))); by != e.userID("admin") {
		t.Fatalf("production created by %d", by)
	}

	names := func(tok, query string) []string {
		t.Helper()
		var l struct{ Items []map[string]any }
		json.Unmarshal(e.do(req{method: "GET", path: "/api/environments" + query, bearer: tok}).want(http.StatusOK).Body.Bytes(), &l)
		var out []string
		for _, it := range l.Items {
			out = append(out, it["project"].(string)+"/"+it["name"].(string))
		}
		return out
	}
	if got := names(ngTok, ""); len(got) != 1 || got[0] != "platform/dev" {
		t.Fatalf("ops.ng lists %v", got)
	}
	if got := names(e.admin, "?project=payments"); len(got) != 1 || got[0] != "payments/production" {
		t.Fatalf("payments lists %v", got)
	}
	e.do(req{method: "GET", path: "/api/environments/" + itoa(int64(prod["id"].(float64))) + "/resources", bearer: ngTok}).
		want(http.StatusNotFound)
	e.do(req{method: "GET", path: "/api/environments/" + itoa(int64(mine["id"].(float64))) + "/resources", bearer: ngTok}).
		want(http.StatusOK)
}
