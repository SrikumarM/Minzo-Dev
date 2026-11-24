// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrUnknownTimeZone is a time zone PostgreSQL does not know, so no day bound can be cut in it.
var ErrUnknownTimeZone = errors.New("unknown time zone")

const (
	// StatsLamps is how many of a pipeline's newest runs a health row carries. The dashboard
	// boards draw at most twelve, and a caller that wants fewer takes the newest of them.
	StatsLamps = 12
	// StatsMaxRows caps the pipeline and project rows one answer carries, so neither list grows
	// with the server.
	StatsMaxRows = 100
	// StatsMaxFailures caps the failing-stage rows one answer carries. The board draws the few
	// stages worth fixing first, not every stage that failed once.
	StatsMaxFailures = 5
	// statsFixLookback is how many days before the earliest bucket a failure may have finished and
	// still be paired with its fix. A streak that began before it is missed; thirty days covers
	// the longest window the boards offer.
	statsFixLookback = 30
)

// StatsWindow asks for the run statistics of one window: Days days ending with today in TimeZone,
// over the runs of Project, or of every project the caller sees when Project is "". The answer
// also covers the Days days before the window, which the boards draw deltas and sparklines from.
type StatsWindow struct {
	Project string
	Days    int
	// TimeZone is the zone the day boundaries are cut on, as PostgreSQL names them (an IANA name
	// such as Asia/Kuala_Lumpur, or UTC). A zone the server does not know is ErrUnknownTimeZone.
	TimeZone string
}

// StatsBucket sums the runs of one local day, or of a whole window when Day is nil. A bucket with
// no run is still returned, with zero counts and no percentiles, so a sparkline has no gap.
type StatsBucket struct {
	// Day is the local date the bucket covers; nil: the bucket is a whole window's total.
	Day       *time.Time
	Runs      int // runs created in the bucket, whatever their status
	Succeeded int // of them, Succeeded or SucceededWithIssues
	Failed    int // of them, Failed
	Canceled  int // of them, Canceled
	Completed int // of them, completed; less the canceled ones, the runs a pass rate is measured over
	Deploys   int // of them, those whose deployment to a production environment passed
	// MedianSeconds and P95Seconds are the duration percentiles of the bucket's runs that started
	// and finished; nil: none did, which is not the same as a run that took no time.
	MedianSeconds *float64
	P95Seconds    *float64
	// FixSeconds is the median time from a failure to the run that fixed it, over the fixes that
	// landed in the bucket; nil: none did.
	FixSeconds *float64
}

// StageFailure is one stage of one pipeline that failed over the window: how often it failed and
// the commonest reason recorded for those failures.
type StageFailure struct {
	Pipeline   string
	PipelineID int64
	Stage      string
	Failures   int // the stage's failures over the current window, counted once per failing run
	// Reason is the commonest error message the stage's failures recorded, taken from the failing
	// job's own issues or, for work that failed on an agent, from the agent's report on the job's
	// newest dispatch; nil: none of them recorded one, which is not the same as an empty reason.
	Reason *string
}

// Stats is the run statistics of one window: its totals, the totals of the window before it, and
// one bucket per local day over both windows, oldest first.
type Stats struct {
	Days     []StatsBucket
	Current  StatsBucket
	Previous StatsBucket
	// Failures are the stages that failed most over the current window, worst first and at most
	// StatsMaxFailures rows.
	Failures []StageFailure
}

// PipelineStat is one pipeline's health row: its newest runs, its pass rate and its median
// duration over those runs.
type PipelineStat struct {
	ID     int64
	Name   string
	Folder string
	// Runs are its newest StatsLamps runs that the caller sees, oldest first, each with the three
	// fields a health lamp is drawn from.
	Runs []StatRun
	// Passed and Judged are the runs of Runs that passed and the runs a rate is measured over: the
	// completed ones that were not canceled. Judged 0: no rate can be shown.
	Passed int
	Judged int
	// MedianSeconds is the median duration of the runs of Runs that started and finished; nil: none did.
	MedianSeconds *float64
	LastRunAt     time.Time // when the newest of them was created
}

