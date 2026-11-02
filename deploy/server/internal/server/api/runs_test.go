// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const paramPipeline = `parameters:
  - name: maxParallel
    type: string
    default: '1'
    values: ['1', '25%']
pool: linux
steps:
  - script: make ${{ parameters.maxParallel }}
`

// queueEnv is a gitEnv with pipeline app of project platform on team/app, whose main holds
// paramPipeline at head.
func queueEnv(t *testing.T) (e *gitEnv, queue string, head string) {
	e = newGitEnv(t, "")
	head = e.host.Repo(t, "team/app").Commit("main", "Add pipeline", map[string]string{"pipeline.yml": paramPipeline})
	e.connection("repos", "generic-git", nil)
	pl := e.call("POST", "/api/projects/platform/pipelines", map[string]any{"name": "app", "connection": "repos",
		"repo": "team/app", "defaultBranch": "main", "yamlPath": "pipeline.yml"}).want(http.StatusCreated).json()
	return e, "/api/projects/platform/pipelines/" + itoa(int64(pl["id"].(float64))) + "/runs", head
}

// TestQueueRun covers R29, AS4, AS5 and AE6.
func TestQueueRun(t *testing.T) {
	e, queue, head := queueEnv(t)
	runs := func() int { return e.count("SELECT count(*) FROM runs") }

	got := e.call("POST", queue, map[string]any{"branch": "main", "variables": map[string]string{"verbose": "true"}}).want(http.StatusCreated).json()
	if got["reason"] != "Manual" || got["sourceBranch"] != "refs/heads/main" || got["sourceSha"] != head || got["status"] != "queued" ||
		got["number"] != float64(1) || got["requestedBy"] != "admin" || got["isRedeploy"] != false || got["project"] != "platform" {
		t.Fatalf("run %v", got)
	}
	if a := e.audits("run.queue"); len(a) != 1 || a[0].TargetID != itoa(int64(got["id"].(float64))) {
		t.Fatalf("audit %+v", a)
	}

	// AE6: a value outside values is 422 with a diagnostic, and no run.
	bad := e.call("POST", queue, map[string]any{"parameters": map[string]any{"maxParallel": "50%"}}).want(http.StatusUnprocessableEntity)
	var body struct {
		Error struct {
			Code        string
			Diagnostics []struct {
				Severity, File, Message string
				Line, Col               int
			}
		}
	}
	if err := json.Unmarshal(bad.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if d := body.Error.Diagnostics; body.Error.Code != "unprocessable" || len(d) == 0 || d[0].Severity != "error" ||
		d[0].File != "pipeline.yml" || d[0].Line == 0 || !strings.Contains(d[0].Message, "maxParallel") {
		t.Fatalf("body %s", bad.Body.String())
	}
	if runs() != 1 {
		t.Fatalf("%d runs after a refused queue", runs())
	}

	// AS5: a JSON number reaches the compiler as its text.
	got = e.call("POST", queue, map[string]any{"parameters": map[string]any{"maxParallel": 1}}).want(http.StatusCreated).json()
	run, err := store.RunByID(ctx, e.pool, int64(got["id"].(float64)))
	var params map[string]any
	if err != nil || json.Unmarshal(run.Parameters, &params) != nil || params["maxParallel"] != "1" {
		t.Fatalf("parameters %s, %v", run.Parameters, err)
	}

	// AS4: tags and SHAs are refused in M6.
	for _, branch := range []string{"refs/tags/v1", head, "refs/pull/1/head"} {
		e.call("POST", queue, map[string]any{"branch": branch}).want(http.StatusUnprocessableEntity)
	}
	e.call("POST", queue, map[string]any{"branch": "missing"}).want(http.StatusUnprocessableEntity)
	e.call("POST", strings.Replace(queue, "platform", "payments", 1), map[string]any{}).want(http.StatusNotFound)
	if runs() != 2 {
		t.Fatalf("%d runs, want 2", runs())
	}

	// An unreachable host is 502.
	if _, err := e.pool.Exec(ctx, "UPDATE connections SET url = 'https://127.0.0.1:1'"); err != nil {
		t.Fatal(err)
	}
	if got := e.call("POST", queue, map[string]any{}).want(http.StatusBadGateway); got.code() != "bad_gateway" {
		t.Fatalf("code %q", got.code())
	}
}

// TestGetRun covers R31: the run, its pinned resources, parameters and plan, to readers of its
// project only.
func TestGetRun(t *testing.T) {
	e, queue, head := queueEnv(t)
	id := itoa(int64(e.call("POST", queue, map[string]any{}).want(http.StatusCreated).json()["id"].(float64)))

	got := e.call("GET", "/api/runs/"+id, nil).want(http.StatusOK).json()
	self, _ := got["resources"].(map[string]any)["self"].(map[string]any)
	if self["sha"] != head || got["parameters"].(map[string]any)["maxParallel"] != "1" || got["plan"] == nil ||
		got["result"] != nil || got["buildNumber"] == "" || got["project"] != "platform" {
		t.Fatalf("run %v", got)
	}
	if _, ok := got["variables"]; ok {
		t.Fatal("queue-time variables are returned")
	}
	if gs, ok := got["gitStatus"].([]any); !ok || len(gs) != 0 || got["cancelRequested"] != false {
		t.Fatalf("run %v", got)
	}
	if _, ok := got["waitingReason"]; ok {
		t.Fatalf("waitingReason of a run that waits for nobody: %v", got)
	}

	other := e.token(e.user("other", store.Assignment{Role: "admin", Project: "other"}))
	if got := e.do(req{method: "GET", path: "/api/runs/" + id, bearer: other}).want(http.StatusNotFound); got.code() != "not_found" {
		t.Fatalf("code %q", got.code())
	}
	e.call("GET", "/api/runs/999999", nil).want(http.StatusNotFound)
}

// TestListRuns covers R35 and KTD10: a project's runs newest first, paged, narrowed to a
// pipeline, to readers of the project only.
func TestListRuns(t *testing.T) {
	e, _, _ := queueEnv(t)
	var app int64
	e.pool.QueryRow(ctx, "SELECT id FROM pipelines WHERE name = 'app'").Scan(&app)
	store.CreateProject(ctx, e.pool, "payments")
	e.connection("repos", "generic-git", map[string]any{"project": "payments"})
	pay := int64(e.call("POST", "/api/projects/payments/pipelines", map[string]any{"name": "app", "connection": "repos",
		"repo": "team/app", "defaultBranch": "main", "yamlPath": "pipeline.yml"}).want(http.StatusCreated).json()["id"].(float64))
	older := createRun(t, e.pool, app, nil, false)
	other := createRun(t, e.pool, pay, nil, false)
	newer := createRun(t, e.pool, app, nil, true)

	type page struct {
		Items      []map[string]any
		NextCursor *string
	}
	list := func(bearer, query string, status int) page {
		t.Helper()
		got := e.do(req{method: "GET", path: "/api/runs" + query, bearer: bearer}).want(status)
		var p page
		if status == http.StatusOK {
			if err := json.Unmarshal(got.Body.Bytes(), &p); err != nil {
				t.Fatal(err)
			}
		}
		return p
	}
	ids := func(p page) []float64 {
		out := []float64{}
		for _, it := range p.Items {
			out = append(out, it["id"].(float64))
		}
		return out
	}

	p1 := list(e.admin, "?project=platform&limit=1", http.StatusOK)
	if len(p1.Items) != 1 || p1.NextCursor == nil {
		t.Fatalf("first page %+v", p1)
	}
	if it := p1.Items[0]; it["id"] != float64(newer.ID) || it["project"] != "platform" || it["pipelineId"] != float64(app) ||
		it["startedAt"] == nil || it["finishedAt"] != nil {
		t.Fatalf("newest run %v", it)
	}
	if _, ok := p1.Items[0]["finishedAt"]; !ok {
		t.Fatalf("no finishedAt in %v", p1.Items[0])
	}
	p2 := list(e.admin, "?project=platform&limit=1&cursor="+*p1.NextCursor, http.StatusOK)
	if got := ids(p2); !reflect.DeepEqual(got, []float64{float64(older.ID)}) || p2.NextCursor == nil {
		t.Fatalf("second page %v, cursor %v", got, p2.NextCursor)
	}
	if p3 := list(e.admin, "?project=platform&limit=1&cursor="+*p2.NextCursor, http.StatusOK); len(p3.Items) != 0 || p3.NextCursor != nil {
		t.Fatalf("third page %+v", p3)
	}
	if got := ids(list(e.admin, "?project=payments&pipelineId="+itoa(pay), http.StatusOK)); !reflect.DeepEqual(got, []float64{float64(other.ID)}) {
		t.Fatalf("payments runs %v", got)
	}
	// A pipeline of another project narrows to nothing.
	if got := ids(list(e.admin, "?project=platform&pipelineId="+itoa(pay), http.StatusOK)); len(got) != 0 {
		t.Fatalf("platform runs of a payments pipeline %v", got)
	}
	list(e.admin, "", http.StatusBadRequest)

	viewer := e.token(e.user("viewer.platform", store.Assignment{Role: "viewer", Project: "platform"}))
	if got := ids(list(viewer, "?project=platform", http.StatusOK)); !reflect.DeepEqual(got, []float64{float64(newer.ID), float64(older.ID)}) {
		t.Fatalf("viewer's runs %v", got)
	}
	list(viewer, "?project=payments", http.StatusNotFound)
	stranger := e.token(e.user("stranger", store.Assignment{Role: "admin", Project: "other"}))
	list(stranger, "?project=platform", http.StatusNotFound)
}

// forkPR is the pullRequest field of a run from a fork.
var forkPR = map[string]any{"number": 7, "source": "refs/heads/feature", "target": "refs/heads/main", "isFork": true}

// createRun creates a run of pipeline in the store with pull request pr (nil: none), and starts
// it when start.
func createRun(t *testing.T, pool *pgxpool.Pool, pipeline int64, pr any, start bool) store.Run {
	t.Helper()
	var r store.Run
	err := store.InTx(ctx, pool, func(tx pgx.Tx) (err error) {
		if r, err = store.CreateRun(ctx, tx, store.NewRun{PipelineID: pipeline, BuildNumber: "1", Name: "run", Reason: "Manual",
			SourceBranch: "refs/heads/main", SourceSHA: strings.Repeat("a", 40), PullRequest: pr}); err != nil || !start {
			return err
		}
		if err = store.StartRun(ctx, tx, r.ID); err != nil {
			return err
		}
		r, err = store.RunByID(ctx, tx, r.ID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// waitingStage gives run the stages Build, still pending, and Deploy, waiting for a user to start it.
func waitingStage(t *testing.T, pool *pgxpool.Pool, run int64) {
	t.Helper()
	if err := store.CreateStages(ctx, pool, run, []string{"Build", "Deploy"}); err != nil {
		t.Fatal(err)
	}
	st, err := store.StagesOfRun(ctx, pool, run)
	if err != nil {
		t.Fatal(err)
	}
	st[1].Status, st[1].WaitingReason = "waiting", "manual"
	if err := store.SetStage(ctx, pool, st[1]); err != nil {
		t.Fatal(err)
	}
}

// runOf creates a run of pipeline app of queueEnv; see createRun.
func runOf(e *gitEnv, pr any, start bool) store.Run {
	e.t.Helper()
	var p int64
	if err := e.pool.QueryRow(ctx, "SELECT id FROM pipelines WHERE name = 'app'").Scan(&p); err != nil {
		e.t.Fatal(err)
	}
	return createRun(e.t, e.pool, p, pr, start)
}

func (e *env) userID(name string) int64 {
	e.t.Helper()
	var id int64
	if err := e.pool.QueryRow(ctx, "SELECT id FROM users WHERE username = $1", name).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

// TestCancelRun covers R25: a cancel request is recorded once, by its user, with run.cancel; a
// completed run cannot be canceled.
func TestCancelRun(t *testing.T) {
	e, _, _ := queueEnv(t)
	r := runOf(e, nil, true)
	cancel := "/api/runs/" + itoa(r.ID) + "/cancel"

	got := e.call("POST", cancel, nil).want(http.StatusAccepted).json()
	if got["id"] != float64(r.ID) || got["status"] != "running" || got["cancelRequested"] != true || got["project"] != "platform" {
		t.Fatalf("run %v", got)
	}
	first, err := store.RunByID(ctx, e.pool, r.ID)
	if err != nil || first.CancelRequestedAt == nil || first.CanceledByUserID == nil || *first.CanceledByUserID != e.userID("admin") {
		t.Fatalf("run %+v, %v", first, err)
	}
	if a := e.audits("run.cancel"); len(a) != 1 || a[0].TargetType != "run" || a[0].TargetID != itoa(r.ID) {
		t.Fatalf("audit %+v", a)
	}

	// A second cancel answers 202 and changes nothing.
	if got := e.call("POST", cancel, nil).want(http.StatusAccepted).json(); got["cancelRequested"] != true {
		t.Fatalf("run %v", got)
	}
	if again, _ := store.RunByID(ctx, e.pool, r.ID); !again.CancelRequestedAt.Equal(*first.CancelRequestedAt) {
		t.Fatalf("cancel request moved from %v to %v", first.CancelRequestedAt, again.CancelRequestedAt)
	}
	if a := e.audits("run.cancel"); len(a) != 1 {
		t.Fatalf("%d run.cancel rows after a repeated cancel", len(a))
	}

	done := runOf(e, nil, true)
	if err := store.FinishRun(ctx, e.pool, done.ID, "Succeeded"); err != nil {
		t.Fatal(err)
	}
	if got := e.call("POST", "/api/runs/"+itoa(done.ID)+"/cancel", nil).want(http.StatusConflict); got.code() != "conflict" {
		t.Fatalf("code %q", got.code())
	}
	if d, _ := store.RunByID(ctx, e.pool, done.ID); d.CancelRequestedAt != nil {
		t.Fatal("a completed run got a cancel request")
	}
	e.call("POST", "/api/runs/999999/cancel", nil).want(http.StatusNotFound)
}

// TestAuthorizeRun covers R26: only a queued fork pull request run that is not authorized and has
// no cancel request can be authorized, and the authorization is audited.
func TestAuthorizeRun(t *testing.T) {
	e, _, _ := queueEnv(t)
	authorize := func(id int64) resp { return e.call("POST", "/api/runs/"+itoa(id)+"/authorize", nil) }
	r := runOf(e, forkPR, false)
	if err := store.SetRunWaiting(ctx, e.pool, r.ID, "fork"); err != nil {
		t.Fatal(err)
	}

	if got := authorize(r.ID).want(http.StatusOK).json(); got["id"] != float64(r.ID) || got["status"] != "queued" {
		t.Fatalf("run %v", got)
	}
	a, err := store.RunByID(ctx, e.pool, r.ID)
	if err != nil || a.AuthorizedAt == nil || a.AuthorizedByUserID == nil || *a.AuthorizedByUserID != e.userID("admin") {
		t.Fatalf("run %+v, %v", a, err)
	}
	if a := e.audits("run.authorize"); len(a) != 1 || a[0].TargetType != "run" || a[0].TargetID != itoa(r.ID) {
		t.Fatalf("audit %+v", a)
	}

	sameRepo := map[string]any{"number": 8, "source": "refs/heads/feature", "target": "refs/heads/main", "isFork": false}
	canceled := runOf(e, forkPR, false)
	if _, err := store.RequestRunCancel(ctx, e.pool, canceled.ID, nil); err != nil {
		t.Fatal(err)
	}
	for name, id := range map[string]int64{
		"authorized already":   r.ID,
		"not a pull request":   runOf(e, nil, false).ID,
		"not a fork":           runOf(e, sameRepo, false).ID,
		"fork with a cancel":   canceled.ID,
		"fork already running": runOf(e, forkPR, true).ID,
	} {
		if got := authorize(id); got.Code != http.StatusConflict {
			t.Errorf("%s: status %d, want 409", name, got.Code)
		}
	}
	if a := e.audits("run.authorize"); len(a) != 1 {
		t.Fatalf("%d run.authorize rows", len(a))
	}
}

// TestStartStage covers R3: a user starts a waiting manual stage of a running run once; a stage
// that is not waiting, or one of a run with a cancel request, cannot start.
func TestStartStage(t *testing.T) {
	e, _, _ := queueEnv(t)
	start := func(run int64, stage string) resp {
		return e.call("POST", "/api/runs/"+itoa(run)+"/stages/"+stage+"/start", nil)
	}
	r := runOf(e, nil, true)
	waitingStage(t, e.pool, r.ID)

	if got := start(r.ID, "Deploy").want(http.StatusAccepted).json(); got["id"] != float64(r.ID) {
		t.Fatalf("run %v", got)
	}
	st, err := store.StagesOfRun(ctx, e.pool, r.ID)
	if err != nil || st[1].StartedByUserID == nil || *st[1].StartedByUserID != e.userID("admin") || st[0].StartedByUserID != nil {
		t.Fatalf("stages %+v, %v", st, err)
	}
	if a := e.audits("run.stage.start"); len(a) != 1 || a[0].TargetID != itoa(r.ID) || a[0].Data["stage"] != "Deploy" {
		t.Fatalf("audit %+v", a)
	}

	start(r.ID, "Deploy").want(http.StatusConflict) // started already
	start(r.ID, "Build").want(http.StatusConflict)  // not waiting
	if got := start(r.ID, "Nope").want(http.StatusNotFound); got.code() != "not_found" {
		t.Fatalf("code %q", got.code())
	}
	canceled := runOf(e, nil, true)
	waitingStage(t, e.pool, canceled.ID)
	if _, err := store.RequestRunCancel(ctx, e.pool, canceled.ID, nil); err != nil {
		t.Fatal(err)
	}
	start(canceled.ID, "Deploy").want(http.StatusConflict)
	if st, _ := store.StagesOfRun(ctx, e.pool, canceled.ID); st[1].StartedByUserID != nil {
		t.Fatal("a stage of a canceled run was started")
	}
	if a := e.audits("run.stage.start"); len(a) != 1 {
		t.Fatalf("%d run.stage.start rows", len(a))
	}
}

// TestRunGitStatus covers R34 and R35: GET /api/runs/{id} lists the statuses the run owns with
// their delivery, and shows why the run waits.
func TestRunGitStatus(t *testing.T) {
	e, _, _ := queueEnv(t)
	r := runOf(e, forkPR, false)
	if err := store.SetRunWaiting(ctx, e.pool, r.ID, "fork"); err != nil {
		t.Fatal(err)
	}
	k := store.StatusKey{PipelineID: r.PipelineID, SHA: r.SourceSHA, StatusName: "app"}
	if err := e.pool.QueryRow(ctx, `SELECT p.repository_id, rp.connection_id FROM pipelines p
		JOIN repositories rp ON rp.id = p.repository_id WHERE p.id = $1`, r.PipelineID).Scan(&k.RepositoryID, &k.ConnectionID); err != nil {
		t.Fatal(err)
	}
	for _, pull := range []int{0, 7, 8} {
		k.PullNumber = pull
		if _, err := store.UpsertStatus(ctx, e.pool, k, store.StatusValue{RunID: &r.ID, State: "pending", Description: "Queued"}); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := store.StatusesOfRun(ctx, e.pool, r.ID)
	if err != nil || len(rows) != 3 {
		t.Fatalf("%d rows, %v", len(rows), err)
	}
	// The commit row failed once, then went through; pull request 7's stopped; 8's is retrying.
	for _, err := range []error{
		store.RetryStatus(ctx, e.pool, rows[0].ID, rows[0].StateVersion, time.Second, "502 Bad Gateway"),
		store.DeliveredStatus(ctx, e.pool, rows[0].ID, rows[0].StateVersion, "pending", "Queued"),
		store.StopStatus(ctx, e.pool, rows[1].ID, rows[1].StateVersion, "401 Bad credentials"),
		store.RetryStatus(ctx, e.pool, rows[2].ID, rows[2].StateVersion, time.Minute, "503 Service Unavailable"),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}

	got := e.call("GET", "/api/runs/"+itoa(r.ID), nil).want(http.StatusOK).json()
	if got["waitingReason"] != "fork" || got["cancelRequested"] != false {
		t.Fatalf("run %v", got)
	}
	status := func(target string, pull int, delivery string, lastError any) map[string]any {
		s := map[string]any{"target": target, "sha": r.SourceSHA, "name": "agenthall/app", "state": "pending",
			"description": "Queued", "delivery": delivery, "lastError": lastError}
		if pull != 0 {
			s["pullRequest"] = float64(pull)
		}
		return s
	}
	want := []any{
		status("commit", 0, "delivered", nil),
		status("pullRequest", 7, "failed", "401 Bad credentials"),
		status("pullRequest", 8, "pending", "503 Service Unavailable"),
	}
	if !reflect.DeepEqual(got["gitStatus"], want) {
		t.Fatalf("gitStatus %v\nwant      %v", got["gitStatus"], want)
	}

	if _, err := store.RequestRunCancel(ctx, e.pool, r.ID, nil); err != nil {
		t.Fatal(err)
	}
	if got := e.call("GET", "/api/runs/"+itoa(r.ID), nil).want(http.StatusOK).json(); got["cancelRequested"] != true {
		t.Fatalf("run %v", got)
	}
}

// deployPlan is a stored Plan with a build stage and a deploy stage that depends on it.
const deployPlan = `{"planVersion": 1, "name": "$(Date:yyyyMMdd)$(Rev:.r)", "stages": [
	{"name": "Build", "dependsOn": [], "jobs": [{"name": "Compile", "kind": "job", "dependsOn": [],
		"steps": [{"kind": "checkout", "repository": "self"}]}]},
	{"name": "Deploy", "dependsOn": ["Build"], "jobs": [{"name": "Web", "kind": "deployment", "dependsOn": [],
		"deployment": {"strategy": "runOnce", "hooks": {"deploy": {"steps": [{"kind": "task", "task": "Bash"}], "autoDownload": true}}}}]}]}`

// redeploySource creates a Succeeded run of pipeline with deployPlan and one artifact, drop.
func redeploySource(t *testing.T, pool *pgxpool.Pool, pipeline int64) int64 {
	t.Helper()
	r := createRun(t, pool, pipeline, nil, false)
	pool.Exec(ctx, "UPDATE runs SET plan = $2, status = 'completed', result = 'Succeeded', finished_at = now() WHERE id = $1", r.ID, deployPlan)
	var pl int64
	pool.QueryRow(ctx, "SELECT id FROM pools LIMIT 1").Scan(&pl)
	if pl == 0 {
		p, err := store.CreatePool(ctx, pool, "redeploy", "", false)
		if err != nil {
			t.Fatal(err)
		}
		pl = p.ID
	}
	d, err := store.CreateDispatch(ctx, pool, store.NewDispatch{PoolID: pl, RunID: &r.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO artifacts (run_id, dispatch_id, name, object_key, sha256, size) VALUES ($1, $2, 'drop', $3, $4, 3)`,
		r.ID, d, fmt.Sprint("k/", r.ID), strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	return r.ID
}

