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

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/store"
)

// TestLiveOf covers KTD14's choice of the live build: 0 is a target with no build.
func TestUndeployed(t *testing.T) {
	for _, c := range []struct {
		targets []int64
		want    int
	}{{[]int64{3, 3, 3}, 0}, {[]int64{0, 0, 3}, 2}, {[]int64{4, 0, 3}, 1}, {[]int64{0, 0}, 2}, {nil, 0}} {
		if got := undeployed(c.targets); got != c.want {
			t.Errorf("undeployed(%v) = %d, want %d", c.targets, got, c.want)
		}
	}
}

func TestLiveOf(t *testing.T) {
	for _, c := range []struct {
		name                    string
		targets                 []int64
		live, mixed, mixedCount int64
	}{
		{"all the same", []int64{3, 3, 3}, 3, 0, 0},
		{"most targets win (AE2)", []int64{4, 3, 3}, 3, 4, 1},
		{"a two-two tie picks the newer", []int64{3, 4, 3, 4}, 4, 3, 2},
		{"no build counts but never wins", []int64{0, 0, 3}, 3, 0, 0},
		{"no build in a tie", []int64{4, 0, 3}, 4, 3, 1},
		{"the newest other build", []int64{5, 5, 3, 4}, 5, 4, 1},
		{"a single target", []int64{7}, 7, 0, 0},
		{"no target has a build", []int64{0, 0}, 0, 0, 0},
	} {
		live, mixed, n := liveOf(c.targets)
		if live != c.live || mixed != c.mixed || int64(n) != c.mixedCount {
			t.Errorf("%s: liveOf(%v) = %d, %d, %d, want %d, %d, %d", c.name, c.targets, live, mixed, n, c.live, c.mixed, c.mixedCount)
		}
	}
}

// deployTarget is a resource of a VM deployment and the result of its lifecycle dispatch.
type deployTarget struct {
	resource int64
	result   string
}

