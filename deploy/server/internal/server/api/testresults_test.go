// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/store"
)

func goodRun() *protocol.TestRun {
	return &protocol.TestRun{Title: "unit", Format: "JUnit", Passed: 2, Failed: 1, DurationMs: 9,
		Failures: []protocol.TestFailure{{Name: "divides", Message: "boom"}}}
}

// TestTestReportRoute covers the agent route: a report is stored once, a body that breaks a rule
// is 400, a step the job lacks is 400, the job token gates it, texts are masked, and the
// per-dispatch cap is 413.
func TestTestReportRoute(t *testing.T) {
	f := newJobFixture(t)
	ok := protocol.TestReport{Key: "abc", StepSeq: 1, Run: goodRun()}
	ok.Run.Failures[0].Stack = "token " + f.token
	f.post("tests", f.token, ok).want(http.StatusNoContent)
	f.post("tests", f.token, ok).want(http.StatusNoContent)
	var n int
	var failures string
	if err := f.pool.QueryRow(ctx, "SELECT count(*), max(failures::text) FROM test_runs WHERE dispatch_id = $1", f.id).Scan(&n, &failures); err != nil {
		t.Fatal(err)
	}
	if n != 1 || strings.Contains(failures, f.token) || !strings.Contains(failures, "***") {
		t.Fatalf("%d rows, failures %s", n, failures)
	}
	cov := protocol.TestReport{Key: "cov", StepSeq: 2, Coverage: &protocol.CoverageSummary{Format: "JaCoCo", Files: 1, LinesCovered: 1, LinesTotal: 2}}
	f.post("tests", f.token, cov).want(http.StatusNoContent)

	bad := map[string]func(*protocol.TestReport){
		"no key":           func(r *protocol.TestReport) { r.Key = "" },
		"key with a slash": func(r *protocol.TestReport) { r.Key = "a/b" },
		"both":             func(r *protocol.TestReport) { r.Coverage = cov.Coverage },
		"neither":          func(r *protocol.TestReport) { r.Run = nil },
		"format":           func(r *protocol.TestReport) { r.Run.Format = "Mocha" },
		"negative":         func(r *protocol.TestReport) { r.Run.Skipped = -1 },
		"huge count":       func(r *protocol.TestReport) { r.Run.Passed = protocol.MaxTestCount + 1 },
		"more failures":    func(r *protocol.TestReport) { r.Run.Failed = 0 },
		"51 failures": func(r *protocol.TestReport) {
			r.Run.Failed = 100
			r.Run.Failures = make([]protocol.TestFailure, protocol.MaxTestFailures+1)
		},
		"artifact name": func(r *protocol.TestReport) { r.Run.Artifact = "a/b" },
		"step 0":        func(r *protocol.TestReport) { r.StepSeq = 0 },
		"step 4":        func(r *protocol.TestReport) { r.StepSeq = 4 },
		"coverage over": func(r *protocol.TestReport) {
			r.Run, r.Coverage = nil, &protocol.CoverageSummary{Format: "Cobertura", LinesCovered: 3, LinesTotal: 2}
		},
	}
	for name, mod := range bad {
		r := protocol.TestReport{Key: "bad", StepSeq: 1, Run: goodRun()}
		mod(&r)
		if got := f.post("tests", f.token, r); got.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, got.Code, got.Body.String())
		}
	}
	if got := f.post("tests", "jt_wrong", ok); got.Code != http.StatusUnauthorized || got.code() != protocol.CodeJobTokenInvalid {
		t.Errorf("wrong token: %d %s", got.Code, got.Body.String())
	}

	if _, err := f.pool.Exec(ctx, `INSERT INTO test_runs (dispatch_id, key, step_seq, title, format, passed, failed, skipped, duration_ms)
		SELECT $1, 'fill' || n, 1, 't', 'JUnit', 0, 0, 0, 0 FROM generate_series(1, $2) n`, f.id, protocol.MaxDispatchTestRuns-2); err != nil {
		t.Fatal(err)
	}
	if got := f.post("tests", f.token, protocol.TestReport{Key: "over", StepSeq: 1, Run: goodRun()}); got.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("past the cap: %d %s", got.Code, got.Body.String())
	}
}

