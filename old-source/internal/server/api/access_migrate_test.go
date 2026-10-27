// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/batikair/pipelines/internal/server/rbac"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/batikair/pipelines/migrations"
	"github.com/jackc/pgx/v5/pgxpool"
)

// m14Routes is the M14 route table, frozen: each user route with the permission it needed and
// whether it was judged in a project. The approve and reject routes also needed releases.approve
// in the handler, which TestAccessMigration checks on its own.
var m14Routes = []struct {
	method, pattern, perm string
	project               bool
}{
	{"POST", "/api/auth/login", "(public)", false},
	{"POST", "/api/auth/logout", "(authenticated)", false},
	{"GET", "/api/me", "(authenticated)", false},
	{"POST", "/api/me/password", "(authenticated)", false},
	{"GET", "/api/me/tokens", "(authenticated)", false},
	{"POST", "/api/me/tokens", "(authenticated)", false},
	{"DELETE", "/api/me/tokens/{id}", "(authenticated)", false},
	{"GET", "/api/roles", "(authenticated)", false},
	{"GET", "/api/projects", "(authenticated)", false},
	{"POST", "/api/projects", "projects.manage", false},
	{"GET", "/api/users", "*.read", false},
	{"POST", "/api/users", "users.manage", false},
	{"GET", "/api/users/{id}", "*.read", false},
	{"PATCH", "/api/users/{id}", "users.manage", false},
	{"POST", "/api/users/{id}/password-reset", "users.manage", false},
	{"GET", "/api/users/{id}/tokens", "users.manage", false},
	{"DELETE", "/api/users/{id}/tokens/{tokenId}", "users.manage", false},
	{"GET", "/api/audit", "*.read", false},
	{"GET", "/api/regtokens", "regtokens.manage", false},
	{"POST", "/api/regtokens", "regtokens.manage", false},
	{"POST", "/api/regtokens/{id}/revoke", "regtokens.manage", false},
	{"GET", "/api/pools", "*.read", false},
	{"POST", "/api/pools", "pools.manage", false},
	{"GET", "/api/agents", "*.read", false},
	{"GET", "/api/tasks", "*.read", false},
	{"PATCH", "/api/agents/{id}", "agents.manage", false},
	{"DELETE", "/api/agents/{id}", "agents.manage", false},
	{"GET", "/api/environments", "*.read", true},
	{"POST", "/api/environments", "environments.manage", true},
	{"GET", "/api/environments/{id}/checks", "*.read", true},
	{"POST", "/api/environments/{id}/checks", "environments.manage", true},
	{"GET", "/api/environments/{id}/resources", "*.read", true},
	{"PATCH", "/api/environments/{id}/resources/{resourceId}", "environments.manage", true},
	{"DELETE", "/api/environments/{id}/resources/{resourceId}", "environments.manage", true},
	{"GET", "/api/connections", "*.read", true},
	{"POST", "/api/connections", "connections.manage", true},
	{"PATCH", "/api/connections/{id}", "connections.manage", true},
	{"DELETE", "/api/connections/{id}", "connections.manage", true},
	{"GET", "/api/variable-groups", "*.read", true},
	{"POST", "/api/variable-groups", "secrets.manage", true},
	{"PATCH", "/api/variable-groups/{id}", "secrets.manage", true},
	{"DELETE", "/api/variable-groups/{id}", "secrets.manage", true},
	{"GET", "/api/secure-files", "*.read", true},
	{"POST", "/api/secure-files", "secrets.manage", true},
	{"DELETE", "/api/secure-files/{id}", "secrets.manage", true},
	{"GET", "/api/projects/{p}/pipelines", "*.read", true},
	{"POST", "/api/projects/{p}/pipelines", "pipelines.manage", true},
	{"POST", "/api/projects/{p}/pipelines/{id}/runs", "runs.queue", true},
	{"GET", "/api/projects/{p}/pipelines/{id}/parameters", "runs.queue", true},
	{"GET", "/api/projects/{p}/deployments/current", "*.read", true},
	{"GET", "/api/runs", "*.read", true},
	{"GET", "/api/runs/{id}", "*.read", true},
	{"GET", "/api/runs/{id}/timeline", "*.read", true},
	{"POST", "/api/runs/{id}/cancel", "runs.cancel", true},
	{"POST", "/api/runs/{id}/redeploy", "runs.redeploy", true},
	{"POST", "/api/runs/{id}/authorize", "runs.queue", true},
	{"POST", "/api/runs/{id}/stages/{name}/start", "runs.queue", true},
	{"GET", "/api/dispatches/{id}/logs", "*.read", true},
	{"GET", "/api/approvals", "*.read", true},
	{"POST", "/api/approvals/{id}/approve", "*.read", true},
	{"POST", "/api/approvals/{id}/reject", "*.read", true},
}