// TestRedeployRoute covers R18, R19 (AE6), R21 and R38 through the REST API.
func TestRedeployRoute(t *testing.T) {
	e, _, _ := queueEnv(t)
	var p int64
	e.pool.QueryRow(ctx, "SELECT id FROM pipelines WHERE name = 'app'").Scan(&p)
	src := redeploySource(t, e.pool, p)
	got := e.call("POST", fmt.Sprintf("/api/runs/%d/redeploy", src), nil).want(http.StatusCreated).json()
	if got["isRedeploy"] != true || got["redeployOfRunId"] != float64(src) || got["reason"] != "Redeploy" || got["project"] != "platform" {
		t.Fatalf("redeploy %v", got)
	}
	detail := e.call("GET", fmt.Sprintf("/api/runs/%v", got["id"]), nil).want(http.StatusOK).json()
	if detail["isRedeploy"] != true || detail["artifacts"] == nil {
		t.Errorf("redeploy run %v", detail)
	}
	detail = e.call("GET", fmt.Sprintf("/api/runs/%d", src), nil).want(http.StatusOK).json()
	if arts, _ := detail["artifacts"].([]any); len(arts) != 1 || arts[0].(map[string]any)["name"] != "drop" ||
		arts[0].(map[string]any)["pruned"] != false || detail["isRedeploy"] != false {
		t.Errorf("source run %v", detail)
	}

	failed := redeploySource(t, e.pool, p)
	e.pool.Exec(ctx, "UPDATE runs SET result = 'Failed' WHERE id = $1", failed)
	res := e.call("POST", fmt.Sprintf("/api/runs/%d/redeploy", failed), nil).want(http.StatusConflict)
	if want := fmt.Sprintf("run %d cannot be redeployed: result is Failed (Succeeded required)", failed); !strings.Contains(res.Body.String(), want) {
		t.Errorf("failed source: %s", res.Body.String())
	}
}