// StatRun is one run of a health row.
type StatRun struct {
	Status        string
	Result        string // "": the run has not completed
	WaitingReason string // "": the run waits for nobody
}

// ProjectStat is one project's row on the all-projects overview, over the runs of the window.
type ProjectStat struct {
	Project       string
	Runs          int
	Succeeded     int
	Canceled      int
	Completed     int
	MedianSeconds *float64
}

// statsBounds fixes the local day bounds of a window of $3 days in zone $2: today, the first day
// of the window, and the first day of the window before it. Cutting the days in the caller's zone
// rather than the server's is what makes "the last 7 days" mean the same on both.
const statsBounds = `bounds AS (SELECT t.d AS today, t.d - ($3::int - 1) AS from_day, t.d - (2 * $3::int - 1) AS prev_day
		FROM (SELECT (now() AT TIME ZONE $2)::date) t(d))`

// statsDays is one row per local day of both windows, with whether the day is in the current one.
// Every aggregate is joined onto it, so a day with no run still answers a zeroed bucket.
const statsDays = `days AS (SELECT g::date AS day, g::date >= b.from_day AS current
		FROM bounds b, generate_series(b.prev_day, b.today, interval '1 day') g)`

// statsBucketCols sums the runs of seen that fall in each day of days. The percentiles come from
// one percentile_cont over an array, so the median and the 95th need no second pass, and are NULL
// over a bucket whose runs never started.
const statsBucketCols = `SELECT d.day, d.current, count(s.id),
		count(s.id) FILTER (WHERE s.result IN ('Succeeded', 'SucceededWithIssues')),
		count(s.id) FILTER (WHERE s.result = 'Failed'), count(s.id) FILTER (WHERE s.result = 'Canceled'),
		count(s.id) FILTER (WHERE s.status = 'completed'), count(s.id) FILTER (WHERE s.deployed),
		percentile_cont(ARRAY[0.5, 0.95]) WITHIN GROUP (ORDER BY s.secs) FILTER (WHERE s.secs IS NOT NULL)
	FROM days d LEFT JOIN seen s ON s.day = d.day
	GROUP BY GROUPING SETS ((d.day, d.current), (d.current)) ORDER BY 2, 1 NULLS FIRST`

