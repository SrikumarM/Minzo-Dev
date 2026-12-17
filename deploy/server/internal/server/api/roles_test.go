// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"minzo.dev/minzo/internal/server/store"
)

// roleMatrixRows are the matrix rows of roleRoutes; matrixRows appends them (plan KTD3).
func roleMatrixRows() []matrixRow {
	return []matrixRow{
		{"POST", "/api/roles", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/roles", map[string]any{"id": "r" + f.next(), "name": "R", "grants": map[string]string{}}
		}},
		{"PATCH", "/api/roles/{id}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			id := "r" + f.next()
			f.e.role(id, nil)
			return "/api/roles/" + id, map[string]any{"description": "changed"}
		}},
		{"DELETE", "/api/roles/{id}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			id := "r" + f.next()
			f.e.role(id, nil)
			return "/api/roles/" + id, nil
		}},
		{"POST", "/api/users/{id}/disable", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/users/" + itoa(f.e.user("d"+f.next()).ID) + "/disable", nil
		}},
		{"POST", "/api/users/{id}/enable", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/users/" + itoa(f.e.user("d"+f.next()).ID) + "/enable", nil
		}},
	}
}

// role creates role id with grants (permission to scope) in the database, the way another replica
// would, and bumps rbac_state so the next request sees it.
func (e *env) role(id string, grants map[string]string) {
	e.t.Helper()
	if _, err := e.pool.Exec(ctx, "INSERT INTO roles (id, name) VALUES ($1, $1)", id); err != nil {
		e.t.Fatal(err)
	}
	for p, s := range grants {
		if _, err := e.pool.Exec(ctx, "INSERT INTO role_grants (role_id, permission, scope) VALUES ($1, $2, $3)", id, p, s); err != nil {
			e.t.Fatal(err)
		}
	}
	if _, err := e.pool.Exec(ctx, "UPDATE rbac_state SET version = version + 1"); err != nil {
		e.t.Fatal(err)
	}
}

// message returns the message of an error body.
func (r resp) message() string {
	e, _ := r.json()["error"].(map[string]any)
	s, _ := e["message"].(string)
	return s
}

// webEffective returns the caller's effective grants in project web, from GET /api/me.
func (e *env) webEffective(u store.User) map[string]any {
	e.t.Helper()
	eff := e.do(req{method: "GET", path: "/api/me", bearer: e.token(u)}).want(http.StatusOK).json()["effective"].(map[string]any)
	web, _ := eff["projects"].(map[string]any)["web"].(map[string]any)
	return web
}

// TestRoleClone covers F1 and R25: a clone of Own without runs.stage.start, assigned in web,
// changes the contractor's next request.
func TestRoleClone(t *testing.T) {
	e := newEnv(t)
	admin := e.token(e.user("admin", global("admin")))
	contractor := e.user("contractor", store.Assignment{Role: "own", Project: "web"})
	if got := e.webEffective(contractor)["runs.stage.start"]; got != "own" {
		t.Fatalf("runs.stage.start as Own: %v", got)
	}

	var grants map[string]any
	for _, r := range e.do(req{method: "GET", path: "/api/roles", bearer: admin}).want(http.StatusOK).json()["items"].([]any) {
		if r := r.(map[string]any); r["id"] == "own" {
			grants = r["grants"].(map[string]any)
		}
	}
	if grants["runs.view"] != "own" || grants["pipelines.create"] != "all" {
		t.Fatalf("own grants %v", grants)
	}
	delete(grants, "runs.stage.start")
	e.do(req{method: "POST", path: "/api/roles", bearer: admin, body: map[string]any{"id": "contractor", "name": "Contractor",
		"description": "Own without manual stages", "grants": grants}}).want(http.StatusCreated)
	e.do(req{method: "PATCH", path: "/api/users/" + itoa(contractor.ID), bearer: admin,
		body: map[string]any{"roles": []map[string]any{{"role": "contractor", "project": "web"}}}}).want(http.StatusOK)

	web := e.webEffective(contractor)
	if web["runs.stage.start"] != nil || web["runs.view"] != "own" || web["pipelines.create"] != "all" {
		t.Fatalf("contractor in web %v", web)
	}
	if c := e.audits("role.create"); len(c) != 1 || c[0].TargetID != "contractor" || c[0].Data["grants"].(map[string]any)["runs.view"] != "own" {
		t.Fatalf("role.create rows %+v", c)
	}
}

