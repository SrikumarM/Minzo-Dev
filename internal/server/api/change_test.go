// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/store"
)

// mirroredRun returns a new run of pipeline app whose commit the server's mirror holds.
func (f *fixtures) mirroredRun() int64 {
	p := f.app()
	conn, err := store.ConnectionByID(ctx, f.e.pool, p.ConnectionID)
	if err != nil {
		f.e.t.Fatal(err)
	}
	remote, err := gitprovider.RemoteOf(f.g.sealer, conn, p.Repo)
	if err != nil {
		f.e.t.Fatal(err)
	}
	m := f.e.s.opts.Mirrors.Mirror(p.RepositoryID, remote)
	if err := m.Fetch(ctx); err != nil {
		f.e.t.Fatal(err)
	}
	sha, err := m.RevParse(ctx, "refs/heads/main")
	if err != nil {
		f.e.t.Fatal(err)
	}
	id := f.run(nil, false)
	if _, err := f.e.pool.Exec(ctx, "UPDATE runs SET source_sha = $2 WHERE id = $1", id, sha); err != nil {
		f.e.t.Fatal(err)
	}
	return id
}

// changeMatrixRows are the matrix rows of this unit's routes; matrixRows appends them (plan KTD3).
func changeMatrixRows() []matrixRow {
	return []matrixRow{
		{"GET", "/api/runs/{id}/change", "yyyynhyh", func(f *fixtures, _ store.User) (string, any) {
			return "/api/runs/" + itoa(f.mirroredRun()) + "/change", nil
		}},
		{"GET", "/api/runs/facets", "yyyynhyy", func(f *fixtures, _ store.User) (string, any) {
			f.run(nil, false)
			return "/api/runs/facets?project=matrix", nil
		}},
	}
}

// TestRunChange covers ADR 0026: the commit of a run from the server's mirror, with its subject,
// body, author, short SHA, parent and changed paths; a root commit lists its files; a commit the
// mirror lacks is 404 commit_unavailable; a run the caller cannot see is 404 as ever.
func TestRunChange(t *testing.T) {
	e := newGitEnv(t, "")
	repo := e.host.Repo(t, "team/app")
	first := repo.Commit("main", "Add pipeline", map[string]string{"pipeline.yml": paramPipeline})
	e.connection("repos", "generic-git", nil)
	pl := e.call("POST", "/api/projects/platform/pipelines", map[string]any{"name": "app", "connection": "repos",
		"repo": "team/app", "defaultBranch": "main", "yamlPath": "pipeline.yml"}).want(http.StatusCreated).json()
	queue := "/api/projects/platform/pipelines/" + itoa(int64(pl["id"].(float64))) + "/runs"
	files := map[string]string{"docs/a.md": "a"}
	for i := range 250 {
		files["gen/f"+strings.Repeat("x", i%7)+itoa(int64(i))+".txt"] = "x"
	}
	second := repo.Commit("main", "Add cart\n\nThe cart page and its tests.\nSecond line.", files)
	one := e.call("POST", queue, map[string]any{"branch": "main"}).want(http.StatusCreated).json()

	type change struct {
		SHA, ShortSHA, Subject, Body, Author, Parent string
		Paths                                        []string
		TotalPaths                                   int
	}
	get := func(run any, token string) resp {
		return e.do(req{method: "GET", path: "/api/runs/" + itoa(int64(run.(float64))) + "/change", bearer: token})
	}
	var c change
	decodeBody(t, get(one["id"], e.admin).want(http.StatusOK), &c)
	if c.SHA != second || c.ShortSHA != second[:8] || c.Subject != "Add cart" || c.Body != "The cart page and its tests.\nSecond line." ||
		c.Parent != first || c.Author == "" || c.TotalPaths != 251 || len(c.Paths) != 200 {
		t.Fatalf("change %+v (%d paths)", c, len(c.Paths))
	}
	if c.Paths[0] != "docs/a.md" {
		t.Fatalf("paths start %v", c.Paths[:2])
	}

	// The first commit has no parent: its files are its changes.
	if _, err := e.pool.Exec(ctx, "UPDATE runs SET source_sha = $2 WHERE id = $1", int64(one["id"].(float64)), first); err != nil {
		t.Fatal(err)
	}
	decodeBody(t, get(one["id"], e.admin).want(http.StatusOK), &c)
	if c.Parent != "" || c.Subject != "Add pipeline" || len(c.Paths) != 1 || c.Paths[0] != "pipeline.yml" || c.TotalPaths != 1 {
		t.Fatalf("root commit %+v", c)
	}

	// A commit the mirror no longer has, and a run without one.
	if _, err := e.pool.Exec(ctx, "UPDATE runs SET source_sha = $2 WHERE id = $1", int64(one["id"].(float64)), strings.Repeat("a", 40)); err != nil {
		t.Fatal(err)
	}
	if got := get(one["id"], e.admin); got.Code != http.StatusNotFound || got.code() != "commit_unavailable" {
		t.Fatalf("a commit the mirror lacks: %d %s", got.Code, got.Body.String())
	}
	if _, err := e.pool.Exec(ctx, "UPDATE runs SET source_sha = '' WHERE id = $1", int64(one["id"].(float64))); err != nil {
		t.Fatal(err)
	}
	get(one["id"], e.admin).want(http.StatusNotFound)

	e.do(req{method: "GET", path: "/api/runs/999999/change", bearer: e.admin}).want(http.StatusNotFound)
	other := e.token(e.user("other", store.Assignment{Role: "admin", Project: "other"}))
	get(one["id"], other).want(http.StatusNotFound)
}

