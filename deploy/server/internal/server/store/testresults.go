// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/jackc/pgx/v5"
)

// testReportGate follows jobGate: ok holds the dispatch when step $4 is one of its task steps and
// it stores fewer than $5 test runs and coverage summaries, dup when it already has key $6.
const testReportGate = `, ok AS (SELECT auth.id FROM auth WHERE $4 BETWEEN 1 AND auth.steps
		AND (SELECT count(*) FROM test_runs WHERE dispatch_id = $1) + (SELECT count(*) FROM test_coverage WHERE dispatch_id = $1) < $5),
	dup AS (SELECT 1 FROM test_runs WHERE dispatch_id = $1 AND key = $6 UNION ALL SELECT 1 FROM test_coverage WHERE dispatch_id = $1 AND key = $6)`

// AddTestReport stores the test run or the coverage summary of r behind the job gate, its texts
// without NUL and cut to their protocol limits; the caller checked the counts. A key the dispatch
// already has is not stored again. ErrNotFound: the gate refused k. A *Refusal with ErrInvalid:
// the job has no task step r.StepSeq; with ErrTooLarge: the dispatch holds
// protocol.MaxDispatchTestRuns reports already.
func AddTestReport(ctx context.Context, db DB, k JobKey, r protocol.TestReport) error {
	args := []any{k.Dispatch, k.Agent, k.TokenHash, r.StepSeq, protocol.MaxDispatchTestRuns, noNUL(r.Key)}
	var q string
	if t := r.Run; t != nil {
		failures := make([]protocol.TestFailure, len(t.Failures))
		for i, f := range t.Failures {
			failures[i] = protocol.TestFailure{Name: cut(f.Name, protocol.MaxTestName), Class: cut(f.Class, protocol.MaxTestName),
				Message: cut(f.Message, protocol.MaxTestMessage), Stack: cut(f.Stack, protocol.MaxTestStack), DurationMs: f.DurationMs}
		}
		q = `INSERT INTO test_runs (dispatch_id, key, step_seq, title, format, platform, configuration, passed, failed, skipped,
			duration_ms, artifact, failures)
			SELECT ok.id, $6::text, $4::integer, $7::text, $8::text, $9::text, $10::text, $11::integer, $12::integer, $13::integer,
				$14::bigint, $15::text, $16::jsonb FROM ok WHERE NOT EXISTS (SELECT 1 FROM dup)
			ON CONFLICT (dispatch_id, key) DO NOTHING`
		args = append(args, cut(t.Title, protocol.MaxTestName), cut(t.Format, protocol.MaxTestName), cut(t.Platform, protocol.MaxTestName),
			cut(t.Configuration, protocol.MaxTestName), t.Passed, t.Failed, t.Skipped, t.DurationMs, noNUL(t.Artifact), failures)
	} else {
		c := r.Coverage
		q = `INSERT INTO test_coverage (dispatch_id, key, step_seq, format, files, lines_covered, lines_total, branches_covered,
			branches_total, artifact)
			SELECT ok.id, $6::text, $4::integer, $7::text, $8::integer, $9::bigint, $10::bigint, $11::bigint, $12::bigint, $13::text
			FROM ok WHERE NOT EXISTS (SELECT 1 FROM dup)
			ON CONFLICT (dispatch_id, key) DO NOTHING`
		args = append(args, cut(c.Format, protocol.MaxTestName), c.Files, c.LinesCovered, c.LinesTotal, c.BranchesCovered, c.BranchesTotal,
			noNUL(c.Artifact))
	}
	var found, ok, dup bool
	var steps int
	err := db.QueryRow(ctx, `WITH `+jobGate+testReportGate+`, ins AS (`+q+` RETURNING 1)
		SELECT EXISTS (SELECT 1 FROM auth), coalesce((SELECT steps FROM auth), 0), EXISTS (SELECT 1 FROM ok), EXISTS (SELECT 1 FROM dup)`,
		args...).Scan(&found, &steps, &ok, &dup)
	switch {
	case err != nil:
		return badValue(err)
	case !found:
		return ErrNotFound
	case r.StepSeq < 1 || r.StepSeq > steps:
		return refuse(ErrInvalid, "stepSeq %d is not a task step of this job, which has %d", r.StepSeq, steps)
	case !ok && !dup:
		return refuse(ErrTooLarge, "a dispatch stores at most %d test runs and coverage summaries", protocol.MaxDispatchTestRuns)
	}
	return nil
}

