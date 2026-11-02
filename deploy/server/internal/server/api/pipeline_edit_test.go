// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"testing"

	"github.com/batikair/pipelines/internal/server/store"
)

// Edit renames a pipeline and moves its file and branch, keeping the status name and queueing a
// rules refresh; Delete removes a pipeline that has no runs and refuses one that has.
func TestPipelineEditDelete(t *testing.T) {
	e := newGitEnv(t, "")
	e.host.Repo(t, "team/app").Commit("main", "init", map[string]string{"pipeline.yml": minimalPipeline, "ci/other.yaml": minimalPipeline})
	e.connection("repos", "generic-git", nil)
	create := func(name string) int64 {
		got := e.call("POST", "/api/projects/platform/pipelines", map[string]any{"name": name, "connection": "repos", "repo": "team/app",
			"defaultBranch": "main", "yamlPath": "pipeline.yml"}).want(http.StatusCreated).json()
		return int64(got["id"].(float64))
	}
	app, other := create("app"), create("other")
	settings := func(id int64) string { return "/api/projects/platform/pipelines/" + itoa(id) + "/settings" }
	refreshes := func(id int64) int {
		return e.count("SELECT count(*) FROM trigger_events WHERE kind = 'refresh' AND pipeline_id = $1", id)
	}

	got := e.call("PATCH", settings(app), map[string]any{"name": "App-Renamed", "yamlPath": "ci/other.yaml", "defaultBranch": "refs/heads/dev"}).
		want(http.StatusOK).json()
	if got["name"] != "App-Renamed" || got["yamlPath"] != "ci/other.yaml" || got["defaultBranch"] != "dev" || got["statusName"] != "app" {
		t.Fatalf("edited %v", got)
	}
	if n := refreshes(app); n != 2 {
		t.Errorf("%d refresh events after a path change, want 2", n)
	}
	e.call("PATCH", settings(app), map[string]any{"name": "app-final"}).want(http.StatusOK) // a rename alone refreshes nothing
	if n := refreshes(app); n != 2 {
		t.Errorf("%d refresh events after a rename, want 2", n)
	}
	if n := e.count("SELECT count(*) FROM audit_log WHERE action = 'pipeline.update' AND target_id = $1", itoa(app)); n != 2 {
		t.Errorf("%d pipeline.update audit rows, want 2", n)
	}
	e.call("PATCH", settings(app), map[string]any{"name": "OTHER"}).want(http.StatusConflict) // names ignore case
	for _, bad := range []map[string]any{{"name": ""}, {"yamlPath": "../x.yml"}, {"yamlPath": ""}, {"defaultBranch": "a..b"}, {"unknown": 1}} {
		e.call("PATCH", settings(app), bad).want(http.StatusBadRequest)
	}
	e.call("PATCH", "/api/projects/platform/pipelines/999999/settings", map[string]any{"name": "x"}).want(http.StatusNotFound)

	// A pipeline with a run stays; one without goes, with its rules and events.
	createRun(t, e.pool, app, nil, false)
	if r := e.call("DELETE", "/api/projects/platform/pipelines/"+itoa(app), nil).want(http.StatusConflict); r.code() != "conflict" {
		t.Errorf("delete with runs: %s", r.Body)
	}
	e.call("DELETE", "/api/projects/platform/pipelines/"+itoa(other), nil).want(http.StatusNoContent)
	if _, err := store.PipelineByID(ctx, e.pool, other); err != store.ErrNotFound {
		t.Errorf("deleted pipeline still reads: %v", err)
	}
	if n := e.count("SELECT count(*) FROM trigger_events WHERE pipeline_id = $1", other); n != 0 {
		t.Errorf("%d trigger events of the deleted pipeline remain", n)
	}
	if n := e.count("SELECT count(*) FROM audit_log WHERE action = 'pipeline.delete' AND target_id = $1", itoa(other)); n != 1 {
		t.Errorf("%d pipeline.delete audit rows, want 1", n)
	}
	e.call("DELETE", "/api/projects/platform/pipelines/"+itoa(other), nil).want(http.StatusNotFound)
}
