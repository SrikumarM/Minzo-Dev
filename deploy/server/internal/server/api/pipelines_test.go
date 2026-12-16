// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"minzo.dev/minzo/internal/protocol"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/compiler"
	"minzo.dev/minzo/internal/server/gitprovider"
	"minzo.dev/minzo/internal/server/gitprovider/gittest"
	"minzo.dev/minzo/internal/server/runs"
	"minzo.dev/minzo/internal/server/secrets"
	"minzo.dev/minzo/internal/server/store"
)

// gitEnv is an env whose connections reach a test git host, with pool linux and a global admin.
type gitEnv struct {
	*env
	host   *gittest.Server
	sealer *secrets.Sealer
	woken  *atomic.Int32
	admin  string // API token of the global admin
}

// newGitEnv serves the API with a sealer, mirrors and a run creator. The test git host answers
// only requests whose Authorization header is auth.
func newGitEnv(t *testing.T, auth string, extra ...route) *gitEnv {
	t.Helper()
	host := gittest.New(t, auth)
	sealer, err := secrets.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	comp, err := compiler.New()
	if err != nil {
		t.Fatal(err)
	}
	mirrors := &gitprovider.Mirrors{Dir: t.TempDir(), CAFile: host.CAFile}
	woken := new(atomic.Int32)
	e := newEnvWith(t, Options{Sealer: sealer, Wake: func() { woken.Add(1) }, PublicURL: "https://ci.example.internal/",
		Mirrors: mirrors}, extra...)
	e.s.opts.Runs = &runs.Creator{DB: e.pool, Compiler: comp, Mirrors: mirrors, Sealer: sealer}
	if _, err := store.CreatePool(ctx, e.pool, "linux", "", false); err != nil {
		t.Fatal(err)
	}
	return &gitEnv{env: e, host: host, sealer: sealer, woken: woken, admin: e.token(e.user("admin", global("admin")))}
}

// call sends a request as the global admin.
func (e *gitEnv) call(method, path string, body any) resp {
	e.t.Helper()
	return e.do(req{method: method, path: path, body: body, bearer: e.admin})
}

// connection creates connection name of kind in project platform to the test host through the
// API, with body adding or replacing fields.
func (e *gitEnv) connection(name, kind string, body map[string]any) map[string]any {
	e.t.Helper()
	store.CreateProject(ctx, e.pool, "platform") // may exist already
	b := map[string]any{"project": "platform", "name": name, "kind": kind, "url": e.host.URL}
	for k, v := range body {
		b[k] = v
	}
	return e.call("POST", "/api/connections", b).want(http.StatusCreated).json()
}

func (e *gitEnv) count(sql string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func basic(user, password string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password))
}

const minimalPipeline = "pool: linux\nsteps:\n  - script: make\n"