// TestRunRow is a stored test run with the stage and job of its dispatch.
type TestRunRow struct {
	ID         int64
	DispatchID int64
	Stage      string
	Job        string
	Instance   string
	Attempt    int
	StepSeq    int
	protocol.TestRun
	CreatedAt time.Time
}

// CoverageRow is a stored coverage summary with the stage and job of its dispatch.
type CoverageRow struct {
	ID         int64
	DispatchID int64
	Stage      string
	Job        string
	Instance   string
	Attempt    int
	StepSeq    int
	protocol.CoverageSummary
	CreatedAt time.Time
}

// testWhere joins a report row t to the job of its dispatch d, in run $1.
const testWhere = ` JOIN dispatches d ON d.id = t.dispatch_id LEFT JOIN run_jobs j ON j.id = d.job_id
	LEFT JOIN run_stages s ON s.id = j.stage_id WHERE d.run_id = $1`

// TestResultsOfRun returns up to limit test runs, without their failed cases, and up to limit
// coverage summaries of run, each in dispatch, step and publish order.
func TestResultsOfRun(ctx context.Context, db DB, run int64, limit int) ([]TestRunRow, []CoverageRow, error) {
	rows, err := db.Query(ctx, `SELECT t.id, t.dispatch_id, coalesce(s.name, ''), coalesce(j.name, ''), coalesce(j.instance, ''),
		coalesce(s.attempt, 1), t.step_seq, t.title, t.format, t.platform, t.configuration, t.passed, t.failed, t.skipped, t.duration_ms,
		t.artifact, t.created_at FROM test_runs t`+testWhere+` ORDER BY t.dispatch_id, t.step_seq, t.id LIMIT $2`, run, limit)
	if err != nil {
		return nil, nil, err
	}
	tests, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (TestRunRow, error) {
		var t TestRunRow
		err := r.Scan(&t.ID, &t.DispatchID, &t.Stage, &t.Job, &t.Instance, &t.Attempt, &t.StepSeq, &t.Title, &t.Format, &t.Platform,
			&t.Configuration, &t.Passed, &t.Failed, &t.Skipped, &t.DurationMs, &t.Artifact, &t.CreatedAt)
		return t, err
	})
	if err != nil {
		return nil, nil, err
	}
	rows, err = db.Query(ctx, `SELECT t.id, t.dispatch_id, coalesce(s.name, ''), coalesce(j.name, ''), coalesce(j.instance, ''),
		coalesce(s.attempt, 1), t.step_seq, t.format, t.files, t.lines_covered, t.lines_total, t.branches_covered, t.branches_total,
		t.artifact, t.created_at FROM test_coverage t`+testWhere+` ORDER BY t.dispatch_id, t.step_seq, t.id LIMIT $2`, run, limit)
	if err != nil {
		return nil, nil, err
	}
	cov, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (CoverageRow, error) {
		var c CoverageRow
		err := r.Scan(&c.ID, &c.DispatchID, &c.Stage, &c.Job, &c.Instance, &c.Attempt, &c.StepSeq, &c.Format, &c.Files, &c.LinesCovered,
			&c.LinesTotal, &c.BranchesCovered, &c.BranchesTotal, &c.Artifact, &c.CreatedAt)
		return c, err
	})
	return tests, cov, err
}

// TestFailures returns the failed cases of test run id of run. ErrNotFound: run has no such test run.
func TestFailures(ctx context.Context, db DB, run, id int64) ([]protocol.TestFailure, error) {
	var raw []byte
	err := db.QueryRow(ctx, `SELECT t.failures FROM test_runs t JOIN dispatches d ON d.id = t.dispatch_id
		WHERE t.id = $2 AND d.run_id = $1`, run, id).Scan(&raw)
	if err != nil {
		return nil, one(err)
	}
	out := []protocol.TestFailure{}
	return out, json.Unmarshal(raw, &out)
}
