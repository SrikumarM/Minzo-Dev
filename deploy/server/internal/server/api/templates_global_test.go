// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/server/checks"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
)

// libYAML is a pipeline that reads steps/build.yml from library name at ref.
func libYAML(name, ref string) string {
	return "resources:\n  repositories:\n    - repository: lib\n      type: library\n      name: " + name + "\n      ref: " + ref + "\n" +
		"pool: linux\nsteps:\n  - template: steps/build.yml@lib\n"
}

// checkYAML compiles yaml in project and returns its diagnostics' messages.
func checkYAML(e *gitEnv, project, yaml string) []string {
	e.t.Helper()
	var out []string
	for _, d := range e.call("POST", "/api/projects/"+project+"/pipeline-checks", map[string]any{"yaml": yaml}).want(http.StatusOK).json()["diagnostics"].([]any) {
		out = append(out, fmt.Sprint(d.(map[string]any)["message"]))
	}
	return out
}

// saveLib adds steps/build.yml as the first version of library at and returns the version id.
func saveLib(e *gitEnv, at string) string {
	e.t.Helper()
	return e.call("POST", at+"/versions", map[string]any{"base": "", "changes": map[string]any{"steps/build.yml": libSteps}}).
		want(http.StatusCreated).json()["id"].(string)
}