// TestCreatePipeline covers R6 and AS3: the repository and branch are checked with the host, and
// the registration queues a refresh of the rules instead of reading the file.
func TestCreatePipeline(t *testing.T) {
	e := newGitEnv(t, "")
	e.host.Repo(t, "team/app").Commit("main", "init", map[string]string{"pipeline.yml": minimalPipeline})
	e.host.Repo(t, "team/broken").Commit("main", "init", map[string]string{"pipeline.yml": "steps: ["})
	e.connection("repos", "generic-git", nil)
	e.connection("registry", "registry", map[string]any{"auth": map[string]string{"username": "u", "password": "p"}})
	body := func(name, repo, branch string) map[string]any {
		return map[string]any{"name": name, "connection": "repos", "repo": repo, "defaultBranch": branch,
			"yamlPath": "pipeline.yml", "settings": map[string]any{"variables": map[string]string{"appTier": "web"}}}
	}

	got := e.call("POST", "/api/projects/platform/pipelines", body("app", "team/app", "refs/heads/main")).want(http.StatusCreated).json()
	if got["name"] != "app" || got["connection"] != "repos" || got["repo"] != "team/app" || got["defaultBranch"] != "main" ||
		got["yamlPath"] != "pipeline.yml" || got["statusName"] != "app" || got["rulesError"] != nil {
		t.Fatalf("pipeline %v", got)
	}
	id := int64(got["id"].(float64))
	if n := e.count("SELECT count(*) FROM trigger_events WHERE kind = 'refresh' AND pipeline_id = $1", id); n != 1 || e.woken.Load() != 1 {
		t.Fatalf("%d refresh events, %d wakes; want 1 and 1", n, e.woken.Load())
	}
	if p, err := store.PipelineByID(ctx, e.pool, id); err != nil || p.Variables["appTier"] != "web" {
		t.Fatalf("stored %+v, %v", p, err)
	}
	if a := e.audits("pipeline.create"); len(a) != 1 || a[0].TargetID != itoa(id) || a[0].Data["name"] != "app" {
		t.Fatalf("audit %+v", a)
	}

	// AS3: the host is asked; the file is not read until the refresh.
	for _, b := range []map[string]any{body("none", "team/none", "main"), body("dev", "team/app", "dev")} {
		e.call("POST", "/api/projects/platform/pipelines", b).want(http.StatusUnprocessableEntity)
	}
	b := body("reg", "team/app", "main")
	b["connection"] = "registry"
	e.call("POST", "/api/projects/platform/pipelines", b).want(http.StatusUnprocessableEntity)
	// R20: a connection outside the caller's connections.view scope is not found, as one that does not exist.
	b["connection"] = "nope"
	e.call("POST", "/api/projects/platform/pipelines", b).want(http.StatusNotFound)
	broken := e.call("POST", "/api/projects/platform/pipelines", body("broken", "team/broken", "main")).want(http.StatusCreated).json()
	brokenID := int64(broken["id"].(float64))
	if err := store.SetRulesError(ctx, e.pool, brokenID, "", "pipeline.yml:1:8: did not find expected node content"); err != nil {
		t.Fatal(err)
	}
	list := e.call("GET", "/api/projects/platform/pipelines", nil).want(http.StatusOK).json()
	items := list["items"].([]any)
	if len(items) != 2 || items[1].(map[string]any)["rulesError"] != "pipeline.yml:1:8: did not find expected node content" {
		t.Fatalf("list %v", list)
	}
	// A caller who holds connections.view only at Own may use only the connections they created.
	if _, err := e.pool.Exec(ctx, `INSERT INTO roles (id, name) VALUES ('builder', 'Builder');
		INSERT INTO role_grants VALUES ('builder', 'pipelines.view', 'all'), ('builder', 'pipelines.create', 'all'),
			('builder', 'connections.view', 'own');
		UPDATE rbac_state SET version = version + 1`); err != nil {
		t.Fatal(err)
	}
	builder := e.user("builder", store.Assignment{Role: "builder", Project: "platform"})
	byBuilder := func(b map[string]any) resp {
		return e.do(req{method: "POST", path: "/api/projects/platform/pipelines", body: b, bearer: e.token(builder)})
	}
	byBuilder(body("mine", "team/app", "main")).want(http.StatusNotFound)
	if _, err := e.pool.Exec(ctx, "UPDATE connections SET created_by_user_id = $1 WHERE name = 'repos'", builder.ID); err != nil {
		t.Fatal(err)
	}
	mine := byBuilder(body("mine", "team/app", "main")).want(http.StatusCreated).json()
	if n := e.count("SELECT count(*) FROM pipelines WHERE id = $1 AND created_by_user_id = $2", int64(mine["id"].(float64)), builder.ID); n != 1 {
		t.Fatal("the pipeline's creator is not its caller")
	}
	e.call("POST", "/api/projects/platform/pipelines", body("App", "team/app", "main")).want(http.StatusConflict)
}

