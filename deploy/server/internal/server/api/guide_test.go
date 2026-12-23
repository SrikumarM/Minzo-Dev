// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"strings"
	"testing"

	"minzo.dev/minzo/docs"
	"minzo.dev/minzo/internal/server/store"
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
		{"GET", "/api/guide/charts/{file}", "yyyynyyy", func(f *fixtures, _ store.User) (string, any) { return "/api/guide/charts/" + aChart(f.e.t), nil }},
	}
}

// aChart names one drawn chart file in docs/charts.
func aChart(t *testing.T) string {
	t.Helper()
	files, err := fs.Glob(docs.FS, "charts/*-dark.svg")
	if err != nil || len(files) == 0 {
		t.Fatalf("no drawn chart: %v", err)
	}
	return strings.TrimPrefix(files[0], "charts/")
}

// TestGuide covers AE14, R51 and R58: the index marks each task's availability and tier meaning,
// a page answers with its blocks, an unknown page is 404, and Own in one project is enough.
func TestGuide(t *testing.T) {
	e := newEnvWith(t, Options{Tasks: catalog(t)})
	devTan := e.token(e.user("dev.tan", store.Assignment{Role: "own", Project: "web"}))
	nobody := e.token(e.user("nobody"))

	type task struct {
		Name, Page, Category, Tier, TierMeaning, Purpose string
	}
	var index struct {
		Tasks      []task
		References []struct{ Page, Title string }
		Sections   []struct {
			Title string
			Pages []struct{ Page, Title string }
		}
	}
	if err := json.Unmarshal(e.do(req{method: "GET", path: "/api/guide", bearer: devTan}).want(http.StatusOK).Body.Bytes(), &index); err != nil {
		t.Fatal(err)
	}
	byName := map[string]task{}
	for _, tk := range index.Tasks {
		byName[tk.Name] = tk
	}
	if got, want := byName["FileCopy@1"], (task{Name: "FileCopy@1", Page: "FileCopy", Category: "Utility", Tier: "T1", TierMeaning: "v1",
		Purpose: "Copies the files under a source folder that match a set of glob patterns into a target folder."}); got != want {
		t.Errorf("FileCopy@1 = %+v\nwant %+v", got, want)
	}
	// A task this build does not ship is left out, and so is its page.
	if got, ok := byName["CloudFileCopy@1"]; ok {
		t.Errorf("CloudFileCopy@1 = %+v, want it left out", got)
	}
	e.do(req{method: "GET", path: "/api/guide/CloudFileCopy", bearer: devTan}).want(http.StatusNotFound)
	// Every task the catalogue ships is listed, so a name written differently in README.md shows.
	if n := len(e.s.opts.Tasks.List()); len(index.Tasks) != n {
		t.Errorf("%d tasks listed, want the %d the catalogue ships", len(index.Tasks), n)
	}
	if len(index.References) != 5 || index.References[1].Page != "templates" || index.References[0].Page != "yaml-reference" || index.References[0].Title != "Pipeline YAML reference" {
		t.Errorf("references %+v", index.References)
	}
	// The page tree's documentation pages, with a nested page's id flattened (api/rest.md).
	if len(index.Sections) == 0 || index.Sections[0].Title != "Get started" {
		t.Errorf("sections %+v", index.Sections)
	}
	e.do(req{method: "GET", path: "/api/guide/api-rest", bearer: devTan}).want(http.StatusOK)

	// A drawn chart is an SVG that, opened on its own, runs no script; any other name is not found.
	r := e.do(req{method: "GET", path: "/api/guide/charts/" + aChart(t), bearer: devTan}).want(http.StatusOK)
	if h := r.Header(); h.Get("Content-Type") != "image/svg+xml" || h.Get("Content-Security-Policy") != "default-src 'none'; style-src 'unsafe-inline'" || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("chart headers %v", h)
	}
	e.do(req{method: "GET", path: "/api/guide/charts/embed.go", bearer: devTan}).want(http.StatusNotFound)
	e.do(req{method: "GET", path: "/api/guide/charts/" + aChart(t), bearer: nobody}).want(http.StatusForbidden)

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
