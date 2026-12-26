// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"net/http"
	"testing"

	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// TestDeniedMutation covers AE7.
func TestDeniedMutation(t *testing.T) {
	e := newEnv(t)
	dev := e.user("dev.tan", global("developer"))
	r := e.do(req{method: "POST", path: "/api/users", cookie: e.session(dev), csrf: true, body: map[string]string{"username": "x"}})
	r.want(http.StatusForbidden)
	if msg := r.json()["error"].(map[string]any)["message"]; msg != "missing permission users.create" {
		t.Fatalf("message %v", msg)
	}
	denied := e.audits("access.denied")
	if len(denied) != 1 || denied[0].Data["permission"] != "users.create" || denied[0].Data["route"] != "/api/users" ||
		denied[0].ActorID != dev.ID {
		t.Fatalf("access.denied rows %+v", denied)
	}
	if len(e.audits("user.create")) != 0 {
		t.Fatal("a user.create row was written")
	}
	// A refused read writes nothing.
	e.do(req{method: "GET", path: "/api/users", bearer: e.token(e.user("nobody"))}).want(http.StatusForbidden)
	if len(e.audits("access.denied")) != 1 {
		t.Fatal("a refused read was audited")
	}
}

func TestCreateUser(t *testing.T) {
	e := newEnv(t)
	admin := e.user("admin", global("admin"))
	c := e.session(admin)
	post := func(body any) resp {
		return e.do(req{method: "POST", path: "/api/users", cookie: c, csrf: true, body: body})
	}
	r := post(map[string]any{"username": "Dev.Tan", "email": "dev.tan@example.internal", "displayName": "D. Tan",
		"roles": []map[string]any{{"role": "developer", "project": nil}, {"role": "release_manager", "project": "platform"}}})
	// The project does not exist yet.
	r.want(http.StatusBadRequest)
	store.CreateProject(ctx, e.pool, "platform")
	r = post(map[string]any{"username": "Dev.Tan", "email": "dev.tan@example.internal", "displayName": "D. Tan",
		"roles": []map[string]any{{"role": "developer", "project": nil}, {"role": "release_manager", "project": "platform"}}})
	r.want(http.StatusCreated)
	body := r.json()
	if otp, _ := body["oneTimePassword"].(string); len(otp) < 12 {
		t.Fatalf("oneTimePassword %q", otp)
	}
	user := body["user"].(map[string]any)
	if user["mustChangePassword"] != true || len(user["roles"].([]any)) != 2 {
		t.Fatalf("user %v", user)
	}
	if len(e.audits("user.create")) != 1 || len(e.audits("role.assign")) != 2 {
		t.Fatal("missing user.create or role.assign rows")
	}
	if e.audits("user.create")[0].Data["oneTimePassword"] != nil {
		t.Fatal("the one-time password reached the audit log")
	}

	post(map[string]string{"username": "dev.tan"}).want(http.StatusConflict)
	if d := e.audits("access.denied"); len(d) != 1 || d[0].Data["reason"] != "conflict" {
		t.Fatalf("access.denied rows %+v", d)
	}
	for _, bad := range []any{
		map[string]string{"username": "has space"},
		map[string]string{"username": ""},
		map[string]any{"username": "a", "roles": []map[string]any{{"role": "owner", "project": nil}}},
		map[string]any{"username": "a", "roles": []map[string]any{{"role": "viewer", "project": nil}, {"role": "Viewer", "project": nil}}},
		map[string]any{"username": "a", "roles": []map[string]any{{"role": "viewer", "project": "Bad Name"}}},
		"not json",
	} {
		post(bad).want(http.StatusBadRequest)
	}
}