// TestEscalation covers AE4 and the no-escalation rule of R27 for roles, assignments, password
// resets and disables (ADR 0022, Guards).
func TestEscalation(t *testing.T) {
	e := newEnv(t)
	e.role("useradmin", map[string]string{"users.view": "all", "users.edit": "all", "users.disable": "all",
		"users.resetpassword": "all", "roles.view": "all", "roles.create": "all", "runs.view": "own"})
	e.role("approver", map[string]string{"approvals.decide": "all"})
	lee := e.user("lee", global("useradmin"))
	dev := e.user("dev.tan")
	admin := e.user("admin", global("admin"))
	tok, c := e.token(lee), e.session(lee)
	escalation := func(r resp, missing string) {
		t.Helper()
		r.want(http.StatusForbidden)
		if r.code() != "escalation" || !strings.Contains(r.message(), missing) {
			t.Fatalf("refusal %s, want escalation naming %s", r.Body.String(), missing)
		}
	}

	// AE4: assigning a role that grants approvals.decide, which lee lacks.
	r := e.do(req{method: "PATCH", path: "/api/users/" + itoa(dev.ID), bearer: tok,
		body: map[string]any{"roles": []map[string]any{{"role": "approver", "project": nil}}}})
	escalation(r, "approvals.decide")
	if r.message() != "you do not hold approvals.decide" {
		t.Errorf("message %q", r.message())
	}
	// Nor next to a role lee does cover.
	e.role("looker", map[string]string{"users.view": "all"})
	escalation(e.do(req{method: "PATCH", path: "/api/users/" + itoa(dev.ID), bearer: tok,
		body: map[string]any{"roles": []map[string]any{{"role": "looker", "project": nil}, {"role": "approver", "project": nil}}}}), "approvals.decide")
	if u, _ := store.UserByID(ctx, e.pool, dev.ID); len(u.Roles) != 0 {
		t.Fatalf("dev.tan roles %v", u.Roles)
	}

	// runs.view is held at Own only, so a role cannot grant it at All.
	escalation(e.do(req{method: "POST", path: "/api/roles", bearer: tok, body: map[string]any{"id": "wide", "name": "Wide",
		"grants": map[string]string{"runs.view": "all"}}}), "runs.view")
	e.do(req{method: "POST", path: "/api/roles", bearer: tok, body: map[string]any{"id": "narrow", "name": "Narrow",
		"grants": map[string]string{"runs.view": "own"}}}).want(http.StatusCreated)

	// Removing an Admin's assignment, resetting an Admin's password or disabling an Admin needs
	// Admin's grants.
	escalation(e.do(req{method: "PATCH", path: "/api/users/" + itoa(admin.ID), bearer: tok, body: map[string]any{"roles": []any{}}}),
		"approvals.decide")
	escalation(e.do(req{method: "POST", path: "/api/users/" + itoa(admin.ID) + "/password-reset", cookie: c, csrf: true}), "approvals.decide")
	escalation(e.do(req{method: "POST", path: "/api/users/" + itoa(admin.ID) + "/disable", bearer: tok}), "approvals.decide")
	if u, _ := store.UserByID(ctx, e.pool, admin.ID); len(u.Roles) != 1 || u.Disabled {
		t.Fatalf("admin changed: %+v", u)
	}
	// A user whose grants lee holds can be reset and disabled.
	e.do(req{method: "POST", path: "/api/users/" + itoa(dev.ID) + "/password-reset", cookie: c, csrf: true}).want(http.StatusOK)
	e.do(req{method: "POST", path: "/api/users/" + itoa(dev.ID) + "/disable", bearer: tok}).want(http.StatusOK)

	n := 0
	for _, d := range e.audits("access.denied") {
		if d.Data["reason"] == "escalation" {
			n++
		}
	}
	if n != 6 {
		t.Errorf("%d access.denied rows for escalation, want 6", n)
	}
}

