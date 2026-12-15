// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/server/store"
)

// wizardMatrixRows are the matrix rows of this unit's routes; matrixRows appends them (plan KTD3).
func wizardMatrixRows() []matrixRow {
	return []matrixRow{
		{"GET", "/api/pipeline-schema", "yyyyyyyy", static("/api/pipeline-schema", nil)},
		{"GET", "/api/connection-kinds", "yyyyyyyy", static("/api/connection-kinds", nil)},
		{"GET", "/api/starters", "yyyyyyyy", static("/api/starters", nil)},
		{"GET", "/api/starters/{id}", "yyyyyyyy", static("/api/starters/go", nil)},
		// A caller without pipelines.create is refused at the gate; one who holds connections.view
		// only at Own does not see a connection they did not create.
		{"GET", "/api/connections/{id}/repositories", "ynynnhyh", func(f *fixtures, _ store.User) (string, any) {
			return "/api/connections/" + itoa(f.connection("c"+f.next()).ID) + "/repositories", nil
		}},
		{"POST", "/api/projects/{p}/pipeline-checks", "ynynnnyh", func(f *fixtures, _ store.User) (string, any) {
			f.app()
			return "/api/projects/matrix/pipeline-checks", map[string]string{"connection": "repos", "repo": "team/app"}
		}},
		// The Branch control picker: of the built-in roles only Admin holds environments.checks.edit,
		// as on POST /api/environments/{id}/checks, and a caller who cannot see the environment gets 404.
		{"GET", "/api/environments/{id}/repositories", "ynnnnhnn", func(f *fixtures, _ store.User) (string, any) {
			conn := f.connection("b" + f.next())
			_, env := f.agent()
			return "/api/environments/" + itoa(env) + "/repositories?connection=" + conn.Name, nil
		}},
		{"POST", "/api/environments/{id}/branches", "ynnnnhnn", func(f *fixtures, _ store.User) (string, any) {
			f.app()
			_, env := f.agent()
			return "/api/environments/" + itoa(env) + "/branches", map[string]string{"connection": "repos", "repo": "team/app"}
		}},
	}
}

func items(t *testing.T, r resp) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, it := range r.json()["items"].([]any) {
		out = append(out, it.(map[string]any))
	}
	return out
}

func TestConnectionKinds(t *testing.T) {
	e := newEnv(t)
	got := map[string]map[string]any{}
	for _, k := range items(t, e.do(req{method: "GET", path: "/api/connection-kinds", bearer: e.token(e.user("anyone"))}).want(http.StatusOK)) {
		got[k["kind"].(string)] = k
		if k["label"] == "" || k["description"] == "" || k["details"] == "" {
			t.Errorf("kind %v has no label, description or details", k)
		}
	}
	for _, kind := range connectionKinds {
		if got[kind] == nil {
			t.Errorf("kind %s is not listed", kind)
		}
	}
	for kind, want := range map[string][2]bool{"github": {true, true}, "gitlab": {true, true}, "ms-git-repos": {true, true},
		"generic-git": {true, false}, "registry": {false, false}, "generic": {false, false}} {
		if got[kind]["git"] != want[0] || got[kind]["listsRepositories"] != want[1] {
			t.Errorf("kind %s = %v, want git %v and listsRepositories %v", kind, got[kind], want[0], want[1])
		}
	}
}

