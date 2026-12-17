// SPDX-License-Identifier: Apache-2.0

package rbac_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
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

// TestMatrixMatchesDocs checks the catalogue and the seeded roles against the permission matrix
// in docs/rbac.md (plan R76).
func TestMatrixMatchesDocs(t *testing.T) {
	m := matrix(t)
	doc, err := os.ReadFile("../../../docs/rbac.md")
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{"admin", "user", "viewer", "own", "release_manager", "developer"}
	want := map[string]map[rbac.Permission]rbac.Scope{}
	var order []rbac.Permission
	_, table, _ := strings.Cut(string(doc), "## Permission matrix")
	table, _, _ = strings.Cut(table, "\nNotes:")
	for _, line := range strings.Split(table, "\n") {
		cells := strings.Split(line, "|")
		if len(cells) != 13 || !strings.HasPrefix(strings.TrimSpace(cells[1]), "`") {
			continue
		}
		perm := rbac.Permission(strings.Trim(strings.TrimSpace(cells[1]), "`"))
		order = append(order, perm)
		e, ok := rbac.Lookup(perm)
		judged, _ := e.Judged.MarshalText()
		if !ok || strings.ToLower(strings.TrimSpace(cells[4])) != string(judged) || (strings.TrimSpace(cells[5]) == "yes") != e.Ownable {
			t.Errorf("docs/rbac.md row %s does not match the catalogue entry %+v", perm, e)
		}
		for i, id := range ids {
			if want[id] == nil {
				want[id] = map[rbac.Permission]rbac.Scope{}
			}
			switch strings.TrimSpace(cells[6+i]) {
			case "All":
				want[id][perm] = rbac.All
			case "Own":
				want[id][perm] = rbac.Own
			}
		}
	}
	var catalogue []rbac.Permission
	for _, e := range rbac.Catalogue {
		catalogue = append(catalogue, e.ID)
	}
	if !slices.Equal(order, catalogue) {
		t.Fatalf("docs/rbac.md lists %v, the catalogue in menu order is %v", order, catalogue)
	}
	var got []string
	for _, r := range m.Roles() {
		got = append(got, r.ID)
		if !reflect.DeepEqual(r.Grants, want[r.ID]) {
			t.Errorf("role %s grants %v, docs/rbac.md says %v", r.ID, r.Grants, want[r.ID])
		}
	}
	if !slices.Equal(got, []string{"admin", "user", "viewer", "own", "developer", "release_manager"}) {
		t.Errorf("roles %v", got)
	}
}

// TestCatalogue: every permission's area view is in the catalogue, so access can judge it, and
// ids are unique.
func TestCatalogue(t *testing.T) {
	seen := map[rbac.Permission]bool{}
	for _, e := range rbac.Catalogue {
		if seen[e.ID] {
			t.Errorf("%s twice", e.ID)
		}
		seen[e.ID] = true
		if _, ok := rbac.Lookup(rbac.View(e.ID)); !ok {
			t.Errorf("%s: no %s in the catalogue", e.ID, rbac.View(e.ID))
		}
	}
	if rbac.View(rbac.RunsStageStart) != rbac.RunsView || rbac.View(rbac.EnvironmentsChecksEdit) != rbac.EnvironmentsView ||
		rbac.View(rbac.PipelinesFoldersCreate) != rbac.PipelinesView || rbac.View(rbac.RegTokensRenew) != rbac.RegTokensView {
		t.Error("View")
	}
}