// TestSelfAssignment covers R27's last sentence: without Admin, a user cannot change their own
// assignments, even ones their grants cover.
func TestSelfAssignment(t *testing.T) {
	e := newEnv(t)
	e.role("useradmin", map[string]string{"users.view": "all", "users.edit": "all"})
	lee := e.user("lee", global("useradmin"))
	tok := e.token(lee)
	patch := func(body any) resp {
		return e.do(req{method: "PATCH", path: "/api/users/" + itoa(lee.ID), bearer: tok, body: body})
	}
	patch(map[string]any{"roles": []any{}}).want(http.StatusForbidden)
	if d := e.audits("access.denied"); len(d) != 1 || d[0].Data["reason"] != "self_assignment" {
		t.Fatalf("access.denied rows %+v", d)
	}
	if u, _ := store.UserByID(ctx, e.pool, lee.ID); len(u.Roles) != 1 {
		t.Fatalf("roles %v", u.Roles)
	}
	// The same assignments, and the profile, are not an assignment change.
	patch(map[string]any{"displayName": "Lee", "roles": []map[string]any{{"role": "useradmin", "project": nil}}}).want(http.StatusOK)

	// An Admin changes their own assignments.
	e.noApproval()
	admin := e.user("admin", global("admin"))
	e.user("admin2", global("admin"))
	e.do(req{method: "PATCH", path: "/api/users/" + itoa(admin.ID), bearer: e.token(admin),
		body: map[string]any{"roles": []map[string]any{{"role": "viewer", "project": nil}}}}).want(http.StatusOK)
}

// TestApproverRole covers R27's approver rule: without Admin, a user administrator who covers an
// approver role's grants still cannot create a user with that role, nor reset the password of or
// disable one who holds it, unless they hold the role there themselves.
func TestApproverRole(t *testing.T) {
	e := newEnv(t)
	e.role("approver", map[string]string{"approvals.view": "all", "approvals.decide": "all"})
	e.role("useradmin", map[string]string{"users.view": "all", "users.create": "all", "users.edit": "all", "users.disable": "all",
		"users.resetpassword": "all", "approvals.view": "all", "approvals.decide": "all"})
	adminUser := e.user("admin", global("admin"))
	admin := e.token(adminUser)
	store.CreateProject(ctx, e.pool, "platform")
	env, err := store.CreateEnvironment(ctx, e.pool, "platform", "production")
	if err != nil {
		t.Fatal(err)
	}
	e.do(req{method: "POST", path: "/api/environments/" + itoa(env.ID) + "/checks", bearer: admin, body: []any{
		map[string]any{"kind": "approval", "config": map[string]any{"approverRoles": []string{"approver"}}}}}).want(http.StatusOK)
	rm := e.user("rm.lee", store.Assignment{Role: "approver", Project: "platform"})
	lee := e.user("lee", global("useradmin"))
	tok, c := e.token(lee), e.session(lee)
	refused := func(r resp) {
		t.Helper()
		if r.want(http.StatusForbidden).code() != "approver_role" || !strings.Contains(r.message(), "platform/production") {
			t.Fatalf("refusal %s, want approver_role", r.Body.String())
		}
	}

	// The finding's scenario: a puppet approver whose one-time password lee would get.
	refused(e.do(req{method: "POST", path: "/api/users", cookie: c, csrf: true, body: map[string]any{"username": "puppet",
		"roles": []map[string]any{{"role": "approver", "project": "platform"}}}}))
	if _, err := store.UserByName(ctx, e.pool, "puppet"); err == nil {
		t.Fatal("puppet was created")
	}
	refused(e.do(req{method: "POST", path: "/api/users/" + itoa(rm.ID) + "/password-reset", cookie: c, csrf: true}))
	refused(e.do(req{method: "POST", path: "/api/users/" + itoa(rm.ID) + "/disable", bearer: tok}))
	if u, _ := store.UserByID(ctx, e.pool, rm.ID); u.MustChangePassword || u.Disabled {
		t.Fatalf("rm.lee changed: %+v", u)
	}
	n := 0
	for _, d := range e.audits("access.denied") {
		if d.Data["reason"] == "approver_role" {
			n++
		}
	}
	if n != 3 {
		t.Errorf("%d access.denied rows for approver_role, want 3", n)
	}

	// A holder of the role in platform may, and so may an Admin.
	holder := e.user("ng", global("useradmin"), store.Assignment{Role: "approver", Project: "platform"})
	e.do(req{method: "POST", path: "/api/users/" + itoa(rm.ID) + "/password-reset", cookie: e.session(holder), csrf: true}).want(http.StatusOK)
	e.do(req{method: "POST", path: "/api/users", cookie: e.session(adminUser), csrf: true, body: map[string]any{"username": "puppet",
		"roles": []map[string]any{{"role": "approver", "project": "platform"}}}}).want(http.StatusCreated)
}

