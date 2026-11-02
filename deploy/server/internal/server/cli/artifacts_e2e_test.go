// SPDX-License-Identifier: Apache-2.0

//go:build integration

package cli

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/gitprovider/gittest"
	"github.com/batikair/pipelines/internal/server/objects"
	"github.com/batikair/pipelines/internal/server/objects/objectstest"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
)

// releasePipeline builds a file holding the commit it builds, publishes it as drop, and deploys it:
// the deploy hook downloads drop on its own, checks out the template repository and prints both.
const releasePipeline = `resources:
  repositories:
    - repository: templates
      type: git
      name: team/templates
      ref: refs/heads/main
pool: linux-docker-builds
stages:
  - stage: Build
    jobs:
      - job: Compile
        steps:
          - bash: mkdir -p out && echo "built $(Build.SourceVersion)" > out/sha.txt
          - publish: out
            artifact: drop
  - stage: Deploy
    dependsOn: Build
    jobs:
      - deployment: Web
        environment: production
        strategy:
          runOnce:
            deploy:
              steps:
                - checkout: templates
                - bash: |
                    cat "$(Pipeline.Workspace)/drop/sha.txt"
                    find "$(Pipeline.Workspace)/s" -name version.txt -exec cat {} \;
                  displayName: Show the deployed build
`