// A library is global (ADR 0031): a pipeline reads it only in a project it applies to, PATCH
// changes the projects it applies to, and the project list for pickers shows only the libraries
// that apply to the project.
func TestTemplateApplicability(t *testing.T) {
	e := newGitEnv(t, "")
	for _, p := range []string{"web", "api", "Mixed-Case"} {
		if _, err := store.CreateProject(ctx, e.pool, p); err != nil {
			t.Fatal(err)
		}
	}
	// Projects named in any case are stored as spelled; an unknown or malformed one is refused.
	lib := e.call("POST", "/api/templates", map[string]any{"name": "shared", "projects": []string{"WEB", "mixed-case"}}).want(http.StatusCreated).json()
	if fmt.Sprint(lib["projects"], lib["allProjects"]) != "[Mixed-Case web] false" {
		t.Fatalf("created %v", lib)
	}
	e.call("POST", "/api/templates", map[string]any{"name": "other", "projects": []string{"nope"}}).want(http.StatusBadRequest)
	e.call("POST", "/api/templates", map[string]any{"name": "other", "projects": []string{"a b"}}).want(http.StatusBadRequest)
	if n := e.count("SELECT count(*) FROM template_libraries WHERE name = 'other'"); n != 0 {
		t.Errorf("a refused create left %d libraries", n)
	}
	// Names are unique across every project, whatever the case.
	e.call("POST", "/api/templates", map[string]any{"name": "SHARED", "projects": []string{"api"}}).want(http.StatusConflict)
	at := "/api/templates/" + itoa(int64(lib["id"].(float64)))
	saveLib(e, at)

	has := func(ds []string, s string) bool {
		return slices.ContainsFunc(ds, func(d string) bool { return strings.Contains(d, s) })
	}
	if ds := checkYAML(e, "web", libYAML("shared", "main")); len(ds) != 0 {
		t.Errorf("web, which the library applies to: %q", ds)
	}
	if ds := checkYAML(e, "api", libYAML("Shared", "main")); !has(ds, "template library 'shared' does not apply to project 'api'") {
		t.Errorf("api, which the library does not apply to: %q", ds)
	}

	// PATCH: every project, then a list again; a field left out keeps its value.
	got := e.call("PATCH", at, map[string]any{"allProjects": true}).want(http.StatusOK).json()
	if got["allProjects"] != true || fmt.Sprint(got["projects"]) != "[]" || got["head"] != float64(1) {
		t.Fatalf("all projects %v", got)
	}
	if ds := checkYAML(e, "api", libYAML("shared", "main")); len(ds) != 0 {
		t.Errorf("api with allProjects: %q", ds)
	}
	got = e.call("PATCH", at, map[string]any{"allProjects": false, "projects": []string{"api"}, "description": " d "}).want(http.StatusOK).json()
	if fmt.Sprintf("%v %v %v", got["allProjects"], got["projects"], got["description"]) != "false [api] d" {
		t.Fatalf("patched %v", got)
	}
	if ds := checkYAML(e, "web", libYAML("shared", "main")); !has(ds, "does not apply to project 'web'") {
		t.Errorf("web after the change: %q", ds)
	}
	e.call("PATCH", at, map[string]any{"projects": []string{"nope"}}).want(http.StatusBadRequest)
	e.call("PATCH", at, map[string]any{"description": strings.Repeat("x", 1001)}).want(http.StatusBadRequest)
	if got := e.call("GET", at, nil).want(http.StatusOK).json(); fmt.Sprint(got["projects"]) != "[api]" {
		t.Errorf("a refused PATCH changed the library: %v", got)
	}
	if a := e.audits("template.update"); len(a) != 2 {
		t.Errorf("template.update rows %+v", a)
	}
	// A PATCH that changes nothing writes nothing.
	e.call("PATCH", at, map[string]any{}).want(http.StatusOK)
	e.call("PATCH", at, map[string]any{"allProjects": false, "projects": []string{"API"}, "description": "d"}).want(http.StatusOK)
	if a := e.audits("template.update"); len(a) != 2 {
		t.Errorf("a PATCH without a change was audited: %+v", a)
	}

	// git holds a path as a file or a folder, never both: a version that would is refused.
	head := e.call("GET", at, nil).want(http.StatusOK).json()["headId"]
	e.call("POST", at+"/versions", map[string]any{"base": head, "changes": map[string]any{"steps/build.yml/more.yml": "x"}}).want(http.StatusBadRequest)
	e.call("POST", at+"/versions", map[string]any{"base": head, "changes": map[string]any{"a.yml": "x", "a.yml/b.yml": "y"}}).want(http.StatusBadRequest)

	// The pickers' list: libraries that apply to the project, without files or sync.
	e.call("POST", "/api/templates", map[string]any{"name": "everywhere", "allProjects": true}).want(http.StatusCreated)
	names := func(project string) (out []string) {
		for _, it := range items(t, e.call("GET", "/api/projects/"+project+"/templates", nil).want(http.StatusOK)) {
			if _, leak := it["sync"]; leak {
				t.Errorf("project list carries sync: %v", it)
			}
			out = append(out, it["name"].(string))
		}
		return out
	}
	if got := fmt.Sprint(names("api"), names("web"), names("MIXED-CASE")); got != "[everywhere shared] [everywhere] [everywhere]" {
		t.Errorf("project lists %s", got)
	}
	// A caller who may read pipelines in web, and holds no templates permission, may list it.
	cookie := e.session(e.user("dev", store.Assignment{Role: "viewer", Project: "web"}))
	r := e.do(req{method: "GET", path: "/api/projects/web/templates", cookie: cookie, csrf: true}).want(http.StatusOK)
	if !strings.Contains(r.Body.String(), `"everywhere"`) {
		t.Errorf("viewer in web: %s", r.Body)
	}
	e.do(req{method: "GET", path: "/api/projects/api/templates", cookie: cookie, csrf: true}).want(http.StatusForbidden)
}