func TestStarters(t *testing.T) {
	e := newEnv(t)
	nobody := e.token(e.user("nobody")) // no role at all
	var ids []string
	for _, s := range items(t, e.do(req{method: "GET", path: "/api/starters", bearer: nobody}).want(http.StatusOK)) {
		ids = append(ids, s["id"].(string))
		if s["title"] == "" || s["description"] == "" || s["icon"] == "" || s["order"] == nil || s["content"] != nil {
			t.Errorf("starter %v", s)
		}
	}
	if want := []string{"go", "node", "python", "container-image", "multi-stage", "starter", "existing"}; !slices.Equal(ids, want) {
		t.Errorf("ids = %v, want %v", ids, want)
	}
	one := e.do(req{method: "GET", path: "/api/starters/go", bearer: nobody}).want(http.StatusOK).json()
	if one["id"] != "go" || one["title"] != "Go" || !strings.Contains(one["content"].(string), "go build") {
		t.Errorf("starter go = %v", one)
	}
	// The existing-file entry has no YAML: it answers with an empty content.
	if ex := e.do(req{method: "GET", path: "/api/starters/existing", bearer: nobody}).want(http.StatusOK).json(); ex["content"] != "" {
		t.Errorf("starter existing = %v", ex)
	}
	for _, id := range []string{"nope", "..%2Fgo", "go.yml"} {
		e.do(req{method: "GET", path: "/api/starters/" + id, bearer: nobody}).want(http.StatusNotFound)
	}
}

// hostRequests counts the requests the test host got for the repository list of github.
func hostListCalls(e *gitEnv) (n int) {
	for _, r := range e.host.Requests() {
		if r.Path == "/api/v3/user/repos" {
			n++
		}
	}
	return n
}

