// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"

	"github.com/batikair/pipelines/internal/server/store"
)

// TestChecksRoutes covers R1, R2, R4 and AE16.
func TestChecksRoutes(t *testing.T) {
	e := newEnv(t)
	admin := e.token(e.user("admin", global("admin")))
	dev := e.token(e.user("dev.tan", global("developer")))
	other := e.token(e.user("other", store.Assignment{Role: "admin", Project: "payments"}))
	store.CreateProject(ctx, e.pool, "platform")
	env, err := store.CreateEnvironment(ctx, e.pool, "platform", "production")
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/environments/" + itoa(env.ID) + "/checks"
	as := func(tok, method, path string, body any) resp {
		return e.do(req{method: method, path: path, body: body, bearer: tok})
	}

	example, err := os.ReadFile("../../../examples/environment-checks/production.json")
	if err != nil {
		t.Fatal(err)
	}
	var posted []map[string]any
	json.Unmarshal(as(admin, "POST", path, string(example)).want(http.StatusOK).Body.Bytes(), &posted)
	if len(posted) != 4 || posted[0]["ordinal"] != float64(1) || posted[3]["ordinal"] != float64(4) ||
		posted[2]["config"].(map[string]any)["timeoutMinutes"] != float64(1440) {
		t.Fatalf("stored %v", posted)
	}
	var got []map[string]any
	json.Unmarshal(as(dev, "GET", path, nil).want(http.StatusOK).Body.Bytes(), &got)
	if len(got) != 4 || got[1]["kind"] != "required_template" || got[3]["id"] != posted[3]["id"] {
		t.Fatalf("GET %v", got)
	}

	two := []map[string]any{
		{"kind": "branch_control", "config": map[string]any{"allowedBranches": []string{"main"}}},
		{"kind": "approval", "config": map[string]any{"approverRoles": []string{"release_manager"}}},
	}
	json.Unmarshal(as(admin, "POST", path, two).want(http.StatusOK).Body.Bytes(), &got)
	if len(got) != 2 || got[0]["config"].(map[string]any)["allowedBranches"].([]any)[0] != "refs/heads/main" {
		t.Fatalf("replaced %v", got)
	}
	if a := e.audits("environment.checks.update"); len(a) != 2 || len(a[1].Data["old"].([]any)) != 4 || len(a[1].Data["new"].([]any)) != 2 {
		t.Fatalf("audit %+v", a)
	}

	for _, bad := range []any{
		[]map[string]any{{"kind": "approval", "config": map[string]any{"approverUsers": []string{"nobody"}}}},
		[]map[string]any{{"kind": "approval", "config": map[string]any{"approverRoles": []string{"admin"}}},
			{"kind": "approval", "config": map[string]any{"approverRoles": []string{"admin"}}}},
	} {
		as(admin, "POST", path, bad).want(http.StatusUnprocessableEntity)
	}
	if cs, _ := store.ChecksOfEnvironment(ctx, e.pool, env.ID); len(cs) != 2 {
		t.Fatalf("a refused list changed the stored one: %+v", cs)
	}
	// Usernames are unique in any letter case, so an approver may be named in other capitals.
	as(admin, "POST", path, []map[string]any{{"kind": "approval", "config": map[string]any{"approverUsers": []string{"DEV.Tan"}}}}).
		want(http.StatusOK)
	if cs, _ := store.ChecksOfEnvironment(ctx, e.pool, env.ID); len(cs) != 1 {
		t.Fatalf("stored %+v", cs)
	}

	as(dev, "POST", path, two).want(http.StatusForbidden)
	as(other, "GET", path, nil).want(http.StatusNotFound)
	as(other, "POST", path, two).want(http.StatusNotFound)
	as(admin, "GET", "/api/environments/production/checks", nil).want(http.StatusNotFound)
}

// TestChecksOwnScope covers plan R92: with environments.checks.edit at Own, a caller replaces the
// checks of an environment they created and is refused own_scope on one they can only view.
func TestChecksOwnScope(t *testing.T) {
	e := newEnv(t)
	store.CreateProject(ctx, e.pool, "platform")
	e.scopedRole("checksown", "environments.view all", "environments.create all", "environments.checks.edit own")
	tok := e.token(e.user("ops.ng", global("checksown")))
	theirs, err := store.CreateEnvironment(ctx, e.pool, "platform", "production")
	if err != nil {
		t.Fatal(err)
	}
	mine := e.do(req{method: "POST", path: "/api/environments", body: map[string]string{"project": "platform", "name": "dev"}, bearer: tok}).
		want(http.StatusCreated).json()
	list := []map[string]any{{"kind": "branch_control", "config": map[string]any{"allowedBranches": []string{"main"}}}}
	if got := e.do(req{method: "POST", path: "/api/environments/" + itoa(theirs.ID) + "/checks", body: list, bearer: tok}).
		want(http.StatusForbidden).code(); got != "own_scope" {
		t.Fatalf("code %q, want own_scope", got)
	}
	e.do(req{method: "POST", path: "/api/environments/" + itoa(int64(mine["id"].(float64))) + "/checks", body: list, bearer: tok}).
		want(http.StatusOK)
}