// TestProjectRoles: global roles and the roles in a project add up, and several roles in one place do
// too (ADR 0072).
func TestProjectRoles(t *testing.T) {
	m := matrix(t)
	rmLee := principal(m, store.Assignment{Role: "developer"}, store.Assignment{Role: "release_manager", Project: "platform"})
	opsWong := principal(m, store.Assignment{Role: "viewer"}, store.Assignment{Role: "developer", Project: "payments"})
	admin := principal(m, store.Assignment{Role: "admin"}, store.Assignment{Role: "viewer", Project: "platform"})
	both := principal(m, store.Assignment{Role: "developer", Project: "platform"}, store.Assignment{Role: "release_manager", Project: "platform"})

	for _, c := range []struct {
		name    string
		p       *rbac.Principal
		perm    rbac.Permission
		project string
		want    bool
	}{
		{"rm.lee approves in platform", rmLee, rbac.ApprovalsDecide, "platform", true},
		{"rm.lee approves in payments", rmLee, rbac.ApprovalsDecide, "payments", false},
		{"rm.lee creates pipelines in platform", rmLee, rbac.PipelinesCreate, "platform", true},
		{"rm.lee creates pipelines in payments", rmLee, rbac.PipelinesCreate, "payments", true},
		{"ops.wong creates pipelines in payments", opsWong, rbac.PipelinesCreate, "payments", true},
		{"ops.wong creates pipelines in platform", opsWong, rbac.PipelinesCreate, "platform", false},
		{"ops.wong views runs in platform", opsWong, rbac.RunsView, "platform", true},
		{"an admin who is also a viewer in platform queues there", admin, rbac.RunsQueue, "platform", true},
		{"an admin edits users asked in platform", admin, rbac.UsersEdit, "platform", true},
		{"two roles in platform: creates pipelines", both, rbac.PipelinesCreate, "platform", true},
		{"two roles in platform: approves", both, rbac.ApprovalsDecide, "platform", true},
		{"two roles in platform: nothing in payments", both, rbac.RunsView, "payments", false},
	} {
		if got := c.p.Can(c.perm, c.project); got != c.want {
			t.Errorf("%s: Can = %v, want %v", c.name, got, c.want)
		}
	}
	for _, c := range []struct {
		role, project string
		want          bool
	}{
		{"developer", "platform", true}, {"developer", "", true}, {"release_manager", "platform", true},
		{"release_manager", "payments", false}, {"release_manager", "", false}, {"viewer", "platform", false},
	} {
		if got := rmLee.Holds(c.role, c.project); got != c.want {
			t.Errorf("rm.lee Holds(%s, %q) = %v", c.role, c.project, got)
		}
	}
	if !rmLee.CanSomewhere(rbac.ApprovalsDecide) || opsWong.CanSomewhere(rbac.ApprovalsDecide) {
		t.Error("CanSomewhere")
	}
	if got := opsWong.Projects(); !reflect.DeepEqual(got, []string{"payments"}) || !opsWong.HasGlobalRole() {
		t.Errorf("Projects = %v", got)
	}
}