// templates.* are judged on the global role (ADR 0031): a project role does not reach a library,
// and Own on the global role shows only the caller's libraries.
func TestTemplatePermissionsAreGlobal(t *testing.T) {
	e := newGitEnv(t, "")
	store.CreateProject(ctx, e.pool, "web")
	lib := e.call("POST", "/api/templates", map[string]any{"name": "admins", "allProjects": true}).want(http.StatusCreated).json()
	at := "/api/templates/" + itoa(int64(lib["id"].(float64)))

	as := func(u store.User) func(method, path string, body any) resp {
		cookie := e.session(u)
		return func(method, path string, body any) resp {
			return e.do(req{method: method, path: path, body: body, cookie: cookie, csrf: true})
		}
	}
	project := as(e.user("projectadmin", store.Assignment{Role: "admin", Project: "web"}))
	project("GET", "/api/templates", nil).want(http.StatusForbidden)
	project("POST", "/api/templates", map[string]any{"name": "mine"}).want(http.StatusForbidden)
	project("GET", at, nil).want(http.StatusForbidden)

	own := as(e.user("owner", global("own")))
	if ls := items(t, own("GET", "/api/templates", nil).want(http.StatusOK)); len(ls) != 0 {
		t.Errorf("Own sees another user's library: %v", ls)
	}
	own("GET", at, nil).want(http.StatusNotFound)
	mine := own("POST", "/api/templates", map[string]any{"name": "mine", "projects": []string{"web"}}).want(http.StatusCreated).json()
	mineAt := "/api/templates/" + itoa(int64(mine["id"].(float64)))
	if ls := items(t, own("GET", "/api/templates", nil).want(http.StatusOK)); len(ls) != 1 || ls[0]["name"] != "mine" {
		t.Errorf("Own list %v", ls)
	}
	own("PATCH", mineAt, map[string]any{"allProjects": true}).want(http.StatusForbidden)
	own("PATCH", at, map[string]any{"allProjects": false}).want(http.StatusNotFound)
	// A global Viewer reads every library and changes none.
	viewer := as(e.user("reader", global("viewer")))
	viewer("GET", at, nil).want(http.StatusOK)
	viewer("PATCH", at, map[string]any{"allProjects": false}).want(http.StatusForbidden)
}

// Sync names a project and one of its git connections; the connection is judged in that project.
func TestTemplateSyncProject(t *testing.T) {
	e := newGitEnv(t, "")
	e.connection("repos", "generic-git", nil) // in project platform
	store.CreateProject(ctx, e.pool, "web")
	lib := e.call("POST", "/api/templates", map[string]any{"name": "synced", "projects": []string{"web"}}).want(http.StatusCreated).json()
	at := "/api/templates/" + itoa(int64(lib["id"].(float64)))
	saveLib(e, at)
	repo := e.host.Repo(t, "team/tpl")
	repo.Commit("main", "init", map[string]string{"README.md": "x\n"})
	allowPush(t, repo.Path)
	body := func(project string) map[string]any {
		return map[string]any{"project": project, "connection": "repos", "repo": "team/tpl", "branch": "main", "folder": "ci"}
	}
	e.call("POST", at+"/push", body("")).want(http.StatusBadRequest)
	e.call("POST", at+"/push", body("web")).want(http.StatusNotFound) // web has no connection repos
	pushed := e.call("POST", at+"/push", body("PLATFORM")).want(http.StatusOK).json()
	if got := hostGit(t, repo.Path, "ls-tree", "-r", "--name-only", "main"); got != "README.md\nci/steps/build.yml" {
		t.Errorf("pushed tree %q", got)
	}
	if s := e.call("GET", at, nil).want(http.StatusOK).json()["sync"].(map[string]any); s["project"] != "platform" || s["connection"] != "repos" || s["commit"] != pushed["commit"] {
		t.Errorf("sync %v", s)
	}

	// templates.edit on the global role, and connections.view nowhere: the connection is hidden.
	e.scopedRole("editor", "templates.view all", "templates.edit all")
	cookie := e.session(e.user("ed", global("editor")))
	r := e.do(req{method: "POST", path: at + "/pull", body: body("platform"), cookie: cookie, csrf: true}).want(http.StatusNotFound)
	if !strings.Contains(r.Body.String(), "connection") {
		t.Errorf("pull without connections.view: %s", r.Body)
	}
	// connections.view in platform through a project role is not enough: a push writes with the
	// connection's token and a pull brings the project's files in, so pipelines.edit there too.
	e.scopedRole("conns", "connections.view all")
	if _, err := e.pool.Exec(ctx, `INSERT INTO user_roles (user_id, role_id, project_id) SELECT u.id, 'conns', p.id FROM users u, projects p
		WHERE u.username = 'ed' AND p.name = 'platform'`); err != nil {
		t.Fatal(err)
	}
	r = e.do(req{method: "POST", path: at + "/pull", body: body("platform"), cookie: cookie, csrf: true}).want(http.StatusForbidden)
	if !strings.Contains(r.Body.String(), "pipelines.edit") {
		t.Errorf("pull without pipelines.edit: %s", r.Body)
	}
	e.do(req{method: "POST", path: at + "/push", body: body("platform"), cookie: cookie, csrf: true}).want(http.StatusForbidden)
	if _, err := e.pool.Exec(ctx, "INSERT INTO role_grants VALUES ('conns', 'pipelines.edit', 'all'); UPDATE rbac_state SET version = version + 1"); err != nil {
		t.Fatal(err)
	}
	e.do(req{method: "POST", path: at + "/pull", body: body("platform"), cookie: cookie, csrf: true}).want(http.StatusOK)
}