// RunStats returns the run statistics of w over the runs vis sees. It runs two queries: one sums
// the runs of each day, the other pairs each failure with its fix. A window with no runs answers
// zeroed buckets, not missing ones.
//
// pipes is the pipelines the caller may see, and it narrows the stage failures alone: a failure row
// names a pipeline and its id, so it is held to pipelines.view as every other row naming one is,
// while the day sums count runs and name nothing.
//
// shortcut: the day sums seek runs_created_at_idx (migration 0040), but the fix pairing bounds its
// runs on runs.finished_at, which has no index, so that pass still scans the runs of the projects
// it covers; index finished_at, or bound the lookback tighter, when the sums pass 100 ms (TD-290).
func RunStats(ctx context.Context, db DB, w StatsWindow, vis, pipes Visibility) (Stats, error) {
	// Both queries read now() to find today in the caller's zone, so they run in one transaction:
	// a request that crosses midnight must not sum the days of one date and the fixes of another.
	if pool, ok := db.(*pgxpool.Pool); ok {
		var st Stats
		err := InTx(ctx, pool, func(tx pgx.Tx) (err error) {
			st, err = RunStats(ctx, tx, w, vis, pipes)
			return err
		})
		return st, err
	}
	if err := checkTimeZone(ctx, db, w.TimeZone); err != nil {
		return Stats{}, err
	}
	seen, args := vis.Where("pj.name", "r", OwnedRunSQL, 4)
	args = append([]any{w.Project, w.TimeZone, w.Days}, args...)
	// A run sits in the bucket of the day it was created, so it is counted once however long it
	// ran, and its duration is counted on the day it was asked for.
	//
	// A deploy is production when the environment the job named carries environments.production
	// (migration 0039), never when its name looks like production: that is the bug the flag
	// replaced. A project may flag several environments, and EXISTS counts the run once whichever
	// of them it reached. The environment is matched inside the run's own project, ignoring case,
	// because a job of a run created before ADR 0025 keeps the spelling its YAML typed.
	rows, err := db.Query(ctx, `WITH `+statsBounds+`, `+statsDays+`,
		seen AS (SELECT r.id, (r.created_at AT TIME ZONE $2)::date AS day, r.status, r.result,
				extract(epoch FROM r.finished_at - r.started_at)::float8 AS secs,
				EXISTS (SELECT FROM run_jobs j JOIN environments ev ON ev.project_id = p.project_id
						AND lower(ev.name) = lower(j.environment) AND ev.production
					WHERE j.run_id = r.id AND j.kind = 'deployment' AND j.superseded_at IS NULL
						AND j.result IN ('Succeeded', 'SucceededWithIssues')) AS deployed`+runFrom+` CROSS JOIN bounds b
			WHERE ($1 = '' OR pj.name = $1)
				AND r.created_at >= (b.prev_day::timestamp AT TIME ZONE $2)
				AND r.created_at < ((b.today + 1)::timestamp AT TIME ZONE $2)
				AND `+seen+`)
		`+statsBucketCols, args...)
	if err != nil {
		return Stats{}, err
	}
	st, err := collectBuckets(rows)
	if err != nil {
		return Stats{}, err
	}
	fixes, err := runFixTimes(ctx, db, w, vis)
	if err != nil {
		return Stats{}, err
	}
	// Both are bucketed on the same days CTE, so the fixes line up one for one with the sums.
	for i := range st.Days {
		st.Days[i].FixSeconds = fixes.Days[i].FixSeconds
	}
	st.Current.FixSeconds, st.Previous.FixSeconds = fixes.Current.FixSeconds, fixes.Previous.FixSeconds
	st.Failures, err = stageFailures(ctx, db, w, vis, pipes)
	if err != nil {
		return Stats{}, err
	}
	return st, nil
}

