// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/server/store"
)

const libSteps = "steps:\n  - script: echo from the library\n"

// templateMatrixRows are the matrix rows of templateRoutes; matrixRows appends them (plan KTD3).
func templateMatrixRows() []matrixRow {
	lib := func(f *fixtures) int64 {
		f.app() // creates project matrix and connection repos on team/app
		l, err := store.CreateTemplateLibrary(ctx, f.e.pool, store.TemplateLibrary{Name: "l" + f.next(), Projects: []string{"matrix"}})
		if err != nil {
			f.e.t.Fatal(err)
		}
		files := map[string]string{"steps.yml": libSteps}
		if err := store.AddTemplateVersion(ctx, f.e.pool, l.ID, store.TemplateVersion{Number: 1, ID: store.TemplateVersionID("", files),
			Message: "init", Files: files, Author: "m"}); err != nil {
			f.e.t.Fatal(err)
		}
		return l.ID
	}
	path := func(suffix string) func(*fixtures, store.User) (string, any) {
		return func(f *fixtures, _ store.User) (string, any) {
			return "/api/templates/" + itoa(lib(f)) + suffix, nil
		}
	}
	sync := func(f *fixtures) map[string]string {
		allowPush(f.e.t, f.g.host.Root+"/team/app.git")
		return map[string]string{"project": "matrix", "connection": "repos", "repo": "team/app", "branch": "main", "folder": "templates"}
	}
	return []matrixRow{
		{"GET", "/api/templates", "yyyynnyy", func(f *fixtures, _ store.User) (string, any) {
			lib(f)
			return "/api/templates", nil
		}},
		{"POST", "/api/templates", "ynynnnyy", func(f *fixtures, _ store.User) (string, any) {
			return "/api/templates", map[string]string{"name": "n" + f.next()}
		}},
		{"GET", "/api/templates/{id}", "yyyynnyh", path("")},
		{"PATCH", "/api/templates/{id}", "ynynnnyh", func(f *fixtures, _ store.User) (string, any) {
			return "/api/templates/" + itoa(lib(f)), map[string]any{"description": "changed"}
		}},
		{"DELETE", "/api/templates/{id}", "ynynnnyh", path("")},
		{"GET", "/api/templates/{id}/versions", "yyyynnyh", path("/versions")},
		{"GET", "/api/templates/{id}/versions/{version}", "yyyynnyh", path("/versions/1")},
		{"POST", "/api/templates/{id}/versions", "ynynnnyh", func(f *fixtures, _ store.User) (string, any) {
			id := lib(f)
			return "/api/templates/" + itoa(id) + "/versions", map[string]any{
				"base": store.TemplateVersionID("", map[string]string{"steps.yml": libSteps}), "changes": map[string]string{"more.yml": libSteps}}
		}},
		{"PUT", "/api/templates/{id}/tags/{tag}", "ynynnnyh", func(f *fixtures, _ store.User) (string, any) {
			return "/api/templates/" + itoa(lib(f)) + "/tags/v1", map[string]int{"version": 1}
		}},
		{"DELETE", "/api/templates/{id}/tags/{tag}", "ynynnnyh", func(f *fixtures, _ store.User) (string, any) {
			id := lib(f)
			if err := store.SetTemplateTag(ctx, f.e.pool, id, "v1", 1); err != nil {
				f.e.t.Fatal(err)
			}
			return "/api/templates/" + itoa(id) + "/tags/v1", nil
		}},
		{"POST", "/api/templates/{id}/push", "ynynnnyh", func(f *fixtures, _ store.User) (string, any) {
			return "/api/templates/" + itoa(lib(f)) + "/push", sync(f)
		}},
		{"POST", "/api/templates/{id}/pull", "ynynnnyh", func(f *fixtures, _ store.User) (string, any) {
			return "/api/templates/" + itoa(lib(f)) + "/pull", sync(f)
		}},
		{"POST", "/api/templates/{id}/folders", "ynynnnyh", func(f *fixtures, _ store.User) (string, any) {
			return "/api/templates/" + itoa(lib(f)) + "/folders", sync(f)
		}},
		{"POST", "/api/templates/{id}/branches", "ynynnnyh", func(f *fixtures, _ store.User) (string, any) {
			allowPush(f.e.t, f.g.host.Root+"/team/app.git")
			// The branch-picker route takes only project, connection and repo; branch and folder are
			// rejected as unknown fields.
			return "/api/templates/" + itoa(lib(f)) + "/branches", map[string]string{"project": "matrix", "connection": "repos", "repo": "team/app"}
		}},
		// The pickers' list is judged by pipelines.view in the project, with no Own rule.
		{"GET", "/api/projects/{p}/templates", "yyyynnyy", func(f *fixtures, _ store.User) (string, any) {
			lib(f)
			return "/api/projects/matrix/templates", nil
		}},
	}
}