// TestRoleEditOldGrants: a user who cannot cover a role's current grants cannot edit it, even to
// grants they hold.
func TestRoleEditOldGrants(t *testing.T) {
	e := newEnv(t)
	e.role("roleadmin", map[string]string{"roles.view": "all", "roles.edit": "all", "runs.view": "all"})
	e.role("approver", map[string]string{"runs.view": "all", "approvals.decide": "all"})
	tok := e.token(e.user("lee", global("roleadmin")))
	r := e.do(req{method: "PATCH", path: "/api/roles/approver", bearer: tok, body: map[string]any{"grants": map[string]string{"runs.view": "all"}}})
	if r.want(http.StatusForbidden).code() != "escalation" || r.message() != "you do not hold approvals.decide" {
		t.Fatalf("refusal %s", r.Body.String())
	}
	e.do(req{method: "PATCH", path: "/api/roles/approver", bearer: tok, body: map[string]any{"name": "Approver"}}).want(http.StatusForbidden)
	e.role("narrow", map[string]string{"runs.view": "own"})
	e.do(req{method: "PATCH", path: "/api/roles/narrow", bearer: tok, body: map[string]any{"grants": map[string]string{"runs.view": "all"}}}).
		want(http.StatusOK)
}

// TestLastAdmin covers AE5 and R28; the Admin's other roles do not stand in for it.
func TestLastAdmin(t *testing.T) {
	e := newEnv(t)
	admin := e.user("admin", global("admin"), global("viewer"))
	tok := e.token(admin)
	toViewer := map[string]any{"roles": []map[string]any{{"role": "viewer", "project": nil}}}
	r := e.do(req{method: "PATCH", path: "/api/users/" + itoa(admin.ID), bearer: tok, body: toViewer}).want(http.StatusConflict)
	if r.code() != "last_admin" {
		t.Fatalf("refusal %s", r.Body.String())
	}
	e.do(req{method: "POST", path: "/api/users/" + itoa(admin.ID) + "/disable", bearer: tok}).want(http.StatusConflict)
	if u, _ := store.UserByID(ctx, e.pool, admin.ID); len(u.Roles) != 2 || u.Roles[0].Role != "admin" || u.Disabled {
		t.Fatalf("admin changed: %+v", u)
	}
	if d := e.audits("access.denied"); len(d) != 2 || d[0].Data["reason"] != "last_admin" {
		t.Fatalf("access.denied rows %+v", d)
	}

	// Two admins demoting each other at once leave one.
	e.noApproval()
	admin2 := e.user("admin2", global("admin"))
	tok2 := e.token(admin2)
	codes := make([]int, 2)
	var wg sync.WaitGroup
	for i, c := range []struct {
		target store.User
		tok    string
	}{{admin2, tok}, {admin, tok2}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i] = e.do(req{method: "PATCH", path: "/api/users/" + itoa(c.target.ID), bearer: c.tok, body: toViewer}).Code
		}()
	}
	wg.Wait()
	slices.Sort(codes)
	// The second is refused as the last-admin case, or, when it is judged after the first
	// committed, because its caller is no longer an Admin.
	if codes[0] != http.StatusOK || codes[1] != http.StatusConflict && codes[1] != http.StatusForbidden {
		t.Fatalf("codes %v", codes)
	}
	if n, _ := store.CountEnabledGlobalAdmins(ctx, e.pool); n != 1 {
		t.Fatalf("%d enabled global admins", n)
	}

	// Disable and enable of anyone else.
	dev := e.user("dev.tan", global("developer"))
	var last string
	for _, a := range []string{admin.Username, admin2.Username} {
		if u, _ := store.UserByName(ctx, e.pool, a); u.Roles[0].Role == "admin" {
			last = e.token(u)
		}
	}
	r = e.do(req{method: "POST", path: "/api/users/" + itoa(dev.ID) + "/disable", bearer: last}).want(http.StatusOK)
	if r.json()["disabled"] != true {
		t.Fatalf("disable %s", r.Body.String())
	}
	e.do(req{method: "POST", path: "/api/users/" + itoa(dev.ID) + "/enable", bearer: last}).want(http.StatusOK)
	if len(e.audits("user.disable")) != 1 || len(e.audits("user.enable")) != 1 {
		t.Fatal("missing user.disable or user.enable row")
	}
}