// Making a library apply to a project changes what that project's pipelines may run (ADR 0031):
// adding project X needs pipelines.edit in X, every project at once needs the templates
// permission and pipelines.edit both at All on the global role, and taking a project away needs
// only templates.edit.
func TestTemplateApplicabilityNeedsPipelinesEdit(t *testing.T) {
	e := newGitEnv(t, "")
	for _, p := range []string{"web", "api"} {
		if _, err := store.CreateProject(ctx, e.pool, p); err != nil {
			t.Fatal(err)
		}
	}
	e.scopedRole("tpl", "templates.view all", "templates.create all", "templates.edit all")
	e.scopedRole("dev", "pipelines.view all", "pipelines.edit own")
	as := func(u store.User) func(method, path string, body any) resp {
		cookie := e.session(u)
		return func(method, path string, body any) resp {
			return e.do(req{method: method, path: path, body: body, cookie: cookie, csrf: true})
		}
	}
	tpl := as(e.user("tpl", global("tpl"), store.Assignment{Role: "dev", Project: "web"}))
	r := tpl("POST", "/api/templates", map[string]any{"name": "lib", "projects": []string{"web", "api"}}).want(http.StatusForbidden)
	if !strings.Contains(r.Body.String(), "pipelines.edit in api") {
		t.Errorf("adding api: %s", r.Body)
	}
	tpl("POST", "/api/templates", map[string]any{"name": "lib", "allProjects": true}).want(http.StatusForbidden)
	lib := tpl("POST", "/api/templates", map[string]any{"name": "lib", "projects": []string{"web"}}).want(http.StatusCreated).json()
	at := "/api/templates/" + itoa(int64(lib["id"].(float64)))
	tpl("PATCH", at, map[string]any{"projects": []string{"web", "api"}}).want(http.StatusForbidden)
	tpl("PATCH", at, map[string]any{"allProjects": true}).want(http.StatusForbidden)

	// An admin adds api; the caller may keep it while changing something else, and take web away.
	e.call("PATCH", at, map[string]any{"projects": []string{"web", "api"}}).want(http.StatusOK)
	tpl("PATCH", at, map[string]any{"projects": []string{"api", "web"}, "description": "both"}).want(http.StatusOK)
	if got := tpl("PATCH", at, map[string]any{"projects": []string{"api"}}).want(http.StatusOK).json(); fmt.Sprint(got["projects"]) != "[api]" {
		t.Errorf("after taking web away %v", got)
	}
	// Taking a library from every project down to a list needs nothing more either.
	e.call("PATCH", at, map[string]any{"allProjects": true}).want(http.StatusOK)
	tpl("PATCH", at, map[string]any{"allProjects": false, "projects": []string{"web"}}).want(http.StatusOK)

	// pipelines.edit at All on the global role, with templates.create at All, may make one apply everywhere.
	e.scopedRole("lead", "templates.view all", "templates.create all", "templates.edit own", "pipelines.view all", "pipelines.edit all")
	lead := as(e.user("lead", global("lead")))
	mine := lead("POST", "/api/templates", map[string]any{"name": "everywhere", "allProjects": true}).want(http.StatusCreated).json()
	// templates.edit at Own is not All: the owner may not turn it back on once it is off.
	mineAt := "/api/templates/" + itoa(int64(mine["id"].(float64)))
	lead("PATCH", mineAt, map[string]any{"allProjects": false, "projects": []string{"web"}}).want(http.StatusOK)
	lead("PATCH", mineAt, map[string]any{"allProjects": true}).want(http.StatusForbidden)
	lead("PATCH", mineAt, map[string]any{"projects": []string{"web", "api"}}).want(http.StatusOK)
}