// A library keeps a linear history of every change, tags and restores; pipelines read its files
// through a repository resource of type library pinned to a version; push and pull move its head
// to and from a folder of a git branch (ADR 0027).
func TestTemplateLibraries(t *testing.T) {
	e := newGitEnv(t, "")
	e.connection("repos", "generic-git", nil)
	base := "/api/templates"
	lib := e.call("POST", base, map[string]any{"name": "ci-templates", "description": "shared steps", "projects": []string{"platform"}}).want(http.StatusCreated).json()
	at := base + "/" + itoa(int64(lib["id"].(float64)))
	e.call("POST", base, map[string]any{"name": "CI-Templates"}).want(http.StatusConflict)
	for _, bad := range []string{"", "-x", "a b", strings.Repeat("a", 101)} {
		e.call("POST", base, map[string]any{"name": bad}).want(http.StatusBadRequest)
	}
	if ls := items(t, e.call("GET", base, nil).want(http.StatusOK)); len(ls) != 1 || ls[0]["head"] != float64(0) {
		t.Fatalf("list %v", ls)
	}

	save := func(want int, body map[string]any) map[string]any {
		t.Helper()
		return e.call("POST", at+"/versions", body).want(want).json()
	}
	v1 := save(http.StatusCreated, map[string]any{"base": "", "changes": map[string]any{"steps/build.yml": libSteps}})
	if v1["number"] != float64(1) || v1["id"] != store.TemplateVersionID("", map[string]string{"steps/build.yml": libSteps}) || v1["message"] != "Update steps/build.yml" {
		t.Fatalf("v1 %v", v1)
	}
	// The head moved past the base.
	save(http.StatusConflict, map[string]any{"base": "", "changes": map[string]any{"x.yml": "a: 1\n"}})
	v2 := save(http.StatusCreated, map[string]any{"base": v1["id"], "message": "Add a job",
		"changes": map[string]any{"jobs/test.yaml": "jobs:\n  - job: T\n    steps:\n      - script: t\n"}})
	// Unchanged files, a bad path, neither changes nor restore, and both.
	save(http.StatusBadRequest, map[string]any{"base": v2["id"], "changes": map[string]any{"steps/build.yml": libSteps}})
	for _, p := range []string{"../x.yml", "/x.yml", "a/./x.yml", "x.txt", "a b.yml"} {
		save(http.StatusUnprocessableEntity, map[string]any{"base": v2["id"], "changes": map[string]any{p: "a: 1\n"}})
	}
	save(http.StatusBadRequest, map[string]any{"base": v2["id"]})
	save(http.StatusBadRequest, map[string]any{"base": v2["id"], "restore": 1, "changes": map[string]any{"x.yml": "a: 1"}})

	e.call("PUT", at+"/tags/v1.0.0", map[string]any{"version": 1}).want(http.StatusOK)
	for _, bad := range []string{"main", "latest", v1["id"].(string), "a..b"} {
		e.call("PUT", at+"/tags/"+bad, map[string]any{"version": 1}).want(http.StatusBadRequest)
	}
	e.call("PUT", at+"/tags/v9", map[string]any{"version": 9}).want(http.StatusNotFound)

	if vs := items(t, e.call("GET", at+"/versions", nil).want(http.StatusOK)); len(vs) != 2 || vs[0]["number"] != float64(2) || vs[0]["files"] != nil {
		t.Fatalf("history %v", vs)
	}
	for _, ref := range []string{"1", v1["id"].(string)} {
		if v := e.call("GET", at+"/versions/"+ref, nil).want(http.StatusOK).json(); v["files"].(map[string]any)["steps/build.yml"] != libSteps {
			t.Errorf("version %s %v", ref, v)
		}
	}
	e.call("GET", at+"/versions/7", nil).want(http.StatusNotFound)
	v3 := save(http.StatusCreated, map[string]any{"base": v2["id"], "restore": 1})
	if v3["message"] != "Restore version 1" || v3["parent"] != v2["id"] {
		t.Errorf("restore %v", v3)
	}
	if head := e.call("GET", at+"/versions/head", nil).want(http.StatusOK).json(); len(head["files"].(map[string]any)) != 1 {
		t.Errorf("head after the restore %v", head)
	}

	// A pipeline uses the library at a tag and at its head; checkout, endpoint and a missing library
	// or tag are diagnostics.
	check := func(yaml string) []string {
		t.Helper()
		var out []string
		for _, d := range e.call("POST", "/api/projects/platform/pipeline-checks", map[string]any{"yaml": yaml}).want(http.StatusOK).json()["diagnostics"].([]any) {
			out = append(out, fmt.Sprint(d.(map[string]any)["message"]))
		}
		return out
	}
	use := func(ref string) string {
		return "resources:\n  repositories:\n    - repository: lib\n      type: library\n      name: ci-templates\n      ref: " + ref + "\n" +
			"pool: linux\nsteps:\n  - template: steps/build.yml@lib\n"
	}
	has := func(ds []string, s string) bool {
		return slices.ContainsFunc(ds, func(d string) bool { return strings.Contains(d, s) })
	}
	for _, ref := range []string{"refs/tags/v1.0.0", "v1.0.0", "main", "refs/heads/main", v1["id"].(string)} {
		if ds := check(use(ref)); has(ds, "lib") || has(ds, "template") {
			t.Errorf("ref %s: %q", ref, ds)
		}
	}
	for ref, want := range map[string]string{"refs/tags/nope": "no tag 'nope'", "refs/heads/dev": "no branches but main", strings.Repeat("ab", 20): "has no version"} {
		if ds := check(use(ref)); !has(ds, want) {
			t.Errorf("ref %s: %q, want %q", ref, ds, want)
		}
	}
	if ds := check(strings.Replace(use("main"), "name: ci-templates", "name: nope", 1)); !has(ds, "no template library 'nope'") {
		t.Errorf("missing library: %q", ds)
	}
	if ds := check(use("main") + "  - checkout: lib\n"); !has(ds, "names a template library") {
		t.Errorf("checkout: %q", ds)
	}
	if ds := check(strings.Replace(use("main"), "type: library\n", "type: library\n      endpoint: repos\n", 1)); !has(ds, "has no 'endpoint'") {
		t.Errorf("endpoint: %q", ds)
	}

	// Push writes the head into the folder: the folder's other YAML goes, other files stay.
	repo := e.host.Repo(t, "team/tpl")
	head := repo.Commit("main", "init", map[string]string{"README.md": "keep\n", "ci/old.yml": "a: 1\n", "other.yml": "b: 2\n"})
	sync := map[string]any{"project": "platform", "connection": "repos", "repo": "team/tpl", "branch": "main", "folder": "/ci/"}
	if r := e.call("POST", at+"/push", sync).want(http.StatusBadGateway); !strings.Contains(r.Body.String(), "did not take the commit") {
		t.Errorf("refused push: %s", r.Body)
	}
	allowPush(t, repo.Path)
	pushed := e.call("POST", at+"/push", sync).want(http.StatusOK).json()
	if got := hostGit(t, repo.Path, "ls-tree", "-r", "--name-only", "main"); got != "README.md\nci/steps/build.yml\nother.yml" {
		t.Errorf("pushed tree %q", got)
	}
	if pushed["commit"] != hostGit(t, repo.Path, "rev-parse", "main") || pushed["version"] != float64(3) || pushed["unchanged"] != false {
		t.Errorf("push %v", pushed)
	}
	if got := hostGit(t, repo.Path, "log", "-1", "--format=%an%n%P%n%s", "main"); got != "admin\n"+head+"\nTemplates ci-templates version 3: Restore version 1" {
		t.Errorf("commit %q", got)
	}
	if again := e.call("POST", at+"/push", sync).want(http.StatusOK).json(); again["unchanged"] != true || again["commit"] != pushed["commit"] {
		t.Errorf("second push %v", again)
	}
	// A push to the repository root adds and updates but deletes no other YAML file.
	e.call("POST", at+"/push", map[string]any{"project": "platform", "connection": "repos", "repo": "team/tpl", "branch": "main"}).want(http.StatusOK)
	if got := hostGit(t, repo.Path, "ls-tree", "-r", "--name-only", "main"); got != "README.md\nci/steps/build.yml\nother.yml\nsteps/build.yml" {
		t.Errorf("root push tree %q", got)
	}

	// Pull adds a version when the folder differs, and nothing when it does not. (The test host
	// builds commits apart from what the server pushed, so the pull reads a second repository.)
	e.host.Repo(t, "team/tpl2").Commit("main", "init", map[string]string{"ci/steps/build.yml": libSteps, "ci/new.yaml": "c: 3\n", "top.yml": "d: 4\n"})
	sync["repo"] = "team/tpl2"
	// The folder picker lists each folder holding YAML at any depth, with how many a pull would read.
	folders := e.call("POST", at+"/folders", sync).want(http.StatusOK).json()
	if got := fmt.Sprint(folders["folders"]); got != "[map[files:3 path:] map[files:2 path:ci] map[files:1 path:ci/steps]]" {
		t.Errorf("folders %s", got)
	}
	// The root is offered even when its YAML sits only in folders; a root pull reads them all.
	e.host.Repo(t, "team/nested").Commit("main", "init", map[string]string{"pipeline-v3/a.yml": "a: 1\n", "pipeline-v3/b.yml": "b: 2\n"})
	if got := e.call("POST", at+"/folders", map[string]any{"project": "platform", "connection": "repos", "repo": "team/nested", "branch": "main"}).want(http.StatusOK).json(); fmt.Sprint(got["folders"]) != "[map[files:2 path:] map[files:2 path:pipeline-v3]]" {
		t.Errorf("folders of a branch with YAML only in a folder %v", got)
	}
	e.host.Repo(t, "team/notpl").Commit("main", "init", map[string]string{"README.md": "x\n"})
	if got := e.call("POST", at+"/folders", map[string]any{"project": "platform", "connection": "repos", "repo": "team/notpl", "branch": "main"}).want(http.StatusOK).json(); fmt.Sprint(got["folders"]) != "[]" {
		t.Errorf("folders of a branch with no YAML %v", got)
	}
	e.call("POST", at+"/folders", map[string]any{"project": "platform", "connection": "repos", "repo": "team/tpl2", "branch": "nope"}).want(http.StatusNotFound)
	pulled := e.call("POST", at+"/pull", sync).want(http.StatusOK).json()
	if pulled["version"] != float64(4) || pulled["unchanged"] != false {
		t.Fatalf("pull %v", pulled)
	}
	if v := e.call("GET", at+"/versions/4", nil).want(http.StatusOK).json(); len(v["files"].(map[string]any)) != 2 || !strings.HasPrefix(v["message"].(string), "Pull from team/tpl2@main ") {
		t.Errorf("pulled version %v", v)
	}
	if again := e.call("POST", at+"/pull", sync).want(http.StatusOK).json(); again["unchanged"] != true || again["version"] != float64(4) {
		t.Errorf("second pull %v", again)
	}
	for _, bad := range []map[string]any{{"project": "platform", "connection": "nope", "repo": "team/tpl2", "branch": "main"},
		{"project": "platform", "connection": "repos", "repo": "team/tpl2", "branch": "nope"}} {
		e.call("POST", at+"/pull", bad).want(http.StatusNotFound)
	}
	e.call("POST", at+"/pull", map[string]any{"project": "platform", "connection": "repos", "repo": "team/tpl2", "branch": "main", "folder": "../x"}).want(http.StatusBadRequest)
	// A folder with no YAML files, such as a branch name typed as the folder, adds no empty version.
	e.call("POST", at+"/pull", map[string]any{"project": "platform", "connection": "repos", "repo": "team/tpl2", "branch": "main", "folder": "release/v5"}).want(http.StatusUnprocessableEntity)

	got := e.call("GET", at, nil).want(http.StatusOK).json()
	if s := got["sync"].(map[string]any); s["project"] != "platform" || s["connection"] != "repos" || s["repo"] != "team/tpl2" || s["folder"] != "ci" || s["commit"] != pulled["commit"] {
		t.Errorf("sync %v", s)
	}
	if tags := got["tags"].([]any); len(tags) != 1 || tags[0].(map[string]any)["id"] != v1["id"] {
		t.Errorf("tags %v", tags)
	}
	e.call("DELETE", at+"/tags/v1.0.0", nil).want(http.StatusNoContent)
	e.call("DELETE", at+"/tags/v1.0.0", nil).want(http.StatusNotFound)
	for action, want := range map[string]int{"template.create": 1, "template.version.create": 3, "template.tag.set": 1, "template.tag.delete": 1,
		"template.push": 3, "template.pull": 1} {
		if n := e.count("SELECT count(*) FROM audit_log WHERE action = $1", action); n != want {
			t.Errorf("%d %s audit rows, want %d", n, action, want)
		}
	}
	e.call("DELETE", at, nil).want(http.StatusNoContent)
	e.call("GET", at, nil).want(http.StatusNotFound)
	if n := e.count("SELECT count(*) FROM template_versions"); n != 0 {
		t.Errorf("%d versions left after the delete", n)
	}
}

