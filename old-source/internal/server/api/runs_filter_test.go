// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/server/store"
)

// TestListRunsFilters covers ADR 0026: q, state, repository, requestedFor, branch and pinned narrow
// GET /api/runs, a bad state is 400, items carry requestedFor, attempt and pinned, and an Own
// caller's filters work over their own runs only.
func TestListRunsFilters(t *testing.T) {
	e, _, _ := queueEnv(t)
	var app int64
	e.pool.QueryRow(ctx, "SELECT id FROM pipelines WHERE name = 'app'").Scan(&app)
	ann := e.user("ann.lee", store.Assignment{Role: "admin"})
	set := func(r store.Run, sql string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, "UPDATE runs SET "+sql+" WHERE id = $1", append([]any{r.ID}, args...)...); err != nil {
			t.Fatal(err)
		}
	}
	a, b, c := createRun(t, e.pool, app, nil, false), createRun(t, e.pool, app, nil, false), createRun(t, e.pool, app, nil, true)
	set(a, "name = '1 Fix login', status = 'completed', result = 'Failed', finished_at = now(), requested_for = 'octo'")
	set(b, "name = '1 Add cart', status = 'completed', result = 'Succeeded', finished_at = now(), requested_for = 'Ann Lee', requested_by_user_id = $2, source_branch = 'refs/heads/feature/cart', attempt = 2", ann.ID)
	set(c, "name = '1 Running one', requested_for = 'octo'")
	if _, _, err := store.PinRun(ctx, e.pool, a.ID, ann.ID, ""); err != nil {
		t.Fatal(err)
	}

	type item struct {
		ID           int64
		RequestedFor string
		Attempt      int
		Pinned       bool
	}
	get := func(token, query string) (out []item, code int) {
		t.Helper()
		r := e.do(req{method: "GET", path: "/api/runs?project=platform" + query, bearer: token})
		if r.Code != http.StatusOK {
			return nil, r.Code
		}
		var p struct{ Items []item }
		decodeBody(t, r, &p)
		return p.Items, r.Code
	}
	ids := func(items []item) (out []int64) {
		for _, it := range items {
			out = append(out, it.ID)
		}
		return out
	}
	for _, tc := range []struct {
		query string
		want  []int64
	}{
		{"", []int64{c.ID, b.ID, a.ID}},
		{"&q=LOGIN", []int64{a.ID}},
		{"&q=app", []int64{c.ID, b.ID, a.ID}},
		{"&q=2", []int64{b.ID}}, // the runs are numbered 1 to 3, and no name or build number holds a 2
		{"&state=failed", []int64{a.ID}},
		{"&state=succeeded", []int64{b.ID}},
		{"&state=running", []int64{c.ID}},
		{"&repository=TEAM/APP", []int64{c.ID, b.ID, a.ID}},
		{"&repository=team/other", nil},
		{"&requestedFor=octo", []int64{c.ID, a.ID}},
		{"&requestedFor=ann", []int64{b.ID}},
		{"&branch=feature/cart", []int64{b.ID}},
		{"&branch=main&state=failed", []int64{a.ID}},
		{"&pinned=true", []int64{a.ID}},
	} {
		got, code := get(e.admin, tc.query)
		if code != http.StatusOK || !slices.Equal(ids(got), tc.want) {
			t.Errorf("%q: %v (status %d), want %v", tc.query, ids(got), code, tc.want)
		}
	}
	got, _ := get(e.admin, "")
	if got[0].RequestedFor != "octo" || got[1].RequestedFor != "Ann Lee" || got[1].Attempt != 2 || got[0].Attempt != 1 || !got[2].Pinned || got[0].Pinned {
		t.Fatalf("items %+v", got)
	}
	if _, code := get(e.admin, "&state=weird"); code != http.StatusBadRequest {
		t.Fatalf("bad state: %d", code)
	}
	if _, code := get(e.admin, "&q="+strings.Repeat("a", 201)); code != http.StatusBadRequest {
		t.Fatalf("long q: %d", code)
	}

	e.scopedRole("run-own", "runs.view own", "pipelines.view all")
	bob := e.user("bob", store.Assignment{Role: "run-own", Project: "platform"})
	set(b, "requested_by_user_id = $2", bob.ID)
	if got, _ := get(e.token(bob), "&q=cart"); fmt.Sprint(ids(got)) != fmt.Sprint([]int64{b.ID}) {
		t.Fatalf("own caller's search %v", ids(got))
	}
	if got, _ := get(e.token(bob), "&q=login"); len(got) != 0 {
		t.Fatalf("own caller found a run they do not own: %v", ids(got))
	}
}

// TestRunDetailAttemptRepositories covers ADR 0026: GET /api/runs/{id} adds the attempt, the
// repositories the run pinned (self first, with the connection's name) and the attempt of each
// artifact.
func TestRunDetailAttemptRepositories(t *testing.T) {
	e, queue, head := queueEnv(t)
	run := e.call("POST", queue, map[string]any{"branch": "main"}).want(http.StatusCreated).json()
	id := int64(run["id"].(float64))
	if _, err := e.pool.Exec(ctx, "UPDATE runs SET attempt = 3 WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	var disp int64
	if err := e.pool.QueryRow(ctx, "INSERT INTO dispatches (pool_id, run_id) SELECT id, $1 FROM pools LIMIT 1 RETURNING id", id).Scan(&disp); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO artifacts (run_id, dispatch_id, name, object_key, sha256, size, attempt) VALUES ($1, $2, 'drop', 'k/drop', $3, 3, 2)`,
		id, disp, strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	var d struct {
		Attempt      int
		RequestedFor string
		Repositories []struct{ Alias, Path, Connection, Ref, SHA string }
		Artifacts    []struct {
			Name    string
			Attempt int
		}
	}
	decodeBody(t, e.do(req{method: "GET", path: "/api/runs/" + itoa(id), bearer: e.admin}).want(http.StatusOK), &d)
	if d.Attempt != 3 || d.RequestedFor != "admin" || len(d.Repositories) != 1 || d.Repositories[0].Alias != "self" || d.Repositories[0].Path != "team/app" ||
		d.Repositories[0].Connection != "repos" || d.Repositories[0].Ref != "refs/heads/main" || d.Repositories[0].SHA != head ||
		len(d.Artifacts) != 1 || d.Artifacts[0].Attempt != 2 {
		t.Fatalf("detail %+v", d)
	}
}