// TestScope: the widest scope of the roles that count wins, so Own next to All is All;
// Global-judged permissions read the global assignments, Any-judged ones take the widest, and
// Admin holds every catalogue permission without role_grants rows.
func TestScope(t *testing.T) {
	m := matrix(t)
	devTan := principal(m, store.Assignment{Role: "viewer"}, store.Assignment{Role: "own", Project: "web"})
	ownFirst := principal(m, store.Assignment{Role: "own"}, store.Assignment{Role: "viewer", Project: "web"})
	otherAdmin := principal(m, store.Assignment{Role: "admin", Project: "other"})
	onlyOwn := principal(m, store.Assignment{Role: "own", Project: "web"})
	admin := principal(m, store.Assignment{Role: "admin"})

	for _, c := range []struct {
		name    string
		p       *rbac.Principal
		perm    rbac.Permission
		project string
		want    rbac.Scope
	}{
		{"viewer, own in web: runs in web", devTan, rbac.RunsView, "web", rbac.All},
		{"viewer, own in web: runs in platform", devTan, rbac.RunsView, "platform", rbac.All},
		{"viewer, own in web: environments in web", devTan, rbac.EnvironmentsView, "web", rbac.All},
		{"own, viewer in web: runs in web", ownFirst, rbac.RunsView, "web", rbac.All},
		{"own, viewer in web: cancel runs in web", ownFirst, rbac.RunsCancel, "web", rbac.Own},
		{"own, viewer in web: runs in platform", ownFirst, rbac.RunsView, "platform", rbac.Own},
		{"admin in other: users asked in other", otherAdmin, rbac.UsersView, "other", rbac.None},
		{"admin in other: runs in other", otherAdmin, rbac.RunsCancel, "other", rbac.All},
		{"own in web only: guide", onlyOwn, rbac.GuideView, "", rbac.All},
		{"own in web only: guide asked in platform", onlyOwn, rbac.GuideView, "platform", rbac.All},
		{"own in web only: runs globally", onlyOwn, rbac.RunsView, "", rbac.None},
		{"admin: regtokens.rotate, which has no grant rows", admin, rbac.RegTokensRotate, "", rbac.All},
		{"admin: a permission outside the catalogue", admin, rbac.Permission("runs.purge"), "", rbac.None},
	} {
		if got := c.p.Scope(c.perm, c.project); got != c.want {
			t.Errorf("%s: Scope = %v, want %v", c.name, got, c.want)
		}
	}
	var rows int
	if err := storetest.New(t).QueryRow(context.Background(), "SELECT count(*) FROM role_grants WHERE role_id = 'admin'").Scan(&rows); err != nil || rows != 0 {
		t.Errorf("admin has %d role_grants rows: %v", rows, err)
	}

	v := ownFirst.Visibility(rbac.RunsView)
	if want := (store.Visibility{Global: "own", Projects: map[string]string{"web": "all"}, User: ownFirst.User.ID}); !reflect.DeepEqual(v, want) {
		t.Errorf("Visibility = %+v, want %+v", v, want)
	}
	global, projects := ownFirst.Effective()
	if global[rbac.RunsView] != rbac.Own || projects["web"][rbac.RunsView] != rbac.All || projects["web"][rbac.RunsCancel] != rbac.Own || len(projects) != 1 {
		t.Errorf("Effective = %v, %v", global, projects)
	}
	if _, ok := projects["web"][rbac.UsersView]; ok {
		t.Error("Effective lists a permission held at None")
	}
}

func TestRequire(t *testing.T) {
	m := matrix(t)
	none := principal(m)
	projectAdmin := principal(m, store.Assignment{Role: "admin", Project: "other"})
	dev := principal(m, store.Assignment{Role: "developer", Project: "platform"})
	own := principal(m, store.Assignment{Role: "own", Project: "platform"})

	req := func(pattern, path string) *http.Request {
		var got *http.Request
		mux := http.NewServeMux()
		mux.HandleFunc(pattern, func(_ http.ResponseWriter, r *http.Request) { got = r })
		mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", path, nil))
		return got
	}
	users := rbac.Route{Method: "POST", Pattern: "/api/users", Perm: rbac.UsersCreate}
	me := rbac.Route{Method: "GET", Pattern: "/api/me", Perm: rbac.Authenticated}
	pipelines := rbac.Route{Method: "POST", Pattern: "/api/projects/{p}/pipelines", Perm: rbac.PipelinesCreate, Judged: rbac.Project}
	cancel := rbac.Route{Method: "POST", Pattern: "/api/runs/{id}/cancel", Perm: rbac.RunsCancel, Judged: rbac.Project}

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
		{"project admin, global read", projectAdmin, rbac.Route{Perm: rbac.AuditView}, req("/api/audit", "/api/audit"), false},
		{"developer in own project", dev, pipelines, req("/api/projects/{p}/pipelines", "/api/projects/platform/pipelines"), true},
		{"developer in other project", dev, pipelines, req("/api/projects/{p}/pipelines", "/api/projects/payments/pipelines"), false},
		{"coarse check", dev, cancel, req("/api/runs/{id}/cancel", "/api/runs/7/cancel"), true},
		{"coarse check, no role", none, cancel, req("/api/runs/{id}/cancel", "/api/runs/7/cancel"), false},
		{"coarse check, own scope passes", own, cancel, req("/api/runs/{id}/cancel", "/api/runs/7/cancel"), true},
	} {
		if got := rbac.Require(c.p, c.rt, c.r); got != c.want {
			t.Errorf("%s: Require = %v, want %v", c.name, got, c.want)
		}
	}
}
