// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/server/secrets"
	"github.com/batikair/pipelines/internal/server/store"
)

// groupSecrets opens the stored secrets of group id.
func (e *gitEnv) groupSecrets(id int64) (map[string]string, store.VariableGroup) {
	e.t.Helper()
	g, err := store.VariableGroupByID(ctx, e.pool, id)
	if err != nil {
		e.t.Fatal(err)
	}
	out := map[string]string{}
	if g.Secrets != nil {
		b, err := e.sealer.Open(secrets.VariableGroupPurpose, g.Secrets)
		if err != nil || json.Unmarshal(b, &out) != nil {
			e.t.Fatalf("secrets do not open: %v", err)
		}
	}
	return out, g
}

// TestVariableGroups covers R3 to R7 and AE1: a secret is sealed and never in a response or an
// audit row, an update keeps a secret sent without a value, and a new one without a value is 422.
func TestVariableGroups(t *testing.T) {
	e := newGitEnv(t, "")
	store.CreateProject(ctx, e.pool, "platform")
	const token = "tok-9f2c41"
	body := map[string]any{"project": "platform", "name": "docker-api-secrets", "variables": map[string]any{
		"REGISTRY_TOKEN": map[string]any{"value": token, "isSecret": true},
		"REGISTRY_HOST":  map[string]any{"value": "registry.internal"},
	}}
	r := e.call("POST", "/api/variable-groups", body).want(http.StatusCreated)
	if strings.Contains(r.Body.String(), token) {
		t.Fatalf("response holds the secret: %s", r.Body)
	}
	vars := r.json()["variables"].(map[string]any)
	if v := vars["REGISTRY_TOKEN"].(map[string]any); len(v) != 1 || v["isSecret"] != true {
		t.Fatalf("secret shown as %v", v)
	}
	if v := vars["REGISTRY_HOST"].(map[string]any); v["value"] != "registry.internal" || v["isSecret"] != false {
		t.Fatalf("plain shown as %v", v)
	}
	id := int64(r.json()["id"].(float64))
	if by := e.creator("variable_groups", id); by != e.userID("admin") {
		t.Fatalf("created by %d", by)
	}
	var column string
	e.pool.QueryRow(ctx, "SELECT variables::text FROM variable_groups WHERE id = $1", id).Scan(&column)
	if s, _ := e.groupSecrets(id); s["REGISTRY_TOKEN"] != token || len(s) != 1 || strings.Contains(column, token) {
		t.Fatalf("secrets %v, column %s", s, column)
	}

	e.call("POST", "/api/variable-groups", map[string]any{"project": "platform", "name": "Docker-API-Secrets",
		"variables": map[string]any{}}).want(http.StatusConflict)
	for _, vars := range []map[string]any{
		{"S": map[string]any{"isSecret": true}},
		{"a": map[string]any{"value": "1"}, "A": map[string]any{"value": "2"}},
		{"": map[string]any{"value": "1"}},
	} {
		e.call("POST", "/api/variable-groups", map[string]any{"project": "platform", "name": "bad", "variables": vars}).
			want(http.StatusUnprocessableEntity)
	}

	// AE1.
	path := "/api/variable-groups/" + itoa(id)
	e.call("PATCH", path, map[string]any{"variables": map[string]any{
		"REGISTRY_TOKEN": map[string]any{"isSecret": true}, "REGISTRY_HOST": map[string]any{"value": "2"}}}).want(http.StatusOK)
	s, g := e.groupSecrets(id)
	if s["REGISTRY_TOKEN"] != token || *g.Variables["REGISTRY_HOST"].Value != "2" {
		t.Fatalf("after update: secrets %v, variables %v", s, g.Variables)
	}
	e.call("PATCH", path, map[string]any{"variables": map[string]any{"REGISTRY_TOKEN": map[string]any{"isSecret": true},
		"C": map[string]any{"isSecret": true}}}).want(http.StatusUnprocessableEntity)
	if s, g := e.groupSecrets(id); len(g.Variables) != 2 || s["REGISTRY_TOKEN"] != token {
		t.Fatalf("a refused update changed the group: %v, %v", s, g.Variables)
	}

	// R7: a group a pipeline names may be deleted.
	e.call("DELETE", path, nil).want(http.StatusNoContent)
	e.call("DELETE", path, nil).want(http.StatusNotFound)

	for _, action := range []string{"variablegroup.create", "variablegroup.update", "variablegroup.delete"} {
		a := e.audits(action)
		if len(a) != 1 {
			t.Fatalf("%s: %d rows", action, len(a))
		}
		b, _ := json.Marshal(a[0].Data)
		if strings.Contains(string(b), token) || a[0].Data["name"] != "docker-api-secrets" {
			t.Fatalf("%s: %s", action, b)
		}
		if action != "variablegroup.delete" && a[0].Data["variables"].(map[string]any)["REGISTRY_TOKEN"] != "***" {
			t.Fatalf("%s: %s", action, b)
		}
	}

	// A caller who cannot read the project neither lists the group nor reaches it.
	other := e.call("POST", "/api/variable-groups", map[string]any{"project": "platform", "name": "g2",
		"variables": map[string]any{}}).want(http.StatusCreated).json()
	outsider := e.token(e.user("outsider", store.Assignment{Role: "admin", Project: "payments"}))
	items := e.do(req{method: "GET", path: "/api/variable-groups", bearer: outsider}).want(http.StatusOK).json()["items"].([]any)
	if len(items) != 0 {
		t.Fatalf("outsider lists %v", items)
	}
	e.do(req{method: "DELETE", path: "/api/variable-groups/" + itoa(int64(other["id"].(float64))), bearer: outsider}).
		want(http.StatusNotFound)
}