// TestAccessMigration covers AE7 and R32: for every role seeded before 0011 and every M14 route,
// held globally or in project web and asked in web and in other, migration 0011 and the new route
// table give the answer the M14 rules gave at 0010.
func TestAccessMigration(t *testing.T) {
	pool, err := store.Open(ctx, storetest.Database(t, false), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	migrateTo(t, pool, "0011")

	// The M14 rules, over the 0010 seed: a project role replaces the global one, except for a
	// global-only permission.
	grants := map[string]map[string]bool{}
	rows, err := pool.Query(ctx, "SELECT r.id, rp.permission_id FROM roles r LEFT JOIN role_permissions rp ON rp.role_id = r.id")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var role string
		var perm *string
		if err := rows.Scan(&role, &perm); err != nil {
			t.Fatal(err)
		}
		if grants[role] == nil {
			grants[role] = map[string]bool{}
		}
		if perm != nil {
			grants[role][*perm] = true
		}
	}
	if rows.Err() != nil || len(grants) != 4 {
		t.Fatalf("seeded roles %v: %v", grants, rows.Err())
	}
	var globalOnly []string
	if err := pool.QueryRow(ctx, "SELECT array_agg(id) FROM permissions WHERE global_only").Scan(&globalOnly); err != nil {
		t.Fatal(err)
	}
	type holds struct{ global, project string } // role ids; project is the role in web
	oldCan := func(h holds, perm, project string) bool {
		role := h.global
		if project == "web" && h.project != "" && !slices.Contains(globalOnly, perm) {
			role = h.project
		}
		return grants[role][perm]
	}
	oldAnswer := func(h holds, perm string, project bool, asked string) bool {
		switch {
		case strings.HasPrefix(perm, "("):
			return true
		case !project:
			return oldCan(h, perm, "")
		}
		return oldCan(h, "*.read", asked) && oldCan(h, perm, asked)
	}

	migrateTo(t, pool, "9999")
	m, err := rbac.LoadMatrix(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	table := map[string]route{}
	for _, rt := range (&Server{}).table() {
		table[rt.Method+" "+rt.Pattern] = rt
	}
	for role := range grants {
		for _, h := range []holds{{global: role}, {project: role}} {
			var as []store.Assignment
			if h.global != "" {
				as = append(as, store.Assignment{Role: h.global})
			} else {
				as = append(as, store.Assignment{Role: h.project, Project: "web"})
			}
			p := m.Principal(store.User{Roles: as})
			for _, asked := range []string{"web", "other"} {
				for _, old := range m14Routes {
					rt, ok := table[old.method+" "+old.pattern]
					if !ok {
						t.Fatalf("M14 route %s %s is gone", old.method, old.pattern)
					}
					r := httptest.NewRequest(old.method, "/", nil)
					if strings.Contains(old.pattern, "{p}") {
						r.SetPathValue("p", asked)
					}
					got := rbac.Require(p, rt.Route, r)
					if got && rt.Judged == rbac.Project {
						got = access(&call{p: p}, rt.Perm, asked, false, "item") == nil
					}
					if want := oldAnswer(h, old.perm, old.project, asked); got != want {
						t.Errorf("%+v asked in %s: %s %s (was %s, now %s) answers %v, before 0011 %v",
							h, asked, old.method, old.pattern, old.perm, rt.Perm, got, want)
					}
				}
				if got, want := p.Can(rbac.ApprovalsDecide, asked), oldCan(h, "releases.approve", asked); got != want {
					t.Errorf("%+v asked in %s: approvals.decide %v, releases.approve before 0011 %v", h, asked, got, want)
				}
			}
		}
	}
}

// migrateTo applies the migrations before version.
func migrateTo(t *testing.T, pool *pgxpool.Pool, version string) {
	t.Helper()
	files := fstest.MapFS{}
	all, err := migrations.FS.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range all {
		if f.Name() < version {
			b, err := migrations.FS.ReadFile(f.Name())
			if err != nil {
				t.Fatal(err)
			}
			files[f.Name()] = &fstest.MapFile{Data: b}
		}
	}
	if _, err := store.Migrate(ctx, pool, files); err != nil {
		t.Fatal(err)
	}
}
