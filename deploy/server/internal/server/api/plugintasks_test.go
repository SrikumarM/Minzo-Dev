// SPDX-License-Identifier: Apache-2.0

package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/server/objects/objectstest"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/tasks"
)

// pluginBundle is the example plugin's bundle zip at version, as POST /api/tasks/import takes it.
func pluginBundle(t *testing.T, version string) form {
	t.Helper()
	return pluginBundleEdit(t, version, "", "")
}

// pluginBundleEdit is pluginBundle with old replaced by new in task.yaml.
func pluginBundleEdit(t *testing.T, version, old, new string) form {
	t.Helper()
	data, err := tasks.ZipFolder("../../../examples/plugins/webhook-notify")
	if err != nil {
		t.Fatal(err)
	}
	zr, _ := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, f := range zr.File {
		r, _ := f.Open()
		body, _ := io.ReadAll(r)
		if f.Name == "task.yaml" {
			body = bytes.Replace(body, []byte("version: 1.0.0"), []byte("version: "+version), 1)
			if old != "" {
				body = bytes.Replace(body, []byte(old), []byte(new), 1)
			}
		}
		w, _ := zw.Create(f.Name)
		w.Write(body)
	}
	zw.Close()
	return form{"application/zip", b.String()}
}

// TestImportTask covers POST /api/tasks/import, GET /api/tasks with plugin tasks, and the agent's
// bundle download (ADR 0029).
func TestImportTask(t *testing.T) {
	e := newEnvWith(t, Options{Tasks: catalog(t), Objects: objectstest.S3(t)})
	admin := e.user("plug.admin", global("admin"))
	viewer := e.user("plug.viewer", global("viewer"))
	post := func(u store.User, body any) resp {
		return e.do(req{method: "POST", path: "/api/tasks/import", cookie: e.session(u), csrf: true, body: body})
	}
	bundle := pluginBundle(t, "1.0.0")
	if got := post(viewer, bundle); got.Code != http.StatusForbidden {
		t.Fatalf("viewer: %d %s", got.Code, got.Body.String())
	}
	got := post(admin, bundle).want(http.StatusCreated).json()
	if got["name"] != "WebhookNotify" || got["version"] != "1.0.0" || got["plugin"] != true {
		t.Fatalf("import answer %v", got)
	}
	if got := post(admin, bundle); got.Code != http.StatusConflict || got.code() != "exists" || !strings.Contains(got.Body.String(), "imported already") {
		t.Errorf("second import: %d %s", got.Code, got.Body.String())
	}
	broken := pluginBundle(t, "1.1.0")
	broken.data = strings.Replace(broken.data, "PK", "XX", 1)
	if got := post(admin, broken); got.Code != http.StatusUnprocessableEntity {
		t.Errorf("a broken zip: %d %s", got.Code, got.Body.String())
	}
	if got := post(admin, pluginBundle(t, "1.x")); got.Code != http.StatusUnprocessableEntity || !strings.Contains(got.Body.String(), "major.minor.patch") {
		t.Errorf("a bad version: %d %s", got.Code, got.Body.String())
	}
	if got := post(admin, form{"application/json", bundle.data}); got.Code != http.StatusBadRequest {
		t.Errorf("JSON content type: %d %s", got.Code, got.Body.String())
	}
	post(admin, pluginBundle(t, "1.2.0")).want(http.StatusCreated)
	post(admin, pluginBundle(t, "2.0.0")).want(http.StatusCreated)

	var n int
	e.pool.QueryRow(ctx, "SELECT count(*) FROM audit_log WHERE action = 'task.import' AND actor_user_id = $1", admin.ID).Scan(&n)
	if n != 3 {
		t.Errorf("%d task.import audit rows, want 3", n)
	}

	var list struct {
		Items []map[string]any
	}
	json.Unmarshal(e.do(req{method: "GET", path: "/api/tasks", bearer: e.token(viewer)}).want(http.StatusOK).Body.Bytes(), &list)
	var plugins []string
	for _, it := range list.Items {
		if it["plugin"] == true {
			plugins = append(plugins, it["name"].(string)+" "+it["version"].(string)+" "+it["friendlyName"].(string))
			if it["builtIn"] != false {
				t.Errorf("plugin item %v is built in", it)
			}
		}
	}
	if strings.Join(plugins, ", ") != "WebhookNotify 1.2.0 Webhook notify, WebhookNotify 2.0.0 Webhook notify" {
		t.Errorf("plugin items %q, want the highest version of each major", plugins)
	}

	store.CreatePool(ctx, e.pool, "linux", "", false)
	_, secret := e.agent(e.regToken(store.RegToken{Name: "plug", AllowedPools: []string{"linux"}}), "plug-agent", "linux")
	path := agentAPI + "/tasks/7F3C2A64-8C0E-4B8A-9D38-5B8F0D1C2E11/1.2.0.zip"
	dl := e.do(req{method: "GET", path: path, bearer: secret}).want(http.StatusOK)
	if dl.Header().Get("Content-Type") != "application/zip" || dl.Body.String() != pluginBundle(t, "1.2.0").data {
		t.Errorf("bundle download: %s, %d bytes", dl.Header().Get("Content-Type"), dl.Body.Len())
	}
	for _, p := range []string{"/tasks/7f3c2a64-8c0e-4b8a-9d38-5b8f0d1c2e11/1.5.0.zip", "/tasks/7f3c2a64-8c0e-4b8a-9d38-5b8f0d1c2e11/1.2.0",
		"/tasks/not-a-uuid/1.2.0.zip"} {
		if got := e.do(req{method: "GET", path: agentAPI + p, bearer: secret}); got.Code != http.StatusNotFound {
			t.Errorf("GET %s: %d", p, got.Code)
		}
	}
	if got := e.do(req{method: "GET", path: path, bearer: e.token(admin)}); got.Code != http.StatusUnauthorized {
		t.Errorf("a user token on the agent route: %d", got.Code)
	}
}