// TestRedeployAcceptance is the M9 roadmap acceptance (Success Criteria, F1 to F3): three runs on
// three commits publish different bytes; a redeploy of the oldest deploys exactly its bytes,
// downloaded and checked against the stored sha256, with its pinned template commit, and runs no
// build stage. It uses the S3-compatible test store when CI_TEST_S3_ENDPOINT is set, else the fake.
func TestRedeployAcceptance(t *testing.T) {
	if testing.Short() {
		t.Skip("runs real jobs")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	var objs objects.Store
	if os.Getenv("CI_TEST_S3_ENDPOINT") != "" || os.Getenv("CI_REQUIRE_S3") == "1" {
		objs = objectstest.S3(t)
	} else {
		objs = objectstest.New(t)
	}
	host := gittest.New(t, "")
	dbURL := storetest.Database(t, true)
	db := connect(t, dbURL)
	if _, err := bootstrap(ctx, db, "admin", false); err != nil {
		t.Fatal(err)
	}
	db.Exec(ctx, "UPDATE users SET must_change_password = false")
	admin, _ := store.UserByName(ctx, db, "admin")
	apiToken, hash := auth.NewToken()
	if _, err := store.CreateToken(ctx, db, admin.ID, "e2e", hash, 1); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	t.Cleanup(func() { gitCA, hostClient, objectStore = "", http.DefaultClient, nil })
	gitCA, hostClient, objectStore = host.CAFile, host.Client(), objs
	s := startServe(t, map[string]string{"CI_DATABASE_URL": dbURL, "CI_LISTEN": addr, "CI_GIT_CACHE_DIR": t.TempDir(),
		"CI_PUBLIC_URL": "http://" + addr, "CI_MASTER_KEY": masterKey, "CI_S3_BUCKET": "ci-artifacts"})
	e := &gitE2E{t: t, s: s, db: db, host: host, token: apiToken}
	for path, body := range map[string]any{"/api/pools": map[string]string{"name": "linux-docker-builds"},
		"/api/projects": map[string]string{"name": "shop"}} {
		if code := e.call("POST", path, body, nil); code != http.StatusCreated {
			t.Fatalf("POST %s: %d", path, code)
		}
	}
	if code := e.call("POST", "/api/environments", map[string]string{"project": "shop", "name": "production"}, nil); code != http.StatusCreated {
		t.Fatalf("POST /api/environments: %d", code)
	}
	if code := e.call("POST", "/api/connections", map[string]any{"project": "shop", "name": "app", "kind": "generic-git",
		"url": host.URL}, nil); code != http.StatusCreated {
		t.Fatalf("POST /api/connections: %d", code)
	}
	templates := host.Repo(t, "team/templates")
	v1 := templates.Commit("main", "v1", map[string]string{"version.txt": "templates v1"})
	repo := host.Repo(t, "team/app")
	var p struct{ ID int64 }
	repo.Commit("main", "N-2", map[string]string{"pipeline.yml": releasePipeline})
	if code := e.call("POST", "/api/projects/shop/pipelines", map[string]any{"name": "release", "connection": "app",
		"repo": "team/app", "defaultBranch": "main", "yamlPath": "pipeline.yml"}, &p); code != http.StatusCreated {
		t.Fatalf("POST /api/projects/shop/pipelines: %d", code)
	}
	startAgent(t, e)

	type runE2E struct {
		ID              int64
		Status          string
		Result          *string
		SourceSha       string
		IsRedeploy      bool
		RedeployOfRunID *int64
		Artifacts       []struct{ Name, SHA256 string }
		Resources       map[string]struct{ SHA string }
	}
	wait := func(id int64) runE2E {
		t.Helper()
		var r runE2E
		waitFor(t, 2*time.Minute, fmt.Sprintf("run %d to complete", id), func() bool {
			e.call("GET", fmt.Sprintf("/api/runs/%d", id), nil, &r)
			return r.Status == "completed"
		})
		if r.Result == nil || *r.Result != protocol.Succeeded {
			t.Fatalf("run %d result %v; timeline:\n%s", id, r.Result, e.timelineText(id))
		}
		return r
	}
	queue := func() runE2E {
		t.Helper()
		var r struct{ ID int64 }
		if code := e.call("POST", fmt.Sprintf("/api/projects/shop/pipelines/%d/runs", p.ID), map[string]string{"branch": "main"}, &r); code != http.StatusCreated {
			t.Fatalf("queue: %d", code)
		}
		return wait(r.ID)
	}
	n2 := queue()
	templates.Commit("main", "v2", map[string]string{"version.txt": "templates v2"})
	repo.Commit("main", "N-1", map[string]string{"pipeline.yml": releasePipeline, "change.txt": "1"})
	n1 := queue()
	repo.Commit("main", "N", map[string]string{"pipeline.yml": releasePipeline, "change.txt": "2"})
	n := queue()
	if len(n2.Artifacts) != 1 || len(n1.Artifacts) != 1 || len(n.Artifacts) != 1 || n2.Artifacts[0].SHA256 == n1.Artifacts[0].SHA256 ||
		n2.Artifacts[0].SHA256 == n.Artifacts[0].SHA256 || n2.Resources["templates"].SHA != v1 {
		t.Fatalf("builds N-2 %+v, N-1 %+v, N %+v", n2, n1, n)
	}

	var rd struct{ ID int64 }
	if code := e.call("POST", fmt.Sprintf("/api/runs/%d/redeploy", n2.ID), nil, &rd); code != http.StatusCreated {
		t.Fatalf("redeploy: %d", code)
	}
	got := wait(rd.ID)
	if !got.IsRedeploy || got.RedeployOfRunID == nil || *got.RedeployOfRunID != n2.ID || len(got.Artifacts) != 0 {
		t.Fatalf("redeploy run %+v", got)
	}
	text := e.timelineText(rd.ID)
	if strings.Contains(text, "Build") || strings.Contains(text, "Compile") || !strings.Contains(text, "Download artifacts") {
		t.Fatalf("redeploy timeline:\n%s", text)
	}
	logs := e.runLogs(rd.ID)
	if !strings.Contains(logs, "built "+n2.SourceSha) || strings.Contains(logs, "built "+n.SourceSha) {
		t.Fatalf("redeploy did not deploy N-2's bytes:\n%s", logs)
	}
	if !strings.Contains(logs, "templates v1") {
		t.Fatalf("redeploy did not check out the pinned template commit:\n%s", logs)
	}
	if !strings.Contains(logs, fmt.Sprintf("of the artifact drop of run %d (sha256 ", n2.ID)) {
		t.Fatalf("the download log does not name run %d:\n%s", n2.ID, logs)
	}
}

// timelineText lists run's stages, jobs and steps, one per line.
func (e *gitE2E) timelineText(run int64) string {
	e.t.Helper()
	var tl struct {
		Stages []struct {
			Name string
			Jobs []struct {
				Name       string
				Dispatches []timelineDispatchE2E
			}
		}
	}
	e.call("GET", fmt.Sprintf("/api/runs/%d/timeline", run), nil, &tl)
	var b strings.Builder
	for _, st := range tl.Stages {
		for _, j := range st.Jobs {
			for _, d := range j.Dispatches {
				for _, s := range d.Steps {
					fmt.Fprintf(&b, "%s/%s: %s %s %v\n", st.Name, j.Name, s.Name, s.Result, s.Issues)
				}
			}
		}
	}
	return b.String()
}

// runLogs joins the stored lines of every dispatch of run.
func (e *gitE2E) runLogs(run int64) string {
	e.t.Helper()
	var tl struct {
		Stages []struct {
			Jobs []struct{ Dispatches []timelineDispatchE2E }
		}
	}
	e.call("GET", fmt.Sprintf("/api/runs/%d/timeline", run), nil, &tl)
	var b strings.Builder
	for _, st := range tl.Stages {
		for _, j := range st.Jobs {
			for _, d := range j.Dispatches {
				b.WriteString(stepText(e.logs(d.ID), 0))
			}
		}
	}
	return b.String()
}