// TestSelfDisable: a global Admin may disable their own account while another enabled global Admin
// remains, but the last one cannot (plan R28), and neither can the installation's first account.
func TestSelfDisable(t *testing.T) {
	e := newEnv(t)
	first := e.user("first", global("admin"))
	r := e.do(req{method: "POST", path: "/api/users/" + itoa(first.ID) + "/disable", bearer: e.token(first)}).want(http.StatusConflict)
	if r.code() != "own_account" {
		t.Fatalf("the first account's self-disable %s", r.Body.String())
	}
	admin := e.user("admin", global("admin"))
	admin2 := e.user("admin2", global("admin"))
	tok := e.token(admin)
	tok2 := e.token(admin2)

	// Another admin may disable the first account.
	e.do(req{method: "POST", path: "/api/users/" + itoa(first.ID) + "/disable", bearer: tok}).want(http.StatusOK)

	// With two enabled admins, admin disables their own account.
	r = e.do(req{method: "POST", path: "/api/users/" + itoa(admin.ID) + "/disable", bearer: tok}).want(http.StatusOK)
	if r.json()["disabled"] != true {
		t.Fatalf("self-disable %s", r.Body.String())
	}
	if u, _ := store.UserByID(ctx, e.pool, admin.ID); !u.Disabled {
		t.Fatalf("admin not disabled: %+v", u)
	}

	// admin2 is now the last enabled Admin: disabling self is refused.
	r = e.do(req{method: "POST", path: "/api/users/" + itoa(admin2.ID) + "/disable", bearer: tok2}).want(http.StatusConflict)
	if r.code() != "last_admin" {
		t.Fatalf("refusal %s", r.Body.String())
	}
	if u, _ := store.UserByID(ctx, e.pool, admin2.ID); u.Disabled {
		t.Fatalf("admin2 disabled: %+v", u)
	}
}

// TestRoleLocked covers R22: admin is neither editable nor deletable.
func TestRoleLocked(t *testing.T) {
	e := newEnv(t)
	tok := e.token(e.user("admin", global("admin")))
	for _, r := range []resp{
		e.do(req{method: "PATCH", path: "/api/roles/admin", bearer: tok, body: map[string]any{"name": "Root"}}),
		e.do(req{method: "DELETE", path: "/api/roles/admin", bearer: tok}),
	} {
		if r.want(http.StatusConflict).code() != "locked" {
			t.Fatalf("refusal %s", r.Body.String())
		}
	}
}

// TestRoleInUse covers AE6 and R26.
func TestRoleInUse(t *testing.T) {
	e := newEnv(t)
	tok := e.token(e.user("admin", global("admin")))
	rm := e.user("rm.lee", store.Assignment{Role: "release_manager", Project: "platform"})
	env, err := store.CreateEnvironment(ctx, e.pool, "platform", "production")
	if err != nil {
		t.Fatal(err)
	}
	checks := func(list any) {
		e.do(req{method: "POST", path: "/api/environments/" + itoa(env.ID) + "/checks", bearer: tok, body: list}).want(http.StatusOK)
	}
	checks([]any{map[string]any{"kind": "approval", "config": map[string]any{"approverRoles": []string{"release_manager"}}}})

	r := e.do(req{method: "DELETE", path: "/api/roles/release_manager", bearer: tok}).want(http.StatusConflict)
	if r.code() != "in_use" || !strings.Contains(r.message(), "platform/production") || !strings.Contains(r.message(), "rm.lee") {
		t.Fatalf("refusal %s", r.Body.String())
	}
	checks([]any{})
	e.do(req{method: "PATCH", path: "/api/users/" + itoa(rm.ID), bearer: tok, body: map[string]any{"roles": []any{}}}).want(http.StatusOK)
	e.do(req{method: "DELETE", path: "/api/roles/release_manager", bearer: tok}).want(http.StatusNoContent)
	for _, r := range e.do(req{method: "GET", path: "/api/roles", bearer: tok}).json()["items"].([]any) {
		if r.(map[string]any)["id"] == "release_manager" {
			t.Fatal("release_manager still listed")
		}
	}
	if d := e.audits("role.delete"); len(d) != 1 || d[0].TargetID != "release_manager" {
		t.Fatalf("role.delete rows %+v", d)
	}
}

