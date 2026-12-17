// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/server/store"
)

// draftMatrixRows are the matrix rows of this unit's routes; matrixRows appends them (plan KTD3).
func draftMatrixRows() []matrixRow {
	pipe := func(body any) func(*fixtures, store.User) (string, any) {
		return func(f *fixtures, _ store.User) (string, any) {
			return "/api/projects/matrix/pipelines/" + itoa(f.app().ID) + "/draft", body
		}
	}
	lib := func(body any) func(*fixtures, store.User) (string, any) {
		return func(f *fixtures, _ store.User) (string, any) {
			l, err := store.CreateTemplateLibrary(ctx, f.e.pool, store.TemplateLibrary{Name: "l" + f.next()})
			if err != nil {
				f.e.t.Fatal(err)
			}
			return "/api/templates/" + itoa(l.ID) + "/draft", body
		}
	}
	return []matrixRow{
		{"PUT", "/api/projects/{p}/pipelines/{id}/draft", "ynynnnyh", pipe(map[string]string{"commit": strings.Repeat("a", 40), "yaml": "x"})},
		{"DELETE", "/api/projects/{p}/pipelines/{id}/draft", "ynynnnyh", pipe(nil)},
		{"PUT", "/api/templates/{id}/draft", "ynynnnyh", lib(map[string]any{"base": "", "changes": map[string]string{"a.yml": "x"}})},
		{"DELETE", "/api/templates/{id}/draft", "ynynnnyh", lib(nil)},
	}
}

// A pipeline draft comes back with the file to its owner only, says when somebody else changed the
// file since, and goes with the commit.
func TestPipelineDraft(t *testing.T) {
	e := newGitEnv(t, "")
	repo := e.host.Repo(t, "team/app")
	head := repo.Commit("main", "init", map[string]string{"ci/build.yaml": minimalPipeline})
	e.connection("repos", "generic-git", nil)
	got := e.call("POST", "/api/projects/platform/pipelines", map[string]any{"name": "app", "connection": "repos", "repo": "team/app",
		"defaultBranch": "main", "yamlPath": "ci/build.yaml"}).want(http.StatusCreated).json()
	base := "/api/projects/platform/pipelines/" + itoa(int64(got["id"].(float64)))
	draft := func() map[string]any {
		t.Helper()
		d, _ := e.call("GET", base+"/yaml", nil).want(http.StatusOK).json()["draft"].(map[string]any)
		return d
	}
	if d := draft(); d != nil {
		t.Fatalf("a draft before any was saved: %v", d)
	}
	for _, bad := range []map[string]any{{"commit": "abc", "yaml": "x"}, {"commit": head, "yaml": "x", "branch": "a..b"}, {"commit": head, "yaml": "a\x00b"}} {
		e.call("PUT", base+"/draft", bad).want(http.StatusBadRequest)
	}
	// A pipeline file may be larger than the body limit of the other routes.
	e.call("PUT", base+"/draft", map[string]any{"commit": head, "yaml": strings.Repeat("# 64 characters of comment, a line that makes the file large...\n", 2<<20/64)}).want(http.StatusOK)
	edited := "# edited\n" + minimalPipeline
	e.call("PUT", base+"/draft", map[string]any{"commit": head, "yaml": "first"}).want(http.StatusOK)
	e.call("PUT", base+"/draft", map[string]any{"commit": head, "yaml": edited}).want(http.StatusOK) // replaces it
	if d := draft(); d["yaml"] != edited || d["branch"] != "main" || d["commit"] != head || d["changed"] != false || d["savedAt"] == "" {
		t.Errorf("draft %v", d)
	}
	ann := e.token(e.user("ann", store.Assignment{Role: "admin", Project: "platform"}))
	if f := e.do(req{method: "GET", path: base + "/yaml", bearer: ann}).want(http.StatusOK).json(); f["draft"] != nil {
		t.Errorf("another user reads the draft: %v", f["draft"])
	}

	// A commit that leaves the pipeline file alone is no reason to warn; one that changes it is.
	repo.Commit("main", "other", map[string]string{"README.md": "hi", "ci/build.yaml": minimalPipeline})
	if d := draft(); d["changed"] != false {
		t.Errorf("changed after a commit to another file: %v", d)
	}
	now := repo.Commit("main", "theirs", map[string]string{"ci/build.yaml": minimalPipeline + "# theirs\n"})
	if d := draft(); d["changed"] != true || d["yaml"] != edited {
		t.Errorf("not changed after a commit to the file: %v", d)
	}

	// A commit the host refuses keeps the draft; one it takes removes it.
	body := map[string]any{"commit": now, "yaml": edited}
	e.call("PUT", base+"/yaml", body).want(http.StatusBadGateway)
	if draft() == nil {
		t.Error("a refused commit removed the draft")
	}
	allowPush(t, repo.Path)
	sha := e.call("PUT", base+"/yaml", body).want(http.StatusOK).json()["commit"]
	if d := draft(); d != nil {
		t.Errorf("the commit kept the draft %v", d)
	}
	e.call("PUT", base+"/draft", map[string]any{"commit": sha, "yaml": "x"}).want(http.StatusOK)
	for range 2 {
		e.call("DELETE", base+"/draft", nil).want(http.StatusNoContent)
	}
	if draft() != nil {
		t.Error("the discarded draft is back")
	}
}

