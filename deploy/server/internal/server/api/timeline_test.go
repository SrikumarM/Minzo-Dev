// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/store"
)

// TestTimeline covers R41 and KTD4: the stages in Plan order with their job instances and
// dispatches, each dispatch with its hook, batch, target and agent, and canceling for a running
// dispatch asked to cancel, and the step records of each dispatch (R29), where a running record of
// a finished dispatch shows completed with no result. A job instance shows its issues, such as a
// stage gate's check that stopped it (R40). Stages carry their times and dependencies, and job
// instances their times (plan R71); the run's artifacts carry the stage that published them.
func TestTimeline(t *testing.T) {
	e, _, _ := queueEnv(t)
	r := runOf(e, nil, true)
	tok := e.regToken(store.RegToken{Name: "t", AllowedPools: []string{"linux"}})
	agents := map[string]int64{}
	for _, n := range []string{"build-01", "web-01", "web-02", "web-03"} {
		agents[n], _ = e.agent(tok, n, "linux")
	}
	pool := e.poolID("linux")
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}

	if err := store.CreateStages(ctx, e.pool, r.ID, []string{"Build", "Deploy", "Approve"}); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE runs SET plan = '{"stages": [{"name": "Build", "dependsOn": []}, {"name": "Deploy", "dependsOn": ["Build"]},
		{"name": "Approve", "dependsOn": ["Build", "Deploy"]}]}' WHERE id = $1`, r.ID)
	exec(`UPDATE run_stages SET status = 'completed', result = 'Succeeded', started_at = '2026-10-20T08:40:00Z',
		finished_at = '2026-10-20T08:40:30Z' WHERE run_id = $1 AND name = 'Build'`, r.ID)
	exec(`UPDATE run_stages SET status = 'running', started_at = '2026-10-20T08:40:31Z' WHERE run_id = $1 AND name = 'Deploy'`, r.ID)
	exec(`UPDATE run_stages SET status = 'waiting', waiting_reason = 'manual' WHERE run_id = $1 AND name = 'Approve'`, r.ID)
	st, err := store.StagesOfRun(ctx, e.pool, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateJobs(ctx, e.pool, r.ID, []store.NewJob{
		{StageID: st[0].ID, Name: "Compile", Instance: "linux", Position: 1, Total: 1, Kind: "job"},
		{StageID: st[1].ID, Name: "DeployWeb", Position: 1, Total: 1, Kind: "deployment"},
	}); err != nil {
		t.Fatal(err)
	}
	jobs, err := store.JobsOfRun(ctx, e.pool, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE run_jobs SET status = 'completed', result = 'Succeeded', started_at = '2026-10-20T08:40:01Z',
		finished_at = '2026-10-20T08:40:29Z',
		issues = '[{"type": "warning", "message": "environment ''production'': approval 3 expired"}]' WHERE id = $1`, jobs[0].ID)
	exec(`UPDATE run_jobs SET status = 'running', started_at = '2026-10-20T08:40:32Z' WHERE id = $1`, jobs[1].ID)

	dispatch := func(d store.NewDispatch) int64 {
		t.Helper()
		d.PoolID, d.RunID = pool, &r.ID
		id, err := store.CreateDispatch(ctx, e.pool, d)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	lifecycle := func(batch int, target string) store.NewDispatch {
		pin := agents[target]
		return store.NewDispatch{JobID: &jobs[1].ID, Hook: "lifecycle", BatchNo: batch, TargetName: target, PinnedAgentID: &pin}
	}
	compile := dispatch(store.NewDispatch{JobID: &jobs[0].ID})
	exec(`UPDATE dispatches SET status = 'finished', result = 'Succeeded', agent_id = $2 WHERE id = $1`, compile, agents["build-01"])
	canceling := dispatch(lifecycle(1, "web-01"))
	exec(`UPDATE dispatches SET status = 'running', agent_id = pinned_agent_id, cancel_requested_at = now() WHERE id = $1`, canceling)
	running := dispatch(lifecycle(2, "web-02"))
	exec(`UPDATE dispatches SET status = 'running', agent_id = pinned_agent_id WHERE id = $1`, running)
	queued := dispatch(lifecycle(3, "web-03"))
	skipped, err := store.InsertFinished(ctx, e.pool, store.NewDispatch{PoolID: pool, RunID: &r.ID, JobID: &jobs[1].ID,
		Hook: "lifecycle", BatchNo: 4, TargetName: "web-04"}, "Skipped", protocol.Issue{Type: "warning", Message: "an earlier batch failed"})
	if err != nil {
		t.Fatal(err)
	}

	exec(`INSERT INTO timeline (dispatch_id, seq, name, status) VALUES ($1, 1, 'Build', 'running')`, compile)
	exec(`INSERT INTO timeline (dispatch_id, seq, name, status, result, started_at, finished_at, issues) VALUES
		($1, 2, 'Deploy', 'completed', 'Failed', '2026-10-20T08:41:02Z', '2026-10-20T08:41:40Z',
		 '[{"type": "error", "message": "not found", "sourcePath": "deploy.ps1", "lineNumber": 11}]'),
		($1, 1, 'Checkout', 'running', NULL, '2026-10-20T08:41:00Z', NULL, '[]')`, running)

	got := e.call("GET", "/api/runs/"+itoa(r.ID)+"/timeline", nil).want(http.StatusOK)
	want := fmt.Sprintf(`{"runId": %d, "stages": [
		{"id": %d, "name": "Build", "status": "completed", "result": "Succeeded", "startedAt": "2026-10-20T08:40:00Z",
		 "finishedAt": "2026-10-20T08:40:30Z", "dependsOn": [], "attempt": 1, "checks": 0, "jobs": [
			{"id": %d, "name": "Compile", "instance": "linux", "kind": "job", "attempt": 1, "carried": false, "status": "completed", "result": "Succeeded",
			 "startedAt": "2026-10-20T08:40:01Z", "finishedAt": "2026-10-20T08:40:29Z",
			 "issues": [{"type": "warning", "message": "environment 'production': approval 3 expired"}],
			 "dispatches": [{"id": %d, "hook": "job", "agent": "build-01", "status": "completed", "result": "Succeeded",
			   "header": null, "artifacts": 0, "steps": [{"seq": 1, "name": "Build", "kind": "task", "status": "completed"}]}]}]},
		{"id": %d, "name": "Deploy", "status": "running", "result": null, "startedAt": "2026-10-20T08:40:31Z", "finishedAt": null,
		 "dependsOn": ["Build"], "attempt": 1, "checks": 0, "jobs": [
			{"id": %d, "name": "DeployWeb", "kind": "deployment", "attempt": 1, "carried": false, "status": "running", "result": null,
			 "startedAt": "2026-10-20T08:40:32Z", "finishedAt": null, "dispatches": [
				{"id": %d, "hook": "lifecycle", "batchNo": 1, "resource": "web-01", "agent": "web-01", "status": "canceling", "result": null, "header": null, "artifacts": 0, "steps": []},
				{"id": %d, "hook": "lifecycle", "batchNo": 2, "resource": "web-02", "agent": "web-02", "status": "running", "result": null, "header": null, "artifacts": 0, "steps": [
					{"seq": 1, "name": "Checkout", "kind": "task", "status": "running", "startedAt": "2026-10-20T08:41:00Z"},
					{"seq": 2, "name": "Deploy", "kind": "task", "status": "completed", "result": "Failed", "startedAt": "2026-10-20T08:41:02Z",
					 "finishedAt": "2026-10-20T08:41:40Z", "issues": [{"type": "error", "message": "not found", "sourcePath": "deploy.ps1", "lineNumber": 11}]}]},
				{"id": %d, "hook": "lifecycle", "batchNo": 3, "resource": "web-03", "agent": "web-03", "status": "queued", "result": null, "header": null, "artifacts": 0, "steps": [],
				 "wait": {"pool": "linux", "agents": 4, "online": 0, "ahead": 0, "pinned": "web-03", "busy": [
					{"agent": "web-01", "runId": %d, "buildNumber": "%s", "pipeline": "app"}, {"agent": "web-02", "runId": %d, "buildNumber": "%s", "pipeline": "app"}]}},
				{"id": %d, "hook": "lifecycle", "batchNo": 4, "resource": "web-04", "agent": null, "status": "completed", "result": "Skipped", "header": null, "artifacts": 0, "steps": []}]}]},
		{"id": %d, "name": "Approve", "status": "waiting", "result": null, "waitingReason": "manual", "startedAt": null,
		 "finishedAt": null, "dependsOn": ["Build", "Deploy"], "attempt": 1, "checks": 0, "jobs": []}]}`,
		r.ID, st[0].ID, jobs[0].ID, compile, st[1].ID, jobs[1].ID, canceling, running, queued, r.ID, r.BuildNumber, r.ID, r.BuildNumber, skipped, st[2].ID)
	var gotJSON, wantJSON any
	if err := json.Unmarshal(got.Body.Bytes(), &gotJSON); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &wantJSON); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotJSON, wantJSON) {
		t.Fatalf("timeline %s\nwant %s", got.Body.String(), want)
	}

	exec(`INSERT INTO artifacts (run_id, dispatch_id, name, object_key, sha256, size) VALUES ($1, $2, 'drop', 'k/drop', $3, 3)`,
		r.ID, compile, strings.Repeat("a", 64))
	if arts := e.call("GET", "/api/runs/"+itoa(r.ID), nil).want(http.StatusOK).json()["artifacts"].([]any); len(arts) != 1 ||
		arts[0].(map[string]any)["stage"] != "Build" {
		t.Fatalf("artifacts %v", arts)
	}

	// A busy agent working for another project's run is named, but its run is not.
	store.CreateProject(ctx, e.pool, "elsewhere")
	exec(`INSERT INTO pipelines OVERRIDING SYSTEM VALUE SELECT (jsonb_populate_record(p, jsonb_build_object('id', 9999,
		'name', 'secret-app', 'project_id', (SELECT id FROM projects WHERE name = 'elsewhere')))).* FROM pipelines p WHERE name = 'app'`)
	foreign := createRun(t, e.pool, 9999, nil, true)
	exec(`UPDATE dispatches SET run_id = $2 WHERE id = $1`, canceling, foreign.ID)
	body := e.call("GET", "/api/runs/"+itoa(r.ID)+"/timeline", nil).want(http.StatusOK).Body.String()
	if !strings.Contains(body, `{"agent":"web-01"}`) || strings.Contains(body, "secret-app") {
		t.Fatalf("another project's run leaks into the wait: %s", body)
	}

	other := e.token(e.user("other", store.Assignment{Role: "admin", Project: "other"}))
	e.do(req{method: "GET", path: "/api/runs/" + itoa(r.ID) + "/timeline", bearer: other}).want(http.StatusNotFound)
}

// TestTimelineAttempts covers ADR 0026: the timeline lists the current attempt of each stage, and
// with ?attempts=all the superseded ones too, each with its attempt and supersededAt; a carried
// job shows that it is and the dispatches of the job it was carried from; a stage's checks count
// the checks of the environments its started deployment jobs deploy to; a dispatch carries its
// claim header and the number of artifacts it published; a step carries its kind and inputs.
func TestTimelineAttempts(t *testing.T) {
	e, _, _ := queueEnv(t)
	r := runOf(e, nil, true)
	agent, _ := e.agent(e.regToken(store.RegToken{Name: "t", AllowedPools: []string{"linux"}}), "build-01", "linux")
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.CreateEnvironment(ctx, e.pool, "platform", "production"); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO environment_checks (environment_id, ordinal, kind, config) SELECT id, o, k, '{}' FROM environments,
		(VALUES (1, 'approval'), (2, 'exclusive_lock')) AS c (o, k) WHERE name = 'production'`)
	if err := store.CreateStages(ctx, e.pool, r.ID, []string{"Build", "Deploy"}); err != nil {
		t.Fatal(err)
	}
	st, _ := store.StagesOfRun(ctx, e.pool, r.ID)
	build1, deploy := st[0], st[1]
	if err := store.CreateJobs(ctx, e.pool, r.ID, []store.NewJob{
		{StageID: build1.ID, Name: "Lint", Position: 1, Total: 2, Kind: "job"}, {StageID: build1.ID, Name: "Compile", Position: 2, Total: 2, Kind: "job"},
		{StageID: deploy.ID, Name: "Web", Position: 1, Total: 1, Kind: "deployment", Environment: "production"},
	}); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE run_stages SET status = 'completed', result = 'Failed', superseded_at = '2026-10-20T09:00:00Z' WHERE id = $1`, build1.ID)
	exec(`UPDATE run_jobs SET status = 'completed', result = 'Succeeded' WHERE name = 'Lint'`)
	exec(`UPDATE run_jobs SET status = 'completed', result = 'Failed' WHERE name = 'Compile'`)
	exec(`UPDATE run_jobs SET superseded_at = '2026-10-20T09:00:00Z' WHERE stage_id = $1`, build1.ID)
	exec(`UPDATE run_stages SET status = 'running' WHERE id = $1`, deploy.ID)
	exec(`UPDATE run_jobs SET status = 'running', started_at = now() WHERE name = 'Web'`)
	var build2 int64
	if err := e.pool.QueryRow(ctx, `INSERT INTO run_stages (run_id, name, position, status, attempt) VALUES ($1, 'Build', 0, 'running', 2)
		RETURNING id`, r.ID).Scan(&build2); err != nil {
		t.Fatal(err)
	}
	var lint1 int64
	e.pool.QueryRow(ctx, "SELECT id FROM run_jobs WHERE name = 'Lint'").Scan(&lint1)
	exec(`INSERT INTO run_jobs (run_id, stage_id, name, position, total, kind, attempt, status, result, carried_from_job_id)
		VALUES ($1, $2, 'Lint', 1, 2, 'job', 2, 'completed', 'Succeeded', $3), ($1, $2, 'Compile', 2, 2, 'job', 2, 'running', NULL, NULL)`,
		r.ID, build2, lint1)

	d, err := store.CreateDispatch(ctx, e.pool, store.NewDispatch{PoolID: e.poolID("linux"), RunID: &r.ID, JobID: &lint1})
	if err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE dispatches SET status = 'finished', result = 'Succeeded', agent_id = $2, header = '{"pool": "linux", "agent": "build-01"}' WHERE id = $1`, d, agent)
	exec(`INSERT INTO timeline (dispatch_id, seq, name, kind, inputs, status, result) VALUES ($1, 1, 'Run', 'task', '{"script": "make"}', 'completed', 'Succeeded')`, d)
	exec(`INSERT INTO artifacts (run_id, dispatch_id, name, object_key, sha256, size) VALUES ($1, $2, 'drop', 'k/drop', $3, 3)`, r.ID, d, strings.Repeat("a", 64))

	type timeline struct {
		Stages []struct {
			Name         string
			Attempt      int
			SupersededAt *string
			Checks       int
			Jobs         []struct {
				Name       string
				Attempt    int
				Carried    bool
				Dispatches []struct {
					ID        int64
					Header    map[string]any
					Artifacts int
					Steps     []struct {
						Kind   string
						Inputs map[string]string
					}
				}
			}
		}
	}
	get := func(q string) timeline {
		t.Helper()
		var tl timeline
		if err := json.Unmarshal(e.call("GET", "/api/runs/"+itoa(r.ID)+"/timeline"+q, nil).want(http.StatusOK).Body.Bytes(), &tl); err != nil {
			t.Fatal(err)
		}
		return tl
	}
	cur := get("")
	if len(cur.Stages) != 2 || cur.Stages[0].Attempt != 2 || cur.Stages[0].SupersededAt != nil || cur.Stages[1].Checks != 2 || cur.Stages[0].Checks != 0 {
		t.Fatalf("current stages %+v", cur.Stages)
	}
	jobs := cur.Stages[0].Jobs
	if len(jobs) != 2 || jobs[0].Name != "Lint" || !jobs[0].Carried || jobs[0].Attempt != 2 || jobs[1].Carried {
		t.Fatalf("current jobs %+v", jobs)
	}
	dd := jobs[0].Dispatches
	if len(dd) != 1 || dd[0].ID != d || dd[0].Header["agent"] != "build-01" || dd[0].Artifacts != 1 || len(dd[0].Steps) != 1 ||
		dd[0].Steps[0].Kind != "task" || dd[0].Steps[0].Inputs["script"] != "make" {
		t.Fatalf("a carried job's dispatches %+v", dd)
	}
	if len(jobs[1].Dispatches) != 0 {
		t.Fatalf("a new job has no dispatch yet: %+v", jobs[1])
	}

	all := get("?attempts=all")
	if len(all.Stages) != 3 || all.Stages[0].Attempt != 1 || all.Stages[0].SupersededAt == nil || all.Stages[1].Attempt != 2 || all.Stages[2].Name != "Deploy" {
		t.Fatalf("all stages %+v", all.Stages)
	}
	if first := all.Stages[0].Jobs; len(first) != 2 || first[0].Attempt != 1 || first[0].Carried || len(first[0].Dispatches) != 1 {
		t.Fatalf("superseded jobs %+v", first)
	}

	// The logs of a superseded attempt stay readable by its dispatch id, as the run page's attempt
	// select opens them.
	exec(`INSERT INTO log_lines (dispatch_id, step_seq, line_no, ts, text) VALUES ($1, 1, 1, now(), 'attempt one')`, d)
	var logs struct{ Items []struct{ Text string } }
	if err := json.Unmarshal(e.call("GET", "/api/dispatches/"+itoa(all.Stages[0].Jobs[0].Dispatches[0].ID)+"/logs", nil).want(http.StatusOK).Body.Bytes(), &logs); err != nil {
		t.Fatal(err)
	}
	if len(logs.Items) != 1 || logs.Items[0].Text != "attempt one" {
		t.Fatalf("logs of attempt 1 %+v", logs)
	}
}