// TestDeleteTask covers DELETE /api/tasks/{id}/versions/{version} and DELETE /api/tasks/{id}: the
// permission of their own, a browser session only, a built-in task refused, a run that has not
// finished holding its version, the next version of the major listed after a delete, the name
// freed by deleting every version, and the same version imported again with other content.
func TestDeleteTask(t *testing.T) {
	e, _, _ := queueEnv(t)
	e.s.opts.Tasks, e.s.opts.Objects = catalog(t), objectstest.S3(t)
	admin := e.user("del.admin", global("admin"))
	e.role("importer", map[string]string{"tasks.view": "all", "tasks.import": "all"})
	importer := e.user("del.importer", global("importer"))
	as := func(u store.User, method, path string, body any) resp {
		return e.do(req{method: method, path: path, cookie: e.session(u), csrf: true, body: body})
	}
	for _, v := range []string{"1.0.0", "1.2.0", "2.0.0"} {
		as(admin, "POST", "/api/tasks/import", pluginBundle(t, v)).want(http.StatusCreated)
	}
	const id = "7f3c2a64-8c0e-4b8a-9d38-5b8f0d1c2e11"
	one, all := "/api/tasks/"+id+"/versions/1.2.0", "/api/tasks/"+id
	listed := func() []string {
		var out []string
		for _, it := range e.do(req{method: "GET", path: "/api/tasks", cookie: e.session(admin)}).want(http.StatusOK).json()["items"].([]any) {
			if m := it.(map[string]any); m["plugin"] == true {
				out = append(out, fmt.Sprint(m["id"], " ", m["version"], " ", m["versions"]))
			}
		}
		return out
	}
	if got := strings.Join(listed(), ", "); got != id+" 1.2.0 [1.2.0 1.0.0], "+id+" 2.0.0 [2.0.0]" {
		t.Errorf("listed %s", got)
	}

	if got := as(importer, "DELETE", one, nil); got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), "tasks.delete") {
		t.Errorf("without tasks.delete: %d %s", got.Code, got.Body.String())
	}
	if got := e.do(req{method: "DELETE", path: one, bearer: e.token(admin)}); got.Code != http.StatusForbidden || got.code() != "session_only" {
		t.Errorf("with an API token: %d %s", got.Code, got.Body.String())
	}
	builtIn := e.s.opts.Tasks.List()[0].Name
	if got := as(admin, "DELETE", "/api/tasks/"+builtIn, nil); got.Code != http.StatusBadRequest || !strings.Contains(got.Body.String(), "built-in") {
		t.Errorf("a built-in task: %d %s", got.Code, got.Body.String())
	}
	for _, p := range []string{"/api/tasks/" + id + "/versions/1.5.0", "/api/tasks/" + id + "/versions/x", "/api/tasks/00000000-0000-4000-8000-000000000000"} {
		if got := as(admin, "DELETE", p, nil); got.Code != http.StatusNotFound {
			t.Errorf("DELETE %s: %d", p, got.Code)
		}
	}

	// A run that has not finished and pins 1.2.0 holds it, and the whole task.
	app, err := store.PipelineByName(ctx, e.pool, "platform", "app")
	if err != nil {
		t.Fatal(err)
	}
	run := createRun(t, e.pool, app.ID, nil, true)
	e.pool.Exec(ctx, "UPDATE runs SET plan = $2 WHERE id = $1", run.ID, map[string]any{"stages": []any{map[string]any{"jobs": []any{
		map[string]any{"steps": []any{map[string]any{"task": "WebhookNotify", "version": "1.2.0", "taskId": id}}}}}}})
	for _, p := range []string{one, all} {
		if got := as(admin, "DELETE", p, nil); got.Code != http.StatusConflict || got.code() != "in_use" || !strings.Contains(got.message(), fmt.Sprintf("run #%d of pipeline app", run.Number)) {
			t.Errorf("DELETE %s while a run pins 1.2.0: %d %s", p, got.Code, got.Body.String())
		}
	}
	e.pool.Exec(ctx, "UPDATE runs SET status = 'completed', result = 'Canceled', finished_at = now() WHERE id = $1", run.ID)

	as(admin, "DELETE", one, nil).want(http.StatusNoContent)
	if got := strings.Join(listed(), ", "); got != id+" 1.0.0 [1.0.0], "+id+" 2.0.0 [2.0.0]" {
		t.Errorf("after deleting 1.2.0, listed %s; want 1.0.0 to run for @1", got)
	}
	if a := e.audits("task.delete"); len(a) != 1 || a[0].Data["name"] != "WebhookNotify" || fmt.Sprint(a[0].Data["versions"]) != "[1.2.0]" {
		t.Errorf("audit %+v", a)
	}
	// The same version again, with other content: a new sha256, which the job message pins.
	if got := as(admin, "POST", "/api/tasks/import", pluginBundleEdit(t, "1.2.0", "Webhook notify", "Webhook notice")); got.Code != http.StatusCreated || got.json()["friendlyName"] != "Webhook notice" {
		t.Errorf("import 1.2.0 again: %d %s", got.Code, got.Body.String())
	}
	var sums []string
	for _, a := range e.audits("task.import") {
		if a.Data["version"] == "1.2.0" {
			sums = append(sums, fmt.Sprint(a.Data["sha256"]))
		}
	}
	if len(sums) != 2 || sums[0] == sums[1] {
		t.Errorf("sha256 of the two imports of 1.2.0: %v, want two that differ", sums)
	}

	as(admin, "DELETE", all, nil).want(http.StatusNoContent)
	if got := listed(); len(got) != 0 {
		t.Errorf("after deleting every version, listed %v", got)
	}
	if n := e.count("SELECT count(*) FROM plugin_task_names"); n != 0 {
		t.Errorf("%d names left", n)
	}
	if n := e.count("SELECT count(*) FROM object_deletions WHERE object_key LIKE 'tasks/%' AND due_at <= now()"); n != 4 {
		t.Errorf("%d bundles queued for the sweep, want 4", n)
	}
	as(admin, "DELETE", all, nil).want(http.StatusNotFound)
	as(admin, "POST", "/api/tasks/import", pluginBundle(t, "1.0.0")).want(http.StatusCreated)
}

// TestImportTaskNoStore: a server whose object store cannot hold bundles answers 503 unavailable.
func TestImportTaskNoStore(t *testing.T) {
	e := newEnvWith(t, Options{Tasks: catalog(t)})
	admin := e.user("plug.nostore", global("admin"))
	got := e.do(req{method: "POST", path: "/api/tasks/import", cookie: e.session(admin), csrf: true, body: pluginBundle(t, "3.0.0")})
	if got.Code != http.StatusServiceUnavailable || got.code() != "unavailable" || !strings.Contains(got.Body.String(), "cannot hold task bundles") {
		t.Errorf("import without a byte store: %d %s", got.Code, got.Body.String())
	}
}
