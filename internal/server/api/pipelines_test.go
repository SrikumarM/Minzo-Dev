// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"

	"github.com/batikair/pipelines/internal/server/compiler"
	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/gitprovider/gittest"
	"github.com/batikair/pipelines/internal/server/runs"
	"github.com/batikair/pipelines/internal/server/secrets"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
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
	b["connection"] = "nope"
	e.call("POST", "/api/projects/platform/pipelines", b).want(http.StatusUnprocessableEntity)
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
