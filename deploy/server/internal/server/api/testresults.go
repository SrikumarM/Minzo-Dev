// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"regexp"
	"slices"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/rbac"
	"github.com/batikair/pipelines/internal/server/store"
)

// The test-results store of batch T2-5 (ADR 0028): the agent reports each test run and coverage
// summary a step publishes, and the run page's Tests tab reads them.

var testKeyRule = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// testReport stores one test run or coverage summary a task step of the job published. Counts
// past their limits are refused; texts are masked, then cut by the store.
func (s *Server) testReport(c *agentCall) error {
	k, err := jobKey(c)
	if err != nil {
		return err
	}
	var b protocol.TestReport
	if err := readJSON(c.w, c.r, &b); err != nil {
		return err
	}
	if err := checkTestReport(b); err != nil {
		return err
	}
	m, err := s.masker(c, k.Dispatch)
	if err != nil {
		return err
	}
	if t := b.Run; t != nil {
		t.Title, t.Platform, t.Configuration = m.Mask(t.Title), m.Mask(t.Platform), m.Mask(t.Configuration)
		for i, f := range t.Failures {
			t.Failures[i] = protocol.TestFailure{Name: m.Mask(f.Name), Class: m.Mask(f.Class), Message: m.Mask(f.Message),
				Stack: m.Mask(f.Stack), DurationMs: f.DurationMs}
		}
	}
	return noContent(c, store.AddTestReport(c.r.Context(), s.pool, k, b))
}

// checkTestReport applies the rules of docs/api/agent-protocol.md to a report.
func checkTestReport(b protocol.TestReport) error {
	count := func(ns ...int64) bool {
		for _, n := range ns {
			if n < 0 || n > protocol.MaxTestCount {
				return false
			}
		}
		return true
	}
	artifact := func(name string) error {
		if name == "" {
			return nil
		}
		if err := protocol.ArtifactNameError(name); err != nil {
			return badRequest("%v", err)
		}
		return nil
	}
	switch {
	case !testKeyRule.MatchString(b.Key):
		return badRequest("key must be 1 to %d characters from A-Z, a-z, 0-9, '_' and '-'", protocol.MaxTestKey)
	case (b.Run == nil) == (b.Coverage == nil):
		return badRequest("send exactly one of run and coverage")
	case b.Run != nil:
		t := b.Run
		switch {
		case !slices.Contains(protocol.TestFormats, t.Format):
			return badRequest("format must be JUnit, NUnit, TRX, XUnit or CTest")
		case !count(int64(t.Passed), int64(t.Failed), int64(t.Skipped)):
			return badRequest("passed, failed and skipped must be from 0 to %d", protocol.MaxTestCount)
		case t.DurationMs < 0:
			return badRequest("durationMs must be at least 0")
		case len(t.Failures) > protocol.MaxTestFailures:
			return badRequest("send at most %d failed cases", protocol.MaxTestFailures)
		case len(t.Failures) > t.Failed:
			return badRequest("failures holds more cases than failed counts")
		}
		for _, f := range t.Failures {
			if f.DurationMs < 0 {
				return badRequest("durationMs must be at least 0")
			}
		}
		return artifact(t.Artifact)
	}
	cv := b.Coverage
	switch {
	case cv.Format == "":
		return badRequest("format must not be empty")
	case !count(int64(cv.Files)) || cv.LinesCovered < 0 || cv.BranchesCovered < 0 || cv.LinesCovered > cv.LinesTotal || cv.BranchesCovered > cv.BranchesTotal:
		return badRequest("files and the covered counts must be at least 0, and a covered count at most its total")
	}
	return artifact(cv.Artifact)
}

// testListLimit is how many test runs, and how many coverage summaries, GET /api/runs/{id}/tests
// returns.
const testListLimit = 1000

type testRunJSON struct {
	ID         int64  `json:"id"`
	DispatchID int64  `json:"dispatchId"`
	Stage      string `json:"stage"`
	Job        string `json:"job"`
	Instance   string `json:"instance,omitempty"`
	Attempt    int    `json:"attempt"`
	StepSeq    int    `json:"stepSeq"`
	protocol.TestRun
	CreatedAt string `json:"createdAt"`
}

type coverageJSON struct {
	ID         int64  `json:"id"`
	DispatchID int64  `json:"dispatchId"`
	Stage      string `json:"stage"`
	Job        string `json:"job"`
	Instance   string `json:"instance,omitempty"`
	Attempt    int    `json:"attempt"`
	StepSeq    int    `json:"stepSeq"`
	protocol.CoverageSummary
	CreatedAt string `json:"createdAt"`
}

// runTests returns the test runs, without their failed cases, and the coverage summaries of a
// run to a caller who may read its logs.
func (s *Server) runTests(c *call) error {
	r, err := s.pathRun(c, rbac.RunsView)
	if err != nil {
		return err
	}
	tests, cov, err := store.TestResultsOfRun(c.ctx(), s.pool, r.ID, testListLimit+1)
	if err != nil {
		return err
	}
	out := struct {
		RunID     int64          `json:"runId"`
		TestRuns  []testRunJSON  `json:"testRuns"`
		Coverage  []coverageJSON `json:"coverage"`
		Truncated bool           `json:"truncated"`
	}{RunID: r.ID, TestRuns: []testRunJSON{}, Coverage: []coverageJSON{}, Truncated: len(tests) > testListLimit || len(cov) > testListLimit}
	for _, t := range tests[:min(len(tests), testListLimit)] {
		out.TestRuns = append(out.TestRuns, testRunJSON{ID: t.ID, DispatchID: t.DispatchID, Stage: t.Stage, Job: t.Job, Instance: t.Instance,
			Attempt: t.Attempt, StepSeq: t.StepSeq, TestRun: t.TestRun, CreatedAt: ts(t.CreatedAt)})
	}
	for _, v := range cov[:min(len(cov), testListLimit)] {
		out.Coverage = append(out.Coverage, coverageJSON{ID: v.ID, DispatchID: v.DispatchID, Stage: v.Stage, Job: v.Job, Instance: v.Instance,
			Attempt: v.Attempt, StepSeq: v.StepSeq, CoverageSummary: v.CoverageSummary, CreatedAt: ts(v.CreatedAt)})
	}
	writeJSON(c.w, http.StatusOK, out)
	return nil
}

// runTestFailures returns the failed cases one test run of a run kept.
func (s *Server) runTestFailures(c *call) error {
	r, err := s.pathRun(c, rbac.RunsView)
	if err != nil {
		return err
	}
	id, err := pathID(c, "testRunId")
	if err != nil {
		return notFound("test run")
	}
	f, err := store.TestFailures(c.ctx(), s.pool, r.ID, id)
	if errors.Is(err, store.ErrNotFound) {
		return notFound("test run")
	}
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, struct {
		ID       int64                  `json:"id"`
		Failures []protocol.TestFailure `json:"failures"`
	}{id, f})
	return nil
}
