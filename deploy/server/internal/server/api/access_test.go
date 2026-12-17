// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// TestAccess covers AE1 and AE3: an item outside the caller's Own view scope is hidden, and a
// visible item whose action the caller holds only at Own is refused as own_scope.
func TestAccess(t *testing.T) {
	e := newEnv(t)
	// ops.wong's custom role: runs.view at All, runs.cancel at Own (AE3).
	if _, err := e.pool.Exec(ctx, `INSERT INTO roles (id, name) VALUES ('ops', 'Ops');
		INSERT INTO role_grants VALUES ('ops', 'runs.view', 'all'), ('ops', 'runs.cancel', 'own')`); err != nil {
		t.Fatal(err)
	}
	m, err := rbac.LoadMatrix(ctx, e.pool)
	if err != nil {
		t.Fatal(err)
	}
	devTan := &call{p: m.Principal(store.User{Roles: []store.Assignment{{Role: "own", Project: "web"}}})}
	opsWong := &call{p: m.Principal(store.User{Roles: []store.Assignment{{Role: "ops"}}})}
	for _, c := range []struct {
		name   string
		c      *call
		perm   rbac.Permission
		owned  bool
		status int
		code   string
	}{
		{"AE1: own, run not owned", devTan, rbac.RunsView, false, http.StatusNotFound, "not_found"},
		{"own, run owned", devTan, rbac.RunsCancel, true, 0, ""},
		{"own, no runs.delete", devTan, rbac.RunsDelete, true, http.StatusForbidden, "forbidden"},
		{"AE3: cancel at own, not owned", opsWong, rbac.RunsCancel, false, http.StatusForbidden, "own_scope"},
		{"cancel at own, owned", opsWong, rbac.RunsCancel, true, 0, ""},
	} {
		err := access(c.c, c.perm, "web", c.owned, "run")
		var ae *apiError
		switch {
		case c.status == 0 && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.status != 0 && (!errors.As(err, &ae) || ae.status != c.status || ae.code != c.code):
			t.Errorf("%s: %v, want %d %s", c.name, err, c.status, c.code)
		}
	}
}

// TestPermissionsAndEffective covers plan R12, R15 and R17: the catalogue in menu order and the
// caller's effective scopes, for any signed-in user.
func TestPermissionsAndEffective(t *testing.T) {
	e := newEnv(t)
	devTan := e.user("dev.tan", global("viewer"), store.Assignment{Role: "own", Project: "web"})
	nobody := e.user("nobody")

	if r := e.do(req{method: "GET", path: "/api/permissions"}); r.Code != http.StatusUnauthorized {
		t.Errorf("anonymous: %d", r.Code)
	}
	var cat struct {
		Items []struct{ ID rbac.Permission }
	}
	if err := json.Unmarshal(e.do(req{method: "GET", path: "/api/permissions", bearer: e.token(nobody)}).want(http.StatusOK).Body.Bytes(), &cat); err != nil {
		t.Fatal(err)
	}
	if len(cat.Items) != len(rbac.Catalogue) || cat.Items[0].ID != rbac.DashboardView || cat.Items[len(cat.Items)-1].ID != rbac.GuideView {
		t.Errorf("catalogue %+v", cat.Items)
	}
	raw := e.do(req{method: "GET", path: "/api/permissions", bearer: e.token(nobody)}).Body.String()
	if want := `{"id":"runs.cancel","area":"Runs","screen":"Pipelines","label":"Cancel runs","judged":"project","ownable":true}`; !strings.Contains(raw, want) {
		t.Errorf("GET /api/permissions = %s, want an item %s", raw, want)
	}

	var me struct {
		Username  string
		Roles     []map[string]any
		Effective struct {
			Global   map[string]string
			Projects map[string]map[string]string
		}
	}
	if err := json.Unmarshal(e.do(req{method: "GET", path: "/api/me", bearer: e.token(devTan)}).want(http.StatusOK).Body.Bytes(), &me); err != nil {
		t.Fatal(err)
	}
	if me.Username != "dev.tan" || len(me.Roles) != 2 || me.Effective.Global["runs.view"] != "all" || me.Effective.Global["runs.cancel"] != "" ||
		me.Effective.Projects["web"]["runs.view"] != "all" || me.Effective.Projects["web"]["runs.cancel"] != "own" || me.Effective.Projects["web"]["users.view"] != "all" || len(me.Effective.Projects) != 1 {
		t.Errorf("GET /api/me = %+v", me)
	}
}

// TestRoleChangeReachesReplicas covers plan R25: a grant committed with a newer rbac_state
// version applies on the next request on every server sharing the database.
func TestRoleChangeReachesReplicas(t *testing.T) {
	e := newEnv(t)
	roles, err := rbac.NewCache(ctx, e.pool)
	if err != nil {
		t.Fatal(err)
	}
	other := &env{t: t, pool: e.pool, s: newServer(e.pool, roles, Options{SessionTTL: time.Hour, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})}
	viewer := e.token(e.user("v", global("viewer")))
	create := func(env *env, name string) int {
		return env.do(req{method: "POST", path: "/api/projects", bearer: viewer, body: map[string]string{"name": name}}).Code
	}
	if a, b := create(e, "p1"), create(other, "p2"); a != http.StatusForbidden || b != http.StatusForbidden {
		t.Fatalf("before the grant: %d, %d", a, b)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO role_grants VALUES ('viewer', 'projects.create', 'all');
		UPDATE rbac_state SET version = version + 1`); err != nil {
		t.Fatal(err)
	}
	if a, b := create(e, "p3"), create(other, "p4"); a != http.StatusCreated || b != http.StatusCreated {
		t.Errorf("after the grant: %d, %d", a, b)
	}
}

// TestRoleVersionReadError: a database error while reading the caller and the role version, or
// reloading the roles, answers 500, never a pass.
func TestRoleVersionReadError(t *testing.T) {
	e := newEnv(t)
	admin := e.token(e.user("a", global("admin")))
	if _, err := e.pool.Exec(ctx, "ALTER TABLE role_grants RENAME TO role_grants_gone; UPDATE rbac_state SET version = version + 1"); err != nil {
		t.Fatal(err)
	}
	if r := e.do(req{method: "GET", path: "/api/users", bearer: admin}); r.Code != http.StatusInternalServerError {
		t.Errorf("roles reload fails: %d %s", r.Code, r.Body.String())
	}
	if _, err := e.pool.Exec(ctx, "DELETE FROM rbac_state"); err != nil {
		t.Fatal(err)
	}
	if r := e.do(req{method: "GET", path: "/api/me", bearer: admin}); r.Code != http.StatusInternalServerError {
		t.Errorf("no role version: %d %s", r.Code, r.Body.String())
	}
}
