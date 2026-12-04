// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"testing"

	"minzo.dev/minzo/internal/server/store"
)

// retentionMatrixRows are the matrix rows of the retention routes; matrixRows appends them.
func retentionMatrixRows() []matrixRow {
	project := func(f *fixtures, tail string) string {
		f.app()
		return "/api/projects/matrix/retention" + tail
	}
	pipeline := func(f *fixtures, tail string) string {
		return "/api/projects/matrix/pipelines/" + itoa(f.app().ID) + "/retention" + tail
	}
	return []matrixRow{
		{"GET", "/api/retention/default", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) { return "/api/retention/default", nil }},
		{"PUT", "/api/retention/default", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) { return "/api/retention/default", map[string]any{} }},
		{"PUT", "/api/retention/logs", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/retention/logs", map[string]any{"logRetentionDays": 30}
		}},
		{"PUT", "/api/retention/artifacts", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/retention/artifacts", map[string]any{"artifactRetentionDays": 30, "artifactKeepRuns": 10}
		}},
		{"POST", "/api/retention/default/preview", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/retention/default/preview", nil
		}},
		{"GET", "/api/projects/{p}/retention", "yyyynnyn", func(f *fixtures, _ store.User) (string, any) { return project(f, ""), nil }},
		{"PUT", "/api/projects/{p}/retention", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) { return project(f, ""), map[string]any{} }},
		{"POST", "/api/projects/{p}/retention/preview", "yyyynnyn", func(f *fixtures, _ store.User) (string, any) {
			return project(f, "/preview"), nil
		}},
		{"GET", "/api/projects/{p}/pipelines/{id}/retention", "yyyynnyn", func(f *fixtures, _ store.User) (string, any) { return pipeline(f, ""), nil }},
		{"PUT", "/api/projects/{p}/pipelines/{id}/retention", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return pipeline(f, ""), map[string]any{}
		}},
		{"POST", "/api/projects/{p}/pipelines/{id}/retention/preview", "yyyynnyn", func(f *fixtures, _ store.User) (string, any) {
			return pipeline(f, "/preview"), nil
		}},
	}
}

type policyBody struct {
	KeepRuns   *int `json:"keepRuns"`
	KeepDays   *int `json:"keepDays"`
	CacheDays  *int `json:"cacheDays"`
	CacheMaxMB *int `json:"cacheMaxMb"`
}

type retentionBody struct {
	Policy, Inherited, Effective policyBody
	Usage                        struct {
		Runs, ArtifactBytes, CacheBytes, LogBytesEstimate int64
		LogBytesIsEstimate                                bool
	}
	Pipelines []struct {
		ID   int64
		Name string
		Runs int64
	}
	Settings struct{ LogRetentionDays, ArtifactRetentionDays, ArtifactKeepRuns int }
}

type previewBody struct {
	Count  int
	Capped bool
	Items  []struct {
		ID       int64
		Project  string
		Pipeline string
		Number   int64
	}
}