func TestConnectionRepositories(t *testing.T) {
	e := newGitEnv(t, basic("x-access-token", "tok"))
	e.host.SetAPIToken("tok")
	for _, name := range []string{"team/api", "team/web", "ops/tools"} {
		e.host.Repo(t, name)
	}
	if err := os.WriteFile(filepath.Join(e.host.Root, "team/web.git/description"), []byte("The storefront\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gh := int64(e.connection("gh", "github", map[string]any{"auth": map[string]string{"token": "tok"}})["id"].(float64))
	repos := func(id int64, query string) string { return "/api/connections/" + itoa(id) + "/repositories" + query }

	p1 := e.call("GET", repos(gh, "?limit=2"), nil).want(http.StatusOK).json()
	if p1["listable"] != true || p1["nextCursor"] != "2" || len(p1["items"].([]any)) != 2 {
		t.Fatalf("page 1 = %v", p1)
	}
	if first := p1["items"].([]any)[0].(map[string]any); first["path"] != "ops/tools" || first["defaultBranch"] != "main" || first["description"] != "" {
		t.Errorf("first item = %v", first)
	}
	p2 := e.call("GET", repos(gh, "?limit=2&cursor=2"), nil).want(http.StatusOK).json()
	if p2["nextCursor"] != nil || len(p2["items"].([]any)) != 1 || p2["items"].([]any)[0].(map[string]any)["path"] != "team/web" {
		t.Fatalf("page 2 = %v", p2)
	}
	if got := e.call("GET", repos(gh, "?q=STORE"), nil).want(http.StatusOK).json()["items"].([]any); len(got) != 1 ||
		got[0].(map[string]any)["description"] != "The storefront" {
		t.Errorf("q=STORE = %v", got)
	}
	// all=true answers every repository in one call, with no cursor.
	if all := e.call("GET", repos(gh, "?all=true"), nil).want(http.StatusOK).json(); len(all["items"].([]any)) != 3 ||
		all["nextCursor"] != nil || all["truncated"] != false {
		t.Errorf("all = %v", all)
	}
	e.call("GET", repos(gh, "?limit=500"), nil).want(http.StatusOK)
	if last := e.host.Requests(); last[len(last)-1].Query != "sort=full_name&per_page=50&page=1" {
		t.Errorf("limit 500 asked the host for %q, want 50 a page", last[len(last)-1].Query)
	}
	for _, bad := range []string{"?limit=0", "?limit=x", "?cursor=0", "?cursor=abc", "?q=" + strings.Repeat("a", 201), "?all=true&q=x", "?all=true&cursor=2"} {
		e.call("GET", repos(gh, bad), nil).want(http.StatusBadRequest)
	}
	e.call("GET", repos(999999, ""), nil).want(http.StatusNotFound)

	// A kind without a list API answers an empty list; a kind that is not git is refused.
	plain := int64(e.connection("plain", "generic-git", nil)["id"].(float64))
	if got := e.call("GET", repos(plain, ""), nil).want(http.StatusOK).json(); got["listable"] != false || len(got["items"].([]any)) != 0 {
		t.Errorf("generic-git = %v", got)
	}
	reg := int64(e.connection("reg", "registry", map[string]any{"auth": map[string]string{"username": "u", "password": "p"}})["id"].(float64))
	e.call("GET", repos(reg, ""), nil).want(http.StatusUnprocessableEntity)

	// A host that limits the token answers 429 rate_limited; one that refuses it, 502 host_unreachable
	// without the token in the message.
	e.host.LimitAPI(true)
	if r := e.call("GET", repos(gh, ""), nil).want(http.StatusTooManyRequests); r.code() != "rate_limited" {
		t.Errorf("host limit code %q", r.code())
	}
	e.host.LimitAPI(false)
	e.host.SetAPIToken("other")
	if r := e.call("GET", repos(gh, ""), nil).want(http.StatusBadGateway); r.code() != "host_unreachable" || strings.Contains(r.Body.String(), "tok") {
		t.Errorf("refused token: %s", r.Body)
	}
	e.host.SetAPIToken("tok")

	// pipelines.create is judged in the connection's project and connections.view at Own scope
	// hides a connection the caller did not create.
	e.scopedRole("viewonly", "connections.view all")
	e.scopedRole("builder", "pipelines.create all", "connections.view own")
	viewer := e.token(e.user("viewonly", store.Assignment{Role: "viewonly", Project: "platform"}))
	builder := e.user("builder", store.Assignment{Role: "builder", Project: "platform"})
	as := func(tok string) resp { return e.do(req{method: "GET", path: repos(gh, ""), bearer: tok}) }
	as(viewer).want(http.StatusForbidden)
	as(e.token(builder)).want(http.StatusNotFound)
	if _, err := e.pool.Exec(ctx, "UPDATE connections SET created_by_user_id = $1 WHERE id = $2", builder.ID, gh); err != nil {
		t.Fatal(err)
	}
	as(e.token(builder)).want(http.StatusOK)
}

// The test call asks the host for one repository with the typed credentials and saves nothing.
func TestTestConnection(t *testing.T) {
	e := newGitEnv(t, basic("x-access-token", "tok"))
	e.host.SetAPIToken("tok")
	e.host.Repo(t, "team/api")
	store.CreateProject(ctx, e.pool, "platform")
	test := func(body map[string]any) resp {
		b := map[string]any{"project": "platform", "kind": "github", "url": e.host.URL, "auth": map[string]string{"token": "tok"}}
		for k, v := range body {
			b[k] = v
		}
		return e.call("POST", "/api/connections/test", b)
	}
	before := [2]int{e.count("SELECT count(*) FROM connections"), e.count("SELECT count(*) FROM audit_log")}

	if got := test(nil).want(http.StatusOK).json(); got["ok"] != true || got["tested"] != true {
		t.Errorf("good credentials = %v", got)
	}
	if n := hostListCalls(e); n != 1 {
		t.Errorf("the host got %d list calls, want 1", n)
	}
	if r := test(map[string]any{"auth": map[string]string{"token": "wrong"}}).want(http.StatusBadGateway); r.code() != "host_unreachable" || strings.Contains(r.Body.String(), "wrong") {
		t.Errorf("wrong token: %s", r.Body)
	}
	if got := test(map[string]any{"kind": "generic-git", "auth": map[string]string{}}).want(http.StatusOK).json(); got["tested"] != false || got["ok"] != false {
		t.Errorf("generic-git = %v", got)
	}
	test(map[string]any{"url": "http://insecure.example"}).want(http.StatusBadRequest)
	test(map[string]any{"auth": map[string]string{}}).want(http.StatusBadRequest)

	if after := [2]int{e.count("SELECT count(*) FROM connections"), e.count("SELECT count(*) FROM audit_log")}; after != before {
		t.Errorf("connections and audit rows %v before, %v after: a test must store nothing", before, after)
	}
}

// A user may make 30 list calls a minute; the 31st is refused before it reaches the host.
func TestConnectionRepositoriesRateLimit(t *testing.T) {
	e := newGitEnv(t, basic("x-access-token", "tok"))
	e.host.SetAPIToken("tok")
	e.host.Repo(t, "team/api")
	gh := int64(e.connection("gh", "github", map[string]any{"auth": map[string]string{"token": "tok"}})["id"].(float64))
	path := "/api/connections/" + itoa(gh) + "/repositories"
	for i := 0; i < 30; i++ {
		e.call("GET", path, nil).want(http.StatusOK)
	}
	if r := e.call("GET", path, nil).want(http.StatusTooManyRequests); r.code() != "rate_limited" {
		t.Errorf("code %q", r.code())
	}
	if n := hostListCalls(e); n != 30 {
		t.Errorf("the host got %d list calls, want 30", n)
	}
	other := e.token(e.user("other", global("admin")))
	e.do(req{method: "GET", path: path, bearer: other}).want(http.StatusOK)
}

func TestPipelineChecks(t *testing.T) {
	e := newGitEnv(t, "")
	app := e.host.Repo(t, "team/app")
	sha := app.Commit("main", "init", map[string]string{"pipeline.yml": minimalPipeline, ".ci/pipeline.yml": minimalPipeline,
		"deploy/Any Name.YAML": minimalPipeline, "README.md": "not yaml"})
	app.Commit("dev", "dev", map[string]string{"other.yml": minimalPipeline})
	e.host.Repo(t, "team/broken").Commit("main", "init", map[string]string{"pipeline.yml": "steps: ["})
	e.host.Repo(t, "team/pool").Commit("main", "init", map[string]string{"pipeline.yml": "pool: nowhere\nsteps:\n  - script: make\n"})
	big := strings.Repeat("# padding padding padding padding padding\n", 8000) + minimalPipeline // over 256 KiB
	e.host.Repo(t, "team/big").Commit("main", "init", map[string]string{"pipeline.yml": big})
	e.host.Repo(t, "team/empty")
	e.connection("repos", "generic-git", nil)
	e.connection("registry", "registry", map[string]any{"auth": map[string]string{"username": "u", "password": "p"}})
	writes := func() [3]int {
		return [3]int{e.count("SELECT count(*) FROM audit_log"), e.count("SELECT count(*) FROM repositories"), e.count("SELECT count(*) FROM pipelines")}
	}
	before := writes()
	check := func(body map[string]any) resp {
		return e.call("POST", "/api/projects/platform/pipeline-checks", body)
	}
	file := func(repo, branch, path string) map[string]any {
		return map[string]any{"connection": "repos", "repo": repo, "branch": branch, "yamlPath": path}
	}
	diagnostics := func(j map[string]any) []any { return j["diagnostics"].([]any) }

	// A typed path: the host's branches and its default one.
	got := check(map[string]any{"connection": "repos", "repo": "team/app"}).want(http.StatusOK).json()
	if got["defaultBranch"] != "main" || !slices.Equal(toStrings(got["branches"]), []string{"dev", "main"}) {
		t.Errorf("typed path = %v", got)
	}
	if got := check(map[string]any{"connection": "repos", "repo": "team/empty"}).want(http.StatusOK).json(); got["defaultBranch"] != "" || len(got["branches"].([]any)) != 0 {
		t.Errorf("empty repository = %v", got)
	}
	check(map[string]any{"connection": "repos", "repo": "team/typo"}).want(http.StatusUnprocessableEntity)
	check(map[string]any{"connection": "repos", "repo": "../escape"}).want(http.StatusBadRequest)
	check(map[string]any{"connection": "nope", "repo": "team/app"}).want(http.StatusNotFound)
	check(map[string]any{"connection": "registry", "repo": "team/app"}).want(http.StatusUnprocessableEntity)

	// A file at a branch: it compiles, and the answer carries the commit, the text and every YAML
	// file of the branch, whatever its name, in path order.
	ok := check(file("team/app", "main", "pipeline.yml")).want(http.StatusOK).json()
	if ok["ok"] != true || ok["sha"] != sha || ok["content"] != minimalPipeline || len(diagnostics(ok)) != 0 ||
		!slices.Equal(toStrings(ok["candidates"]), []string{".ci/pipeline.yml", "deploy/Any Name.YAML", "pipeline.yml"}) {
		t.Errorf("ok check = %v", ok)
	}
	if ok["candidatesTruncated"] != nil {
		t.Errorf("a short list is flagged truncated: %v", ok["candidatesTruncated"])
	}
	// A branch with more YAML files than maxCheckFiles lists the first ones in path order and says so;
	// a path that is not there still gets the list.
	many := map[string]string{}
	for i := range maxCheckFiles + 5 {
		many[fmt.Sprintf("conf/%04d.yml", i)] = "a: 1\n"
	}
	e.host.Repo(t, "team/many").Commit("main", "init", many)
	lots := check(file("team/many", "main", "pipeline.yml")).want(http.StatusOK).json()
	if c := toStrings(lots["candidates"]); len(c) != maxCheckFiles || c[0] != "conf/0000.yml" || lots["candidatesTruncated"] != true {
		t.Errorf("many files: %d candidates, truncated %v", len(c), lots["candidatesTruncated"])
	}
	if got := check(file("team/app", "refs/heads/main", "pipeline.yml")).want(http.StatusOK).json(); got["ok"] != true {
		t.Errorf("full branch ref = %v", got)
	}
	missing := check(file("team/app", "main", "nope.yml")).want(http.StatusOK).json()
	if d := diagnostics(missing); missing["ok"] != false || len(d) != 1 || !strings.Contains(d[0].(map[string]any)["message"].(string), "not found") ||
		missing["content"] != nil || missing["sha"] != sha {
		t.Errorf("missing file = %v", missing)
	}
	broken := check(file("team/broken", "main", "pipeline.yml")).want(http.StatusOK).json()
	if d := diagnostics(broken); broken["ok"] != false || len(d) == 0 || d[0].(map[string]any)["severity"] != "error" ||
		d[0].(map[string]any)["file"] != "pipeline.yml" || d[0].(map[string]any)["line"] == nil || broken["content"] != "steps: [" {
		t.Errorf("compile error = %v", broken)
	}
	// The compile uses the project's pools: a missing one is a diagnostic.
	pool := check(file("team/pool", "main", "pipeline.yml")).want(http.StatusOK).json()
	if d := diagnostics(pool); pool["ok"] != false || len(d) == 0 || !strings.Contains(d[0].(map[string]any)["message"].(string), "nowhere") {
		t.Errorf("missing pool = %v", pool)
	}
	// A file over 256 KiB is cut at that size and flagged; it still compiles.
	long := check(file("team/big", "main", "pipeline.yml")).want(http.StatusOK).json()
	if long["ok"] != true || long["truncated"] != true || len(long["content"].(string)) != 256<<10 {
		t.Errorf("big file: ok %v truncated %v, %d bytes", long["ok"], long["truncated"], len(long["content"].(string)))
	}
	check(file("team/app", "gone", "pipeline.yml")).want(http.StatusUnprocessableEntity)
	check(file("team/app", "bad..name", "pipeline.yml")).want(http.StatusBadRequest)
	for _, path := range []string{"../pipeline.yml", "/pipeline.yml", "a/../pipeline.yml", "a//b.yml"} {
		check(file("team/app", "main", path)).want(http.StatusBadRequest)
	}

	// Text mode compiles the text alone.
	text := check(map[string]any{"yaml": minimalPipeline}).want(http.StatusOK).json()
	if text["ok"] != true || len(diagnostics(text)) != 0 || text["sha"] != nil || text["content"] != nil {
		t.Errorf("text ok = %v", text)
	}
	bad := check(map[string]any{"yaml": "pool: nowhere\nsteps:\n  - script: make\n"}).want(http.StatusOK).json()
	if d := diagnostics(bad); bad["ok"] != false || len(d) == 0 || d[0].(map[string]any)["file"] != "pipeline.yml" {
		t.Errorf("text with a missing pool = %v", bad)
	}
	if got := check(map[string]any{"yaml": ""}).want(http.StatusOK).json(); got["ok"] != false || len(diagnostics(got)) == 0 {
		t.Errorf("empty text = %v", got)
	}

	// Repository resources: a text check with the wizard's connection pins and reads them as a run
	// does; without one, or with a ref the host lacks, the compile says why.
	e.host.Repo(t, "team/tpl").Commit("main", "init", map[string]string{"steps.yml": "steps:\n  - script: echo hi\n"})
	const head = `resources:
  repositories:
    - repository: tpl
      type: git
      name: team/tpl
`
	const use = `pool: linux
steps:
  - template: steps.yml@tpl
`
	if got := check(map[string]any{"yaml": head + use, "connection": "repos"}).want(http.StatusOK).json(); got["ok"] != true {
		t.Errorf("template of a pinned repository = %v", got)
	}
	if got := check(map[string]any{"yaml": head + use}).want(http.StatusOK).json(); got["ok"] != false ||
		!strings.Contains(fmt.Sprint(diagnostics(got)), "not pinned by a check") {
		t.Errorf("template without a connection = %v", got)
	}
	if got := check(map[string]any{"yaml": head + "      ref: nope\n" + use, "connection": "repos"}).want(http.StatusOK).json(); got["ok"] != false {
		t.Errorf("template at a missing branch = %v", got)
	}
	check(map[string]any{"yaml": "steps: []", "connection": "nope"}).want(http.StatusNotFound)

	// Shapes the body may not take.
	for _, b := range []map[string]any{{}, {"connection": "repos"}, {"repo": "team/app"},
		{"connection": "repos", "repo": "team/app", "branch": "main"}, {"connection": "repos", "repo": "team/app", "yamlPath": "pipeline.yml"},
		{"yaml": "x", "repo": "team/app"}, {"yaml": "x", "branch": "main"}, {"unknown": 1}} {
		check(b).want(http.StatusBadRequest)
	}
	if after := writes(); after != before {
		t.Errorf("checks wrote rows: audit, repositories, pipelines %v before, %v after", before, after)
	}
}

// pipelines.create is judged in the project, and a connection the caller may not see is not found.
func TestPipelineChecksPermissions(t *testing.T) {
	e := newGitEnv(t, "")
	e.host.Repo(t, "team/app").Commit("main", "init", map[string]string{"pipeline.yml": minimalPipeline})
	e.connection("repos", "generic-git", nil)
	e.scopedRole("viewonly", "connections.view all")
	e.scopedRole("builder", "pipelines.create all", "connections.view own")
	viewer := e.token(e.user("viewonly", store.Assignment{Role: "viewonly", Project: "platform"}))
	builder := e.user("builder", store.Assignment{Role: "builder", Project: "platform"})
	do := func(tok string, body any) resp {
		return e.do(req{method: "POST", path: "/api/projects/platform/pipeline-checks", body: body, bearer: tok})
	}
	typed := map[string]any{"connection": "repos", "repo": "team/app"}
	do(viewer, typed).want(http.StatusForbidden)
	do(viewer, map[string]any{"yaml": minimalPipeline}).want(http.StatusForbidden)
	do(e.token(builder), typed).want(http.StatusNotFound) // Own: not the creator
	do(e.token(builder), map[string]any{"yaml": minimalPipeline}).want(http.StatusOK)

	// The editor's Validate: pipelines.edit checks text, and reads no repository with it.
	e.scopedRole("editor", "pipelines.view all", "pipelines.edit all", "connections.view all")
	editor := e.token(e.user("editor", store.Assignment{Role: "editor", Project: "platform"}))
	do(editor, map[string]any{"yaml": minimalPipeline, "connection": "repos"}).want(http.StatusOK)
	do(editor, typed).want(http.StatusForbidden)
	do(editor, map[string]any{"connection": "repos", "repo": "team/app", "branch": "main", "yamlPath": "pipeline.yml"}).want(http.StatusForbidden)
	if _, err := e.pool.Exec(ctx, "UPDATE connections SET created_by_user_id = $1 WHERE name = 'repos'", builder.ID); err != nil {
		t.Fatal(err)
	}
	do(e.token(builder), typed).want(http.StatusOK)
}

func toStrings(v any) []string {
	var out []string
	for _, s := range v.([]any) {
		out = append(out, s.(string))
	}
	return out
}

// A check reads .yml and .yaml files only; others are 400 before the host is asked.
func TestPipelineChecksReadYAMLFilesOnly(t *testing.T) {
	e := newGitEnv(t, "")
	e.host.Repo(t, "team/app").Commit("main", "init", map[string]string{"pipeline.yml": minimalPipeline, "ci.YAML": minimalPipeline, "secrets.txt": "x"})
	e.connection("repos", "generic-git", nil)
	check := func(path string) resp {
		return e.call("POST", "/api/projects/platform/pipeline-checks", map[string]any{"connection": "repos", "repo": "team/app", "branch": "main", "yamlPath": path})
	}
	for _, p := range []string{"secrets.txt", "noextension", "pipeline.yml.bak", ".git/config", "dir.yml/"} {
		check(p).want(http.StatusBadRequest)
	}
	check("pipeline.yml").want(http.StatusOK)
	check("ci.YAML").want(http.StatusOK)
	if n := e.count("SELECT coalesce(sum(count), 0) FROM login_attempts WHERE key LIKE 'checks:%'"); n != 2 {
		t.Errorf("%d checks counted, want 2: refused paths do not reach the host", n)
	}
}

// A user may make 60 checks a minute that reach the host; the 61st is refused. Text checks are not counted.
func TestPipelineChecksRateLimit(t *testing.T) {
	e := newGitEnv(t, "")
	e.host.Repo(t, "team/app").Commit("main", "init", map[string]string{"pipeline.yml": minimalPipeline})
	e.connection("repos", "generic-git", nil)
	typed := map[string]any{"connection": "repos", "repo": "team/app"}
	for range checkCalls {
		e.call("POST", "/api/projects/platform/pipeline-checks", typed).want(http.StatusOK)
	}
	if r := e.call("POST", "/api/projects/platform/pipeline-checks", typed).want(http.StatusTooManyRequests); r.code() != "rate_limited" {
		t.Errorf("code %q", r.code())
	}
	e.call("POST", "/api/projects/platform/pipeline-checks", map[string]any{"yaml": minimalPipeline}).want(http.StatusOK)
	other := e.token(e.user("other", global("admin")))
	e.do(req{method: "POST", path: "/api/projects/platform/pipeline-checks", body: typed, bearer: other}).want(http.StatusOK)
}

// At most maxChecksRunning checks run at once on a replica; the rest get 429, and a finished check frees its slot.
func TestPipelineChecksConcurrencyCap(t *testing.T) {
	e := newGitEnv(t, "")
	e.host.Repo(t, "team/app").Commit("main", "init", map[string]string{"pipeline.yml": minimalPipeline})
	e.connection("repos", "generic-git", nil)
	typed := map[string]any{"connection": "repos", "repo": "team/app"}
	for range maxChecksRunning {
		e.s.checkSlots <- struct{}{}
	}
	if r := e.call("POST", "/api/projects/platform/pipeline-checks", typed).want(http.StatusTooManyRequests); r.code() != "rate_limited" {
		t.Errorf("code %q", r.code())
	}
	<-e.s.checkSlots
	e.call("POST", "/api/projects/platform/pipeline-checks", typed).want(http.StatusOK)
	if len(e.s.checkSlots) != maxChecksRunning-1 {
		t.Errorf("%d slots held after the check, want %d: it must free its slot", len(e.s.checkSlots), maxChecksRunning-1)
	}
}

// TestEnvironmentBranchPicker covers the two routes the Branch control picker browses with: they
// are judged on the environment under environments.checks.edit, at Own only on an environment the
// caller created, and the connection they name must be one of that environment's project.
func TestEnvironmentBranchPicker(t *testing.T) {
	e := newGitEnv(t, "")
	e.host.Repo(t, "team/app").Commit("main", "init", map[string]string{"pipeline.yml": minimalPipeline})
	e.connection("repos", "generic-git", nil) // creates project platform
	store.CreateProject(ctx, e.pool, "other")
	elsewhere := e.call("POST", "/api/connections", map[string]any{"project": "other", "name": "theirs", "kind": "generic-git", "url": e.host.URL}).
		want(http.StatusCreated).json()
	theirs, err := store.CreateEnvironment(ctx, e.pool, "platform", "production")
	if err != nil {
		t.Fatal(err)
	}
	e.scopedRole("pickown", "environments.view all", "environments.create all", "environments.checks.edit own", "connections.view all")
	tok := e.token(e.user("ops.lim", global("pickown")))
	mine := e.do(req{method: "POST", path: "/api/environments", body: map[string]string{"project": "platform", "name": "dev"}, bearer: tok}).
		want(http.StatusCreated).json()
	at := "/api/environments/" + itoa(int64(mine["id"].(float64)))
	own := func(method, path string, body any) resp {
		return e.do(req{method: method, path: at + path, body: body, bearer: tok})
	}
	body := map[string]string{"connection": "repos", "repo": "team/app"}

	// The environment the caller created: generic-git lists no repository, and ls-remote still
	// reads the branches, so the picker works on a repository no pipeline uses.
	if got := own("GET", "/repositories?all=true&connection=repos", nil).want(http.StatusOK).json(); got["listable"] != false || len(got["items"].([]any)) != 0 {
		t.Errorf("repositories of a generic-git connection = %v", got)
	}
	if got := own("POST", "/branches", body).want(http.StatusOK).json(); got["defaultBranch"] != "main" ||
		len(got["branches"].([]any)) != 1 || got["branches"].([]any)[0] != "main" || got["truncated"] != false {
		t.Errorf("branches = %v", got)
	}
	// An environment the caller only views, at Own: refused, and the picker reaches no host.
	if got := e.do(req{method: "POST", path: "/api/environments/" + itoa(theirs.ID) + "/branches", body: body, bearer: tok}).
		want(http.StatusForbidden).code(); got != "own_scope" {
		t.Errorf("code %q, want own_scope", got)
	}
	// A connection of another project is not reachable through this environment, nor is a missing one.
	for _, name := range []string{"theirs", "nope"} {
		own("GET", "/repositories?connection="+name, nil).want(http.StatusNotFound)
		own("POST", "/branches", map[string]string{"connection": name, "repo": "team/app"}).want(http.StatusNotFound)
	}
	if elsewhere["project"] != "other" {
		t.Errorf("the second connection is in %v", elsewhere["project"])
	}
	own("GET", "/repositories", nil).want(http.StatusBadRequest)
	own("POST", "/branches", map[string]string{"connection": "repos"}).want(http.StatusBadRequest)
	own("POST", "/branches", map[string]string{"connection": "repos", "repo": "team/gone"}).want(http.StatusUnprocessableEntity)
}
