// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/store"
)

// anyCaseCall is one project route, with {P} where the project is typed.
type anyCaseCall struct {
	method, route, path string
	body                any
}

// anyCaseCalls tries every route that reads a project from its path ({p}) or from ?project=. The
// caller holds a role only in project Mixed-Case, so a project the gate does not resolve is
// refused where the stored spelling is not (ADR 0025, Names that ignore case).
var anyCaseCalls = []anyCaseCall{
	{"GET", "/api/projects/{p}/pipelines", "/api/projects/{P}/pipelines", nil},
	{"GET", "/api/projects/{p}/retention", "/api/projects/{P}/retention", nil},
	{"PUT", "/api/projects/{p}/retention", "/api/projects/{P}/retention", map[string]any{}},
	{"POST", "/api/projects/{p}/retention/preview", "/api/projects/{P}/retention/preview", nil},
	{"GET", "/api/projects/{p}/pipelines/{id}/retention", "/api/projects/{P}/pipelines/999/retention", nil},
	{"PUT", "/api/projects/{p}/pipelines/{id}/retention", "/api/projects/{P}/pipelines/999/retention", map[string]any{}},
	{"POST", "/api/projects/{p}/pipelines/{id}/retention/preview", "/api/projects/{P}/pipelines/999/retention/preview", nil},
	{"GET", "/api/projects/{p}/pipelines", "/api/projects/{P}/pipelines?failing=true", nil},
	{"POST", "/api/projects/{p}/pipelines", "/api/projects/{P}/pipelines", map[string]any{}},
	{"POST", "/api/projects/{p}/pipelines/{id}/runs", "/api/projects/{P}/pipelines/999/runs", map[string]any{}},
	{"GET", "/api/projects/{p}/pipelines/{id}/parameters", "/api/projects/{P}/pipelines/999/parameters", nil},
	{"GET", "/api/projects/{p}/deployments/current", "/api/projects/{P}/deployments/current", nil},
	{"PATCH", "/api/projects/{p}/pipelines/{id}", "/api/projects/{P}/pipelines/999", map[string]any{"folder": ""}},
	{"PATCH", "/api/projects/{p}/pipelines/{id}/settings", "/api/projects/{P}/pipelines/999/settings", map[string]any{"name": "x"}},
	{"DELETE", "/api/projects/{p}/pipelines/{id}", "/api/projects/{P}/pipelines/999", nil},
	{"GET", "/api/projects/{p}/pipelines/{id}/delete-preview", "/api/projects/{P}/pipelines/999/delete-preview", nil},
	{"POST", "/api/projects/{p}/pipelines/{id}/disable", "/api/projects/{P}/pipelines/999/disable", nil},
	{"POST", "/api/projects/{p}/pipelines/{id}/resume", "/api/projects/{P}/pipelines/999/resume", nil},
	{"GET", "/api/projects/{p}/pipelines/{id}/yaml", "/api/projects/{P}/pipelines/999/yaml", nil},
	{"PUT", "/api/projects/{p}/pipelines/{id}/yaml", "/api/projects/{P}/pipelines/999/yaml", map[string]any{"yaml": "x"}},
	{"GET", "/api/projects/{p}/templates", "/api/projects/{P}/templates", nil},
	{"GET", "/api/projects/{p}/pipelines/{id}/stages", "/api/projects/{P}/pipelines/999/stages", nil},
	{"GET", "/api/projects/{p}/pipelines/{id}/branches", "/api/projects/{P}/pipelines/999/branches", nil},
	{"GET", "/api/projects/{p}/pipelines/{id}/ref-branches", "/api/projects/{P}/pipelines/999/ref-branches", nil},
	// turned off: {"GET", "/api/projects/{p}/pipelines/{id}/analytics", "/api/projects/{P}/pipelines/999/analytics", nil},
	{"GET", "/api/projects/{p}/folders", "/api/projects/{P}/folders", nil},
	{"POST", "/api/projects/{p}/folders", "/api/projects/{P}/folders", map[string]any{"path": ""}},
	{"DELETE", "/api/projects/{p}/folders", "/api/projects/{P}/folders?path=none", nil},
	{"PATCH", "/api/projects/{p}/folders", "/api/projects/{P}/folders", map[string]any{}},
	{"POST", "/api/projects/{p}/pipeline-checks", "/api/projects/{P}/pipeline-checks", map[string]any{}},
	{"PUT", "/api/projects/{p}/pipelines/{id}/favourite", "/api/projects/{P}/pipelines/999/favourite", nil},
	{"DELETE", "/api/projects/{p}/pipelines/{id}/favourite", "/api/projects/{P}/pipelines/999/favourite", nil},
	{"PUT", "/api/projects/{p}/pipelines/{id}/draft", "/api/projects/{P}/pipelines/999/draft", map[string]any{"yaml": "x"}},
	{"DELETE", "/api/projects/{p}/pipelines/{id}/draft", "/api/projects/{P}/pipelines/999/draft", nil},
	{"GET", "/api/runs", "/api/runs?project={P}", nil},
	{"GET", "/api/runs/facets", "/api/runs/facets?project={P}", nil},
	{"GET", "/api/runs/stats", "/api/runs/stats?project={P}", nil},
	{"GET", "/api/environments", "/api/environments?project={P}", nil},
	{"PUT", "/api/projects/{p}/environments/order", "/api/projects/{P}/environments/order", map[string]any{"ids": []int64{}}},
	{"GET", "/api/projects/{p}/notifications/channels", "/api/projects/{P}/notifications/channels", nil},
	{"POST", "/api/projects/{p}/notifications/channels", "/api/projects/{P}/notifications/channels", map[string]any{}},
	{"PATCH", "/api/projects/{p}/notifications/channels/{id}", "/api/projects/{P}/notifications/channels/999", map[string]any{"enabled": false}},
	{"DELETE", "/api/projects/{p}/notifications/channels/{id}", "/api/projects/{P}/notifications/channels/999", nil},
	{"POST", "/api/projects/{p}/notifications/channels/{id}/test", "/api/projects/{P}/notifications/channels/999/test", nil},
	{"GET", "/api/projects/{p}/notifications/subscriptions", "/api/projects/{P}/notifications/subscriptions", nil},
	{"POST", "/api/projects/{p}/notifications/subscriptions", "/api/projects/{P}/notifications/subscriptions", map[string]any{}},
	{"PATCH", "/api/projects/{p}/notifications/subscriptions/{id}", "/api/projects/{P}/notifications/subscriptions/999", map[string]any{"events": []string{"run.failed"}}},
	{"DELETE", "/api/projects/{p}/notifications/subscriptions/{id}", "/api/projects/{P}/notifications/subscriptions/999", nil},
}

