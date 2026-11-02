// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/server/store"
)

// TestFolders covers AE13 and R21-R24: records keep the first spelling, a delete refuses a folder
// that holds a record or a pipeline, and pipeline create and move take the stored spelling.
func TestFolders(t *testing.T) {
	e := newGitEnv(t, "")
	e.host.Repo(t, "team/app").Commit("main", "init", map[string]string{"pipeline.yml": minimalPipeline})
	e.connection("repos", "generic-git", nil)
	const base = "/api/projects/platform/folders"
	post := func(path string) resp { return e.call("POST", base, map[string]any{"path": path}) }
	del := func(path string) resp { return e.call("DELETE", base+"?path="+path, nil) }
	create := func(name, folder string) resp {
		return e.call("POST", "/api/projects/platform/pipelines", map[string]any{"name": name, "connection": "repos", "repo": "team/app",
			"defaultBranch": "main", "yamlPath": "pipeline.yml", "folder": folder})
	}

	// AE13: the first spelling wins per segment, and a parent is deleted after its child.
	if got := post("Web/Frontend").want(http.StatusCreated).field("path"); got != "Web/Frontend" {
		t.Fatalf("stored %v", got)
	}
	r := post("web/frontend/api").want(http.StatusCreated)
	if r.field("path") != "Web/Frontend/api" || r.field("id") == nil || r.field("createdAt") == nil {
		t.Fatalf("created %s", r.Body)
	}
	if r := del("Web/Frontend").want(http.StatusConflict); r.field("error", "code") != "folder_not_empty" {
		t.Errorf("delete a parent: %s", r.Body)
	}
	del("web/frontend/API").want(http.StatusNoContent)
	del("Web/Frontend").want(http.StatusNoContent)
	if a := e.audits("folder.create"); len(a) != 2 || a[1].Data["path"] != "Web/Frontend/api" || a[1].Data["project"] != "platform" {
		t.Errorf("audit %+v", a)
	}
	if a := e.audits("folder.delete"); len(a) != 2 {
		t.Errorf("audit %+v", a)
	}

	// A duplicate under another case, a bad segment and a ninth segment.
	post("Web").want(http.StatusCreated)
	if r := post("WEB").want(http.StatusConflict); !strings.Contains(r.Body.String(), "names ignore case") {
		t.Errorf("duplicate: %s", r.Body)
	}
	for _, p := range []string{"", "web/bad name", "web/", "/web", "a/b/c/d/e/f/g/h/i"} {
		post(p).want(http.StatusBadRequest)
	}
	del("").want(http.StatusBadRequest)

	// A pipeline takes the stored spelling on create and on move; an implicit folder has no record.
	if got := create("site", "WEB").want(http.StatusCreated).field("folder"); got != "Web" {
		t.Errorf("created in %v", got)
	}
	site := create("api", "").want(http.StatusCreated).field("id")
	move := "/api/projects/platform/pipelines/" + itoa(int64(site.(float64)))
	if got := e.call("PATCH", move, map[string]any{"folder": "web/Frontend"}).want(http.StatusOK).field("folder"); got != "Web/Frontend" {
		t.Errorf("moved to %v", got)
	}
	del("Web").want(http.StatusConflict)
	del("Web/Frontend").want(http.StatusNotFound) // implicit: only a pipeline uses it
	e.call("PATCH", move, map[string]any{"folder": ""}).want(http.StatusOK)
	del("Web").want(http.StatusConflict) // pipeline site is in Web
	if got := e.call("GET", base+"?limit=1", nil).want(http.StatusOK); got.field("nextCursor") == nil || len(got.json()["items"].([]any)) != 1 {
		t.Errorf("page %s", got.Body)
	}

	// The 1,001st record is refused.
	if _, err := e.pool.Exec(ctx, `INSERT INTO pipeline_folders (project_id, path)
		SELECT pj.id, 'bulk' || n FROM projects pj, generate_series(1, $1 - 1) n WHERE pj.name = 'platform'`, store.MaxFolders); err != nil {
		t.Fatal(err)
	}
	post("one-too-many").want(http.StatusBadRequest)
	// A project that does not exist.
	e.call("POST", "/api/projects/nope/folders", map[string]any{"path": "a"}).want(http.StatusNotFound)
}

// TestFoldersAccess covers the permission and Own rules: GET needs pipelines.view only, POST and
// DELETE their own permissions, and at Own a caller lists and deletes only records they created.
func TestFoldersAccess(t *testing.T) {
	e := newEnv(t)
	call := adminCall(e)
	call("POST", "/api/projects", map[string]any{"name": "platform"}).want(http.StatusCreated)
	const base = "/api/projects/platform/folders"
	e.scopedRole("viewer_only", "pipelines.view all")
	e.scopedRole("folder_own", "pipelines.view own", "pipelines.folders.create all", "pipelines.folders.delete own")
	as := func(name, role string) func(method, path string, body any) resp {
		tok := e.token(e.user(name, store.Assignment{Role: role, Project: "platform"}))
		return func(method, path string, body any) resp {
			return e.do(req{method: method, path: path, body: body, bearer: tok})
		}
	}
	viewer, ann, bob := as("viewer", "viewer_only"), as("ann", "folder_own"), as("bob", "folder_own")
	none := e.token(e.user("nobody"))

	call("POST", base, map[string]any{"path": "admins"}).want(http.StatusCreated)
	viewer("GET", base, nil).want(http.StatusOK)
	viewer("POST", base, map[string]any{"path": "v"}).want(http.StatusForbidden)
	viewer("DELETE", base+"?path=admins", nil).want(http.StatusForbidden)
	e.do(req{method: "GET", path: base, bearer: none}).want(http.StatusForbidden)

	ann("POST", base, map[string]any{"path": "ann"}).want(http.StatusCreated)
	bob("POST", base, map[string]any{"path": "bob"}).want(http.StatusCreated)
	items := ann("GET", base, nil).want(http.StatusOK).json()["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["path"] != "ann" {
		t.Errorf("ann lists %v", items)
	}
	// R20: a role that may create folders but not view pipelines cannot write or probe paths.
	e.scopedRole("blind_creator", "pipelines.folders.create all")
	blind := as("blind", "blind_creator")
	blind("POST", base, map[string]any{"path": "ann"}).want(http.StatusNotFound) // no 409 that confirms the path
	blind("POST", base, map[string]any{"path": "fresh"}).want(http.StatusNotFound)
	if n := len(call("GET", base+"?limit=100", nil).want(http.StatusOK).json()["items"].([]any)); n != 3 {
		t.Errorf("a blind create wrote: %d records, want 3 (admins, ann, bob)", n)
	}
	// view all with delete own: another user's folder is visible but not deletable.
	e.scopedRole("view_all_delete_own", "pipelines.view all", "pipelines.folders.delete own")
	delOwn := as("delown", "view_all_delete_own")
	if got := delOwn("DELETE", base+"?path=admins", nil).want(http.StatusForbidden).code(); got != "own_scope" {
		t.Errorf("code %q, want own_scope", got)
	}
	ann("DELETE", base+"?path=bob", nil).want(http.StatusNotFound)
	ann("DELETE", base+"?path=admins", nil).want(http.StatusNotFound)
	ann("DELETE", base+"?path=ANN", nil).want(http.StatusNoContent)
	if n := len(call("GET", base, nil).want(http.StatusOK).json()["items"].([]any)); n != 2 {
		t.Errorf("admin lists %d records, want 2", n)
	}
}