// stageFailures returns the stages that failed most over the current window of w, over the runs vis
// sees and the pipelines pipes sees, worst first and at most StatsMaxFailures rows. Both narrow it:
// a row carries a pipeline's name and its id, which a caller without pipelines.view on that
// pipeline may not read, even where they may read the runs that failed. It reads the same now() as the day sums,
// because it is called inside their transaction.
//
// A stage failed when a job of it ended Failed, counted once per failing run however many of the
// stage's jobs failed, so a matrix that fans out to twenty jobs is one failure and not twenty. A
// stage whose own jobs did not fail is not counted, although the stage may read Failed: a
// deployment skipped because an approval was rejected is the approval's answer, not a stage that
// broke, and nothing about it tells the board where to look.
func stageFailures(ctx context.Context, db DB, w StatsWindow, vis, pipes Visibility) ([]StageFailure, error) {
	seen, args := vis.Where("pj.name", "r", OwnedRunSQL, 4)
	visible, pargs := pipes.Where("pj.name", "p", OwnedPipelineSQL, 7)
	args = append(append(append([]any{w.Project, w.TimeZone, w.Days}, args...), pargs...), StatsMaxFailures)
	// One row per failing stage of a run, carrying that stage's first failed job's first error as
	// the reason, so the commonest reason is taken over the failures counted and not over the jobs.
	// An issue with no message, and a warning such as a job canceled before it started, is no
	// reason: it is NULL, which mode() passes over, and which answers nil when every failure is one.
	//
	// The job's own issues hold what the server decided, such as a pool that does not exist or a
	// check that stopped the job; what the agent reported reaches the job's newest dispatch and is
	// never copied up (scheduler.advanceJob completes a job with its dispatch's result alone), so
	// reading the job alone would answer no reason for the commonest failure there is, a job whose
	// work failed on an agent.
	rows, err := db.Query(ctx, `WITH `+statsBounds+`,
		failed AS (SELECT DISTINCT ON (j.stage_id) p.id AS pipeline_id, p.name AS pipeline, s.name AS stage,
				coalesce((SELECT nullif(i ->> 'message', '') FROM jsonb_array_elements(j.issues) WITH ORDINALITY x(i, n)
						WHERE i ->> 'type' = 'error' ORDER BY n LIMIT 1),
					(SELECT nullif(i ->> 'message', '') FROM dispatches d, jsonb_array_elements(d.issues)
							WITH ORDINALITY x(i, n)
						WHERE d.job_id = j.id AND i ->> 'type' = 'error' ORDER BY d.id DESC, n LIMIT 1)) AS reason`+runFrom+` CROSS JOIN bounds b
				JOIN run_jobs j ON j.run_id = r.id AND j.superseded_at IS NULL AND j.result = 'Failed'
				JOIN run_stages s ON s.id = j.stage_id
			WHERE ($1 = '' OR pj.name = $1)
				AND r.created_at >= (b.from_day::timestamp AT TIME ZONE $2)
				AND r.created_at < ((b.today + 1)::timestamp AT TIME ZONE $2)
				AND `+seen+` AND `+visible+`
			ORDER BY j.stage_id, j.position, j.id)
		SELECT f.pipeline, f.pipeline_id, f.stage, count(*), mode() WITHIN GROUP (ORDER BY f.reason)
		FROM failed f GROUP BY f.pipeline, f.pipeline_id, f.stage
		ORDER BY count(*) DESC, f.pipeline, f.stage, f.pipeline_id LIMIT $10`, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (StageFailure, error) {
		var f StageFailure
		err := row.Scan(&f.Pipeline, &f.PipelineID, &f.Stage, &f.Failures, &f.Reason)
		return f, err
	})
}

// runFixTimes returns, in the FixSeconds of each bucket, the median time a failure took to be
// fixed, filed under the day the fix finished. It pairs the first failure of each failure streak
// with the next run of the same pipeline and branch that did not fail, counting a streak as
// FailingPipelines does: completed runs that are not redeploys, did not end Canceled, and were not
// stopped by a check. At Own scope the fix is the next success the caller sees, which is the only
// run they may be told about.
func runFixTimes(ctx context.Context, db DB, w StatsWindow, vis Visibility) (Stats, error) {
	seen, args := vis.Where("pj.name", "r", OwnedRunSQL, 4)
	args = append([]any{w.Project, w.TimeZone, w.Days}, args...)
	rows, err := db.Query(ctx, `WITH `+statsBounds+`, `+statsDays+`,
		counted AS (SELECT r.id, r.pipeline_id, r.source_branch, r.result, r.finished_at`+runFrom+` CROSS JOIN bounds b
			WHERE ($1 = '' OR pj.name = $1) AND r.status = 'completed' AND r.redeploy_of_run_id IS NULL
				AND r.result <> 'Canceled'
				AND NOT (r.result = 'Failed' AND r.plan IS NOT NULL
					AND NOT EXISTS (SELECT FROM run_jobs j WHERE j.run_id = r.id AND j.superseded_at IS NULL AND j.result = 'Failed'))
				AND r.finished_at >= ((b.prev_day - $7::int)::timestamp AT TIME ZONE $2)
				AND `+seen+`),
		starts AS (SELECT m.id, m.pipeline_id, m.source_branch, m.finished_at FROM (
				SELECT c.*, lag(c.result) OVER (PARTITION BY c.pipeline_id, c.source_branch ORDER BY c.id) AS before
				FROM counted c) m
			WHERE m.result = 'Failed' AND (m.before IS NULL OR m.before <> 'Failed')),
		-- The fix is the first later run of the same pipeline and branch that did not fail and
		-- that also finished later: a run that had already passed while the failure was still
		-- going, or before a rerun failed it again, never left the branch red. A streak nothing
		-- fixed yet has no row here, so this median never rises just because a pipeline is broken.
		fixes AS (SELECT (f.finished_at AT TIME ZONE $2)::date AS day,
				extract(epoch FROM f.finished_at - s.finished_at)::float8 AS secs
			FROM starts s CROSS JOIN LATERAL (SELECT c.finished_at FROM counted c
				WHERE c.pipeline_id = s.pipeline_id AND c.source_branch = s.source_branch
					AND c.result <> 'Failed' AND c.id > s.id AND c.finished_at > s.finished_at
				ORDER BY c.id LIMIT 1) f)
		SELECT d.day, d.current, percentile_cont(0.5) WITHIN GROUP (ORDER BY x.secs)
		FROM days d LEFT JOIN fixes x ON x.day = d.day
		GROUP BY GROUPING SETS ((d.day, d.current), (d.current)) ORDER BY 2, 1 NULLS FIRST`,
		append(args, statsFixLookback)...)
	if err != nil {
		return Stats{}, err
	}
	defer rows.Close()
	var st Stats
	for rows.Next() {
		var b StatsBucket
		var current bool
		if err := rows.Scan(&b.Day, &current, &b.FixSeconds); err != nil {
			return Stats{}, err
		}
		fileBucket(&st, b, current)
	}
	return st, rows.Err()
}

