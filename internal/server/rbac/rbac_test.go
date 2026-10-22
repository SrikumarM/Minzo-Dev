// SPDX-License-Identifier: Apache-2.0

package rbac_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/server/rbac"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
)

func matrix(t *testing.T) *rbac.Matrix {
	t.Helper()
	m, err := rbac.LoadMatrix(context.Background(), storetest.New(t))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func principal(m *rbac.Matrix, roles ...store.Assignment) *rbac.Principal {
	return m.Principal(store.User{Roles: roles})
}

// TestMatrixMatchesDocs checks the seeded matrix against the permission table in docs/rbac.md,
// plus projects.manage for Admin.
func TestMatrixMatchesDocs(t *testing.T) {
	m := matrix(t)
	doc, err := os.ReadFile("../../../docs/rbac.md")
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{"admin", "release_manager", "developer", "viewer"}
	want := map[string][]rbac.Permission{"admin": {rbac.ProjectsManage}}
	_, table, _ := strings.Cut(string(doc), "## Permission matrix")
	table, _, _ = strings.Cut(table, "\nNotes:")
	for _, line := range strings.Split(table, "\n") {
		cells := strings.Split(line, "|")
		if len(cells) != 8 || !strings.HasPrefix(strings.TrimSpace(cells[1]), "`") {
			continue
		}
		perm := rbac.Permission(strings.Trim(strings.TrimSpace(cells[1]), "`"))
		for i, id := range ids {
			if strings.TrimSpace(cells[3+i]) != "" {
				want[id] = append(want[id], perm)
			}
		}
	}
	if len(want["viewer"]) != 1 {
		t.Fatalf("parsed %v from docs/rbac.md; the table format changed", want)
	}
	for _, r := range m.Roles() {
		got := map[rbac.Permission]bool{}
		for _, p := range r.Permissions {
			got[p] = true
		}
		exp := map[rbac.Permission]bool{}
		for _, p := range want[r.ID] {
			exp[p] = true
		}
		if !reflect.DeepEqual(got, exp) {
			t.Errorf("role %s grants %v, docs/rbac.md says %v", r.ID, r.Permissions, want[r.ID])
		}
	}
	if len(m.Roles()) != 4 || m.Roles()[0].ID != "admin" {
		t.Fatalf("roles %v", m.Roles())
	}
	for _, p := range []rbac.Permission{rbac.UsersManage, rbac.ProjectsManage, rbac.PoolsManage,
		rbac.AgentsManage, rbac.RegtokensManage, rbac.TasksImport} {
		if !m.GlobalOnly(p) {
			t.Errorf("%s is not global-only", p)
		}
	}
	if m.GlobalOnly(rbac.Read) || m.GlobalOnly(rbac.PipelinesManage) {
		t.Error("a project permission is global-only")
	}
}

// TestProjectRoles covers AE2.
func TestProjectRoles(t *testing.T) {
	m := matrix(t)
	rmLee := principal(m, store.Assignment{Role: "developer"}, store.Assignment{Role: "release_manager", Project: "platform"})
	opsWong := principal(m, store.Assignment{Role: "viewer"}, store.Assignment{Role: "developer", Project: "payments"})
	lowered := principal(m, store.Assignment{Role: "admin"}, store.Assignment{Role: "viewer", Project: "platform"})

	for _, c := range []struct {
		name    string
		p       *rbac.Principal
		perm    rbac.Permission
		project string
		want    bool
	}{
		{"rm.lee approves in platform", rmLee, rbac.ReleasesApprove, "platform", true},
		{"rm.lee approves in payments", rmLee, rbac.ReleasesApprove, "payments", false},
		{"rm.lee manages pipelines in platform", rmLee, rbac.PipelinesManage, "platform", false},
		{"rm.lee manages pipelines in payments", rmLee, rbac.PipelinesManage, "payments", true},
		{"ops.wong manages pipelines in payments", opsWong, rbac.PipelinesManage, "payments", true},
		{"ops.wong manages pipelines in platform", opsWong, rbac.PipelinesManage, "platform", false},
		{"ops.wong reads in platform", opsWong, rbac.Read, "platform", true},
		{"lowered admin reads in platform", lowered, rbac.Read, "platform", true},
		{"lowered admin queues in platform", lowered, rbac.RunsQueue, "platform", false},
		{"lowered admin queues elsewhere", lowered, rbac.RunsQueue, "payments", true},
		{"lowered admin manages users", lowered, rbac.UsersManage, "", true},
		{"lowered admin manages users asked in platform", lowered, rbac.UsersManage, "platform", true},
	} {
		if got := c.p.Can(c.perm, c.project); got != c.want {
			t.Errorf("%s: Can = %v, want %v", c.name, got, c.want)
		}
	}
	for p, want := range map[*rbac.Principal]string{rmLee: "release_manager", lowered: "viewer", opsWong: "viewer"} {
		if got := p.RoleIn("platform"); got != want {
			t.Errorf("RoleIn(platform) = %q, want %q", got, want)
		}
	}
	if got := principal(m).RoleIn("platform"); got != "" {
		t.Errorf("no role: RoleIn = %q", got)
	}
	if !rmLee.CanSomewhere(rbac.ReleasesApprove) || opsWong.CanSomewhere(rbac.ReleasesApprove) {
		t.Error("CanSomewhere")
	}
	if got := opsWong.Projects(); !reflect.DeepEqual(got, []string{"payments"}) || !opsWong.HasGlobalRole() {
		t.Errorf("Projects = %v", got)
	}
}

func TestRequire(t *testing.T) {
	m := matrix(t)
	none := principal(m)
	projectAdmin := principal(m, store.Assignment{Role: "admin", Project: "other"})
	dev := principal(m, store.Assignment{Role: "developer", Project: "platform"})

	req := func(pattern, path string) *http.Request {
		var got *http.Request
		mux := http.NewServeMux()
		mux.HandleFunc(pattern, func(_ http.ResponseWriter, r *http.Request) { got = r })
		mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", path, nil))
		return got
	}
	users := rbac.Route{Method: "POST", Pattern: "/api/users", Perm: rbac.UsersManage}
	me := rbac.Route{Method: "GET", Pattern: "/api/me", Perm: rbac.Authenticated}
	pipelines := rbac.Route{Method: "POST", Pattern: "/api/projects/{p}/pipelines", Perm: rbac.PipelinesManage, Scope: rbac.Project}
	cancel := rbac.Route{Method: "POST", Pattern: "/api/runs/{id}/cancel", Perm: rbac.RunsCancel, Scope: rbac.Project}

	for _, c := range []struct {
		name string
		p    *rbac.Principal
		rt   rbac.Route
		r    *http.Request
		want bool
	}{
		{"no role, authenticated route", none, me, req("/api/me", "/api/me"), true},
		{"no role, permission route", none, users, req("/api/users", "/api/users"), false},
		{"project admin, global-only route", projectAdmin, users, req("/api/users", "/api/users"), false},
		{"project admin, global read", projectAdmin, rbac.Route{Perm: rbac.Read}, req("/api/audit", "/api/audit"), false},
		{"developer in own project", dev, pipelines, req("/api/projects/{p}/pipelines", "/api/projects/platform/pipelines"), true},
		{"developer in other project", dev, pipelines, req("/api/projects/{p}/pipelines", "/api/projects/payments/pipelines"), false},
		{"coarse check", dev, cancel, req("/api/runs/{id}/cancel", "/api/runs/7/cancel"), true},
		{"coarse check, no role", none, cancel, req("/api/runs/{id}/cancel", "/api/runs/7/cancel"), false},
	} {
		if got := rbac.Require(c.p, c.rt, c.r); got != c.want {
			t.Errorf("%s: Require = %v, want %v", c.name, got, c.want)
		}
	}
}
