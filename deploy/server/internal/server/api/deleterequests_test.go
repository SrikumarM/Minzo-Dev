// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/server/store"
)

// deleteRequestMatrixRows covers the delete requests and their settings (ADR 0069). Each call
// decides a request of its own, made by m.target, for a project that exists.
func deleteRequestMatrixRows() []matrixRow {
	made := func(f *fixtures, requester int64) string {
		var id int64
		if err := f.e.pool.QueryRow(ctx, `INSERT INTO delete_requests (kind, target_id, name, project, force, body, details, min_approvals, requested_by_user_id)
			VALUES ('project', $1, 'x', '', false, '', '{}', 2, $2) RETURNING id`, f.emptyProject(), requester).Scan(&id); err != nil {
			f.e.t.Fatal(err)
		}
		return "/api/delete-requests/" + itoa(id)
	}
	return []matrixRow{
		{"GET", "/api/delete-requests", "ynynnyyy", static("/api/delete-requests", nil)},
		{"POST", "/api/delete-requests/{id}/approve", "ynnnnhnn", func(f *fixtures, _ store.User) (string, any) {
			return made(f, f.target.ID) + "/approve", map[string]string{}
		}},
		{"POST", "/api/delete-requests/{id}/reject", "ynnnnhnn", func(f *fixtures, _ store.User) (string, any) {
			return made(f, f.target.ID) + "/reject", map[string]string{"comment": "no"}
		}},
		{"POST", "/api/delete-requests/{id}/cancel", "ynynnyyy", func(f *fixtures, u store.User) (string, any) {
			by := u.ID
			if by == 0 {
				by = f.target.ID
			}
			return made(f, by) + "/cancel", nil
		}},
		{"GET", "/api/delete-requests/settings", "ynynnyyy", static("/api/delete-requests/settings", nil)},
		{"PUT", "/api/delete-requests/settings", "ynnnnnnn", static("/api/delete-requests/settings", map[string]any{"approvals": 0, "kinds": []string{}})},
	}
}

func (e *env) exists(table string, id int64) bool {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(ctx, "SELECT count(*) FROM "+table+" WHERE id = $1", id).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n == 1
}