// TestProjectInAnyCase covers AE2: each project route answers the same status and body whether
// the project is typed as stored or in capitals, and the table is checked so a new {p} route
// cannot skip the test.
func TestProjectInAnyCase(t *testing.T) {
	e := newEnv(t)
	u := e.user("dev", store.Assignment{Role: "developer", Project: "Mixed-Case"})
	cookie := e.session(u)
	if _, err := store.CreateEnvironment(ctx, e.pool, "Mixed-Case", "staging"); err != nil {
		t.Fatal(err)
	}
	covered := map[string]bool{}
	for _, c := range anyCaseCalls {
		covered[c.method+" "+c.route] = true
		do := func(project string) resp {
			return e.do(req{method: c.method, path: strings.ReplaceAll(c.path, "{P}", project), body: c.body, cookie: cookie, csrf: true})
		}
		stored, upper := do("Mixed-Case"), do("MIXED-CASE")
		if upper.Code != stored.Code || upper.Body.String() != stored.Body.String() {
			t.Errorf("%s %s: stored spelling answers %d %s, upper case %d %s", c.method, c.path,
				stored.Code, stored.Body, upper.Code, upper.Body)
		}
	}
	if r := e.do(req{method: "GET", path: "/api/environments?project=MIXED-CASE", cookie: cookie, csrf: true}).want(200); !strings.Contains(r.Body.String(), `"staging"`) {
		t.Errorf("environments of MIXED-CASE: %s", r.Body)
	}
	for _, rt := range e.s.Routes() {
		if strings.Contains(rt.Pattern, "{p}") && !covered[rt.Method+" "+rt.Pattern] {
			t.Errorf("route %s %s names a project in its path and is not in anyCaseCalls", rt.Method, rt.Pattern)
		}
	}
}