// TestRoleWrites covers the id rule, R30 and R31's role.update data.
func TestRoleWrites(t *testing.T) {
	e := newEnv(t)
	tok := e.token(e.user("admin", global("admin")))
	post := func(body any) resp { return e.do(req{method: "POST", path: "/api/roles", bearer: tok, body: body}) }
	for _, bad := range []map[string]any{
		{"id": "Bad Id", "name": "Bad"},
		{"id": "", "name": "Empty"},
		{"id": "qa", "name": ""},
		{"id": "qa", "name": "QA", "grants": map[string]string{"runs.fly": "all"}},
		{"id": "qa", "name": "QA", "grants": map[string]string{"runs.view": "some"}},
		{"id": "qa", "name": "QA", "grants": map[string]string{"roles.view": "own"}}, // not ownable
	} {
		post(bad).want(http.StatusBadRequest)
	}
	post(map[string]any{"id": "viewer", "name": "Viewer"}).want(http.StatusConflict)
	r := post(map[string]any{"id": "qa", "name": "QA", "grants": map[string]string{"runs.view": "own"}}).want(http.StatusCreated)
	if r.json()["id"] != "qa" {
		t.Fatalf("create %s", r.Body.String())
	}
	e.do(req{method: "PATCH", path: "/api/roles/qa", bearer: tok, body: map[string]any{"id": "qa2"}}).want(http.StatusBadRequest)
	e.do(req{method: "PATCH", path: "/api/roles/nope", bearer: tok, body: map[string]any{"name": "x"}}).want(http.StatusNotFound)

	// R30: a check may name the role created a moment ago, not an unknown one.
	store.CreateProject(ctx, e.pool, "platform")
	env, err := store.CreateEnvironment(ctx, e.pool, "platform", "production")
	if err != nil {
		t.Fatal(err)
	}
	approval := func(role string) any {
		return []any{map[string]any{"kind": "approval", "config": map[string]any{"approverRoles": []string{role}}}}
	}
	e.do(req{method: "POST", path: "/api/environments/" + itoa(env.ID) + "/checks", bearer: tok, body: approval("qa")}).want(http.StatusOK)
	e.do(req{method: "POST", path: "/api/environments/" + itoa(env.ID) + "/checks", bearer: tok, body: approval("nope")}).
		want(http.StatusUnprocessableEntity)

	// role.update carries the old and new grants, and holders see the change on their next request.
	tester := e.user("tester", store.Assignment{Role: "qa", Project: "web"})
	if got := e.webEffective(tester)["runs.view"]; got != "own" {
		t.Fatalf("runs.view %v", got)
	}
	r = e.do(req{method: "PATCH", path: "/api/roles/qa", bearer: tok, body: map[string]any{"grants": map[string]string{"runs.view": "all"}}}).
		want(http.StatusOK)
	if r.json()["grants"].(map[string]any)["runs.view"] != "all" {
		t.Fatalf("update %s", r.Body.String())
	}
	u := e.audits("role.update")
	if len(u) != 1 || u[0].Data["old"].(map[string]any)["runs.view"] != "own" || u[0].Data["new"].(map[string]any)["runs.view"] != "all" {
		t.Fatalf("role.update rows %+v", u)
	}
	if got := e.webEffective(tester)["runs.view"]; got != "all" {
		t.Fatalf("runs.view after the update %v", got)
	}
}

// TestRolesGrants covers ADR 0022's GET /api/roles: grants and holders only with roles.view.
func TestRolesGrants(t *testing.T) {
	e := newEnv(t)
	for _, c := range []struct {
		u    store.User
		with bool
	}{{e.user("nobody"), false}, {e.user("viewer", global("viewer")), true}} {
		for _, r := range e.do(req{method: "GET", path: "/api/roles", bearer: e.token(c.u)}).want(http.StatusOK).json()["items"].([]any) {
			r := r.(map[string]any)
			_, grants := r["grants"]
			_, holders := r["holders"]
			if grants != c.with || holders != c.with || r["name"] == nil {
				t.Fatalf("%s sees %v", c.u.Username, r)
			}
			if r["id"] == "viewer" && c.with {
				if h := r["holders"].([]any); len(h) != 1 || h[0].(map[string]any)["username"] != "viewer" {
					t.Fatalf("viewer holders %v", h)
				}
			}
		}
	}
}