// TestDeleteApproval walks a project delete through two approvals, and every way it is refused.
func TestDeleteApproval(t *testing.T) {
	e := newEnv(t)
	ann := e.user("ann", global("admin"))
	as := func(u store.User, method, path string, body any) resp {
		e.t.Helper()
		return e.do(req{method: method, path: path, body: body, cookie: e.session(u), csrf: true})
	}
	project := func(name string) int64 {
		p, err := store.CreateProject(ctx, e.pool, name)
		if err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	settings := func(n int, kinds ...string) {
		t.Helper()
		as(ann, "PUT", "/api/delete-requests/settings", map[string]any{"approvals": n, "kinds": kinds}).want(http.StatusOK)
	}
	path := func(id int64) string { return "/api/projects/" + itoa(id) }
	settings(2, "project")

	// the only person who can approve deletes at once
	p := project("alone")
	as(ann, "DELETE", path(p), nil).want(http.StatusNoContent)
	if e.exists("projects", p) || len(e.audits("project.delete")) != 1 {
		t.Fatal("the delete of the only admin did not run")
	}

	bob, cho, dev := e.user("bob", global("admin")), e.user("cho", global("admin")), e.user("dev", global("developer"))
	request := func(u store.User, id int64, force bool, confirm string) string {
		t.Helper()
		url, body := path(id), any(nil)
		if force {
			url, body = url+"?force=true", map[string]string{"confirm": confirm}
		}
		m := as(u, "DELETE", url, body).want(http.StatusAccepted).json()["deleteRequest"].(map[string]any)
		if m["status"] != "pending" || !e.exists("projects", id) {
			t.Fatalf("request %v", m)
		}
		return "/api/delete-requests/" + itoa(int64(m["id"].(float64)))
	}

	// what the delete itself refuses is refused before anyone is asked
	p = project("full")
	if _, err := e.pool.Exec(ctx, "INSERT INTO environments (project_id, name) VALUES ($1, 'prod')", p); err != nil {
		t.Fatal(err)
	}
	if c := as(ann, "DELETE", path(p), nil).want(http.StatusConflict).code(); c != "project_in_use" {
		t.Fatalf("code %s", c)
	}
	if c := as(ann, "DELETE", path(p)+"?force=true", map[string]string{"confirm": "wrong"}).want(http.StatusBadRequest).code(); c != "confirm_mismatch" {
		t.Fatalf("code %s", c)
	}

	// two approvals delete it; neither the person who asked nor one person twice is enough
	r := request(ann, p, true, "full")
	if c := as(bob, "DELETE", path(p)+"?force=true", map[string]string{"confirm": "full"}).want(http.StatusConflict).code(); c != "delete_requested" {
		t.Fatalf("a second request: %s", c)
	}
	as(ann, "POST", r+"/approve", map[string]string{}).want(http.StatusConflict)
	as(dev, "POST", r+"/approve", map[string]string{}).want(http.StatusForbidden)
	if m := as(bob, "POST", r+"/approve", map[string]string{"comment": "ok"}).want(http.StatusOK).json(); m["status"] != "pending" || m["approvals"] != 1.0 {
		t.Fatalf("after one approval %v", m)
	}
	as(bob, "POST", r+"/approve", map[string]string{}).want(http.StatusConflict)
	if !e.exists("projects", p) {
		t.Fatal("one of two approvals deleted the project")
	}

	// a delete that cannot run leaves the request waiting
	e.pool.Exec(ctx, "UPDATE users SET disabled = true WHERE id = $1", ann.ID)
	if c := as(cho, "POST", r+"/approve", map[string]string{}).want(http.StatusConflict).code(); c != "requester_gone" {
		t.Fatalf("code %s", c)
	}
	e.pool.Exec(ctx, "UPDATE users SET disabled = false WHERE id = $1", ann.ID)
	if m := as(cho, "POST", r+"/approve", map[string]string{}).want(http.StatusOK).json(); m["status"] != "deleted" || e.exists("projects", p) {
		t.Fatalf("after two approvals %v", m)
	}
	as(cho, "POST", r+"/reject", map[string]string{"comment": "late"}).want(http.StatusConflict)
	if a := e.audits("project.delete"); len(a) != 2 || a[1].Actor != "ann" || a[1].Data["deleteRequest"] == nil {
		t.Fatalf("audit %+v", a)
	}

	// reject needs a reason, cancel the person who asked; both free the object for a new request
	p = project("kept")
	r = request(ann, p, false, "")
	as(bob, "POST", r+"/reject", map[string]string{}).want(http.StatusBadRequest)
	as(bob, "POST", r+"/reject", map[string]string{"comment": "still used"}).want(http.StatusOK)
	r = request(ann, p, false, "")
	as(bob, "POST", r+"/cancel", nil).want(http.StatusForbidden)
	as(ann, "POST", r+"/cancel", nil).want(http.StatusOK)
	r = request(ann, p, false, "")
	e.pool.Exec(ctx, "UPDATE delete_requests SET expires_at = now() - interval '1 second' WHERE status = 'pending'")
	if m := as(bob, "POST", r+"/approve", map[string]string{}).want(http.StatusConflict); !strings.Contains(m.Body.String(), "expired") {
		t.Fatalf("expired: %s", m.Body)
	}
	request(ann, p, false, "")
	if n := len(as(bob, "GET", "/api/delete-requests?status=closed", nil).want(http.StatusOK).json()["items"].([]any)); n != 4 {
		t.Fatalf("%d closed requests, want 4", n)
	}

	// at Own only the caller's requests show, and a kind that is off deletes at once
	if n := len(as(dev, "GET", "/api/delete-requests", nil).want(http.StatusOK).json()["items"].([]any)); n != 0 {
		t.Fatalf("a developer sees %d requests of others", n)
	}
	settings(0, "project")
	as(bob, "DELETE", path(project("off")), nil).want(http.StatusNoContent)
	settings(1, "pool")
	as(bob, "DELETE", path(project("other-kind")), nil).want(http.StatusNoContent)
	for _, bad := range []map[string]any{{"approvals": 4, "kinds": []string{}}, {"approvals": 1, "kinds": []string{"user"}}, {"kinds": []string{}}} {
		as(ann, "PUT", "/api/delete-requests/settings", bad).want(http.StatusBadRequest)
	}
}

// TestDeleteApprovalKinds sends every critical route through a request and one approval, so each
// handler works as a trial and inside the approval's transaction.
func TestDeleteApprovalKinds(t *testing.T) {
	g := newGitEnv(t, "", testProjectRoutes()...)
	e := g.env
	f := &fixtures{e: e, g: g, target: e.user("m.target")}
	ann, bob := e.user("ann", global("admin")), e.user("bob", global("admin"))
	kinds := e.s.deleteKinds()
	if len(kinds) != 8 {
		t.Fatalf("kinds %v", kinds)
	}
	if err := store.SetDeleteApproval(ctx, e.pool, 1, kinds, ann.ID); err != nil {
		t.Fatal(err)
	}
	for _, row := range matrixRows() {
		i := -1
		for j, rt := range e.s.routes {
			if rt.critical != "" && rt.Method == row.method && rt.Pattern == row.pattern {
				i = j
			}
		}
		if i < 0 {
			continue
		}
		path, body := row.prep(f, ann)
		call := func(u store.User, method, path string, body any) resp {
			return e.do(req{method: method, path: path, body: body, cookie: e.session(u), csrf: true})
		}
		m := call(ann, "DELETE", path, body).want(http.StatusAccepted).json()["deleteRequest"].(map[string]any)
		if m["kind"] != e.s.routes[i].critical || m["name"] == "" {
			t.Errorf("%s: %v", row.pattern, m)
		}
		call(bob, "POST", "/api/delete-requests/"+itoa(int64(m["id"].(float64)))+"/approve", map[string]string{}).want(http.StatusOK)
		call(ann, "DELETE", path, body).want(http.StatusNotFound)
	}
}
