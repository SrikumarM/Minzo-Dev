// SPDX-License-Identifier: Apache-2.0

//go:build integration

package cli

import (
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/gitprovider/gittest"
	"github.com/batikair/pipelines/internal/server/objects/objectstest"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
)

// approvalPipeline deploys to production in its one stage.
const approvalPipeline = `pool: linux-docker-builds
stages:
  - stage: Deploy_production
    jobs:
      - deployment: Web
        environment: production
        strategy:
          runOnce:
            deploy:
              steps:
                - bash: echo "deployed $(Build.SourceBranch)"
`

// TestApprovalAcceptance is the M10 roadmap acceptance (Success Criteria, F1 to F3, AE1 to AE4):
// with production's checks set through the API, a Developer's approve gets 403, the Release
// Manager who queued the run gets 409, another Release Manager's approve releases the stage and
// the deployment runs on the agent, and a feature branch fails at branch control with no approval.
// Runs are queued by hand, since a trigger-started run has no requester (TD-59).
func TestApprovalAcceptance(t *testing.T) {
	if testing.Short() {
		t.Skip("runs real jobs")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	host := gittest.New(t, "")
	dbURL := storetest.Database(t, true)
	db := connect(t, dbURL)
	if _, err := bootstrap(ctx, db, "admin", false); err != nil {
		t.Fatal(err)
	}
	db.Exec(ctx, "UPDATE users SET must_change_password = false")
	tokenOf := func(name string) string {
		t.Helper()
		u, err := store.UserByName(ctx, db, name)
		if err != nil {
			t.Fatal(err)
		}
		token, hash := auth.NewToken()
		if _, err := store.CreateToken(ctx, db, u.ID, "e2e", hash, 1); err != nil {
			t.Fatal(err)
		}
		return token
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	t.Cleanup(func() { gitCA, hostClient, objectStore = "", http.DefaultClient, nil })
	gitCA, hostClient, objectStore = host.CAFile, host.Client(), objectstest.New(t)
	s := startServe(t, map[string]string{"CI_DATABASE_URL": dbURL, "CI_LISTEN": addr, "CI_GIT_CACHE_DIR": t.TempDir(),
		"CI_PUBLIC_URL": "http://" + addr, "CI_MASTER_KEY": masterKey, "CI_S3_BUCKET": "ci-artifacts"})
	e := &gitE2E{t: t, s: s, db: db, host: host, token: tokenOf("admin")}
	post := func(e *gitE2E, path string, body, out any, want int) {
		t.Helper()
		if code := e.call("POST", path, body, out); code != want {
			t.Fatalf("POST %s: %d, want %d", path, code, want)
		}
	}
	post(e, "/api/pools", map[string]string{"name": "linux-docker-builds"}, nil, http.StatusCreated)
	post(e, "/api/projects", map[string]string{"name": "shop"}, nil, http.StatusCreated)
	var env struct{ ID int64 }
	post(e, "/api/environments", map[string]string{"project": "shop", "name": "production"}, &env, http.StatusCreated)
	post(e, "/api/connections", map[string]any{"project": "shop", "name": "app", "kind": "generic-git", "url": host.URL}, nil, http.StatusCreated)
	as := map[string]*gitE2E{}
	for name, role := range map[string]string{"dev.tan": "developer", "rm.lee": "release_manager", "rm.ong": "release_manager"} {
		u, err := store.CreateUser(ctx, db, name, "", "", "unused", false)
		if err != nil {
			t.Fatal(err)
		}
		if code := e.call("PATCH", fmt.Sprintf("/api/users/%d", u.ID), map[string]any{"roles": []map[string]string{
			{"role": role, "project": "shop"}}}, nil); code != http.StatusOK {
			t.Fatalf("PATCH user %s: %d", name, code)
		}
		as[name] = &gitE2E{t: t, s: s, db: db, host: host, token: tokenOf(name)}
	}
	post(e, fmt.Sprintf("/api/environments/%d/checks", env.ID), []map[string]any{
		{"kind": "branch_control", "config": map[string]any{"allowedBranches": []string{"refs/heads/main"}}},
		{"kind": "approval", "config": map[string]any{"approverRoles": []string{"release_manager"}}},
	}, nil, http.StatusOK)
	repo := host.Repo(t, "team/app")
	repo.Commit("main", "init", map[string]string{"pipeline.yml": approvalPipeline})
	repo.Commit("feature/x", "feature", map[string]string{"pipeline.yml": approvalPipeline, "x.txt": "x"})
	var p struct{ ID int64 }
	post(e, "/api/projects/shop/pipelines", map[string]any{"name": "release", "connection": "app", "repo": "team/app",
		"defaultBranch": "main", "yamlPath": "pipeline.yml"}, &p, http.StatusCreated)
	startAgent(t, e)

	type approvalE2E struct {
		ID     int64
		RunID  int64
		Status string
	}
	pending := func(run int64) []approvalE2E {
		t.Helper()
		var page struct{ Items []approvalE2E }
		e.call("GET", "/api/approvals?status=pending", nil, &page)
		var out []approvalE2E
		for _, a := range page.Items {
			if a.RunID == run {
				out = append(out, a)
			}
		}
		return out
	}
	type runE2E struct {
		Status, WaitingReason string
		Result                *string
	}
	runOf := func(id int64) (r runE2E) {
		t.Helper()
		e.call("GET", fmt.Sprintf("/api/runs/%d", id), nil, &r)
		return r
	}
	queue := func(by *gitE2E, branch string) int64 {
		t.Helper()
		var r struct{ ID int64 }
		post(by, fmt.Sprintf("/api/projects/shop/pipelines/%d/runs", p.ID), map[string]string{"branch": branch}, &r, http.StatusCreated)
		return r.ID
	}
	completed := func(id int64) runE2E {
		t.Helper()
		var r runE2E
		waitFor(t, time.Minute, fmt.Sprintf("run %d to complete", id), func() bool { r = runOf(id); return r.Status == "completed" })
		return r
	}

	// F1, F2: rm.lee queues main; the stage waits for approval.
	run := queue(as["rm.lee"], "main")
	waitFor(t, 30*time.Second, "an approval of run "+fmt.Sprint(run), func() bool { return len(pending(run)) == 1 })
	if r := runOf(run); r.WaitingReason != "approval" {
		t.Fatalf("run %d waiting reason %q, want approval", run, r.WaitingReason)
	}
	approve := fmt.Sprintf("/api/approvals/%d/approve", pending(run)[0].ID)
	comment := map[string]string{"comment": "ok"}
	post(as["dev.tan"], approve, comment, nil, http.StatusForbidden) // AE1
	var refused struct{ Error struct{ Message string } }
	post(as["rm.lee"], approve, comment, &refused, http.StatusConflict) // AE2
	if !strings.Contains(refused.Error.Message, "self-approval is not allowed for this environment") {
		t.Fatalf("self-approval answer %q", refused.Error.Message)
	}
	if len(pending(run)) != 1 {
		t.Fatal("a refused decision closed the approval")
	}
	var a approvalE2E
	post(as["rm.ong"], approve, comment, &a, http.StatusOK) // AE3
	if a.Status != "approved" {
		t.Fatalf("approval after rm.ong: %+v", a)
	}
	if r := completed(run); r.Result == nil || *r.Result != protocol.Succeeded {
		t.Fatalf("run %d result %v; timeline:\n%s", run, r.Result, e.timelineText(run))
	}
	if logs := e.runLogs(run); !strings.Contains(logs, "deployed refs/heads/main") {
		t.Fatalf("the deployment did not run on the agent:\n%s", logs)
	}

	// F3, AE4: a feature branch fails at branch control, with no approval.
	feature := queue(e, "feature/x")
	if r := completed(feature); r.Result == nil || *r.Result != protocol.Failed {
		t.Fatalf("run %d result %v, want Failed", feature, r.Result)
	}
	var tl struct {
		Stages []struct {
			Jobs []struct {
				Result     *string
				Issues     []protocol.Issue
				Dispatches []timelineDispatchE2E
			}
		}
	}
	e.call("GET", fmt.Sprintf("/api/runs/%d/timeline", feature), nil, &tl)
	if len(tl.Stages) != 1 || len(tl.Stages[0].Jobs) != 1 {
		t.Fatalf("timeline of run %d: %+v", feature, tl)
	}
	j := tl.Stages[0].Jobs[0]
	if len(j.Issues) != 1 || len(j.Dispatches) != 0 || !strings.Contains(j.Issues[0].Message,
		"environment 'production': branch_control: refs/heads/feature/x matches none of refs/heads/main") {
		t.Fatalf("feature run job %+v", j)
	}
	var all struct{ Items []approvalE2E }
	e.call("GET", "/api/approvals", nil, &all)
	for _, a := range all.Items {
		if a.RunID == feature {
			t.Fatalf("run %d has approval %+v", feature, a)
		}
	}
}
