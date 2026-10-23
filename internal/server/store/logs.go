// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"math"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/jackc/pgx/v5"
)

// AddLogLines stores lines of step as line numbers from, from+1 and so on, each text without NUL
// and cut to protocol.MaxLineBytes, in one statement behind the job gate. A line number the
// dispatch already has is not stored again, and only stored lines count toward the
// protocol.MaxDispatchLines cap. ErrNotFound: the gate refused k. A *Refusal with ErrInvalid: the
// job has no step step; with ErrTooLarge: the batch would take the dispatch past the cap, and
// nothing is stored.
func AddLogLines(ctx context.Context, db DB, k JobKey, step, from int, lines []protocol.LogLine) error {
	if step > math.MaxInt32 || from < 1 || from > math.MaxInt32-len(lines) {
		return refuse(ErrInvalid, "stepSeq %d and fromLine %d are out of range", step, from)
	}
	ts := make([]time.Time, len(lines))
	texts := make([]string, len(lines))
	for i, l := range lines {
		ts[i], texts[i] = l.TS, cut(l.Text, protocol.MaxLineBytes)
	}
	var found, ok bool
	var steps int
	err := db.QueryRow(ctx, `WITH `+jobGate+`,
		lines AS (SELECT $4::integer AS step_seq, $5::integer + n::integer - 1 AS line_no, ts, text
			FROM unnest($6::timestamptz[], $7::text[]) WITH ORDINALITY AS l (ts, text, n)),
		fresh AS (SELECT count(*) AS n FROM lines WHERE NOT EXISTS (SELECT 1 FROM log_lines g
			WHERE g.dispatch_id = $1 AND g.step_seq = lines.step_seq AND g.line_no = lines.line_no)),
		ok AS (SELECT auth.id FROM auth, fresh WHERE $4 BETWEEN 1 AND auth.steps AND auth.log_line_count + fresh.n <= $8),
		ins AS (INSERT INTO log_lines (dispatch_id, step_seq, line_no, ts, text) SELECT ok.id, lines.* FROM ok, lines
			ON CONFLICT DO NOTHING RETURNING 1),
		counted AS (UPDATE dispatches d SET log_line_count = d.log_line_count + (SELECT count(*) FROM ins)
			FROM ok WHERE d.id = ok.id AND EXISTS (SELECT 1 FROM ins))
		SELECT EXISTS (SELECT 1 FROM auth), coalesce((SELECT steps FROM auth), 0), EXISTS (SELECT 1 FROM ok)`,
		k.Dispatch, k.Agent, k.TokenHash, step, from, ts, texts, protocol.MaxDispatchLines).Scan(&found, &steps, &ok)
	switch {
	case err != nil:
		return badValue(err)
	case !found:
		return ErrNotFound
	case step < 1 || step > steps:
		return refuse(ErrInvalid, "stepSeq %d is not a step of this job, which has %d", step, steps)
	case !ok:
		return refuse(ErrTooLarge, "the dispatch would pass its cap of %d log lines", protocol.MaxDispatchLines)
	}
	return nil
}

// DispatchProject returns the project of dispatch id's run. ErrNotFound: no such dispatch, or it
// has no run.
func DispatchProject(ctx context.Context, db DB, id int64) (string, error) {
	var project string
	err := db.QueryRow(ctx, `SELECT pj.name FROM dispatches d JOIN runs r ON r.id = d.run_id
		JOIN pipelines p ON p.id = r.pipeline_id JOIN projects pj ON pj.id = p.project_id WHERE d.id = $1`, id).Scan(&project)
	return project, one(err)
}

// DispatchStream returns, in one query, whether dispatch is finished, its result, and its step
// records in seq order with seq, name, status and result. A running record of a finished dispatch
// reads as completed with no result, as in StepsOfRun. ErrNotFound: no such dispatch.
func DispatchStream(ctx context.Context, db DB, dispatch int64) (final bool, result string, steps []protocol.TimelineRecord, err error) {
	err = db.QueryRow(ctx, `SELECT d.status = 'finished', coalesce(d.result, ''),
			coalesce((SELECT json_agg(json_build_object('seq', t.seq, 'name', t.name,
				'status', CASE WHEN d.status = 'finished' THEN 'completed' ELSE t.status END, 'result', coalesce(t.result, ''))
				ORDER BY t.seq) FROM timeline t WHERE t.dispatch_id = d.id), '[]')
		FROM dispatches d WHERE d.id = $1`, dispatch).Scan(&final, &result, &steps)
	return final, result, steps, one(err)
}

// StoredLine is a stored log line.
type StoredLine struct {
	StepSeq int
	LineNo  int
	TS      time.Time
	Text    string
}

// LogPage returns up to limit log lines of dispatch, in step and line order, after line
// afterLine of step afterStep (0, 0: from the start).
func LogPage(ctx context.Context, db DB, dispatch int64, afterStep, afterLine, limit int) ([]StoredLine, error) {
	rows, err := db.Query(ctx, `SELECT step_seq, line_no, ts, text FROM log_lines
		WHERE dispatch_id = $1 AND (step_seq, line_no) > ($2, $3) ORDER BY step_seq, line_no LIMIT $4`,
		dispatch, afterStep, afterLine, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[StoredLine])
}

// PurgeCandidates returns up to limit ids above after of the dispatches that finished more than
// days ago and whose logs are not purged yet, in id order.
func PurgeCandidates(ctx context.Context, db DB, days int, after int64, limit int) ([]int64, error) {
	rows, err := db.Query(ctx, `SELECT id FROM dispatches WHERE finished_at IS NOT NULL AND logs_purged_at IS NULL
		AND finished_at < now() - make_interval(days => $1) AND id > $2 ORDER BY id LIMIT $3`, days, after, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// DeleteLogChunk deletes up to n log lines of dispatch and returns how many it deleted.
func DeleteLogChunk(ctx context.Context, db DB, dispatch int64, n int) (int64, error) {
	tag, err := db.Exec(ctx, `DELETE FROM log_lines WHERE (dispatch_id, step_seq, line_no) IN
		(SELECT dispatch_id, step_seq, line_no FROM log_lines WHERE dispatch_id = $1 LIMIT $2)`, dispatch, n)
	return tag.RowsAffected(), err
}

// FinishPurge deletes the variables of dispatch and marks its logs purged, when it has no run or
// its run is completed: a run waiting at a manual stage still needs its secret outputs. It reports
// whether it marked the dispatch.
func FinishPurge(ctx context.Context, db DB, dispatch int64) (bool, error) {
	tag, err := db.Exec(ctx, `WITH done AS (SELECT d.id FROM dispatches d LEFT JOIN runs r ON r.id = d.run_id
			WHERE d.id = $1 AND (d.run_id IS NULL OR r.status = 'completed')),
		vars AS (DELETE FROM run_variables v USING done WHERE v.dispatch_id = done.id)
		UPDATE dispatches d SET logs_purged_at = now() FROM done WHERE d.id = done.id`, dispatch)
	return tag.RowsAffected() == 1, err
}