// TestRunTestsRoutes covers the reads: a reader of the run's project lists the test runs and
// coverage summaries and reads one test run's failed cases; an outsider and an unknown test run
// get 404.
func TestRunTestsRoutes(t *testing.T) {
	e, _, _ := queueEnv(t)
	r := runOf(e, nil, false)
	d, err := store.CreateDispatch(ctx, e.pool, store.NewDispatch{PoolID: e.poolID("linux"), RunID: &r.ID})
	if err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := e.pool.QueryRow(ctx, `INSERT INTO test_runs (dispatch_id, key, step_seq, title, format, passed, failed, skipped, duration_ms,
		artifact, failures) VALUES ($1, 'k', 2, 'unit', 'TRX', 5, 1, 2, 1500, 'TestResults_1',
		'[{"name": "Divides", "class": "Calc", "message": "boom", "stack": "at Divides()"}]') RETURNING id`, d).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO test_coverage (dispatch_id, key, step_seq, format, files, lines_covered, lines_total,
		branches_covered, branches_total) VALUES ($1, 'c', 3, 'Cobertura', 1, 80, 100, 5, 10)`, d); err != nil {
		t.Fatal(err)
	}
	reader := e.token(e.user("reader", store.Assignment{Role: "viewer", Project: "platform"}))
	var list struct {
		RunID    int64
		TestRuns []struct {
			ID, DispatchID                   int64
			StepSeq, Passed, Failed, Skipped int
			Title, Format, Artifact          string
			DurationMs                       int64
			Failures                         []any
		}
		Coverage []struct {
			LinesCovered, LinesTotal, BranchesCovered, BranchesTotal int64
			Format                                                   string
		}
		Truncated bool
	}
	path := fmt.Sprintf("/api/runs/%d/tests", r.ID)
	if err := json.Unmarshal(e.do(req{method: "GET", path: path, bearer: reader}).want(http.StatusOK).Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if list.RunID != r.ID || len(list.TestRuns) != 1 || len(list.Coverage) != 1 || list.Truncated {
		t.Fatalf("list %+v", list)
	}
	if tr := list.TestRuns[0]; tr.ID != id || tr.DispatchID != d || tr.StepSeq != 2 || tr.Passed != 5 || tr.Failed != 1 || tr.Skipped != 2 ||
		tr.Format != "TRX" || tr.Artifact != "TestResults_1" || tr.DurationMs != 1500 || tr.Failures != nil {
		t.Fatalf("test run %+v", tr)
	}
	if c := list.Coverage[0]; c.LinesCovered != 80 || c.BranchesTotal != 10 || c.Format != "Cobertura" {
		t.Fatalf("coverage %+v", c)
	}
	var one struct {
		ID       int64
		Failures []protocol.TestFailure
	}
	if err := json.Unmarshal(e.do(req{method: "GET", path: fmt.Sprintf("%s/%d", path, id), bearer: reader}).want(http.StatusOK).Body.Bytes(), &one); err != nil {
		t.Fatal(err)
	}
	if one.ID != id || len(one.Failures) != 1 || one.Failures[0].Stack != "at Divides()" {
		t.Fatalf("failures %+v", one)
	}

	other := e.token(e.user("other", store.Assignment{Role: "admin", Project: "other"}))
	e.do(req{method: "GET", path: path, bearer: other}).want(http.StatusNotFound)
	e.do(req{method: "GET", path: fmt.Sprintf("%s/%d", path, id), bearer: other}).want(http.StatusNotFound)
	e.do(req{method: "GET", path: fmt.Sprintf("%s/%d", path, id+1), bearer: reader}).want(http.StatusNotFound)
	empty := runOf(e, nil, false)
	if body := e.do(req{method: "GET", path: fmt.Sprintf("/api/runs/%d/tests", empty.ID), bearer: reader}).want(http.StatusOK).Body.String(); !strings.Contains(body, `"testRuns":[]`) {
		t.Fatalf("empty run %s", body)
	}
}