// A template draft holds the pending changes, names the files somebody else changed since, and goes
// with the version saved from it but not with a restore.
func TestTemplateDraft(t *testing.T) {
	e := newGitEnv(t, "")
	lib := e.call("POST", "/api/templates", map[string]any{"name": "lib"}).want(http.StatusCreated).json()
	base := "/api/templates/" + itoa(int64(lib["id"].(float64)))
	save := func(head string, changes map[string]any) string {
		t.Helper()
		return e.call("POST", base+"/versions", map[string]any{"base": head, "changes": changes}).want(http.StatusCreated).json()["id"].(string)
	}
	draft := func() map[string]any {
		t.Helper()
		d, _ := e.call("GET", base, nil).want(http.StatusOK).json()["draft"].(map[string]any)
		return d
	}
	e.call("PUT", base+"/draft", map[string]any{"base": "", "changes": map[string]any{}}).want(http.StatusBadRequest)
	e.call("PUT", base+"/draft", map[string]any{"base": "", "changes": map[string]any{"../a.yml": "x"}}).want(http.StatusUnprocessableEntity)

	v1 := save("", map[string]any{"a.yml": "a1", "b.yml": "b1", "c.yml": "c1"})
	e.call("PUT", base+"/draft", map[string]any{"base": v1, "changes": map[string]any{"a.yml": "mine", "b.yml": nil, "c.yml": "same", "n.yml": "new"}}).want(http.StatusOK)
	d := draft()
	if got := fmt.Sprint(d["changes"]); got != "map[a.yml:mine b.yml:<nil> c.yml:same n.yml:new]" || fmt.Sprint(d["changed"]) != "[]" {
		t.Errorf("draft %v", d)
	}
	if n := e.count("SELECT count(*) FROM template_versions"); n != 1 {
		t.Errorf("a draft made a version: %d", n)
	}
	// Somebody else saves a version: their a.yml clashes, their c.yml is what the draft says, b.yml is theirs untouched.
	ann := e.token(e.user("ann", store.Assignment{Role: "admin"}))
	v2 := e.do(req{method: "POST", path: base + "/versions", bearer: ann, body: map[string]any{"base": v1,
		"changes": map[string]any{"a.yml": "theirs", "c.yml": "same"}}}).want(http.StatusCreated).json()["id"].(string)
	if d = draft(); d == nil || fmt.Sprint(d["changed"]) != "[a.yml]" {
		t.Errorf("after another user's version: %v", d)
	}
	v3 := e.call("POST", base+"/versions", map[string]any{"base": v2, "restore": 1}).want(http.StatusCreated).json()["id"].(string)
	if draft() == nil {
		t.Error("a restore removed the draft")
	}
	save(v3, map[string]any{"a.yml": "mine"})
	if d = draft(); d != nil {
		t.Errorf("the version kept the draft %v", d)
	}
	e.call("PUT", base+"/draft", map[string]any{"base": v3, "changes": map[string]any{"a.yml": "x"}}).want(http.StatusOK)
	e.call("DELETE", base+"/draft", nil).want(http.StatusNoContent)
	if draft() != nil {
		t.Error("the discarded draft is back")
	}
}
