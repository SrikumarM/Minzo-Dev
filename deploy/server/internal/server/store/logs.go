// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// AddLogLines stores lines of step as line numbers from, from+1 and so on, each text without NUL
// and cut to protocol.MaxLineBytes, in one statement behind the job gate. A line number the
// dispatch already has is not stored again, and only stored lines count toward the
// protocol.MaxDispatchLines cap. ErrNotFound: the gate refused k. A *Refusal with ErrInvalid: the
// job has no step step (0 and steps+1 are the init and finalize steps, ADR 0026); with ErrTooLarge: the batch would take the dispatch past the cap, and
// nothing is stored.
func AddLogLines(ctx context.Context, db DB, k JobKey, step, from int, lines []protocol.LogLine) error {
	if step < 0 || step > math.MaxInt32 || from < 1 || from > math.MaxInt32-len(lines) {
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
		ok AS (SELECT auth.id FROM auth, fresh WHERE $4 BETWEEN 0 AND auth.steps + 1 AND auth.log_line_count + fresh.n <= $8),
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
	case step > steps+1:
		return refuse(ErrInvalid, "stepSeq %d is not a step of this job, which has %d and the finalize step", step, steps)
	case !ok:
		return refuse(ErrTooLarge, "the dispatch would pass its cap of %d log lines", protocol.MaxDispatchLines)
	}
	return nil
}

// RunOfDispatch returns the run of dispatch id, without its JSON documents, for the log reads'
// project and owner checks. ErrNotFound: no such dispatch, or it has no run.
func RunOfDispatch(ctx context.Context, db DB, id int64) (Run, error) {
	r, err := scanRun(db.QueryRow(ctx, "SELECT "+runListCols+" WHERE r.id = (SELECT run_id FROM dispatches WHERE id = $1)", id))
	return r, one(err)
}

// DispatchStream returns, in one query, whether dispatch is finished, its result, and its step
// records in seq order with seq, name, kind, status and result. A running record of a finished dispatch
// reads as completed with no result, as in StepsOfRun. ErrNotFound: no such dispatch.
func DispatchStream(ctx context.Context, db DB, dispatch int64) (final bool, result string, steps []protocol.TimelineRecord, err error) {
	err = db.QueryRow(ctx, `SELECT d.status = 'finished', coalesce(d.result, ''),
			coalesce((SELECT json_agg(json_build_object('seq', t.seq, 'name', t.name, 'kind', t.kind,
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

// LogStepPage is LogPage for the lines of one step: up to limit lines of step after line afterLine.
func LogStepPage(ctx context.Context, db DB, dispatch int64, step, afterLine, limit int) ([]StoredLine, error) {
	rows, err := db.Query(ctx, `SELECT step_seq, line_no, ts, text FROM log_lines
		WHERE dispatch_id = $1 AND step_seq = $2 AND line_no > $3 ORDER BY line_no LIMIT $4`, dispatch, step, afterLine, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[StoredLine])
}

// ErrSearchTimeout: a log search did not finish within its 2 s statement timeout.
var ErrSearchTimeout = errors.New("log search timed out")

// SearchLimit is how many hits SearchLog returns.
const SearchLimit = 200

// SearchLog returns the line numbers of the first SearchLimit lines of step of dispatch whose text
// holds q, ignoring case, in line order, and whether more lines match. The scan runs over the
// step's primary-key range under a 2 s statement timeout.
// shortcut: a substring scan of one step, no index, add a trigram index or a search column when
// steps near the 1,000,000 line cap are searched often (TD-121).
func SearchLog(ctx context.Context, pool *pgxpool.Pool, dispatch int64, step int, q string) (lines []int, more bool, err error) {
	err = InTx(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '2s'"); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT line_no FROM log_lines WHERE dispatch_id = $1 AND step_seq = $2
			AND strpos(lower(text), lower($3)) > 0 ORDER BY line_no LIMIT $4`, dispatch, step, q, SearchLimit+1)
		if err != nil {
			return err
		}
		lines, err = pgx.CollectRows(rows, pgx.RowTo[int])
		return err
	})
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "57014" {
		return nil, false, ErrSearchTimeout
	}
	if len(lines) > SearchLimit {
		lines, more = lines[:SearchLimit], true
	}
	return lines, more, badValue(err)
}

// PurgeCandidates returns up to limit ids above after of the dispatches that finished more than
// days ago and whose logs are not purged yet, in id order. A dispatch of a run that holds a pin
// (ADR 0026) keeps its logs.
func PurgeCandidates(ctx context.Context, db DB, days int, after int64, limit int) ([]int64, error) {
	rows, err := db.Query(ctx, `SELECT id FROM dispatches WHERE finished_at IS NOT NULL AND logs_purged_at IS NULL
		AND finished_at < now() - make_interval(days => $1) AND id > $2
		AND NOT EXISTS (SELECT 1 FROM run_leases l WHERE l.run_id = dispatches.run_id) ORDER BY id LIMIT $3`, days, after, limit)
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

// FinishPurge deletes the variables, test runs and coverage summaries of dispatch and marks its
// logs purged, when it has no run or its run is completed: a run waiting at a manual stage still
// needs its secret outputs. It reports whether it marked the dispatch.
func FinishPurge(ctx context.Context, db DB, dispatch int64) (bool, error) {
	tag, err := db.Exec(ctx, `WITH done AS (SELECT d.id FROM dispatches d LEFT JOIN runs r ON r.id = d.run_id
			WHERE d.id = $1 AND (d.run_id IS NULL OR r.status = 'completed')),
		vars AS (DELETE FROM run_variables v USING done WHERE v.dispatch_id = done.id),
		tests AS (DELETE FROM test_runs t USING done WHERE t.dispatch_id = done.id),
		cover AS (DELETE FROM test_coverage t USING done WHERE t.dispatch_id = done.id)
		UPDATE dispatches d SET logs_purged_at = now() FROM done WHERE d.id = done.id`, dispatch)
	return tag.RowsAffected() == 1, err
}
