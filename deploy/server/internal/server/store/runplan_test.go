// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"encoding/json"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/pipeline/diag"
	"minzo.dev/minzo/internal/pipeline/plan"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

// TestCreateRunPlanTooLarge: a plan whose jobs repeat one long pool name past the limit is not
// encoded; the run is created failed, keeps the diagnostics it had, and says why.
func TestCreateRunPlanTooLarge(t *testing.T) {
	pool := storetest.New(t)
	p := runPipeline(t, pool)
	name := strings.Repeat("p", 1<<20)
	var jobs []*plan.Job
	for range 40 { // 40 MB once encoded, from 1 MB of text
		jobs = append(jobs, &plan.Job{Pool: &plan.Pool{Name: name}})
	}
	newRun := func(pl *plan.Plan) store.NewRun {
		return store.NewRun{PipelineID: p.ID, Reason: "Manual", SourceBranch: "refs/heads/main", Plan: pl,
			Diagnostics: []diag.Diagnostic{{Severity: diag.Warning, Message: "kept"}}}
	}
	run, err := createRun(t, pool, newRun(&plan.Plan{Stages: []*plan.Stage{{Jobs: jobs}}}))
	if err != nil {
		t.Fatal(err)
	}
	var ds []struct{ Severity, Message string }
	if err := json.Unmarshal(run.Diagnostics, &ds); err != nil {
		t.Fatal(err)
	}
	if run.Result == nil || *run.Result != "Failed" || run.Plan != nil || len(ds) != 2 || ds[0].Message != "kept" ||
		!strings.Contains(ds[1].Message, "more than 32 MB of text") {
		t.Fatalf("run: result %v, plan %d bytes, diagnostics %v", run.Result, len(run.Plan), ds)
	}

	// A plan under the limit is stored as it is.
	run, err = createRun(t, pool, newRun(&plan.Plan{Stages: []*plan.Stage{{Jobs: jobs[:2]}}}))
	if err != nil || run.Result != nil || !strings.Contains(string(run.Plan), name) {
		t.Fatalf("a plan under the limit: %v, result %v, plan %d bytes", err, run.Result, len(run.Plan))
	}
}
