// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/batikair/pipelines/internal/server/compiler"
	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/gitprovider/gittest"
	"github.com/batikair/pipelines/internal/server/runs"
	"github.com/batikair/pipelines/internal/server/secrets"
	"github.com/batikair/pipelines/internal/server/store"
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