// TestOwnScope covers plan R18, R20, AE1 and AE2: a user who holds Own in platform lists and reads
// only the runs they requested or whose pipeline they created, and only the pipelines they
// created; any other run is not found. Queueing at Own needs a pipeline the caller created: one the
// caller cannot see is not found, one they can see is 403 own_scope.
func TestOwnScope(t *testing.T) {
	e, queue, _ := queueEnv(t) // the admin created pipeline app
	devTan := e.user("dev.tan", store.Assignment{Role: "own", Project: "platform"})
	rmLee := e.user("rm.lee", global("release_manager"))
	app, err := store.PipelineByName(ctx, e.pool, "platform", "app")
	if err != nil {
		t.Fatal(err)
	}
	api, err := store.CreatePipeline(ctx, e.pool, store.NewPipeline{Project: "platform", Name: "api", RepositoryID: app.RepositoryID,
		DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: "api"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, "UPDATE pipelines SET created_by_user_id = $2 WHERE id = $1", api.ID, devTan.ID); err != nil {
		t.Fatal(err)
	}
	requested := func(pipeline int64, by store.User) store.Run {
		t.Helper()
		var r store.Run
		if err := store.InTx(ctx, e.pool, func(tx pgx.Tx) (err error) {
			r, err = store.CreateRun(ctx, tx, store.NewRun{PipelineID: pipeline, BuildNumber: "1", Name: "run", Reason: "Manual",
				SourceBranch: "refs/heads/main", SourceSHA: strings.Repeat("a", 40), RequestedByUserID: by.ID})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return r
	}
	run41 := requested(app.ID, rmLee)        // AE1: rm.lee requested it, on a pipeline dev.tan did not create
	mine := requested(app.ID, devTan)        // dev.tan requested it
	run52 := requested(api.ID, store.User{}) // AE2: a push run of dev.tan's pipeline, with no requester

	tok := e.token(devTan)
	as := func(method, path string, body any) resp {
		return e.do(req{method: method, path: path, body: body, bearer: tok})
	}
	var runs struct{ Items []struct{ ID int64 } }
	if err := json.Unmarshal(as("GET", "/api/runs?project=platform", nil).want(http.StatusOK).Body.Bytes(), &runs); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, r := range runs.Items {
		ids = append(ids, r.ID)
	}
	if want := []int64{run52.ID, mine.ID}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("dev.tan's runs %v, want %v", ids, want)
	}
	for _, p := range []string{"", "/timeline"} {
		as("GET", "/api/runs/"+itoa(run41.ID)+p, nil).want(http.StatusNotFound)
		as("GET", "/api/runs/"+itoa(run52.ID)+p, nil).want(http.StatusOK)
		as("GET", "/api/runs/"+itoa(mine.ID)+p, nil).want(http.StatusOK)
	}
	as("POST", "/api/runs/"+itoa(run41.ID)+"/cancel", nil).want(http.StatusNotFound)
	as("POST", "/api/runs/"+itoa(mine.ID)+"/cancel", nil).want(http.StatusAccepted)

	var pipes struct{ Items []struct{ Name string } }
	if err := json.Unmarshal(as("GET", "/api/projects/platform/pipelines", nil).want(http.StatusOK).Body.Bytes(), &pipes); err != nil {
		t.Fatal(err)
	}
	if len(pipes.Items) != 1 || pipes.Items[0].Name != "api" {
		t.Fatalf("dev.tan's pipelines %+v", pipes.Items)
	}

	// runs.queue at Own: dev.tan queues api, which they created, and cannot see app.
	as("POST", queue, map[string]any{}).want(http.StatusNotFound)
	as("POST", strings.Replace(queue, itoa(app.ID), itoa(api.ID), 1), map[string]any{}).want(http.StatusCreated)
	// ops.wong sees app, but holds runs.queue only at Own.
	if _, err := e.pool.Exec(ctx, `INSERT INTO roles (id, name) VALUES ('ops', 'Ops');
		INSERT INTO role_grants VALUES ('ops', 'pipelines.view', 'all'), ('ops', 'runs.view', 'all'), ('ops', 'runs.queue', 'own');
		UPDATE rbac_state SET version = version + 1`); err != nil {
		t.Fatal(err)
	}
	ops := e.token(e.user("ops.wong", global("ops")))
	if got := e.do(req{method: "POST", path: queue, body: map[string]any{}, bearer: ops}).want(http.StatusForbidden); got.code() != "own_scope" {
		t.Fatalf("code %q", got.code())
	}
	// The pipeline is the item runs.queue acts on: seen through pipelines.view at All, it is 403
	// own_scope even though runs.view is only at Own.
	if _, err := e.pool.Exec(ctx, `INSERT INTO roles (id, name) VALUES ('opsown', 'Ops own');
		INSERT INTO role_grants VALUES ('opsown', 'pipelines.view', 'all'), ('opsown', 'runs.view', 'own'), ('opsown', 'runs.queue', 'own');
		UPDATE rbac_state SET version = version + 1`); err != nil {
		t.Fatal(err)
	}
	opsOwn := e.token(e.user("ops.ng", global("opsown")))
	if got := e.do(req{method: "POST", path: queue, body: map[string]any{}, bearer: opsOwn}).want(http.StatusForbidden); got.code() != "own_scope" {
		t.Fatalf("code %q, want own_scope", got.code())
	}
}