// TestUsersOwn covers R18's Users row and R20: at Own a user sees and acts on their own account
// only.
func TestUsersOwn(t *testing.T) {
	e := newEnv(t)
	e.role("self", map[string]string{"users.view": "own", "users.edit": "own"})
	e.role("editself", map[string]string{"users.view": "all", "users.edit": "own"})
	me := e.user("me", global("self"))
	other := e.user("other")
	tok := e.token(me)
	items := e.do(req{method: "GET", path: "/api/users", bearer: tok}).want(http.StatusOK).json()["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["username"] != "me" {
		t.Fatalf("list %v", items)
	}
	e.do(req{method: "GET", path: "/api/users/" + itoa(me.ID), bearer: tok}).want(http.StatusOK)
	e.do(req{method: "GET", path: "/api/users/" + itoa(other.ID), bearer: tok}).want(http.StatusNotFound)
	e.do(req{method: "PATCH", path: "/api/users/" + itoa(me.ID), bearer: tok, body: map[string]any{"displayName": "Me"}}).want(http.StatusOK)
	e.do(req{method: "PATCH", path: "/api/users/" + itoa(other.ID), bearer: tok, body: map[string]any{"displayName": "X"}}).
		want(http.StatusNotFound)

	// Visible at All, editable at Own: another user's account is 403 own_scope.
	tok = e.token(e.user("editor", global("editself")))
	r := e.do(req{method: "PATCH", path: "/api/users/" + itoa(other.ID), bearer: tok, body: map[string]any{"displayName": "X"}})
	if r.want(http.StatusForbidden).code() != "own_scope" {
		t.Fatalf("refusal %s", r.Body.String())
	}
}

