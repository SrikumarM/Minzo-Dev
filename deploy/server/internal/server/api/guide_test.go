// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/batikair/pipelines/internal/server/store"
)

// guideMatrixRows are the matrix rows of guideRoutes; matrixRows appends them (plan KTD3).
// guide.view is judged on Any assignment, so m.otheradmin, whose only role is in another project,
// reads the Guide too.
func guideMatrixRows() []matrixRow {
	withTasks := func(path string) func(*fixtures, store.User) (string, any) {
		return func(f *fixtures, _ store.User) (string, any) {
			f.e.s.opts.Tasks = catalog(f.e.t)
			return path, nil
		}
	}
	return []matrixRow{
		{"GET", "/api/guide", "yyyynyyy", withTasks("/api/guide")},
		{"GET", "/api/guide/{page}", "yyyynyyy", withTasks("/api/guide/FileCopy")},
	}
}

// TestGuide covers AE14, R51 and R58: the index marks each task's availability and tier meaning,
// a page answers with its blocks, an unknown page is 404, and Own in one project is enough.
func TestGuide(t *testing.T) {
	e := newEnvWith(t, Options{Tasks: catalog(t)})
	devTan := e.token(e.user("dev.tan", store.Assignment{Role: "own", Project: "web"}))
	nobody := e.token(e.user("nobody"))

	type task struct {
		Name, Page, Category, Tier, TierMeaning, Purpose string
		Available                                        bool
	}
	var index struct {
		Tasks      []task
		References []struct{ Page, Title string }
	}
	if err := json.Unmarshal(e.do(req{method: "GET", path: "/api/guide", bearer: devTan}).want(http.StatusOK).Body.Bytes(), &index); err != nil {
		t.Fatal(err)
	}
	byName := map[string]task{}
	available := 0
	for _, tk := range index.Tasks {
		byName[tk.Name] = tk
		if tk.Available {
			available++
		}
	}
	if got, want := byName["FileCopy@1"], (task{Name: "FileCopy@1", Page: "FileCopy", Category: "Utility", Tier: "T1", TierMeaning: "v1",
		Purpose: "Copies the files under a source folder that match a set of glob patterns into a target folder.", Available: true}); got != want {
		t.Errorf("FileCopy@1 = %+v\nwant %+v", got, want)
	}
	if got := byName["CloudCli@1"]; got.Available || got.Tier != "Cloud" || got.TierMeaning != "provider-pluggable via a cloud connection; backlog" || got.Category != "Deploy" {
		t.Errorf("CloudCli@1 = %+v, want not available, Cloud, backlog, Deploy", got)
	}
	// Every task the catalogue ships is marked, so a name written differently in README.md shows.
	if n := len(e.s.opts.Tasks.List()); available != n {
		t.Errorf("%d tasks available, want the %d the catalogue ships", available, n)
	}
	if len(index.References) != 5 || index.References[1].Page != "templates" || index.References[0].Page != "yaml-reference" || index.References[0].Title != "Pipeline YAML reference" {
		t.Errorf("references %+v", index.References)
	}

	var page struct {
		Page, Title string
		Blocks      []struct{ Type string }
	}
	if err := json.Unmarshal(e.do(req{method: "GET", path: "/api/guide/FileCopy", bearer: devTan}).want(http.StatusOK).Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.Page != "FileCopy" || page.Title != "FileCopy@1" || len(page.Blocks) == 0 || page.Blocks[0].Type != "quote" {
		t.Errorf("GET /api/guide/FileCopy = %+v", page)
	}

	e.do(req{method: "GET", path: "/api/guide/no-such-page", bearer: devTan}).want(http.StatusNotFound)
	e.do(req{method: "GET", path: "/api/guide", bearer: nobody}).want(http.StatusForbidden)
}
