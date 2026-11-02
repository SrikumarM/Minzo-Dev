// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/batikair/pipelines/internal/server/store"
)

// The text filter matches a name as a substring, and a build number or a run number exactly: part of
// a build number finds nothing, and the whole one finds its run.
func TestListRunsFilterBuildNumberIsExact(t *testing.T) {
	e, _, _ := queueEnv(t)
	var app int64
	e.pool.QueryRow(ctx, "SELECT id FROM pipelines WHERE name = 'app'").Scan(&app)
	a, b := createRun(t, e.pool, app, nil, false), createRun(t, e.pool, app, nil, false)
	for i, run := range []store.Run{a, b} {
		if _, err := e.pool.Exec(ctx, "UPDATE runs SET build_number = $2, name = 'x' WHERE id = $1", run.ID, []string{"20261022.1", "20261022.12"}[i]); err != nil {
			t.Fatal(err)
		}
	}
	admin := e.token(e.user("filter.admin", store.Assignment{Role: "admin"}))
	for _, tc := range []struct {
		q    string
		want []int64
	}{
		{"20261022.1", []int64{a.ID}}, // not 20261022.12 as well
		{"20261022.12", []int64{b.ID}},
		{"20261022", nil},
		{"%2320261022.12", []int64{b.ID}}, // a leading # is ignored
		{"20261022.1", []int64{a.ID}},
	} {
		got := e.do(req{method: "GET", path: "/api/runs?project=platform&q=" + tc.q, bearer: admin}).want(http.StatusOK).json()["items"].([]any)
		var ids []int64
		for _, it := range got {
			ids = append(ids, int64(it.(map[string]any)["id"].(float64)))
		}
		if fmt.Sprint(ids) != fmt.Sprint(tc.want) {
			t.Errorf("q=%s: %v, want %v", tc.q, ids, tc.want)
		}
	}
}