// TestRolePlaces: a role says where it can be given, and no change of it or of who holds it leaves it in
// another place (ADR 0073).
func TestRolePlaces(t *testing.T) {
	e := newSSOEnv(t)
	c := e.session(e.admin)
	do := func(method, path string, body any) resp {
		return e.do(req{method: method, path: path, cookie: c, csrf: true, body: body})
	}
	refused := func(r resp, status int, code, message string) {
		t.Helper()
		if r.want(status); r.code() != code || r.message() != message {
			t.Fatalf("got %s, want %s: %s", r.Body.String(), code, message)
		}
	}
	create := func(id string, more map[string]any) resp {
		more["id"], more["name"] = id, id
		return do("POST", "/api/roles", more)
	}

	// where a role can be given is one of three values, both when it is left out
	if r := create("anywhere", map[string]any{}).want(http.StatusCreated); r.json()["assignable"] != "both" {
		t.Fatalf("default %s", r.Body.String())
	}
	refused(create("bad", map[string]any{"assignable": ""}), http.StatusBadRequest, "bad_request", "assignable must be global, project or both")
	grants := map[string]string{"pools.view": "all", "agents.view": "own", "guide.view": "all", "runs.view": "all"}
	onlyGlobal := "a role that can only be given in a project cannot hold agents.view, pools.view, which only counts in a global role"
	refused(create("inproject", map[string]any{"assignable": "project", "grants": grants}), http.StatusBadRequest, "bad_request", onlyGlobal)
	create("everywhere", map[string]any{"assignable": "global", "grants": grants}).want(http.StatusCreated)
	refused(do("PATCH", "/api/roles/everywhere", map[string]any{"assignable": "project"}), http.StatusBadRequest, "bad_request", onlyGlobal)
	create("inproject", map[string]any{"assignable": "project", "grants": map[string]string{"guide.view": "all", "runs.view": "all"}}).want(http.StatusCreated)
	refused(do("PATCH", "/api/roles/inproject", map[string]any{"grants": grants}), http.StatusBadRequest, "bad_request", onlyGlobal)

	// every caller reads it, also without roles.view
	for _, u := range []store.User{e.admin, e.user("nobody")} {
		got := map[string]any{}
		for _, r := range e.do(req{method: "GET", path: "/api/roles", bearer: e.token(u)}).want(http.StatusOK).json()["items"].([]any) {
			got[r.(map[string]any)["id"].(string)] = r.(map[string]any)["assignable"]
		}
		if got["admin"] != "both" || got["viewer"] != "both" || got["everywhere"] != "global" || got["inproject"] != "project" {
			t.Fatalf("%s sees %v", u.Username, got)
		}
	}

	// a user gets it only where it can be given
	web := func(role string) []map[string]any { return []map[string]any{{"role": role, "project": "web"}} }
	everywhere := func(role string) []map[string]any { return []map[string]any{{"role": role, "project": nil}} }
	refused(do("POST", "/api/users", map[string]any{"username": "tan", "roles": everywhere("inproject")}), http.StatusBadRequest, "bad_request",
		`role "inproject" can only be given in a project`)
	tan := e.user("tan")
	path := "/api/users/" + itoa(tan.ID)
	refused(do("PATCH", path, map[string]any{"roles": web("everywhere")}), http.StatusBadRequest, "bad_request", `role "everywhere" can only be given globally`)
	do("PATCH", path, map[string]any{"roles": append(append(web("inproject"), everywhere("everywhere")...), append(web("anywhere"), everywhere("anywhere")...)...)}).
		want(http.StatusOK)

	// and so does a group mapping
	provider := func(mappings ...map[string]string) resp {
		return do("PUT", "/api/auth/providers/"+itoa(e.id), map[string]any{"name": "Corp", "issuer": e.idp.URL, "clientId": "minzo", "enabled": true,
			"allowPrivate": true, "groupClaim": "groups", "groupRoles": mappings})
	}
	refused(provider(map[string]string{"group": "a", "role": "inproject"}), http.StatusBadRequest, "bad_request", `role "inproject" can only be given in a project`)
	refused(provider(map[string]string{"group": "a", "role": "everywhere", "project": "web"}), http.StatusBadRequest, "bad_request",
		`role "everywhere" can only be given globally`)
	provider(map[string]string{"group": "a", "role": "anywhere"}, map[string]string{"group": "b", "role": "anywhere"},
		map[string]string{"group": "a", "role": "everywhere"}, map[string]string{"group": "a", "role": "inproject", "project": "web"}).want(http.StatusOK)

	// a role in use is not limited to other places
	limit := func(to string) resp {
		return do("PATCH", "/api/roles/anywhere", map[string]any{"assignable": to})
	}
	refused(limit("project"), http.StatusConflict, "in_use", "role anywhere is in use: held by tan globally; given globally by a group mapping of Corp")
	refused(limit("global"), http.StatusConflict, "in_use", "role anywhere is in use: held by tan in web")
	do("PATCH", path, map[string]any{"roles": web("anywhere")}).want(http.StatusOK)
	refused(limit("project"), http.StatusConflict, "in_use", "role anywhere is in use: given globally by a group mapping of Corp")
	provider(map[string]string{"group": "a", "role": "anywhere", "project": "web"}).want(http.StatusOK)
	// nor deleted while only a group mapping gives it
	do("PATCH", path, map[string]any{"roles": []any{}}).want(http.StatusOK)
	refused(do("DELETE", "/api/roles/anywhere", nil), http.StatusConflict, "in_use", "role anywhere is in use: given in web by a group mapping of Corp")
	if len(e.audits("role.update")) != 0 {
		t.Fatal("a refused change was recorded")
	}
	if r := limit("project").want(http.StatusOK); r.json()["assignable"] != "project" {
		t.Fatalf("update %s", r.Body.String())
	}
	do("PATCH", "/api/roles/anywhere", map[string]any{"description": "still for projects"}).want(http.StatusOK)

	if a := e.audits("role.create"); len(a) != 3 || a[0].Data["assignable"] != "both" || a[1].Data["assignable"] != "global" {
		t.Fatalf("role.create rows %+v", a)
	}
	a := e.audits("role.update")
	if len(a) != 2 || a[0].Data["assignable"] != "project" || a[0].Data["before"].(map[string]any)["assignable"] != "both" || a[1].Data["assignable"] != "project" {
		t.Fatalf("role.update rows %+v", a)
	}

	// a change of nothing else waits for approval as any change of a role does
	do("PUT", "/api/approval-requests/settings", map[string]any{"approvals": 1, "kinds": []string{"role.save"}}).want(http.StatusOK)
	bob := e.user("bob", global("admin"))
	m := limit("both").want(http.StatusAccepted).json()["approvalRequest"].(map[string]any)
	if d := m["events"].([]any)[0].(map[string]any)["data"].(map[string]any); m["kind"] != "role.save" || d["assignable"] != "both" {
		t.Fatalf("request %v", m)
	}
	e.do(req{method: "POST", path: "/api/approval-requests/" + itoa(int64(m["id"].(float64))) + "/approve", cookie: e.session(bob), csrf: true,
		body: map[string]string{}}).want(http.StatusOK)
	if a := e.audits("role.update"); len(a) != 3 || a[2].Data["assignable"] != "both" {
		t.Fatalf("role.update rows after the approval %+v", a)
	}
}