// TestRetentionRoutes covers ADR 0037: who may view and edit the project, pipeline and global
// levels, validation, inheritance in the answer, the audit row with before and after, the dry run
// with a proposed policy and the storage usage.
func TestRetentionRoutes(t *testing.T) {
	e, _, _ := queueEnv(t)
	e.s.opts.LogRetentionDays = 30
	e.scopedRole("ret-view", "retention.view all", "pipelines.view all", "runs.view all")
	e.scopedRole("ret-edit", "retention.view all", "retention.edit all", "pipelines.view all", "runs.view all")
	viewer := e.token(e.user("rv", store.Assignment{Role: "ret-view", Project: "platform"}))
	editor := e.token(e.user("re", store.Assignment{Role: "ret-edit", Project: "platform"}))
	outsider := e.token(e.user("ro", store.Assignment{Role: "admin", Project: "other"}))
	admin := e.token(e.user("ra", global("admin")))
	do := func(method, path, token string, body any) resp {
		return e.do(req{method: method, path: path, bearer: token, body: body})
	}
	var pipeline int64
	if err := e.pool.QueryRow(ctx, "SELECT id FROM pipelines WHERE name = 'app'").Scan(&pipeline); err != nil {
		t.Fatal(err)
	}
	project := "/api/projects/platform/retention"
	pipe := "/api/projects/platform/pipelines/" + itoa(pipeline) + "/retention"
	for i := range 4 { // four finished runs, 40 days old
		r := runOf(e, nil, false)
		if _, err := e.pool.Exec(ctx, "UPDATE runs SET status = 'completed', result = 'Failed', finished_at = now() - interval '40 days' WHERE id = $1", r.ID); err != nil {
			t.Fatal(i, err)
		}
	}

	// Reading: the defaults apply; usage lists the project's pipeline.
	var got retentionBody
	decodeBody(t, do("GET", project, viewer, nil).want(http.StatusOK), &got)
	if got.Effective.KeepRuns == nil || *got.Effective.KeepRuns != 0 || *got.Effective.CacheDays != 7 || got.Policy.KeepRuns != nil ||
		got.Usage.Runs != 4 || !got.Usage.LogBytesIsEstimate || len(got.Pipelines) != 1 || got.Pipelines[0].Runs != 4 {
		t.Fatalf("project %+v", got)
	}
	do("GET", project, outsider, nil).want(http.StatusForbidden)
	do("GET", "/api/projects/nosuch/retention", admin, nil).want(http.StatusNotFound)

	// Editing the project: a viewer may not; invalid values and unknown fields are 400.
	do("PUT", project, viewer, map[string]any{"keepRuns": 2}).want(http.StatusForbidden)
	do("PUT", project, editor, map[string]any{"keepRuns": -1}).want(http.StatusBadRequest)
	do("PUT", project, editor, map[string]any{"keepDays": 99999}).want(http.StatusBadRequest)
	do("PUT", project, editor, map[string]any{"keepRunz": 2}).want(http.StatusBadRequest)
	decodeBody(t, do("PUT", project, editor, map[string]any{"keepRuns": 2, "cacheMaxMb": 500}).want(http.StatusOK), &got)
	if *got.Policy.KeepRuns != 2 || *got.Policy.CacheMaxMB != 500 || got.Policy.KeepDays != nil || *got.Effective.KeepRuns != 2 || *got.Inherited.KeepRuns != 0 {
		t.Fatalf("after PUT %+v", got)
	}
	a := e.audits("retention.update")
	if len(a) != 1 || a[0].TargetID != "project:platform" || a[0].Data["project"] != "platform" || a[0].Data["after"] == nil || a[0].Data["before"] == nil {
		t.Fatalf("audit %+v", a)
	}

	// The dry run: the stored policy keeps the newest 2 of 4; a proposed policy previews without saving.
	var pv previewBody
	decodeBody(t, do("POST", project+"/preview", viewer, nil).want(http.StatusOK), &pv)
	if pv.Count != 2 || len(pv.Items) != 2 || pv.Items[0].Project != "platform" || pv.Items[0].Pipeline != "app" {
		t.Fatalf("stored preview %+v", pv)
	}
	decodeBody(t, do("POST", project+"/preview", viewer, map[string]any{"policy": map[string]any{"keepRuns": 1}}).want(http.StatusOK), &pv)
	if pv.Count != 3 {
		t.Fatalf("proposed preview %+v", pv)
	}
	decodeBody(t, do("POST", project+"/preview", viewer, map[string]any{"policy": map[string]any{"keepDays": 50}}).want(http.StatusOK), &pv)
	if pv.Count != 0 { // the proposed policy replaces the project row: no run is 50 days old
		t.Fatalf("proposed D=50 preview %+v", pv)
	}
	decodeBody(t, do("GET", project, viewer, nil).want(http.StatusOK), &got)
	if *got.Policy.KeepRuns != 2 {
		t.Fatalf("a preview changed the policy %+v", got)
	}
	do("POST", project+"/preview", viewer, map[string]any{"policy": map[string]any{"keepRuns": -3}}).want(http.StatusBadRequest)

	// The pipeline override beats the project's; an empty body clears it.
	do("PUT", pipe, viewer, map[string]any{"keepRuns": 0}).want(http.StatusForbidden)
	decodeBody(t, do("PUT", pipe, editor, map[string]any{"keepRuns": 3}).want(http.StatusOK), &got)
	if *got.Effective.KeepRuns != 3 || *got.Inherited.KeepRuns != 2 {
		t.Fatalf("pipeline %+v", got)
	}
	decodeBody(t, do("POST", pipe+"/preview", viewer, nil).want(http.StatusOK), &pv)
	if pv.Count != 1 {
		t.Fatalf("pipeline preview %+v", pv)
	}
	decodeBody(t, do("PUT", pipe, editor, map[string]any{}).want(http.StatusOK), &got)
	if got.Policy.KeepRuns != nil || *got.Effective.KeepRuns != 2 {
		t.Fatalf("pipeline cleared %+v", got)
	}
	do("GET", "/api/projects/platform/pipelines/999999/retention", viewer, nil).want(http.StatusNotFound)

	// The global default has its own permissions (rebrand part B): a holder of retentiondefaults.view
	// reads it and retentiondefaults.edit writes it, both held by admin only here. A project
	// retention.view holder no longer reaches the org default route; it learns the inherited value
	// from its own project response instead (asserted below).
	var def retentionBody
	do("GET", "/api/retention/default", viewer, nil).want(http.StatusForbidden)
	decodeBody(t, do("GET", "/api/retention/default", admin, nil).want(http.StatusOK), &def)
	// The artifact settings have no env var: unset, they report the built-in defaults (30 days, 10 runs).
	if def.Settings.LogRetentionDays != 30 || def.Settings.ArtifactRetentionDays != 30 || def.Settings.ArtifactKeepRuns != 10 {
		t.Fatalf("default %+v", def)
	}
	do("PUT", "/api/retention/default", editor, map[string]any{"keepDays": 365}).want(http.StatusForbidden)
	do("PUT", "/api/retention/default", outsider, map[string]any{"keepDays": 365}).want(http.StatusForbidden)
	decodeBody(t, do("PUT", "/api/retention/default", admin, map[string]any{"keepDays": 365}).want(http.StatusOK), &def)
	if *def.Policy.KeepDays != 365 || *def.Effective.KeepDays != 365 {
		t.Fatalf("default after PUT %+v", def)
	}
	decodeBody(t, do("GET", project, viewer, nil).want(http.StatusOK), &got)
	if *got.Effective.KeepDays != 365 || *got.Inherited.KeepDays != 365 {
		t.Fatalf("the project inherits the default %+v", got)
	}
	decodeBody(t, do("POST", "/api/retention/default/preview", admin, map[string]any{"policy": map[string]any{"keepRuns": 1}}).want(http.StatusOK), &pv)
	if pv.Count != 2 { // the project override of 2 beats the proposed default of 1
		t.Fatalf("default preview %+v", pv)
	}
	if a := e.audits("retention.update"); len(a) != 4 || a[len(a)-1].TargetID != "global" {
		t.Fatalf("audit rows %d: %+v", len(a), a)
	}
	do("POST", "/api/retention/default/preview", editor, nil).want(http.StatusForbidden)

	// Log retention is its own admin setting (rebrand): retentiondefaults.edit sets it, a project
	// viewer cannot, a bad value is refused, and the default view reports the effective value.
	do("PUT", "/api/retention/logs", viewer, map[string]any{"logRetentionDays": 30}).want(http.StatusForbidden)
	do("PUT", "/api/retention/logs", admin, map[string]any{"logRetentionDays": -1}).want(http.StatusBadRequest)
	do("PUT", "/api/retention/logs", admin, map[string]any{"logRetentionDays": 45}).want(http.StatusOK)
	decodeBody(t, do("GET", "/api/retention/default", admin, nil).want(http.StatusOK), &def)
	if def.Settings.LogRetentionDays != 45 {
		t.Fatalf("log retention after PUT %+v", def.Settings)
	}

	// Artifact retention is its own admin setting (rebrand): same permissions, both fields validated,
	// and a PUT of one leaves the log window alone.
	do("PUT", "/api/retention/artifacts", viewer, map[string]any{"artifactRetentionDays": 30, "artifactKeepRuns": 10}).want(http.StatusForbidden)
	do("PUT", "/api/retention/artifacts", admin, map[string]any{"artifactRetentionDays": -1, "artifactKeepRuns": 10}).want(http.StatusBadRequest)
	do("PUT", "/api/retention/artifacts", admin, map[string]any{"artifactRetentionDays": 90, "artifactKeepRuns": 5}).want(http.StatusOK)
	decodeBody(t, do("GET", "/api/retention/default", admin, nil).want(http.StatusOK), &def)
	if def.Settings.ArtifactRetentionDays != 90 || def.Settings.ArtifactKeepRuns != 5 || def.Settings.LogRetentionDays != 45 {
		t.Fatalf("artifact retention after PUT %+v", def.Settings)
	}
}