// TestRunFacets covers ADR 0026: the values the Runs filters offer come from the project's newest
// runs the caller sees, each list sorted and without repeats, and an Own caller sees only their own
// runs' values; a project the caller has no role in is 404 and ?project= is required.
func TestRunFacets(t *testing.T) {
	e, _, _ := queueEnv(t)
	mk := func(branch, by string, user int64) {
		t.Helper()
		r := runOf(e, nil, false)
		if _, err := e.pool.Exec(ctx, "UPDATE runs SET source_branch = $2, requested_for = $3, requested_by_user_id = nullif($4::bigint, 0) WHERE id = $1",
			r.ID, branch, by, user); err != nil {
			t.Fatal(err)
		}
	}
	e.scopedRole("run-own", "runs.view own", "pipelines.view all")
	bob := e.user("bob", store.Assignment{Role: "run-own", Project: "platform"})
	mk("refs/heads/main", "octo", 0)
	mk("refs/heads/feature/x", "bob", bob.ID)
	mk("refs/heads/main", "octo", 0)
	var f struct{ Repositories, Requesters, Branches []string }
	get := func(q, token string) resp {
		return e.do(req{method: "GET", path: "/api/runs/facets" + q, bearer: token})
	}
	decodeBody(t, get("?project=platform", e.admin).want(http.StatusOK), &f)
	if strings.Join(f.Repositories, ",") != "team/app" || strings.Join(f.Requesters, ",") != "bob,octo" || strings.Join(f.Branches, ",") != "feature/x,main" {
		t.Fatalf("facets %+v", f)
	}
	decodeBody(t, get("?project=PLATFORM", e.token(bob)).want(http.StatusOK), &f)
	if strings.Join(f.Requesters, ",") != "bob" || strings.Join(f.Branches, ",") != "feature/x" {
		t.Fatalf("own facets %+v", f)
	}
	get("", e.admin).want(http.StatusBadRequest)
	decodeBody(t, get("?project=nothing", e.admin).want(http.StatusOK), &f)
	if len(f.Repositories)+len(f.Requesters)+len(f.Branches) != 0 {
		t.Fatalf("facets of no project %+v", f)
	}
	get("?project=platform", e.token(e.user("other", store.Assignment{Role: "admin", Project: "other"}))).want(http.StatusNotFound)
}