// The text check returns the parameters of the templates the text calls, typed as declared, also
// while the text does not compile, so the editor can fill them in.
func TestCheckTemplateParameters(t *testing.T) {
	e := newGitEnv(t, "")
	lib := e.call("POST", "/api/templates", map[string]any{"name": "Templates", "allProjects": true}).want(http.StatusCreated).json()
	e.call("POST", "/api/templates/"+itoa(int64(lib["id"].(float64)))+"/versions", map[string]any{"base": "", "changes": map[string]string{
		"jobs/deploy.yml": "parameters:\n  - name: env\n    values: [dev, prod]\n  - name: wait\n    type: boolean\n    default: false\n" +
			"  - name: port\n    type: number\n    default: 8080\n  - name: tag\n    default: '1'\n  - name: extra\n    type: object\n    default: {a: 1, b: [x, true], c: }\n" +
			"jobs:\n  - job: d\n    steps:\n      - script: echo\n"}}).want(http.StatusCreated)
	got := e.call("POST", "/api/projects/platform/pipeline-checks", map[string]any{"yaml": "resources:\n  repositories:\n    - repository: lib\n      type: library\n      name: Templates\n" +
		"stages:\n  - stage: Dev\n    jobs:\n      - template: jobs/deploy.yml@lib\n        parameters:\n"}).want(http.StatusOK).json()
	if got["ok"] != false {
		t.Errorf("a missing parameter compiles: %v", got)
	}
	out, err := json.Marshal(got["templates"])
	if err != nil {
		t.Fatal(err)
	}
	want := `{"jobs/deploy.yml@lib":[{"name":"env","options":["dev","prod"],"required":true,"type":"string"},` +
		`{"default":false,"name":"wait","type":"boolean"},{"default":8080,"name":"port","type":"number"},{"default":"1","name":"tag","type":"string"},` +
		`{"default":{"a":1,"b":["x",true],"c":null},"name":"extra","type":"object"}]}`
	if string(out) != want {
		t.Errorf("templates\n%s\nwant\n%s", out, want)
	}
}