// TestBodyProjectInAnyCase covers AE2 for the routes that take the project from the body, not the
// path: a connection, a variable group and a secure file made for MIXED-CASE are created in the
// stored Mixed-Case, for a global Admin and for a caller whose role is scoped to that project.
func TestBodyProjectInAnyCase(t *testing.T) {
	e := newGitEnv(t, "")
	if _, err := store.CreateProject(ctx, e.pool, "Mixed-Case"); err != nil {
		t.Fatal(err)
	}
	e.scopedRole("library", "connections.view all", "connections.create all", "variablegroups.view all", "variablegroups.create all",
		"securefiles.view all", "securefiles.upload all")
	cookie := e.session(e.user("dev", store.Assignment{Role: "library", Project: "Mixed-Case"}))
	for _, who := range []struct {
		name string
		do   func(path string, body any) resp
	}{
		{"admin", func(path string, body any) resp { return e.call("POST", path, body) }},
		{"scoped", func(path string, body any) resp {
			return e.do(req{method: "POST", path: path, body: body, cookie: cookie, csrf: true})
		}},
	} {
		for _, c := range []struct {
			path string
			body any
		}{
			{"/api/connections", map[string]any{"project": "MIXED-CASE", "name": who.name, "kind": "generic-git", "url": "https://git.example"}},
			{"/api/variable-groups", map[string]any{"project": "MIXED-CASE", "name": who.name, "variables": map[string]any{"A": map[string]any{"value": "1"}}}},
			{"/api/secure-files", newForm("MIXED-CASE", who.name, []byte("x"))},
		} {
			if got := who.do(c.path, c.body).want(http.StatusCreated).field("project"); got != "Mixed-Case" {
				t.Errorf("%s POST %s: project %v, want the stored Mixed-Case", who.name, c.path, got)
			}
		}
	}
}

// adminCall returns a function that calls the API as a global Admin.
func adminCall(e *env) func(method, path string, body any) resp {
	cookie := e.session(e.user("root", global("admin")))
	return func(method, path string, body any) resp {
		return e.do(req{method: method, path: path, body: body, cookie: cookie, csrf: true})
	}
}

// field returns the value at keys in the JSON object r.
func (r resp) field(keys ...string) any {
	var v any = r.json()
	for _, k := range keys {
		m, _ := v.(map[string]any)
		v = m[k]
	}
	return v
}

// TestNamesIgnoreCase covers AE1: a name keeps the case typed and is refused when another name
// differs from it only by case.
func TestNamesIgnoreCase(t *testing.T) {
	e := newEnv(t)
	call := adminCall(e)
	for _, c := range []struct{ path, first, same, other string }{
		{"/api/projects", "web", "Web", "Mixed-Case"},
		{"/api/pools", "linux", "LINUX", "Mixed-Pool"},
	} {
		call("POST", c.path, map[string]any{"name": c.first}).want(201)
		r := call("POST", c.path, map[string]any{"name": c.same}).want(409)
		if !strings.Contains(r.Body.String(), "names ignore case") {
			t.Errorf("%s %s: %s", c.path, c.same, r.Body)
		}
		if got := call("POST", c.path, map[string]any{"name": c.other}).want(201).field("name"); got != c.other {
			t.Errorf("%s stored %v, want %s", c.path, got, c.other)
		}
	}
	// The project of an environment may be typed in any case; the answer shows the stored one.
	if got := call("POST", "/api/environments", map[string]any{"project": "WEB", "name": "staging"}).want(201).field("project"); got != "web" {
		t.Errorf("environment project %v, want web", got)
	}
	r := call("POST", "/api/environments", map[string]any{"project": "web", "name": "Staging"}).want(409)
	if !strings.Contains(r.Body.String(), "names ignore case") {
		t.Errorf("environment: %s", r.Body)
	}
	call("POST", "/api/environments", map[string]any{"project": "web", "name": "Production"}).want(201)
	call("POST", "/api/projects", map[string]any{"name": "-bad"}).want(400)
}

