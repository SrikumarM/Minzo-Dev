// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/batikair/pipelines/internal/server/store"
)

// favouriteMatrixRows are the matrix rows of this unit's routes; matrixRows appends them (plan KTD3).
func favouriteMatrixRows() []matrixRow {
	star := func(f *fixtures, _ store.User) (string, any) {
		return "/api/projects/matrix/pipelines/" + itoa(f.app().ID) + "/favourite", nil
	}
	return []matrixRow{
		{"PUT", "/api/projects/{p}/pipelines/{id}/favourite", "yyyynnyh", star},
		{"DELETE", "/api/projects/{p}/pipelines/{id}/favourite", "yyyynnyh", star},
	}
}

type pipelineItem struct {
	ID        int64
	Name      string
	Favourite bool
}

// TestFavouriteRoutes covers ADR 0026: a star is the caller's own, idempotent to add and to remove
// (204 both times), shown as favourite on the project's list, which ?favourite=true narrows and
// pages; a pipeline the caller cannot see is 404 as elsewhere; no audit row; at most 200 a user.
func TestFavouriteRoutes(t *testing.T) {
	e, _, _ := queueEnv(t)
	repoID := e.count("SELECT repository_id FROM pipelines WHERE name = 'app'")
	for i := range 3 {
		if _, err := e.pool.Exec(ctx, `INSERT INTO pipelines (project_id, name, repository_id, default_branch, yaml_path, status_name)
			SELECT project_id, 'p' || $1::integer, repository_id, 'main', 'pipeline.yml', 'p' || $1::integer FROM pipelines WHERE name = 'app' AND repository_id = $2`, i, repoID); err != nil {
			t.Fatal(err)
		}
	}
	e.scopedRole("pipe-view", "pipelines.view all")
	ann := e.token(e.user("ann", store.Assignment{Role: "pipe-view", Project: "platform"}))
	bob := e.token(e.user("bob", store.Assignment{Role: "pipe-view", Project: "platform"}))
	outsider := e.token(e.user("outsider", store.Assignment{Role: "admin", Project: "other"}))
	ids := map[string]int64{}
	rows, err := e.pool.Query(ctx, "SELECT name, id FROM pipelines")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var n string
		var id int64
		rows.Scan(&n, &id)
		ids[n] = id
	}
	rows.Close()
	path := func(name string) string {
		return fmt.Sprintf("/api/projects/platform/pipelines/%d/favourite", ids[name])
	}
	do := func(method, path, token string) resp { return e.do(req{method: method, path: path, bearer: token}) }
	listOf := func(token, q string) (out []pipelineItem, next *string) {
		t.Helper()
		var l struct {
			Items      []pipelineItem
			NextCursor *string
		}
		decodeBody(t, do("GET", "/api/projects/platform/pipelines"+q, token).want(http.StatusOK), &l)
		return l.Items, l.NextCursor
	}
	names := func(items []pipelineItem) (out []string) {
		for _, p := range items {
			out = append(out, p.Name)
		}
		return out
	}

	for range 2 {
		do("PUT", path("p1"), ann).want(http.StatusNoContent)
	}
	do("PUT", path("p2"), ann).want(http.StatusNoContent)
	do("PUT", path("app"), bob).want(http.StatusNoContent)
	items, _ := listOf(ann, "")
	if len(items) != 4 {
		t.Fatalf("pipelines %v", names(items))
	}
	for _, p := range items {
		if p.Favourite != (p.Name == "p1" || p.Name == "p2") {
			t.Errorf("ann's star on %s: %v", p.Name, p.Favourite)
		}
	}
	if got, _ := listOf(ann, "?favourite=true"); fmt.Sprint(names(got)) != "[p1 p2]" {
		t.Fatalf("starred pipelines of ann %v", names(got))
	}
	if got, _ := listOf(bob, "?favourite=true"); fmt.Sprint(names(got)) != "[app]" {
		t.Fatalf("starred pipelines of bob %v", names(got))
	}
	got, next := listOf(ann, "?favourite=true&limit=1")
	if fmt.Sprint(names(got)) != "[p1]" || next == nil {
		t.Fatalf("first starred page %v %v", names(got), next)
	}
	if got, next = listOf(ann, "?favourite=true&limit=1&cursor="+*next); fmt.Sprint(names(got)) != "[p2]" {
		t.Fatalf("second starred page %v", names(got))
	}
	if got, _ = listOf(ann, "?favourite=true&limit=1&cursor="+*next); len(got) != 0 {
		t.Fatalf("past the last star %v", names(got))
	}

	for range 2 {
		do("DELETE", path("p1"), ann).want(http.StatusNoContent)
	}
	if got, _ := listOf(ann, "?favourite=true"); fmt.Sprint(names(got)) != "[p2]" {
		t.Fatalf("after the unstar %v", names(got))
	}
	do("PUT", "/api/projects/platform/pipelines/999999/favourite", ann).want(http.StatusNotFound)
	do("PUT", path("app"), outsider).want(http.StatusForbidden) // no pipelines.view in platform
	do("PUT", "/api/projects/platform/pipelines/x/favourite", ann).want(http.StatusNotFound)
	if n := e.count("SELECT count(*) FROM audit_log WHERE action LIKE '%favourite%'"); n != 0 {
		t.Fatalf("%d audit rows for stars", n)
	}

	// At most 200 stars a user.
	if _, err := e.pool.Exec(ctx, `INSERT INTO pipelines (project_id, name, repository_id, default_branch, yaml_path, status_name)
		SELECT project_id, 'm' || n, repository_id, 'main', 'pipeline.yml', 'm' || n FROM pipelines, generate_series(1, 200) n WHERE name = 'app'`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO pipeline_favourites (user_id, pipeline_id) SELECT $1, id FROM pipelines WHERE name LIKE 'm%' LIMIT 199`, e.userID("ann")); err != nil {
		t.Fatal(err)
	}
	var extra int64
	e.pool.QueryRow(ctx, "SELECT id FROM pipelines WHERE name NOT LIKE 'm%' AND name = 'p0'").Scan(&extra)
	if got := do("PUT", fmt.Sprintf("/api/projects/platform/pipelines/%d/favourite", extra), ann); got.Code != http.StatusConflict || got.code() != "too_many_favourites" {
		t.Fatalf("201st star: %d %s", got.Code, got.Body.String())
	}
	do("PUT", path("p2"), ann).want(http.StatusNoContent) // already starred
}