func TestUpdateUserRoles(t *testing.T) {
	e := newEnv(t)
	admin := e.user("admin", global("admin"))
	u := e.user("rm.lee", global("developer"))
	store.CreateProject(ctx, e.pool, "platform")
	patch := func(body any) resp {
		return e.do(req{method: "PATCH", path: "/api/users/" + itoa(u.ID), bearer: e.token(admin), body: body})
	}
	patch(map[string]any{"roles": []map[string]any{{"role": "viewer", "project": nil}, {"role": "release_manager", "project": "platform"}}}).
		want(http.StatusOK)
	if len(e.audits("role.revoke")) != 1 || len(e.audits("role.assign")) != 2 {
		t.Fatalf("revoke %v assign %v", e.audits("role.revoke"), e.audits("role.assign"))
	}
	// Several roles in one place add up; the same one twice is a mistake (ADR 0072).
	several := []map[string]any{{"role": "viewer", "project": nil}, {"role": "developer", "project": nil},
		{"role": "own", "project": "platform"}, {"role": "release_manager", "project": "platform"}}
	r := patch(map[string]any{"roles": several}).want(http.StatusOK)
	if got := r.json()["roles"].([]any); len(got) != 4 || len(e.audits("role.revoke")) != 1 || len(e.audits("role.assign")) != 4 {
		t.Fatalf("roles %v", got)
	}
	patch(map[string]any{"roles": append(several, map[string]any{"role": "OWN", "project": "Platform"})}).want(http.StatusBadRequest)
	patch(map[string]any{"roles": several[:1]}).want(http.StatusOK)
	patch(map[string]any{"roles": append(several[:1:1], several[3])}).want(http.StatusOK)
	before := len(e.audits(""))
	patch(map[string]any{"roles": []map[string]any{{"role": "viewer", "project": nil}, {"role": "release_manager", "project": "platform"}}}).
		want(http.StatusOK)
	patch(map[string]any{}).want(http.StatusOK)
	if after := len(e.audits("")); after != before {
		t.Fatalf("a no-op change wrote %d rows", after-before)
	}
	// A new email needs a browser session, as a password reset does.
	patch(map[string]any{"email": "rm.lee@example.internal"}).want(http.StatusForbidden)
	r = e.do(req{method: "PATCH", path: "/api/users/" + itoa(u.ID), cookie: e.session(admin), csrf: true,
		body: map[string]any{"displayName": "R. Lee", "email": "rm.lee@example.internal"}}).want(http.StatusOK)
	if r.json()["displayName"] != "R. Lee" || len(e.audits("user.update")) != 1 {
		t.Fatalf("update %s", r.Body.String())
	}
	r = patch(map[string]any{"roles": []any{}}).want(http.StatusOK)
	if len(r.json()["roles"].([]any)) != 0 {
		t.Fatal("roles not removed")
	}
	e.do(req{method: "PATCH", path: "/api/users/9999", bearer: e.token(admin), body: map[string]any{}}).want(http.StatusNotFound)
	e.do(req{method: "GET", path: "/api/users/abc", bearer: e.token(admin)}).want(http.StatusNotFound)
}

