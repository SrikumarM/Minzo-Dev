// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"testing"

	"github.com/batikair/pipelines/internal/server/store"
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
		map[string]any{"username": "a", "roles": []map[string]any{{"role": "viewer", "project": nil}, {"role": "developer", "project": nil}}},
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
	before := len(e.audits(""))
	patch(map[string]any{"roles": []map[string]any{{"role": "viewer", "project": nil}, {"role": "release_manager", "project": "platform"}}}).
		want(http.StatusOK)
	patch(map[string]any{}).want(http.StatusOK)
	if after := len(e.audits("")); after != before {
		t.Fatalf("a no-op change wrote %d rows", after-before)
	}
	r := patch(map[string]any{"displayName": "R. Lee", "email": "rm.lee@example.internal"}).want(http.StatusOK)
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
	if len(tok) < 40 || tok[:4] != "cit_" {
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
	get("?targetId=1").want(http.StatusBadRequest)
	get("?since=yesterday").want(http.StatusBadRequest)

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