// A required_template check names a global library as library:<name>, and a run of a project the
// library applies to passes it.
func TestRequiredTemplateGlobalLibrary(t *testing.T) {
	e := newGitEnv(t, "")
	e.connection("repos", "generic-git", nil)
	lib := e.call("POST", "/api/templates", map[string]any{"name": "deploy-lib", "projects": []string{"platform"}}).want(http.StatusCreated).json()
	at := "/api/templates/" + itoa(int64(lib["id"].(float64)))
	e.call("POST", at+"/versions", map[string]any{"base": "", "changes": map[string]any{"pipelines/app.yml": "pool: linux\nsteps:\n  - script: make\n"}}).want(http.StatusCreated)
	e.call("PUT", at+"/tags/v1.0.0", map[string]any{"version": 1}).want(http.StatusOK)
	e.host.Repo(t, "team/app").Commit("main", "init", map[string]string{"pipeline.yml": "resources:\n  repositories:\n    - repository: lib\n" +
		"      type: library\n      name: deploy-lib\n      ref: refs/tags/v1.0.0\nextends:\n  template: pipelines/app.yml@lib\n"})
	pl := e.call("POST", "/api/projects/platform/pipelines", map[string]any{"name": "app", "connection": "repos", "repo": "team/app",
		"defaultBranch": "main", "yamlPath": "pipeline.yml"}).want(http.StatusCreated).json()
	run := e.call("POST", "/api/projects/platform/pipelines/"+itoa(int64(pl["id"].(float64)))+"/runs", map[string]any{"branch": "main"}).
		want(http.StatusCreated).json()
	var raw []byte
	if err := e.pool.QueryRow(ctx, "SELECT plan FROM runs WHERE id = $1", int64(run["id"].(float64))).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var p plan.Plan
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	cfg := func(repo string) json.RawMessage {
		return json.RawMessage(`{"repository": "` + repo + `", "paths": ["pipelines/app.yml"], "refs": ["refs/tags/v*"]}`)
	}
	if err := checks.Template("production", cfg("library:deploy-lib"), &p); err != nil {
		t.Errorf("library:deploy-lib: %v", err)
	}
	if err := checks.Template("production", cfg("deploy-lib"), &p); err == nil {
		t.Error("a plain repository name passed for a library")
	}
}