// collectBuckets reads the rows of statsBucketCols: one per day, plus one total per window, which
// the grouping sets return with a NULL day.
func collectBuckets(rows pgx.Rows) (Stats, error) {
	defer rows.Close()
	var st Stats
	for rows.Next() {
		var b StatsBucket
		var current bool
		var pct *[]float64
		if err := rows.Scan(&b.Day, &current, &b.Runs, &b.Succeeded, &b.Failed, &b.Canceled, &b.Completed, &b.Deploys, &pct); err != nil {
			return Stats{}, err
		}
		// A percentile over no row is NULL, which stays nil rather than reading as nought seconds.
		if pct != nil && len(*pct) == 2 {
			b.MedianSeconds, b.P95Seconds = &(*pct)[0], &(*pct)[1]
		}
		fileBucket(&st, b, current)
	}
	return st, rows.Err()
}

// fileBucket files one scanned row: a NULL day is a window total, any other a day of the series,
// which the query returns in date order with the previous window first.
func fileBucket(st *Stats, b StatsBucket, current bool) {
	switch {
	case b.Day != nil:
		st.Days = append(st.Days, b)
	case current:
		st.Current = b
	default:
		st.Previous = b
	}
}

// PipelineStats returns one health row per pipeline of project with a run the caller sees, newest
// run first and at most StatsMaxRows rows. The runs are numbered inside the visibility the runs
// are read with, so a caller at Own scope counts and draws their own newest runs instead of being
// handed a gap where another user's run was.
//
// shortcut: PostgreSQL cannot push the row number's cap into the window, so the numbering reads the
// project's whole run history although the answer is capped; narrow it when a project's history
// makes this slow (TD-291).
func PipelineStats(ctx context.Context, db DB, project string, pipes, runs Visibility) ([]PipelineStat, error) {
	seen, args := runs.Where("pj.name", "r", OwnedRunSQL, 2)
	visible, pargs := pipes.Where("pj.name", "p", OwnedPipelineSQL, 5)
	args = append(append([]any{project}, args...), pargs...)
	rows, err := db.Query(ctx, `WITH seen AS (SELECT r.id, r.pipeline_id, r.status, coalesce(r.result, '') AS result,
				coalesce(r.waiting_reason, '') AS waiting, r.created_at,
				extract(epoch FROM r.finished_at - r.started_at)::float8 AS secs,
				row_number() OVER (PARTITION BY r.pipeline_id ORDER BY r.id DESC) AS n`+runFrom+`
			WHERE pj.name = $1 AND `+seen+`),
		last AS (SELECT * FROM seen WHERE n <= $8)
		SELECT p.id, p.name, p.folder, array_agg(l.status ORDER BY l.n DESC), array_agg(l.result ORDER BY l.n DESC),
			array_agg(l.waiting ORDER BY l.n DESC),
			count(*) FILTER (WHERE l.result IN ('Succeeded', 'SucceededWithIssues')),
			count(*) FILTER (WHERE l.status = 'completed' AND l.result <> 'Canceled'),
			percentile_cont(0.5) WITHIN GROUP (ORDER BY l.secs) FILTER (WHERE l.secs IS NOT NULL), max(l.created_at)
		FROM last l JOIN pipelines p ON p.id = l.pipeline_id JOIN projects pj ON pj.id = p.project_id
		WHERE `+visible+`
		GROUP BY p.id, p.name, p.folder ORDER BY max(l.created_at) DESC LIMIT $9`,
		append(args, StatsLamps, StatsMaxRows)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (PipelineStat, error) {
		var s PipelineStat
		var status, result, waiting []string
		err := row.Scan(&s.ID, &s.Name, &s.Folder, &status, &result, &waiting, &s.Passed, &s.Judged, &s.MedianSeconds, &s.LastRunAt)
		for i := range status {
			s.Runs = append(s.Runs, StatRun{Status: status[i], Result: result[i], WaitingReason: waiting[i]})
		}
		return s, err
	})
}