// deployTo gives run a stage holding deployment job web to environment env, started and ended with
// result: a pool deployment without targets, otherwise a VM deployment with a lifecycle dispatch
// per target.
func deployTo(t *testing.T, pool *pgxpool.Pool, run int64, env, result string, targets ...deployTarget) {
	t.Helper()
	if err := store.CreateStages(ctx, pool, run, []string{env}); err != nil {
		t.Fatal(err)
	}
	var stage int64
	pool.QueryRow(ctx, "SELECT id FROM run_stages WHERE run_id = $1 AND name = $2", run, env).Scan(&stage)
	if err := store.CreateJobs(ctx, pool, run, []store.NewJob{{StageID: stage, Name: "web", Position: 1, Total: 1,
		Kind: "deployment", Environment: env}}); err != nil {
		t.Fatal(err)
	}
	jobs, _ := store.JobsOfRun(ctx, pool, run)
	j, now := jobs[len(jobs)-1], time.Now()
	j.Status, j.Result, j.StartedAt, j.FinishedAt = "completed", &result, &now, &now
	var snap []map[string]any
	var agentPool int64
	pool.QueryRow(ctx, "SELECT id FROM pools WHERE name = 'linux'").Scan(&agentPool)
	for k, tg := range targets {
		snap = append(snap, map[string]any{"name": fmt.Sprint("web-", k+1), "resourceId": tg.resource})
		if _, err := store.InsertFinished(ctx, pool, store.NewDispatch{PoolID: agentPool, RunID: &run, JobID: &j.ID, Hook: "lifecycle",
			BatchNo: k + 1, EnvironmentResourceID: &tg.resource, TargetName: fmt.Sprint("web-", k+1)}, tg.result,
			protocol.Issue{Type: "warning", Message: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	if snap != nil {
		j.Targets, _ = json.Marshal(snap)
	}
	if err := store.SetJob(ctx, pool, j); err != nil {
		t.Fatal(err)
	}
}

// TestCurrentDeployments covers R24, R39 and AE2: production's three targets ran build .3, then a
// rolling build .4 passed on web-1, failed on web-2 and skipped web-3, so production shows .3 with
// one of three targets on .4. Staging shows the redeploy of .3 that passed there.
func TestCurrentDeployments(t *testing.T) {
	e, _, _ := queueEnv(t)
	app, err := store.PipelineByName(ctx, e.pool, "platform", "app")
	if err != nil {
		t.Fatal(err)
	}
	staging, err := store.CreateEnvironment(ctx, e.pool, "platform", "staging")
	if err != nil {
		t.Fatal(err)
	}
	production, err := store.CreateEnvironment(ctx, e.pool, "platform", "production")
	if err != nil {
		t.Fatal(err)
	}
	tok := e.regToken(store.RegToken{Name: "web", AllowedPools: []string{"linux"}, AllowedEnvironments: []string{"platform/production"}})
	var web [3]int64
	for i := range web {
		var out protocol.RegisterResponse
		json.Unmarshal(e.register(tok, fmt.Sprint("web-", i+1), "linux", protocol.EnvironmentRequest{Name: "platform/production"}).
			want(http.StatusOK).Body.Bytes(), &out)
		e.pool.QueryRow(ctx, "SELECT id FROM environment_resources WHERE agent_id = $1", out.AgentID).Scan(&web[i])
	}
	run := func(build string, redeployOf int64) store.Run {
		t.Helper()
		nr := store.NewRun{PipelineID: app.ID, BuildNumber: build, Name: build, Reason: "Manual", SourceBranch: "refs/heads/main",
			SourceSHA: strings.Repeat(build[len(build)-1:], 40), RequestedFor: "Ana Lim", RedeployOfRunID: redeployOf}
		if redeployOf != 0 {
			nr.Reason = "Redeploy"
		}
		var r store.Run
		if err := store.InTx(ctx, e.pool, func(tx pgx.Tx) (err error) { r, err = store.CreateRun(ctx, tx, nr); return err }); err != nil {
			t.Fatal(err)
		}
		if _, err := e.pool.Exec(ctx, `UPDATE runs SET status = 'completed', result = 'Succeeded', started_at = '2026-10-23T08:00:00Z',
			finished_at = '2026-10-23T08:10:00Z' WHERE id = $1`, r.ID); err != nil {
			t.Fatal(err)
		}
		return r
	}
	r3 := run("20261023.3", 0)
	deployTo(t, e.pool, r3.ID, "staging", protocol.Succeeded)
	deployTo(t, e.pool, r3.ID, "production", protocol.Succeeded, deployTarget{web[0], protocol.Succeeded},
		deployTarget{web[1], protocol.Succeeded}, deployTarget{web[2], protocol.Succeeded})
	r4 := run("20261023.4", 0)
	deployTo(t, e.pool, r4.ID, "production", protocol.Failed, deployTarget{web[0], protocol.Succeeded},
		deployTarget{web[1], protocol.Failed}, deployTarget{web[2], protocol.Skipped})
	r5 := run("20261023.5", r3.ID)
	deployTo(t, e.pool, r5.ID, "staging", protocol.Succeeded)

	got := e.call("GET", "/api/projects/platform/deployments/current", nil).want(http.StatusOK)
	want := fmt.Sprintf(`{"environments": [{"id": %d, "name": "staging"}, {"id": %d, "name": "production"}],
		"items": [{"pipelineId": %d, "pipeline": "app", "cells": {
			"staging": {"live": {"runId": %d, "buildNumber": "20261023.5", "sourceBranch": "refs/heads/main",
				"sourceSha": "5555555555555555555555555555555555555555", "requestedBy": "Ana Lim",
				"startedAt": "2026-10-23T08:00:00Z", "finishedAt": "2026-10-23T08:10:00Z", "isRedeploy": true,
				"redeployOfBuildNumber": "20261023.3"}, "mixed": null},
			"production": {"live": {"runId": %d, "buildNumber": "20261023.3", "sourceBranch": "refs/heads/main",
				"sourceSha": "3333333333333333333333333333333333333333", "requestedBy": "Ana Lim",
				"startedAt": "2026-10-23T08:00:00Z", "finishedAt": "2026-10-23T08:10:00Z", "isRedeploy": false,
				"redeployOfBuildNumber": null},
				"mixed": {"count": 1, "total": 3, "runId": %d, "buildNumber": "20261023.4"}}}}]}`,
		staging.ID, production.ID, app.ID, r5.ID, r3.ID, r4.ID)
	var g, w any
	json.Unmarshal(got.Body.Bytes(), &g)
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Fatalf("answer\n got %s\nwant %s", got.Body.String(), want)
	}
	// Plan R18: dev.tan, at Own, requested only build .3, so sees production's cell without the
	// mixed line of build .4, and not staging's, whose live run is the admin's redeploy.
	devTan := e.user("dev.tan", store.Assignment{Role: "own", Project: "platform"})
	if _, err := e.pool.Exec(ctx, "UPDATE runs SET requested_by_user_id = $2 WHERE id = $1", r3.ID, devTan.ID); err != nil {
		t.Fatal(err)
	}
	var own struct {
		Items []struct {
			Cells map[string]struct {
				Live  struct{ RunID int64 }
				Mixed any
			}
		}
	}
	body := e.do(req{method: "GET", path: "/api/projects/platform/deployments/current", bearer: e.token(devTan)}).want(http.StatusOK).Body
	if err := json.Unmarshal(body.Bytes(), &own); err != nil {
		t.Fatal(err)
	}
	if c := own.Items; len(c) != 1 || len(c[0].Cells) != 1 || c[0].Cells["production"].Live.RunID != r3.ID || c[0].Cells["production"].Mixed != nil {
		t.Fatalf("dev.tan's answer %s", body)
	}

	// The columns follow the project's delivery path, not creation order: a reorder that puts
	// production first is answered in that order, and the ids alone no longer decide it.
	e.call("PUT", "/api/projects/platform/environments/order", map[string]any{"ids": []int64{production.ID, staging.ID}}).
		want(http.StatusNoContent)
	var after struct {
		Environments []struct {
			ID   int64
			Name string
		}
	}
	body = e.call("GET", "/api/projects/platform/deployments/current", nil).want(http.StatusOK).Body
	if err := json.Unmarshal(body.Bytes(), &after); err != nil {
		t.Fatal(err)
	}
	if n := after.Environments; len(n) != 2 || n[0].Name != "production" || n[1].Name != "staging" {
		t.Fatalf("columns after the reorder %s", body)
	}
}