// TestVariableGroupOwnScope covers plan R18 and R20 for variable groups: at variablegroups.view
// Own another user's group is not listed and not found; at view All and edit and delete Own it is
// refused own_scope, while the caller's own group is edited and deleted.
func TestVariableGroupOwnScope(t *testing.T) {
	e := newGitEnv(t, "")
	store.CreateProject(ctx, e.pool, "platform")
	theirs := "/api/variable-groups/" + itoa(int64(e.call("POST", "/api/variable-groups", map[string]any{"project": "platform",
		"name": "theirs", "variables": map[string]any{}}).want(http.StatusCreated).json()["id"].(float64)))
	e.scopedRole("viewown", "variablegroups.view own", "variablegroups.edit own")
	e.scopedRole("editown", "variablegroups.view all", "variablegroups.create all", "variablegroups.edit own", "variablegroups.delete own")
	viewer := e.token(e.user("ops.lim", global("viewown")))
	editor := e.user("ops.ng", global("editown"))
	editorTok := e.token(editor)
	vars := map[string]any{"variables": map[string]any{}}

	if items := e.do(req{method: "GET", path: "/api/variable-groups", bearer: viewer}).want(http.StatusOK).json()["items"].([]any); len(items) != 0 {
		t.Fatalf("ops.lim lists %v", items)
	}
	e.do(req{method: "PATCH", path: theirs, body: vars, bearer: viewer}).want(http.StatusNotFound)
	for _, method := range []string{"PATCH", "DELETE"} {
		if got := e.do(req{method: method, path: theirs, body: vars, bearer: editorTok}).want(http.StatusForbidden).code(); got != "own_scope" {
			t.Fatalf("%s: code %q, want own_scope", method, got)
		}
	}
	mine := e.do(req{method: "POST", path: "/api/variable-groups", body: map[string]any{"project": "platform", "name": "mine",
		"variables": map[string]any{}}, bearer: editorTok}).want(http.StatusCreated).json()
	id := int64(mine["id"].(float64))
	if by := e.creator("variable_groups", id); by != editor.ID {
		t.Fatalf("mine created by %d, want %d", by, editor.ID)
	}
	e.do(req{method: "PATCH", path: "/api/variable-groups/" + itoa(id), body: vars, bearer: editorTok}).want(http.StatusOK)
	e.do(req{method: "DELETE", path: "/api/variable-groups/" + itoa(id), bearer: editorTok}).want(http.StatusNoContent)
}
