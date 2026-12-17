// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// approvalRequestMatrixRows covers the approval requests and their settings (ADR 0071). Each call
// decides a request of its own, made by m.target, for a project that exists.
func approvalRequestMatrixRows() []matrixRow {
	made := func(f *fixtures, requester int64) string {
		var id int64
		if err := f.e.pool.QueryRow(ctx, `INSERT INTO approval_requests (kind, name, project, method, path, events, min_approvals, requested_by_user_id)
			VALUES ('project.delete', 'x', '', 'DELETE', $1, '[]', 2, $2) RETURNING id`, "/api/projects/"+itoa(f.emptyProject()), requester).Scan(&id); err != nil {
			f.e.t.Fatal(err)
		}
		return "/api/approval-requests/" + itoa(id)
	}
	return []matrixRow{
		{"GET", "/api/approval-requests", "yyyyyyyy", static("/api/approval-requests", nil)},
		{"POST", "/api/approval-requests/{id}/approve", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return made(f, f.target.ID) + "/approve", map[string]string{}
		}},
		{"POST", "/api/approval-requests/{id}/reject", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return made(f, f.target.ID) + "/reject", map[string]string{"comment": "no"}
		}},
		{"POST", "/api/approval-requests/{id}/cancel", "yyyyyyyy", func(f *fixtures, u store.User) (string, any) {
			by := u.ID
			if by == 0 {
				by = f.target.ID
			}
			return made(f, by) + "/cancel", nil
		}},
		{"POST", "/api/approval-requests/{id}/secret", "yyyyyyyy", func(f *fixtures, u store.User) (string, any) {
			by := u.ID
			if by == 0 {
				by = f.target.ID
			}
			path := made(f, by)
			if _, err := f.e.pool.Exec(ctx, "UPDATE approval_requests SET status = 'done', closed_at = now(), result = $1 WHERE requested_by_user_id = $2 AND status = 'pending'",
				f.e.s.opts.Sealer.Seal(requestResultPurpose, []byte(`{"token": "x"}`)), by); err != nil {
				f.e.t.Fatal(err)
			}
			return path + "/secret", nil
		}},
		{"GET", "/api/approval-requests/settings", "yyyyyyyy", static("/api/approval-requests/settings", nil)},
		{"PUT", "/api/approval-requests/settings", "ynnnnnnn", static("/api/approval-requests/settings", map[string]any{"approvals": 0, "kinds": []string{}})},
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
		as(ann, "PUT", "/api/approval-requests/settings", map[string]any{"approvals": n, "kinds": kinds}).want(http.StatusOK)
	}
	path := func(id int64) string { return "/api/projects/" + itoa(id) }
	settings(2, "project.delete")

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
		m := as(u, "DELETE", url, body).want(http.StatusAccepted).json()["approvalRequest"].(map[string]any)
		if m["status"] != "pending" || !e.exists("projects", id) {
			t.Fatalf("request %v", m)
		}
		return "/api/approval-requests/" + itoa(int64(m["id"].(float64)))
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
	if c := as(bob, "DELETE", path(p)+"?force=true", map[string]string{"confirm": "full"}).want(http.StatusConflict).code(); c != "already_requested" {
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
	if m := as(cho, "POST", r+"/approve", map[string]string{}).want(http.StatusOK).json(); m["status"] != "done" || e.exists("projects", p) {
		t.Fatalf("after two approvals %v", m)
	}
	as(cho, "POST", r+"/reject", map[string]string{"comment": "late"}).want(http.StatusConflict)
	if a := e.audits("project.delete"); len(a) != 2 || a[1].Actor != "ann" || a[1].Data["approvalRequest"] == nil {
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
	e.pool.Exec(ctx, "UPDATE approval_requests SET expires_at = now() - interval '1 second' WHERE status = 'pending'")
	if m := as(bob, "POST", r+"/approve", map[string]string{}).want(http.StatusConflict); !strings.Contains(m.Body.String(), "expired") {
		t.Fatalf("expired: %s", m.Body)
	}
	request(ann, p, false, "")
	if n := len(as(bob, "GET", "/api/approval-requests?status=closed", nil).want(http.StatusOK).json()["items"].([]any)); n != 4 {
		t.Fatalf("%d closed requests, want 4", n)
	}

	// at Own only the caller's requests show, and a kind that is off deletes at once
	if n := len(as(dev, "GET", "/api/approval-requests", nil).want(http.StatusOK).json()["items"].([]any)); n != 0 {
		t.Fatalf("a developer sees %d requests of others", n)
	}
	settings(0, "project.delete")
	as(bob, "DELETE", path(project("off")), nil).want(http.StatusNoContent)
	settings(1, "pool.delete")
	as(bob, "DELETE", path(project("other-kind")), nil).want(http.StatusNoContent)
	for _, bad := range []map[string]any{{"approvals": 4, "kinds": []string{}}, {"approvals": 1, "kinds": []string{"user"}}, {"kinds": []string{}}} {
		as(ann, "PUT", "/api/approval-requests/settings", bad).want(http.StatusBadRequest)
	}
}

// TestApprovalKinds sends every critical route through a request and one approval, so each handler
// works as a trial and inside the approval's transaction, and does then what it said at first.
func TestApprovalKinds(t *testing.T) {
	g := newGitEnv(t, "", testProjectRoutes()...)
	e := g.env
	f := &fixtures{e: e, g: g, target: e.user("m.target")}
	ann, bob := e.user("ann", global("admin")), e.user("bob", global("admin"))
	var kinds []string
	for k := range e.s.criticalKinds() {
		kinds = append(kinds, k)
	}
	seen := map[string]bool{}
	for _, row := range matrixRows() {
		i := slices.IndexFunc(e.s.routes, func(rt route) bool {
			return len(rt.critical) > 0 && rt.Method == row.method && rt.Pattern == row.pattern
		})
		if i < 0 {
			continue
		}
		rt, name := e.s.routes[i], row.method+" "+row.pattern
		if err := store.SetApprovalSettings(ctx, e.pool, 0, kinds, ann.ID); err != nil { // the fixtures change things too
			t.Fatal(err)
		}
		path, body := row.prep(f, ann)
		if next := map[string]any{
			"PATCH /api/users/{id}":               map[string]any{"roles": []map[string]any{{"role": "viewer", "project": nil}}},
			"PUT /api/approval-requests/settings": map[string]any{"approvals": 1, "kinds": []string{"pool.delete"}},
		}; next[name] != nil {
			body = next[name]
		}
		// these two turn something on again, so it must be off
		for end, sql := range map[string]string{"/enable": "UPDATE users SET disabled = true WHERE id = $1",
			"/resume": "UPDATE pipelines SET enabled = false WHERE id = $1"} {
			if rest, ok := strings.CutSuffix(path, end); ok {
				if _, err := e.pool.Exec(ctx, sql, rest[strings.LastIndex(rest, "/")+1:]); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := store.SetApprovalSettings(ctx, e.pool, 1, kinds, ann.ID); err != nil {
			t.Fatal(err)
		}
		call := func(u store.User, method, path string, body any) resp {
			return e.do(req{method: method, path: path, body: body, cookie: e.session(u), csrf: true})
		}
		r := call(ann, row.method, path, body)
		if r.Code != http.StatusAccepted {
			t.Errorf("%s: %d %s", name, r.Code, r.Body)
			continue
		}
		m := r.json()["approvalRequest"].(map[string]any)
		if !slices.Contains(rt.critical, m["kind"].(string)) || len(m["events"].([]any)) == 0 {
			t.Errorf("%s: %v", name, m)
		}
		if nameless := []string{"signin.settings", "org.settings", "retention.save", "approval.settings", "agentversion.default"}; m["name"] == "" && !slices.Contains(nameless, m["kind"].(string)) {
			t.Errorf("%s has no name: %v", name, m)
		}
		if project, _ := m["project"].(string); (project == "") != (rt.Judged == 0) {
			t.Errorf("%s: project %q, judged %v", name, project, rt.Judged)
		}
		if slices.Contains([]string{"user.password", "user.signin", "regtoken.save"}, m["kind"].(string)) {
			time.Sleep(1100 * time.Millisecond) // an expiry counted from now differs at the approval
		}
		if r := call(bob, "POST", "/api/approval-requests/"+itoa(int64(m["id"].(float64)))+"/approve", map[string]string{}); r.Code != http.StatusOK || r.json()["status"] != "done" {
			t.Errorf("%s: approve %d %s", name, r.Code, r.Body)
			continue
		}
		if row.method == "DELETE" {
			call(ann, "DELETE", path, body).want(http.StatusNotFound)
		}
		for _, k := range rt.critical {
			seen[k] = true
		}
	}
	for _, k := range kinds {
		if !seen[k] {
			t.Errorf("%s was not tried", k)
		}
	}
}

// TestUserApproval covers the changes to users that need approval from the start, what an approver
// cannot be shown, and a request that no longer does what it says.
func TestUserApproval(t *testing.T) {
	e := newEnv(t)
	ann, bob := e.user("ann", global("admin")), e.user("bob", global("admin"))
	as := func(u store.User, method, path string, body any) resp {
		e.t.Helper()
		return e.do(req{method: method, path: path, body: body, cookie: e.session(u), csrf: true})
	}
	request := func(r resp, kind, name string) string {
		t.Helper()
		m := r.want(http.StatusAccepted).json()["approvalRequest"].(map[string]any)
		if m["kind"] != kind || m["name"] != name {
			t.Fatalf("request %v", m)
		}
		return "/api/approval-requests/" + itoa(int64(m["id"].(float64)))
	}
	role := func(ids ...string) map[string]any {
		rs := []map[string]any{}
		for _, id := range ids {
			rs = append(rs, map[string]any{"role": id, "project": nil})
		}
		return map[string]any{"roles": rs}
	}

	// a new user exists only once approved; the one-time password goes to the one who asked, once
	body := map[string]any{"username": "cho", "email": "cho@example.test", "roles": []map[string]any{{"role": "viewer", "project": nil}}}
	r := request(as(ann, "POST", "/api/users", body), "user.create", "cho")
	if _, err := store.UserByName(ctx, e.pool, "cho"); err == nil {
		t.Fatal("the user exists before the approval")
	}
	var sealed []byte
	if err := e.pool.QueryRow(ctx, "SELECT body FROM approval_requests WHERE status = 'pending'").Scan(&sealed); err != nil || len(sealed) == 0 || bytes.Contains(sealed, []byte("cho")) {
		t.Fatalf("the body is not sealed: %q %v", sealed, err)
	}
	as(ann, "POST", "/api/users", body).want(http.StatusConflict)
	as(ann, "POST", r+"/secret", nil).want(http.StatusNotFound)
	done := as(bob, "POST", r+"/approve", map[string]string{}).want(http.StatusOK)
	if m := done.json(); m["status"] != "done" || m["hasSecret"] != false || strings.Contains(done.Body.String(), "assword\":") {
		t.Fatalf("the approver reads %v", m)
	}
	as(bob, "POST", r+"/secret", nil).want(http.StatusNotFound)
	otp, _ := as(ann, "POST", r+"/secret", nil).want(http.StatusOK).json()["oneTimePassword"].(string)
	as(ann, "POST", r+"/secret", nil).want(http.StatusNotFound)
	e.do(req{method: "POST", path: "/api/auth/login", body: map[string]string{"username": "cho", "password": otp}, csrf: true}).want(http.StatusOK)
	if err := e.pool.QueryRow(ctx, "SELECT coalesce(body, result) FROM approval_requests").Scan(&sealed); err != nil || sealed != nil {
		t.Fatalf("a closed request keeps %q %v", sealed, err)
	}
	cho, err := store.UserByName(ctx, e.pool, "cho")
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/users/" + itoa(cho.ID)

	// a name alone needs nobody; a role does, and stays as it was until approved
	as(ann, "PATCH", path, map[string]any{"displayName": "Cho"}).want(http.StatusOK)
	r = request(as(ann, "PATCH", path, role("developer")), "user.roles", "cho")
	if u, _ := store.UserByID(ctx, e.pool, cho.ID); u.Roles[0].Role != "viewer" {
		t.Fatalf("roles %v", u.Roles)
	}
	// the person asked about changed meanwhile, so what the approver sees is not what would happen
	if _, err := e.pool.Exec(ctx, "UPDATE user_roles SET role_id = 'contributor' WHERE user_id = $1", cho.ID); err != nil {
		e.pool.Exec(ctx, "DELETE FROM user_roles WHERE user_id = $1", cho.ID)
	}
	if c := as(bob, "POST", r+"/approve", map[string]string{}).want(http.StatusConflict).code(); c != "request_outdated" {
		t.Fatalf("code %s", c)
	}
	as(ann, "POST", r+"/cancel", nil).want(http.StatusOK)
	r = request(as(ann, "PATCH", path, role("developer")), "user.roles", "cho")
	as(bob, "POST", r+"/approve", map[string]string{"comment": "ok"}).want(http.StatusOK)
	if u, _ := store.UserByID(ctx, e.pool, cho.ID); len(u.Roles) != 1 || u.Roles[0].Role != "developer" {
		t.Fatalf("roles %v", u.Roles)
	}

	// a role in a project is still a change to a user, which a role in that project cannot approve
	lead := e.user("lead", store.Assignment{Role: "admin", Project: "web"})
	r = request(as(ann, "PATCH", path, map[string]any{"roles": []map[string]any{{"role": "viewer", "project": "web"}}}), "user.roles", "cho")
	if c := as(lead, "POST", r+"/approve", map[string]string{}).Code; c != http.StatusForbidden && c != http.StatusNotFound {
		t.Fatalf("a project admin approves: %d", c)
	}

	// the settings can need approval themselves, so nobody turns the check off alone
	set := map[string]any{"approvals": 1, "kinds": []string{"approval.settings", "user.signin"}}
	as(ann, "PUT", "/api/approval-requests/settings", set).want(http.StatusOK)
	request(as(ann, "PUT", "/api/approval-requests/settings", map[string]any{"approvals": 0, "kinds": []string{}}), "approval.settings", "")
	request(as(ann, "PATCH", path, map[string]any{"email": "new@example.test"}), "user.signin", "cho")

	// housekeeping forgets what is sealed in a request that expired, and a secret nobody read
	if _, err := e.pool.Exec(ctx, `UPDATE approval_requests SET expires_at = now() - interval '1 second' WHERE status = 'pending';
		UPDATE approval_requests SET result = 'x', closed_at = now() - interval '8 days' WHERE status = 'done'`); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteExpired(ctx, e.pool, time.Hour); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := e.pool.QueryRow(ctx, "SELECT count(*) FROM approval_requests WHERE status = 'pending' OR body IS NOT NULL OR result IS NOT NULL").Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d requests keep something sealed, %v", left, err)
	}
}

// noApproval makes every change run at once, for a test with a second administrator.
func (e *env) noApproval() {
	if _, err := e.pool.Exec(ctx, "UPDATE org_settings SET approvals_needed = 0"); err != nil {
		e.t.Fatal(err)
	}
}

// TestRequestApproversMatchCan: the approvers that a change counts in SQL are the users whom the role
// rules let approve it, whichever roles they hold and where.
func TestRequestApproversMatchCan(t *testing.T) {
	e := newEnv(t)
	e.role("approver", map[string]string{"requests.view": "all", "requests.approve": "all"})
	store.CreateProject(ctx, e.pool, "web")
	store.CreateProject(ctx, e.pool, "other")
	in := func(role, project string) store.Assignment { return store.Assignment{Role: role, Project: project} }
	me := e.user("me", global("admin"))
	var us []store.User
	for i, as := range [][]store.Assignment{
		{}, {global("viewer")}, {global("approver")}, {global("admin")}, {in("approver", "web")}, {in("approver", "other")},
		{global("approver"), in("viewer", "web")}, {global("viewer"), in("approver", "web")}, {in("viewer", "web"), in("approver", "web")},
		{global("viewer"), global("approver"), in("viewer", "other"), in("approver", "other")},
	} {
		u, err := store.UserByID(ctx, e.pool, e.user(fmt.Sprint("u", i), as...).ID) // with its roles
		if err != nil {
			t.Fatal(err)
		}
		us = append(us, u)
	}
	matrix, err := rbac.LoadMatrix(ctx, e.pool)
	if err != nil {
		t.Fatal(err)
	}
	want := 0
	for _, u := range us {
		if matrix.Principal(u).Can(rbac.RequestsApprove, "") {
			want++
		}
	}
	if got, err := store.OtherRequestApprovers(ctx, e.pool, me.ID); err != nil || got != want || want != 4 {
		t.Errorf("%d approvers, want %d: %v", got, want, err)
	}
}

// TestApprovalWithProjectRoles: with roles in a project alone, a user follows and withdraws their own
// requests, and neither sees, decides nor counts for those of others, not even as Admin there.
func TestApprovalWithProjectRoles(t *testing.T) {
	e := newEnv(t)
	var env [3]int64
	p, err := store.CreateProject(ctx, e.pool, "web")
	if err != nil {
		t.Fatal(err)
	}
	for i := range env {
		if err := e.pool.QueryRow(ctx, "INSERT INTO environments (project_id, name) VALUES ($1, $2) RETURNING id", p.ID, fmt.Sprint("env", i)).Scan(&env[i]); err != nil {
			t.Fatal(err)
		}
	}
	e.role("cleaner", map[string]string{"environments.view": "all", "environments.delete": "all"})
	ann := e.user("ann", global("admin"))
	dev := e.user("dev", store.Assignment{Role: "cleaner", Project: "web"})
	lead := e.user("lead", store.Assignment{Role: "admin", Project: "web"})
	if err := store.SetApprovalSettings(ctx, e.pool, 1, []string{"environment.delete"}, ann.ID); err != nil {
		t.Fatal(err)
	}
	as := func(u store.User, method, path string, body any) resp {
		e.t.Helper()
		return e.do(req{method: method, path: path, body: body, cookie: e.session(u), csrf: true})
	}
	request := func(u store.User, id int64) string {
		t.Helper()
		m := as(u, "DELETE", "/api/environments/"+itoa(id), nil).want(http.StatusAccepted).json()["approvalRequest"].(map[string]any)
		if m["project"] != "web" || m["minApprovals"] != 1.0 {
			t.Fatalf("request %v", m)
		}
		return "/api/approval-requests/" + itoa(int64(m["id"].(float64)))
	}
	sees := func(u store.User, want ...string) {
		t.Helper()
		got := []string{}
		for _, x := range as(u, "GET", "/api/approval-requests", nil).want(http.StatusOK).json()["items"].([]any) {
			m := x.(map[string]any)
			got = append(got, m["requestedBy"].(string))
			if u.ID != ann.ID && m["canApprove"] != false {
				t.Errorf("%s can approve %v", u.Username, m)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s sees requests of %v, want %v", u.Username, got, want)
		}
	}

	// the Admin of the project is no approver, so the only global one changes it at once
	as(ann, "DELETE", "/api/environments/"+itoa(env[0]), nil).want(http.StatusNoContent)

	bob := e.user("bob", global("admin"))
	own, other := request(dev, env[1]), request(bob, env[2])
	sees(ann, "bob", "dev")
	sees(dev, "dev")
	sees(lead)
	for _, u := range []store.User{dev, lead} {
		for _, action := range []string{"/approve", "/reject"} {
			as(u, "POST", other+action, map[string]string{"comment": "x"}).want(http.StatusForbidden)
		}
		as(u, "POST", other+"/cancel", nil).want(http.StatusNotFound)
		as(u, "POST", other+"/secret", nil).want(http.StatusNotFound)
		as(u, "GET", "/api/approval-requests/settings", nil).want(http.StatusOK)
	}
	as(lead, "POST", own+"/approve", map[string]string{}).want(http.StatusForbidden)
	if m := as(dev, "POST", own+"/cancel", nil).want(http.StatusOK).json(); m["status"] != "canceled" {
		t.Fatalf("withdrawn: %v", m)
	}
	if !e.exists("environments", env[1]) || !e.exists("environments", env[2]) {
		t.Fatal("a request deleted the environment")
	}
}