// Migration 0022 makes every library global and applying to its old project; on a name clash
// between projects the oldest keeps the name and the later ones become <name>-<project>, else
// <name>-<id>, else <name>-<id>-<n>, recorded for the server to log. Versions, tags and sync
// settings stay. A pipeline of a renamed library's project that still names the old name is
// refused, even once the library that kept the name applies there, and after its own is deleted.
func TestGlobalTemplatesMigration(t *testing.T) {
	pool, err := store.Open(ctx, storetest.Database(t, false), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	migrateTo(t, pool, "0022")
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	lib := func(project, name, at string) (id int64) {
		t.Helper()
		if err := pool.QueryRow(ctx, `INSERT INTO template_libraries (project_id, name, created_at)
			SELECT id, $2, $3::timestamptz FROM projects WHERE name = $1 RETURNING id`, project, name, at).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	exec("INSERT INTO projects (name) VALUES ('web'), ('api'), ('ops'), ('q'), ('tmp')")
	exec(`INSERT INTO connections (project_id, name, kind, url, auth_enc, trigger_mode, poll_interval_seconds, report_status)
		SELECT id, 'repos', 'generic-git', 'https://git.example', '', 'webhook', 60, false FROM projects WHERE name = 'web'`)
	shared := lib("web", "shared", "2026-01-01")
	exec("UPDATE template_libraries SET sync_connection_id = (SELECT id FROM connections), sync_repo = 'team/tpl' WHERE id = $1", shared)
	lib("api", "Shared", "2026-02-01")
	lib("ops", "SHARED", "2026-03-01")
	lib("api", "solo", "2026-01-01")
	// dup of api cannot be dup-api, nor dup-<id>, which other libraries hold: it becomes dup-<id>-1.
	lib("web", "dup", "2026-01-01")
	lib("ops", "dup-api", "2026-01-01")
	dup := lib("api", "dup", "2026-02-01")
	lib("ops", fmt.Sprintf("dup-%d", dup), "2026-01-01")
	// x of a project named after the id of q's x takes x-<that id> first, so q's x, whose x-q is
	// taken, finds x-<id> taken too and becomes x-<id>-1.
	lib("web", "x", "2026-01-01")
	lib("ops", "x-q", "2026-01-01")
	lib("tmp", "x", "2026-02-01")
	qx := lib("q", "x", "2026-03-01")
	exec("UPDATE projects SET name = $1 WHERE name = 'tmp'", fmt.Sprint(qx))
	exec(`INSERT INTO template_versions (library_id, number, id, message, files, author)
		SELECT id, 1, repeat('a', 40), 'init', '{"a.yml": "x"}', 'm' FROM template_libraries`)
	exec("INSERT INTO template_tags (library_id, name, number) SELECT id, 'v1', 1 FROM template_libraries")

	migrateTo(t, pool, "0023")
	renames, err := store.TemplateRenames(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	var renamed []string
	for _, r := range renames {
		renamed = append(renamed, r.Project+":"+r.OldName+">"+r.NewName)
	}
	slices.Sort(renamed)
	want := []string{"api:Shared>Shared-api", fmt.Sprintf("api:dup>dup-%d-1", dup), "ops:SHARED>SHARED-ops",
		fmt.Sprintf("q:x>x-%d-1", qx), fmt.Sprintf("%d:x>x-%d", qx, qx)}
	slices.Sort(want)
	if !slices.Equal(renamed, want) {
		t.Errorf("renames %v, want %v", renamed, want)
	}
	var libs, applies, versions, tags int
	var syncRepo string
	pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM template_libraries), (SELECT count(*) FROM template_library_projects),
		(SELECT count(*) FROM template_versions), (SELECT count(*) FROM template_tags),
		(SELECT sync_repo FROM template_libraries WHERE name = 'shared')`).Scan(&libs, &applies, &versions, &tags, &syncRepo)
	if libs != 12 || applies != 12 || versions != 12 || tags != 12 || syncRepo != "team/tpl" {
		t.Errorf("libraries %d, applying %d, versions %d, tags %d, sync %q", libs, applies, versions, tags, syncRepo)
	}
	l, err := store.TemplateLibraryByName(ctx, pool, "SHARED")
	if err != nil {
		t.Fatal(err)
	}
	if l.ID != shared || l.Sync.Project != "web" || l.AllProjects || fmt.Sprint(l.Projects) != "[web]" {
		t.Errorf("library %+v", l)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO template_libraries (name) VALUES ('SOLO')"); err == nil {
		t.Error("a name that differs only by case was accepted")
	}

	// The renamed name stays api's: shared applying to every project does not reach api through it.
	if _, err := store.SetTemplateProjects(ctx, pool, shared, true, nil); err != nil {
		t.Fatal(err)
	}
	pin := func(project, name string) error {
		_, _, err := store.PinTemplateLibrary(ctx, pool, project, name, "main")
		return err
	}
	tomb := "template library 'SHARED' was renamed to 'Shared-api' for project api in the upgrade; change the YAML"
	if err := pin("api", "SHARED"); err == nil || err.Error() != tomb {
		t.Errorf("api naming the old name: %v", err)
	}
	for _, c := range [][2]string{{"web", "shared"}, {"ops", "solo"}, {"api", "Shared-api"}} {
		if err := pin(c[0], c[1]); err != nil && !strings.Contains(err.Error(), "does not apply") {
			t.Errorf("%s naming %s: %v", c[0], c[1], err)
		}
	}
	if err := pin("api", "Shared-api"); err != nil {
		t.Errorf("api naming the new name: %v", err)
	}
	// The record outlives the library.
	renamedID, err := store.TemplateLibraryByName(ctx, pool, "Shared-api")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteTemplateLibrary(ctx, pool, renamedID.ID); err != nil {
		t.Fatal(err)
	}
	if err := pin("api", "shared"); err == nil || !strings.Contains(err.Error(), "was renamed to 'Shared-api'") {
		t.Errorf("api naming the old name after the delete: %v", err)
	}
}