// TestPipelineStatusNames covers R6: a statusName is unique per host repository on the reporting
// kinds, in any case and however the path is written.
func TestPipelineStatusNames(t *testing.T) {
	e := newGitEnv(t, basic("x-access-token", "tok"))
	e.host.Repo(t, "team/app").Commit("main", "init", map[string]string{"pipeline.yml": minimalPipeline})
	e.connection("gh", "github", map[string]any{"auth": map[string]string{"token": "tok"}})
	body := func(name, repo, status string) map[string]any {
		return map[string]any{"name": name, "connection": "gh", "repo": repo, "defaultBranch": "main", "yamlPath": "pipeline.yml",
			"statusName": status}
	}
	e.call("POST", "/api/projects/platform/pipelines", body("a", "team/app", "app")).want(http.StatusCreated)
	if got := e.call("POST", "/api/projects/platform/pipelines", body("b", "team/app.git", "APP")).want(http.StatusConflict); got.code() != "conflict" {
		t.Fatalf("code %q", got.code())
	}
	e.call("POST", "/api/projects/platform/pipelines", body("c", "team/app", "app-c")).want(http.StatusCreated)
}

// TestPipelinesLastRunAndFailing covers R23, R36, R42 and AE3: every pipeline carries its newest
// run, and failing=true lists the failing pipelines newest failure first with the failed run, its
// first error issue, the failure streak and its start. The first error is a step's, a dispatch's
// when the job failed before any step, or a compile failure's first error diagnostic.
func TestPipelinesLastRunAndFailing(t *testing.T) {
	e, _, _ := queueEnv(t)
	list := e.call("GET", "/api/projects/platform/pipelines", nil).want(http.StatusOK).json()
	if item := list["items"].([]any)[0].(map[string]any); item["name"] != "app" || item["lastRun"] != nil {
		t.Fatalf("pipeline with no run %v", item)
	}
	app, err := store.PipelineByName(ctx, e.pool, "platform", "app")
	if err != nil {
		t.Fatal(err)
	}
	pipeline := func(name string) store.Pipeline {
		t.Helper()
		p, err := store.CreatePipeline(ctx, e.pool, store.NewPipeline{Project: "platform", Name: name, RepositoryID: app.RepositoryID,
			DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: name})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	plan := map[string]any{"stages": []any{}}
	done := func(p store.Pipeline, result string, plan, diags any, redeployOf int64) store.Run {
		t.Helper()
		nr := store.NewRun{PipelineID: p.ID, BuildNumber: "1", Name: "run", Reason: "Manual", SourceBranch: "refs/heads/main",
			Result: result, Plan: plan, Diagnostics: diags, RedeployOfRunID: redeployOf}
		if redeployOf != 0 {
			nr.Reason = "Redeploy"
		}
		var r store.Run
		if err := store.InTx(ctx, e.pool, func(tx pgx.Tx) (err error) { r, err = store.CreateRun(ctx, tx, nr); return err }); err != nil {
			t.Fatal(err)
		}
		return r
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	// failedJob gives run r stage stage with one Failed job instance job.
	failedJob := func(r store.Run, stage, job string) int64 {
		t.Helper()
		if err := store.CreateStages(ctx, e.pool, r.ID, []string{stage}); err != nil {
			t.Fatal(err)
		}
		st, err := store.StagesOfRun(ctx, e.pool, r.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.CreateJobs(ctx, e.pool, r.ID, []store.NewJob{{StageID: st[0].ID, Name: job, Position: 1, Total: 1, Kind: "job"}}); err != nil {
			t.Fatal(err)
		}
		exec(`UPDATE run_stages SET status = 'completed', result = 'Failed' WHERE run_id = $1`, r.ID)
		exec(`UPDATE run_jobs SET status = 'completed', result = 'Failed', issues = '[{"type": "error", "message": "job failed"}]'
			WHERE run_id = $1`, r.ID)
		jobs, err := store.JobsOfRun(ctx, e.pool, r.ID)
		if err != nil {
			t.Fatal(err)
		}
		return jobs[0].ID
	}
	linux := e.poolID("linux")

	// app: a step fails, then a redeploy of an older build succeeds (AE3).
	appFailed := done(app, "Failed", plan, nil, 0)
	job := failedJob(appFailed, "Deploy_dev", "SetUp")
	d, err := store.CreateDispatch(ctx, e.pool, store.NewDispatch{PoolID: linux, RunID: &appFailed.ID, JobID: &job})
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO timeline (dispatch_id, seq, name, status, result, issues) VALUES
		($1, 1, 'Checkout', 'completed', 'Succeeded', '[{"type": "warning", "message": "shallow clone"}]'),
		($1, 2, 'Run script', 'completed', 'Failed', '[{"type": "warning", "message": "slow"}, {"type": "error", "message": "exit code 1"}]')`, d)
	redeploy := done(app, "Succeeded", plan, nil, appFailed.ID)

	// offline: the job failed before any step ran.
	offline := done(pipeline("offline"), "Failed", plan, nil, 0)
	job = failedJob(offline, "Deploy", "Web")
	if _, err := store.InsertFinished(ctx, e.pool, store.NewDispatch{PoolID: linux, RunID: &offline.ID, JobID: &job, Hook: "lifecycle",
		BatchNo: 1, TargetName: "web-04"}, "Failed", protocol.Issue{Type: "error", Message: "target offline: web-04"}); err != nil {
		t.Fatal(err)
	}

	broken := done(pipeline("broken"), "Failed", nil, []map[string]any{{"severity": "warning", "message": "unused"},
		{"severity": "error", "message": "pipeline.yml:3:1: unknown key"}, {"severity": "error", "message": "second"}}, 0)
	passing := done(pipeline("passing"), "Succeeded", nil, nil, 0)

	lastRun := func(item any) any {
		if r, ok := item.(map[string]any)["lastRun"].(map[string]any); ok {
			return r["id"]
		}
		return nil
	}
	list = e.call("GET", "/api/projects/platform/pipelines", nil).want(http.StatusOK).json()
	var lasts []any
	for _, item := range list["items"].([]any) {
		lasts = append(lasts, lastRun(item))
	}
	if want := []any{float64(redeploy.ID), float64(offline.ID), float64(broken.ID), float64(passing.ID)}; !reflect.DeepEqual(lasts, want) {
		t.Fatalf("last runs %v, want %v", lasts, want)
	}

	type failing struct {
		name       string
		failedRun  int64
		lastRun    int64
		firstError map[string]any
		streak     float64
		since      string
	}
	firstError := func(stage, job, step, message string) map[string]any {
		return map[string]any{"stage": stage, "job": job, "step": step, "message": message}
	}
	want := []failing{
		{"broken", broken.ID, broken.ID, firstError("", "", "", "pipeline.yml:3:1: unknown key"), 1, ts(*broken.FinishedAt)},
		{"offline", offline.ID, offline.ID, firstError("Deploy", "Web", "", "target offline: web-04"), 1, ts(*offline.FinishedAt)},
		{"app", appFailed.ID, redeploy.ID, firstError("Deploy_dev", "SetUp", "Run script", "exit code 1"), 1, ts(*appFailed.FinishedAt)},
	}
	viewer := e.token(e.user("viewer", store.Assignment{Role: "viewer", Project: "platform"}))
	got := e.do(req{method: "GET", path: "/api/projects/platform/pipelines?failing=true", bearer: viewer}).want(http.StatusOK).json()
	if got["nextCursor"] != nil {
		t.Fatalf("nextCursor %v", got["nextCursor"])
	}
	items := got["items"].([]any)
	if len(items) != len(want) {
		t.Fatalf("failing %v", items)
	}
	for i, w := range want {
		item := items[i].(map[string]any)
		if item["name"] != w.name || item["failedRun"].(map[string]any)["id"] != float64(w.failedRun) ||
			lastRun(item) != float64(w.lastRun) || !reflect.DeepEqual(item["firstError"], w.firstError) ||
			item["failureStreak"] != w.streak || item["failingSince"] != w.since {
			t.Fatalf("failing item %d %v\nwant %+v", i, item, w)
		}
	}

	// A caller with no role in the project is refused.
	other := e.token(e.user("other", store.Assignment{Role: "admin", Project: "other"}))
	e.do(req{method: "GET", path: "/api/projects/platform/pipelines?failing=true", bearer: other}).want(http.StatusForbidden)
}

// TestPipelineParameters covers R37 and KTD12: the declarations at the head of a branch, refused
// as queueing that branch would be.
func TestPipelineParameters(t *testing.T) {
	e, queue, _ := queueEnv(t)
	params := strings.TrimSuffix(queue, "/runs") + "/parameters"
	repo := e.host.Repo(t, "team/app") // a second handle: its commits must start new branches
	head := repo.Commit("params", "Declare", map[string]string{"pipeline.yml": `parameters:
  - name: target
    displayName: Target host
  - name: workers
    type: number
    values: [1, 2]
    default: 1
  - name: dryRun
    type: boolean
    default: true
pool: linux
steps:
  - script: echo ${{ parameters.target }}
`})
	repo.Commit("bad", "Bad type", map[string]string{"pipeline.yml": "parameters:\n  - name: x\n    type: text\nsteps: []\n"})

	developer := e.token(e.user("dev", store.Assignment{Role: "developer", Project: "platform"}))
	got := e.do(req{method: "GET", path: params + "?branch=params", bearer: developer}).want(http.StatusOK).json()
	want := map[string]any{"branch": "refs/heads/params", "sha": head, "parameters": []any{
		map[string]any{"name": "target", "displayName": "Target host", "type": "string", "default": nil, "values": []any{}, "required": true},
		map[string]any{"name": "workers", "displayName": "workers", "type": "number", "default": "1", "values": []any{"1", "2"}, "required": false},
		map[string]any{"name": "dryRun", "displayName": "dryRun", "type": "boolean", "default": "true", "values": []any{}, "required": false},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parameters %v", got)
	}
	viewer := e.token(e.user("viewer", store.Assignment{Role: "viewer", Project: "platform"}))
	e.do(req{method: "GET", path: params + "?branch=params", bearer: viewer}).want(http.StatusForbidden)

	// A missing branch has the diagnostic queueing it has; a tag, a SHA or a pull request ref the
	// same refusal.
	diags := func(r resp) any { return r.json()["error"].(map[string]any)["diagnostics"] }
	missing := e.call("GET", params+"?branch=nosuch", nil).want(http.StatusUnprocessableEntity)
	queued := e.call("POST", queue, map[string]any{"branch": "nosuch"}).want(http.StatusUnprocessableEntity)
	if d := diags(missing); d == nil || !reflect.DeepEqual(d, diags(queued)) {
		t.Fatalf("missing branch %s, queue %s", missing.Body, queued.Body)
	}
	for _, branch := range []string{"refs/tags/v1", head, "refs/pull/1/head"} {
		got := e.call("GET", params+"?branch="+branch, nil).want(http.StatusUnprocessableEntity)
		queued := e.call("POST", queue, map[string]any{"branch": branch}).want(http.StatusUnprocessableEntity)
		if !reflect.DeepEqual(got.json(), queued.json()) {
			t.Fatalf("branch %s: %s, queue %s", branch, got.Body, queued.Body)
		}
	}

	bad := diags(e.call("GET", params+"?branch=bad", nil).want(http.StatusUnprocessableEntity)).([]any)
	if d := bad[0].(map[string]any); len(bad) != 1 || d["file"] != "pipeline.yml" || d["line"] != float64(3) {
		t.Fatalf("bad declaration %v", bad)
	}

	// A pipeline of another project is not found, before any fetch.
	before := len(e.host.Requests())
	e.call("GET", strings.Replace(params, "platform", "payments", 1), nil).want(http.StatusNotFound)
	if n := len(e.host.Requests()); n != before {
		t.Fatalf("%d host requests for another project's pipeline", n-before)
	}

	if _, err := e.pool.Exec(ctx, "UPDATE connections SET url = 'https://127.0.0.1:1'"); err != nil {
		t.Fatal(err)
	}
	if got := e.call("GET", params, nil).want(http.StatusBadGateway); got.code() != "bad_gateway" {
		t.Fatalf("code %q", got.code())
	}
}

// TestPipelineFolders covers plan R63, R64 and AE16: a pipeline is created in a folder, which the
// list returns; a folder of more than 8 segments, with a segment that breaks the project-name rule,
// or of more than 255 characters is 400; a move needs pipelines.move and is audited as
// pipeline.update with the old and new folder.
func TestPipelineFolders(t *testing.T) {
	e := newGitEnv(t, "")
	e.host.Repo(t, "team/app").Commit("main", "init", map[string]string{"pipeline.yml": minimalPipeline})
	e.connection("repos", "generic-git", nil)
	create := func(name, folder string) resp {
		t.Helper()
		return e.call("POST", "/api/projects/platform/pipelines", map[string]any{"name": name, "connection": "repos", "repo": "team/app",
			"defaultBranch": "main", "yamlPath": "pipeline.yml", "folder": folder})
	}
	site := create("site", "web/frontend").want(http.StatusCreated).json()
	create("api", "web").want(http.StatusCreated)
	create("tools", "").want(http.StatusCreated)
	create("deep", "a/b/c/d/e/f/g/h").want(http.StatusCreated)
	seg := strings.Repeat("x", 64)
	for _, f := range []string{"a/b/c/d/e/f/g/h/i", "web/bad name", "web/", "/web", seg + "/" + seg + "/" + seg + "/" + seg} {
		create("bad", f).want(http.StatusBadRequest)
	}
	folders := map[any]any{}
	for _, it := range e.call("GET", "/api/projects/platform/pipelines", nil).want(http.StatusOK).json()["items"].([]any) {
		folders[it.(map[string]any)["name"]] = it.(map[string]any)["folder"]
	}
	if want := map[any]any{"site": "web/frontend", "api": "web", "tools": "", "deep": "a/b/c/d/e/f/g/h"}; !reflect.DeepEqual(folders, want) {
		t.Fatalf("folders %v, want %v", folders, want)
	}

	id := itoa(int64(site["id"].(float64)))
	move := "/api/projects/platform/pipelines/" + id
	if got := e.call("PATCH", move, map[string]any{"folder": "web/legacy"}).want(http.StatusOK).json(); got["folder"] != "web/legacy" {
		t.Fatalf("moved %v", got)
	}
	if a := e.audits("pipeline.update"); len(a) != 1 || a[0].TargetID != id || a[0].Data["old"] != "web/frontend" || a[0].Data["new"] != "web/legacy" {
		t.Fatalf("audit %+v", a)
	}
	e.call("PATCH", move, map[string]any{"folder": "web/bad name"}).want(http.StatusBadRequest)
	viewer := e.token(e.user("viewer", store.Assignment{Role: "viewer", Project: "platform"}))
	e.do(req{method: "PATCH", path: move, body: map[string]any{"folder": ""}, bearer: viewer}).want(http.StatusForbidden)
}

// TestPipelineHistory covers plan R67-R70, F5 and AE18: Stages gives each stage the newest of the
// pipeline's latest 50 runs that ran it, and a stage none of them ran as not run; Branches the
// newest run of each branch, newest first; Analytics the Succeeded and SucceededWithIssues counts
// and the average duration over the latest 50 completed runs; the runs list each run's stages in
// position order with its commit subject. A caller who sees only their own runs gets only those.
func TestPipelineHistory(t *testing.T) {
	e, queue, _ := queueEnv(t)
	base := strings.TrimSuffix(queue, "/runs")
	app, err := store.PipelineByName(ctx, e.pool, "platform", "app")
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var rs []store.Run // rs[i] is run i+1
	add := func(branch, result string, seconds int, stages ...string) {
		t.Helper()
		n := itoa(int64(len(rs) + 1))
		var r store.Run
		if err := store.InTx(ctx, e.pool, func(tx pgx.Tx) (err error) {
			r, err = store.CreateRun(ctx, tx, store.NewRun{PipelineID: app.ID, BuildNumber: n, Name: n + " Fix the build",
				Reason: "IndividualCI", SourceBranch: branch, SourceSHA: strings.Repeat("a", 40), Result: result})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if err := store.CreateStages(ctx, e.pool, r.ID, stages); err != nil {
			t.Fatal(err)
		}
		if result != "" {
			exec("UPDATE runs SET started_at = finished_at - $2 * interval '1 second' WHERE id = $1", r.ID, seconds)
			exec(`UPDATE run_stages s SET status = 'completed', result = $2, started_at = r.started_at, finished_at = r.finished_at
				FROM runs r WHERE r.id = s.run_id AND s.run_id = $1`, r.ID, result)
		}
		rs = append(rs, r)
	}
	main, login := "refs/heads/main", "refs/heads/feature/login"
	add(main, "Failed", 600, "Build", "Smoke") // AE18: Smoke last ran 80 runs ago
	for i := 2; i <= 80; i++ {
		branch, result, seconds := main, "Failed", 600
		if i == 78 {
			branch = login
		}
		if i > 30 { // the latest 50 completed runs: 40 Succeeded, 10 SucceededWithIssues, 60 s each
			result, seconds = "Succeeded", 60
			if i%5 == 0 {
				result = "SucceededWithIssues"
			}
		}
		add(branch, result, seconds, "Build")
	}
	add(main, "", 0, "Build", "Approve") // queued: its stages have not run

	type page struct{ Items []map[string]any }
	get := func(bearer, path string) page {
		t.Helper()
		var p page
		if err := json.Unmarshal(e.do(req{method: "GET", path: path, bearer: bearer}).want(http.StatusOK).Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	runID := func(v any) any {
		if r, ok := v.(map[string]any); ok {
			return r["id"]
		}
		return nil
	}
	stages := func(bearer string) []string {
		t.Helper()
		var out []string
		for _, it := range get(bearer, base+"/stages").Items {
			out = append(out, fmt.Sprintf("%v %v %v %v", it["name"], runID(it["run"]), it["result"], it["startedAt"] != nil))
		}
		return out
	}
	branches := func(bearer string) []string {
		t.Helper()
		var out []string
		for _, it := range get(bearer, base+"/branches").Items {
			out = append(out, fmt.Sprintf("%v %v", it["sourceBranch"], it["id"]))
		}
		return out
	}
	// The analytics route is turned off; these checks come back with it.
	// analytics := func(bearer string) map[string]any {
	// 	t.Helper()
	// 	return e.do(req{method: "GET", path: base + "/analytics", bearer: bearer}).want(http.StatusOK).json()
	// }
	id := func(n int) float64 { return float64(rs[n-1].ID) }

	if got, want := stages(e.admin), []string{fmt.Sprintf("Build %v SucceededWithIssues true", id(80)), "Approve <nil> <nil> false",
		"Smoke <nil> <nil> false"}; !reflect.DeepEqual(got, want) {
		t.Errorf("stages %q, want %q", got, want)
	}
	if got, want := branches(e.admin), []string{fmt.Sprint(main, " ", id(81)), fmt.Sprint(login, " ", id(78))}; !reflect.DeepEqual(got, want) {
		t.Errorf("branches %q, want %q", got, want)
	}
	// if got, want := analytics(e.admin), map[string]any{"completed": float64(50), "succeeded": float64(40), "succeededWithIssues": float64(10),
	// 	"averageDurationSeconds": float64(60), "durationRuns": float64(50)}; !reflect.DeepEqual(got, want) {
	// 	t.Errorf("analytics %v, want %v", got, want)
	// }

	runs := get(e.admin, "/api/runs?project=platform&pipelineId="+itoa(app.ID)+"&limit=2").Items
	strip := func(r map[string]any) string {
		var out []string
		ss, _ := r["stages"].([]any)
		for _, s := range ss {
			m := s.(map[string]any)
			out = append(out, fmt.Sprintf("%v %v %v", m["name"], m["status"], m["result"]))
		}
		return strings.Join(out, ", ")
	}
	if len(runs) != 2 || strip(runs[0]) != "Build pending <nil>, Approve pending <nil>" || strip(runs[1]) != "Build completed SucceededWithIssues" ||
		runs[0]["sourceMessage"] != "Fix the build" {
		t.Errorf("runs %v", runs)
	}

	// A caller who sees every pipeline but only their own runs, of which run 78 is the one.
	exec(`INSERT INTO roles (id, name) VALUES ('watcher', 'Watcher');
		INSERT INTO role_grants VALUES ('watcher', 'pipelines.view', 'all'), ('watcher', 'runs.view', 'own');
		UPDATE rbac_state SET version = version + 1`)
	watcher := e.user("watcher", store.Assignment{Role: "watcher", Project: "platform"})
	exec("UPDATE runs SET requested_by_user_id = $2 WHERE id = $1", rs[77].ID, watcher.ID)
	tok := e.token(watcher)
	if got, want := stages(tok), []string{fmt.Sprintf("Build %v Succeeded true", id(78))}; !reflect.DeepEqual(got, want) {
		t.Errorf("watcher's stages %q, want %q", got, want)
	}
	if got, want := branches(tok), []string{fmt.Sprint(login, " ", id(78))}; !reflect.DeepEqual(got, want) {
		t.Errorf("watcher's branches %q, want %q", got, want)
	}
	// if got := analytics(tok); got["completed"] != float64(1) || got["succeeded"] != float64(1) {
	// 	t.Errorf("watcher's analytics %v", got)
	// }
}

// historyMatrixRows are the matrix rows of historyRoutes; matrixRows appends them (plan KTD3).
func historyMatrixRows() []matrixRow {
	read := func(suffix string) func(*fixtures, store.User) (string, any) {
		return func(f *fixtures, _ store.User) (string, any) {
			return "/api/projects/matrix/pipelines/" + itoa(f.app().ID) + suffix, nil
		}
	}
	return []matrixRow{
		{"PATCH", "/api/projects/{p}/pipelines/{id}", "ynynnnyh", func(f *fixtures, _ store.User) (string, any) {
			return "/api/projects/matrix/pipelines/" + itoa(f.app().ID), map[string]string{"folder": "f" + f.next()}
		}},
		{"PATCH", "/api/projects/{p}/pipelines/{id}/settings", "ynynnnyh", func(f *fixtures, _ store.User) (string, any) {
			return "/api/projects/matrix/pipelines/" + itoa(f.app().ID) + "/settings", map[string]string{"name": "app"}
		}},
		{"DELETE", "/api/projects/{p}/pipelines/{id}", "ynynnnyh", func(f *fixtures, _ store.User) (string, any) {
			name := "d" + f.next()
			p, err := store.CreatePipeline(ctx, f.e.pool, store.NewPipeline{Project: "matrix", Name: name, RepositoryID: f.app().RepositoryID,
				DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: name})
			if err != nil {
				f.e.t.Fatal(err)
			}
			return "/api/projects/matrix/pipelines/" + itoa(p.ID), nil
		}},
		{"GET", "/api/projects/{p}/pipelines/{id}/delete-preview", "ynynnnyh", read("/delete-preview")},
		{"POST", "/api/projects/{p}/pipelines/{id}/disable", "ynynnnyh", func(f *fixtures, _ store.User) (string, any) {
			return "/api/projects/matrix/pipelines/" + itoa(f.extraPipeline()) + "/disable", nil
		}},
		{"POST", "/api/projects/{p}/pipelines/{id}/resume", "ynynnnyh", func(f *fixtures, _ store.User) (string, any) {
			return "/api/projects/matrix/pipelines/" + itoa(f.extraPipeline()) + "/resume", nil
		}},
		{"GET", "/api/projects/{p}/pipelines/{id}/yaml", "yyyynnyh", read("/yaml")},
		{"PUT", "/api/projects/{p}/pipelines/{id}/yaml", "ynynnnyh", func(f *fixtures, _ store.User) (string, any) {
			n, id := f.next(), f.app().ID // app first: it commits the repository's first file
			repo := f.g.host.Root + "/team/app.git"
			allowPush(f.e.t, repo)
			head := hostGit(f.e.t, repo, "rev-parse", "main") // each allowed call moves main
			return "/api/projects/matrix/pipelines/" + itoa(id) + "/yaml", map[string]string{"commit": head, "yaml": "# " + n + "\n" + minimalPipeline}
		}},
		{"GET", "/api/projects/{p}/pipelines/{id}/stages", "yyyynnyh", read("/stages")},
		{"GET", "/api/projects/{p}/pipelines/{id}/branches", "yyyynnyh", read("/branches")},
		// {"GET", "/api/projects/{p}/pipelines/{id}/analytics", "yyyynnyh", read("/analytics")}, // turned off
	}
}