// ProjectStats sums the window of w per project, over the runs vis sees, busiest project first and
// at most StatsMaxRows rows. It covers the current window only: the all-projects overview draws
// one row per project, with no delta.
func ProjectStats(ctx context.Context, db DB, w StatsWindow, vis Visibility) ([]ProjectStat, error) {
	if err := checkTimeZone(ctx, db, w.TimeZone); err != nil {
		return nil, err
	}
	seen, args := vis.Where("pj.name", "r", OwnedRunSQL, 4)
	args = append([]any{w.Project, w.TimeZone, w.Days}, args...)
	rows, err := db.Query(ctx, `WITH `+statsBounds+`
		SELECT pj.name, count(*), count(*) FILTER (WHERE r.result IN ('Succeeded', 'SucceededWithIssues')),
			count(*) FILTER (WHERE r.result = 'Canceled'), count(*) FILTER (WHERE r.status = 'completed'),
			percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM r.finished_at - r.started_at)::float8)
				FILTER (WHERE r.started_at IS NOT NULL AND r.finished_at IS NOT NULL)`+runFrom+` CROSS JOIN bounds b
		WHERE ($1 = '' OR pj.name = $1)
			AND r.created_at >= (b.from_day::timestamp AT TIME ZONE $2)
			AND r.created_at < ((b.today + 1)::timestamp AT TIME ZONE $2)
			AND `+seen+`
		GROUP BY pj.name ORDER BY count(*) DESC, pj.name LIMIT $7`, append(args, StatsMaxRows)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ProjectStat, error) {
		var s ProjectStat
		err := row.Scan(&s.Project, &s.Runs, &s.Succeeded, &s.Canceled, &s.Completed, &s.MedianSeconds)
		return s, err
	})
}

// checkTimeZone reports ErrUnknownTimeZone for a zone PostgreSQL cannot cut a day on. The zone
// reaches the aggregates as a query parameter, so this is not about injection: it turns what would
// be a query error deep in the statement into a refusal the caller can read.
func checkTimeZone(ctx context.Context, db DB, zone string) error {
	var known bool
	if err := db.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_timezone_names WHERE lower(name) = lower($1))
		OR EXISTS (SELECT FROM pg_timezone_abbrevs WHERE lower(abbrev) = lower($1))`, zone).Scan(&known); err != nil {
		return err
	}
	if !known {
		return ErrUnknownTimeZone
	}
	return nil
}