// TestEndedSessionActsOnNoAccount: a create, an edit or a reset that was in flight when the caller's
// own session ended changes nothing and hands out no one-time password.
func TestEndedSessionActsOnNoAccount(t *testing.T) {
	e := newEnv(t)
	admin, u := e.user("admin", global("admin")), e.user("lee")
	for _, r := range []req{
		{method: "POST", path: "/api/users", body: map[string]string{"username": "new"}},
		{method: "PATCH", path: "/api/users/" + itoa(u.ID), body: map[string]string{"displayName": "X"}},
		{method: "POST", path: "/api/users/" + itoa(u.ID) + "/password-reset"},
	} {
		r.cookie, r.csrf = e.session(admin), true
		tx, err := e.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.LockUser(ctx, tx, admin.ID); err != nil {
			t.Fatal(err)
		}
		done := make(chan resp, 1)
		go func() { done <- e.do(r) }()
		for waiting := 0; waiting == 0 && len(done) == 0; {
			if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
				WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := tx.Exec(ctx, "DELETE FROM sessions WHERE user_id = $1", admin.ID); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if got := <-done; got.Code != http.StatusUnauthorized {
			t.Errorf("%s %s: %d %s", r.method, r.path, got.Code, got.Body.String())
		}
	}
	if us, err := store.ListUsers(ctx, e.pool, nil, 0, 10); err != nil || len(us) != 2 || us[1].DisplayName != "" || us[1].MustChangePassword {
		t.Fatalf("%+v %v", us, err)
	}
}

func TestProjects(t *testing.T) {
	e := newEnv(t)
	admin := e.user("admin", global("admin"))
	tok := e.token(admin)
	post := func(name string) resp {
		return e.do(req{method: "POST", path: "/api/projects", bearer: tok, body: map[string]string{"name": name}})
	}
	post("platform").want(http.StatusCreated)
	post("payments").want(http.StatusCreated)
	post("platform").want(http.StatusConflict)
	post("Platform").want(http.StatusConflict) // names ignore case
	post("bad name").want(http.StatusBadRequest)
	if len(e.audits("project.create")) != 2 {
		t.Fatal("project.create rows")
	}

	names := func(u store.User) []string {
		r := e.do(req{method: "GET", path: "/api/projects", bearer: e.token(u)}).want(http.StatusOK)
		var out []string
		for _, p := range r.json()["items"].([]any) {
			out = append(out, p.(map[string]any)["name"].(string))
		}
		return out
	}
	if got := names(admin); len(got) != 2 {
		t.Errorf("admin sees %v", got)
	}
	if got := names(e.user("pay.dev", store.Assignment{Role: "developer", Project: "payments"})); len(got) != 1 || got[0] != "payments" {
		t.Errorf("payments developer sees %v", got)
	}
	if got := names(e.user("nobody")); len(got) != 0 {
		t.Errorf("user without roles sees %v", got)
	}
}

func TestRolesList(t *testing.T) {
	e := newEnv(t)
	r := e.do(req{method: "GET", path: "/api/roles", bearer: e.token(e.user("nobody"))}).want(http.StatusOK)
	items := r.json()["items"].([]any)
	if len(items) != 6 || items[0].(map[string]any)["id"] != "admin" {
		t.Fatalf("roles %v", items)
	}
}

func TestTokens(t *testing.T) {
	e := newEnv(t)
	admin := e.user("admin", global("admin"))
	u := e.user("dev.tan")
	c := e.session(u)
	create := func(body any) resp {
		return e.do(req{method: "POST", path: "/api/me/tokens", cookie: c, csrf: true, body: body})
	}
	r := create(map[string]any{"name": "deploy"}).want(http.StatusCreated)
	tok := r.json()["token"].(string)
	id := int64(r.json()["id"].(float64))
	if len(tok) < 40 || tok[:4] != "mzt_" {
		t.Fatalf("token %q", tok)
	}
	if e.audits("apitoken.create")[0].Data["token"] != nil {
		t.Fatal("the token value reached the audit log")
	}
	e.do(req{method: "GET", path: "/api/me", bearer: tok}).want(http.StatusOK)
	list := e.do(req{method: "GET", path: "/api/me/tokens", bearer: tok}).want(http.StatusOK).json()["items"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["token"] != nil {
		t.Fatalf("list %v", list)
	}

	e.do(req{method: "POST", path: "/api/me/tokens", bearer: tok, body: map[string]any{"name": "again"}}).want(http.StatusForbidden)
	create(map[string]any{"name": "x", "expiresInDays": 0}).want(http.StatusBadRequest)
	create(map[string]any{"name": "x", "expiresInDays": 366}).want(http.StatusBadRequest)
	create(map[string]any{"name": ""}).want(http.StatusBadRequest)

	// Another user's token is not found; the owner revokes theirs.
	other := e.user("ops.wong")
	e.do(req{method: "DELETE", path: "/api/me/tokens/" + itoa(id), bearer: e.token(other)}).want(http.StatusNotFound)
	e.do(req{method: "DELETE", path: "/api/me/tokens/" + itoa(id), cookie: c, csrf: true}).want(http.StatusNoContent)
	e.do(req{method: "GET", path: "/api/me", bearer: tok}).want(http.StatusUnauthorized)

	// An admin lists and revokes any user's tokens.
	tok2 := e.token(u)
	at := e.token(admin)
	list = e.do(req{method: "GET", path: "/api/users/" + itoa(u.ID) + "/tokens", bearer: at}).want(http.StatusOK).json()["items"].([]any)
	if len(list) != 1 {
		t.Fatalf("admin list %v", list)
	}
	id2 := int64(list[0].(map[string]any)["id"].(float64))
	e.do(req{method: "DELETE", path: "/api/users/" + itoa(u.ID) + "/tokens/" + itoa(id2), bearer: at}).want(http.StatusNoContent)
	e.do(req{method: "GET", path: "/api/me", bearer: tok2}).want(http.StatusUnauthorized)
	e.do(req{method: "GET", path: "/api/users/9999/tokens", bearer: at}).want(http.StatusNotFound)
	if len(e.audits("apitoken.revoke")) != 2 {
		t.Fatal("apitoken.revoke rows")
	}
}

func TestAuditList(t *testing.T) {
	e := newEnv(t)
	admin := e.user("admin", global("admin"))
	viewer := e.user("viewer", global("viewer"))
	for _, n := range []string{"a", "b", "c"} {
		e.do(req{method: "POST", path: "/api/projects", bearer: e.token(admin), body: map[string]string{"name": n}}).want(http.StatusCreated)
	}
	get := func(q string) resp { return e.do(req{method: "GET", path: "/api/audit" + q, bearer: e.token(viewer)}) }
	items := func(r resp) []any { return r.json()["items"].([]any) }

	all := items(get("").want(http.StatusOK))
	if len(all) != 3 || all[0].(map[string]any)["data"].(map[string]any)["name"] != "c" || all[0].(map[string]any)["actor"] != "admin" {
		t.Fatalf("all %v", all)
	}
	p1 := get("?limit=2").want(http.StatusOK).json()
	if len(p1["items"].([]any)) != 2 || p1["nextCursor"] == nil {
		t.Fatalf("page 1 %v", p1)
	}
	p2 := get("?limit=2&cursor=" + p1["nextCursor"].(string)).want(http.StatusOK).json()
	if len(p2["items"].([]any)) != 1 || p2["nextCursor"] != nil {
		t.Fatalf("page 2 %v", p2)
	}
	if n := len(items(get("?action=project.create&actor=ADMIN&targetType=project&since=2000-01-01T00:00:00Z").want(http.StatusOK))); n != 3 {
		t.Fatalf("filtered %d", n)
	}
	if n := len(items(get("?until=2000-01-01T00:00:00Z").want(http.StatusOK))); n != 0 {
		t.Fatalf("until %d", n)
	}
	get("?limit=500").want(http.StatusOK)
	get("?limit=0").want(http.StatusBadRequest)
	get("?cursor=garbage").want(http.StatusBadRequest)
	// targetId filters independently of targetType and matches a substring (no guard any more).
	if n := len(items(get("?targetId=1").want(http.StatusOK))); n != 1 {
		t.Fatalf("targetId=1 %d, want 1", n)
	}
	get("?since=yesterday").want(http.StatusBadRequest)

	// Numbered pages: the auditPage body (total, page, anchor), the q search, and ?row opening the
	// page that holds a row. Oldest-first, "a" is the last row, so with two per page it is on page 2.
	pg := get("?page=1&limit=2").want(http.StatusOK).json()
	if len(pg["items"].([]any)) != 2 || pg["total"].(float64) != 3 || pg["page"].(float64) != 1 || pg["anchor"].(float64) == 0 {
		t.Fatalf("page body %v", pg)
	}
	if n := len(items(get("?page=2&limit=2").want(http.StatusOK))); n != 1 {
		t.Fatalf("page 2 count %d, want 1", n)
	}
	if n := len(items(get("?page=1&limit=10&q=project").want(http.StatusOK))); n != 3 {
		t.Fatalf("q search %d, want 3", n)
	}
	aID := int64(all[2].(map[string]any)["id"].(float64))
	if p := get(fmt.Sprintf("?row=%d&limit=2", aID)).want(http.StatusOK).json()["page"].(float64); p != 2 {
		t.Fatalf("row page = %v, want 2", p)
	}
	get("?page=-1").want(http.StatusBadRequest)

	projectOnly := e.user("pay.admin", store.Assignment{Role: "admin", Project: "a"})
	e.do(req{method: "GET", path: "/api/audit", bearer: e.token(projectOnly)}).want(http.StatusForbidden)
}

func TestListLimitClamp(t *testing.T) {
	e := newEnv(t)
	admin := e.user("admin", global("admin"))
	e.pool.Exec(ctx, "INSERT INTO users (username, password_hash) SELECT 'u' || g, 'x' FROM generate_series(1, 205) g")
	r := e.do(req{method: "GET", path: "/api/users?limit=500", bearer: e.token(admin)}).want(http.StatusOK)
	if n := len(r.json()["items"].([]any)); n != 200 {
		t.Fatalf("%d items, want 200", n)
	}
	if n := len(e.do(req{method: "GET", path: "/api/users", bearer: e.token(admin)}).json()["items"].([]any)); n != 50 {
		t.Fatalf("default page %d items, want 50", n)
	}
}

// TestSelfDelete: a global Admin may delete their own account while another remains, the first account
// never, and another admin may delete the first one.
func TestSelfDelete(t *testing.T) {
	e := newEnv(t)
	e.noApproval()
	first, second, third := e.user("first", global("admin")), e.user("second", global("admin")), e.user("third", global("admin"))
	del := func(as, u store.User) resp {
		return e.do(req{method: "DELETE", path: "/api/users/" + itoa(u.ID), cookie: e.session(as), csrf: true, body: map[string]string{"confirm": u.Username}})
	}
	if del(first, first).want(http.StatusConflict).code() != "own_account" {
		t.Fatal("the first account deleted itself")
	}
	del(second, first).want(http.StatusNoContent)
	ck := e.session(second)
	del(second, second).want(http.StatusNoContent)
	e.do(req{method: "GET", path: "/api/me", cookie: ck}).want(http.StatusUnauthorized)
	if a := e.audits("user.delete"); len(a) != 2 || a[1].ActorID != second.ID {
		t.Fatalf("user.delete rows %+v", a)
	}
	if del(third, third).want(http.StatusConflict).code() != "last_admin" {
		t.Fatal("the last Admin deleted themselves")
	}
	list := e.do(req{method: "GET", path: "/api/users", cookie: e.session(third)}).want(http.StatusOK).json()["items"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["initial"] != false {
		t.Fatalf("users %v", list)
	}
}

// TestDeleteUser covers ADR 0052: a delete confirms the username, keeps the row and its history,
// ends the credentials, writes user.delete, and refuses yourself, a caller without users.disable
// and the last enabled global Admin.
func TestDeleteUser(t *testing.T) {
	e := newEnv(t)
	admin := e.user("admin", global("admin"))
	ck := e.session(admin)
	gone := e.user("gone.lee", global("developer"))
	tok := e.token(gone)
	path := "/api/users/" + itoa(gone.ID)
	del := func(cookie, p, confirm string) resp {
		return e.do(req{method: "DELETE", path: p, cookie: cookie, csrf: true, body: map[string]string{"confirm": confirm}})
	}

	if del(ck, path, "gone").want(http.StatusBadRequest).code() != "confirm_mismatch" {
		t.Fatal("a wrong confirm was not refused")
	}
	if del(ck, "/api/users/"+itoa(admin.ID), "admin").want(http.StatusConflict).code() != "own_account" {
		t.Fatal("deleting yourself was not refused")
	}
	dev := e.user("dev.tan", global("developer"))
	del(e.session(dev), path, "gone.lee").want(http.StatusForbidden)

	// a user that history names is kept; one that nothing names is removed (store.TestDeleteUserFreesName)
	if err := store.Audit(ctx, e.pool, store.Event{ActorID: gone.ID, Action: "x", TargetType: "user", TargetID: "1"}); err != nil {
		t.Fatal(err)
	}
	del(ck, path, "gone.lee").want(http.StatusNoContent)
	var deleted bool
	if err := e.pool.QueryRow(ctx, "SELECT deleted_at IS NOT NULL AND disabled AND email = '' FROM users WHERE id = $1", gone.ID).Scan(&deleted); err != nil || !deleted {
		t.Fatalf("row not kept as deleted: %v %v", deleted, err)
	}
	e.do(req{method: "GET", path: "/api/me", bearer: tok}).want(http.StatusUnauthorized)
	e.do(req{method: "GET", path: path, cookie: ck}).want(http.StatusNotFound)
	del(ck, path, "gone.lee").want(http.StatusNotFound)
	list := e.do(req{method: "GET", path: "/api/users", cookie: ck}).want(http.StatusOK).json()["items"].([]any)
	for _, u := range list {
		if u.(map[string]any)["username"] == "gone.lee" {
			t.Fatal("a deleted user is listed")
		}
	}
	if a := e.audits("user.delete"); len(a) != 1 || a[0].Data["username"] != "gone.lee" || a[0].ActorID != admin.ID {
		t.Fatalf("user.delete rows %+v", a)
	}
	// the username is free for somebody else
	again := e.do(req{method: "POST", path: "/api/users", cookie: ck, csrf: true, body: map[string]string{"username": "gone.lee"}}).want(http.StatusCreated).json()
	if id := int64(again["user"].(map[string]any)["id"].(float64)); id == gone.ID {
		t.Fatal("the new user took over the deleted account")
	}

	// A caller who holds every grant but is no Admin cannot delete the last enabled global Admin.
	all := map[string]string{}
	for _, p := range rbac.Catalogue {
		all[string(p.ID)] = "all"
	}
	e.role("super", all)
	super := e.user("super", global("super"))
	if del(e.session(super), "/api/users/"+itoa(admin.ID), "admin").want(http.StatusConflict).code() != "last_admin" {
		t.Fatal("the last Admin was deleted")
	}
	if u, err := store.UserByID(ctx, e.pool, admin.ID); err != nil || len(u.Roles) != 1 {
		t.Fatalf("admin changed: %+v %v", u, err)
	}
}

// TestUserListMFA: the user list carries the enrolment date and the recovery codes left.
func TestUserListMFA(t *testing.T) {
	e := newEnv(t)
	admin := e.user("admin", global("admin"))
	lee := e.user("lee")
	if _, err := e.pool.Exec(ctx, "INSERT INTO user_mfa (user_id, secret, confirmed_at) VALUES ($1, $2, now())", lee.ID, []byte{0}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, "INSERT INTO user_mfa_recovery (user_id, code_hash) VALUES ($1, $2), ($1, $3)", lee.ID, []byte{1}, []byte{2}); err != nil {
		t.Fatal(err)
	}
	for _, it := range e.do(req{method: "GET", path: "/api/users", cookie: e.session(admin)}).want(http.StatusOK).json()["items"].([]any) {
		u := it.(map[string]any)
		switch u["username"] {
		case "lee":
			if u["mfaEnrolledAt"] == nil || u["recoveryCodesLeft"] != 2.0 {
				t.Fatalf("lee %+v", u)
			}
		case "admin":
			if _, ok := u["mfaEnrolledAt"]; ok {
				t.Fatalf("admin %+v", u)
			}
		}
	}
}

// TestUserListLogins: an administrator of accounts sees when, how and whether each user is signed in;
// a caller with users.view alone sees none of it.
func TestUserListLogins(t *testing.T) {
	e := newSSOEnv(t)
	viewer := e.user("viewer", global("viewer"))
	e.user("never")
	r, local := e.login("viewer", password("viewer"), "192.0.2.1")
	r.want(http.StatusOK)
	e.idp.SetUser(map[string]any{"sub": "u-9", "email": "ben@corp.example", "email_verified": true, "preferred_username": "ben"})
	if _, c := e.signIn("/", nil); c == "" {
		t.Fatal("single sign-on failed")
	}
	list := func(cookie string) map[string]map[string]any {
		t.Helper()
		out := map[string]map[string]any{}
		for _, it := range e.do(req{method: "GET", path: "/api/users", cookie: cookie}).want(http.StatusOK).json()["items"].([]any) {
			u := it.(map[string]any)
			out[u["username"].(string)] = u
		}
		return out
	}
	admin := e.session(e.admin)
	us := list(admin)
	for name, via := range map[string]any{"viewer": "password", "ben": "oidc", "never": nil} {
		u := us[name]
		if u == nil || u["lastLoginVia"] != via || u["online"] != (via != nil) || (u["lastLoginAt"] != nil) != (via != nil) {
			t.Errorf("%s: %v", name, u)
		}
	}
	for name, u := range list(local) {
		for _, k := range []string{"lastLoginAt", "lastLoginVia", "online", "localLogin", "ssoLogin", "mustChangePassword", "mfaEnabled"} {
			if _, ok := u[k]; ok && (name != "viewer" || k == "online") {
				t.Errorf("a viewer reads %s of %s", k, name)
			}
		}
	}

	// Offline after five quiet minutes; the last login stays.
	e.pool.Exec(ctx, "UPDATE sessions SET last_seen_at = now() - interval '6 minutes' WHERE user_id = $1", viewer.ID)
	if u := list(admin)["viewer"]; u["online"] != false || u["lastLoginAt"] == nil {
		t.Errorf("a quiet user: %v", u)
	}
}
