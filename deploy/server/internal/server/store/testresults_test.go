// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
)

func testRunReport(key string, step int) protocol.TestReport {
	return protocol.TestReport{Key: key, StepSeq: step, Run: &protocol.TestRun{Title: "unit", Format: "JUnit", Passed: 3, Failed: 1,
		Skipped: 1, DurationMs: 42, Artifact: "TestResults_1", Failures: []protocol.TestFailure{{Name: "divides", Class: "calc.CalcTest",
			Message: "a\x00b", Stack: strings.Repeat("é", protocol.MaxTestStack)}}}}
}

// TestAddTestReport covers the job gate, a resent key, the step range, the per-dispatch cap, the
// cuts, the reads by run and the purge with the dispatch's logs.
func TestAddTestReport(t *testing.T) {
	pool := storetest.New(t)
	run, job := runWithJob(t, pool, "job")
	k := reporting(t, pool, &run.ID, 2)
	if _, err := pool.Exec(ctx, "UPDATE dispatches SET job_id = $2 WHERE id = $1", k.Dispatch, job.ID); err != nil {
		t.Fatal(err)
	}
	for range 2 { // a resent key is stored once
		if err := store.AddTestReport(ctx, pool, k, testRunReport("k1", 1)); err != nil {
			t.Fatal(err)
		}
	}
	cov := protocol.TestReport{Key: "k2", StepSeq: 2, Coverage: &protocol.CoverageSummary{Format: "Cobertura", Files: 1, LinesCovered: 8,
		LinesTotal: 10, BranchesCovered: 1, BranchesTotal: 2, Artifact: "Coverage_1"}}
	if err := store.AddTestReport(ctx, pool, k, cov); err != nil {
		t.Fatal(err)
	}

	bad := k
	bad.TokenHash = []byte("other")
	if err := store.AddTestReport(ctx, pool, bad, testRunReport("k3", 1)); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("wrong token: %v", err)
	}
	for _, step := range []int{0, 3} {
		if err := store.AddTestReport(ctx, pool, k, testRunReport("k4", step)); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("step %d: %v", step, err)
		}
	}

	tests, covs, err := store.TestResultsOfRun(ctx, pool, run.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(tests) != 1 || len(covs) != 1 {
		t.Fatalf("%d test runs, %d coverage summaries", len(tests), len(covs))
	}
	if r := tests[0]; r.DispatchID != k.Dispatch || r.Job != "web" || r.Stage != "Deploy" || r.StepSeq != 1 || r.Passed != 3 ||
		r.Failed != 1 || r.Artifact != "TestResults_1" || r.Failures != nil {
		t.Fatalf("test run %+v", r)
	}
	if c := covs[0]; c.LinesCovered != 8 || c.BranchesTotal != 2 || c.Format != "Cobertura" || c.Job != "web" {
		t.Fatalf("coverage %+v", c)
	}
	f, err := store.TestFailures(ctx, pool, run.ID, tests[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(f) != 1 || f[0].Message != "a�b" && f[0].Message != "ab" || len(f[0].Stack) > protocol.MaxTestStack {
		t.Fatalf("failures %+v", f)
	}
	if _, err := store.TestFailures(ctx, pool, run.ID+1, tests[0].ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("another run's test run: %v", err)
	}

	// The cap counts test runs and coverage summaries together; a resent key still answers stored.
	for i := 2; i < protocol.MaxDispatchTestRuns; i++ {
		if err := store.AddTestReport(ctx, pool, k, testRunReport("n"+strconv.Itoa(i), 1)); err != nil {
			t.Fatal(i, err)
		}
	}
	if err := store.AddTestReport(ctx, pool, k, testRunReport("over", 1)); !errors.Is(err, store.ErrTooLarge) {
		t.Errorf("past the cap: %v", err)
	}
	if err := store.AddTestReport(ctx, pool, k, testRunReport("k1", 1)); err != nil {
		t.Errorf("resent at the cap: %v", err)
	}

	// The purge of the dispatch's logs takes its reports with it, once the run is completed.
	if _, err := pool.Exec(ctx, "UPDATE runs SET status = 'completed', result = 'Succeeded', finished_at = now() WHERE id = $1", run.ID); err != nil {
		t.Fatal(err)
	}
	if ok, err := store.FinishPurge(ctx, pool, k.Dispatch); err != nil || !ok {
		t.Fatalf("purge %v %v", ok, err)
	}
	if tests, covs, _ := store.TestResultsOfRun(ctx, pool, run.ID, 10); len(tests)+len(covs) != 0 {
		t.Fatalf("after the purge: %d and %d", len(tests), len(covs))
	}
}