// TestRegistrationInAnyCase covers AE3 for tokens and agents: a token stores the spelling of the
// pool and environment it names, an agent typing them in another case joins the stored ones, and
// a pool an auto_create token makes is made once whatever the case.
func TestRegistrationInAnyCase(t *testing.T) {
	e := newEnv(t)
	call := adminCall(e)
	call("POST", "/api/projects", map[string]any{"name": "Mixed-Case"}).want(201)
	call("POST", "/api/pools", map[string]any{"name": "linux"}).want(201)
	call("POST", "/api/environments", map[string]any{"project": "Mixed-Case", "name": "staging"}).want(201)
	newToken := func(autoCreate bool, pools []string, envs []string) (id int64, value string, r resp) {
		r = call("POST", "/api/regtokens", map[string]any{"name": "t", "allowedPools": pools, "allowedEnvironments": envs,
			"autoCreate": autoCreate, "expiresAt": time.Now().Add(time.Hour).Format(time.RFC3339)})
		if r.Code == 201 {
			id, value = int64(r.json()["id"].(float64)), r.json()["token"].(string)
		}
		return
	}

	_, value, r := newToken(false, []string{"Linux", "LINUX"}, []string{"MIXED-CASE/Staging"})
	r.want(201)
	if pools, envs := r.field("allowedPools"), r.field("allowedEnvironments"); fmt.Sprint(pools, envs) != "[linux] [Mixed-Case/staging]" {
		t.Errorf("stored pools %v, environments %v", pools, envs)
	}
	e.agent(value, "agent-1", "LINUX")
	e.register(value, "agent-2", "Linux", protocol.EnvironmentRequest{Name: "STAGING"}).want(200)
	var pool, joined int
	e.pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM agents WHERE pool_id = (SELECT id FROM pools WHERE name = 'linux')), (SELECT count(*) FROM environment_resources)").Scan(&pool, &joined)
	if pool != 2 || joined != 1 {
		t.Errorf("agents in pool linux %d, environment resources %d; want 2 and 1", pool, joined)
	}
	if rows := e.audits("agent.register"); len(rows) != 2 || rows[1].Data["pool"] != "linux" {
		t.Errorf("agent.register rows %+v", rows)
	}
	_, _, r = newToken(false, []string{"nosuch"}, nil)
	r.want(400)

	// An auto_create token stores its spelling; the pool takes the spelling of the first agent.
	_, auto, r := newToken(true, []string{"Fresh"}, nil)
	r.want(201)
	e.register(auto, "agent-3", "fresh").want(200)
	e.register(auto, "agent-4", "FRESH").want(200)
	// Two first registrations at once make one pool.
	_, race, r := newToken(true, []string{"Race"}, nil)
	r.want(201)
	codes := make(chan int, 2)
	for _, spelling := range []string{"race", "RACE"} {
		go func() { codes <- e.register(race, "agent-"+spelling, spelling).Code }()
	}
	if a, b := <-codes, <-codes; a != 200 || b != 200 {
		t.Errorf("concurrent registrations answered %d and %d", a, b)
	}
	var fresh, raced int
	e.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE lower(name) = 'fresh'), count(*) FILTER (WHERE lower(name) = 'race') FROM pools`).Scan(&fresh, &raced)
	if fresh != 1 || raced != 1 {
		t.Errorf("pools fresh %d, race %d; want one each", fresh, raced)
	}
}

// TestRolesInAnyCase covers user role assignments and role ids and names: a project in an
// assignment is stored as spelled, a role id is folded to lower case, and a role name that
// differs from another's only by case is refused, while old duplicates stay editable.
func TestRolesInAnyCase(t *testing.T) {
	e := newEnv(t)
	call := adminCall(e)
	call("POST", "/api/projects", map[string]any{"name": "web"}).want(201)
	r := call("POST", "/api/users", map[string]any{"username": "ann", "roles": []map[string]any{{"role": "Viewer", "project": "WEB"}}}).want(201)
	roles, _ := r.field("user", "roles").([]any)
	if len(roles) != 1 || roles[0].(map[string]any)["project"] != "web" || roles[0].(map[string]any)["role"] != "viewer" {
		t.Errorf("assignment %v", roles)
	}
	call("POST", "/api/users", map[string]any{"username": "bob", "roles": []map[string]any{{"role": "viewer", "project": "nosuch"}}}).want(400)

	if got := call("POST", "/api/roles", map[string]any{"id": "Deployer", "name": "Deployer"}).want(201).field("id"); got != "deployer" {
		t.Errorf("role id %v, want deployer", got)
	}
	for _, name := range []string{"deployer", "DEPLOYER"} {
		r := call("POST", "/api/roles", map[string]any{"id": "other", "name": name}).want(409)
		if !strings.Contains(r.Body.String(), "names ignore case") {
			t.Errorf("role name %s: %s", name, r.Body)
		}
	}
	call("POST", "/api/roles", map[string]any{"id": "second", "name": "Second"}).want(201)
	call("PATCH", "/api/roles/SECOND", map[string]any{"name": "DEPLOYER"}).want(409)
	call("PATCH", "/api/roles/Second", map[string]any{"name": "SECOND"}).want(200)

	// Two roles that already share a name stay as they are, and a change that leaves the name alone passes.
	e.pool.Exec(ctx, "INSERT INTO roles (id, name) VALUES ('old_a', 'Twin'), ('old_b', 'twin')")
	call("PATCH", "/api/roles/old_a", map[string]any{"description": "still editable"}).want(200)
	call("DELETE", "/api/roles/OLD_B", nil).want(204)
}
