// SPDX-License-Identifier: Apache-2.0

package store

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/jackc/pgx/v5"
)

// lastPerSeq keeps one record per seq, in first-seen order, chosen by the upsert's rule: a later
// record replaces an earlier one unless only the earlier one is completed. One statement must not
// hit a row twice.
func lastPerSeq(recs []protocol.TimelineRecord) []protocol.TimelineRecord {
	last := map[int]int{}
	var keep []protocol.TimelineRecord
	for _, r := range recs {
		i, seen := last[r.Seq]
		switch {
		case !seen:
			last[r.Seq] = len(keep)
			keep = append(keep, r)
		case keep[i].Status != protocol.StepCompleted || r.Status == protocol.StepCompleted:
			if len(r.Inputs) == 0 { // as the upsert, a later record without inputs or kind keeps what the earlier gave
				r.Inputs = keep[i].Inputs
			}
			r.Kind = cmp.Or(r.Kind, keep[i].Kind)
			keep[i] = r
		}
	}
	return keep
}

// cleanInputs keeps the first protocol.MaxRecordInputs inputs by name, each name cut like a record
// name and each value to protocol.MaxInputValue bytes, without NUL.
func cleanInputs(in map[string]string) map[string]string {
	out := make(map[string]string, min(len(in), protocol.MaxRecordInputs))
	for _, k := range slices.Sorted(maps.Keys(in)) {
		if len(out) == protocol.MaxRecordInputs {
			break
		}
		out[cutRunes(k, protocol.MaxNameLength)] = cut(in[k], protocol.MaxInputValue)
	}
	return out
}

// UpsertTimeline stores step records of a dispatch in one statement behind the job gate. A record
// replaces the stored one of its seq, except that a completed record is never replaced by a
// running one; that write still succeeds. Names are cut to protocol.MaxNameLength characters,
// issues to the first protocol.MaxRecordIssues with messages cut to protocol.MaxIssueMessage
// bytes, and NUL is replaced. Kind is stored as given (empty: task) and Inputs, cut to
// protocol.MaxRecordInputs entries of protocol.MaxInputValue bytes; a later record without inputs
// keeps the stored ones. Seq 0 and steps+1 are the init and finalize records (ADR 0026).
// ErrNotFound: the gate refused k. A *Refusal with ErrInvalid: a seq is not 0 to steps+1, or a kind
// is unknown.
func UpsertTimeline(ctx context.Context, db DB, k JobKey, recs []protocol.TimelineRecord) error {
	maxSeq := 0
	for _, r := range recs {
		if r.Seq < 0 || r.Seq > math.MaxInt32 {
			return refuse(ErrInvalid, "seq %d is not a step of this job", r.Seq)
		}
		if !protocol.KindValid(r.Kind) {
			return refuse(ErrInvalid, "kind %q is not a step kind", r.Kind)
		}
		maxSeq = max(maxSeq, r.Seq)
	}
	keep := lastPerSeq(recs)
	var (
		seqs                   []int
		names, status, results []string
		kinds, inputs          []string
		started, finished      []*time.Time
		issues                 []string
	)
	for _, r := range keep {
		is, err := json.Marshal(cleanIssues(r.Issues, protocol.MaxRecordIssues))
		if err != nil {
			return err
		}
		in := ""
		if len(r.Inputs) > 0 {
			b, err := json.Marshal(cleanInputs(r.Inputs))
			if err != nil {
				return err
			}
			in = string(b)
		}
		seqs, names, status, results = append(seqs, r.Seq), append(names, cutRunes(r.Name, protocol.MaxNameLength)),
			append(status, r.Status), append(results, r.Result)
		kinds, inputs = append(kinds, r.Kind), append(inputs, in)
		started, finished, issues = append(started, r.StartedAt), append(finished, r.FinishedAt), append(issues, string(is))
	}
	var found bool
	var steps int
	err := db.QueryRow(ctx, `WITH `+jobGate+`,
		ok AS (SELECT auth.id FROM auth WHERE $4 <= auth.steps + 1),
		ins AS (INSERT INTO timeline (dispatch_id, seq, name, kind, inputs, status, result, started_at, finished_at, issues)
			SELECT ok.id, r.seq, r.name, coalesce(nullif(r.kind, ''), 'task'), nullif(r.inputs, '')::jsonb, r.status,
				nullif(r.result, ''), r.started_at, r.finished_at, r.issues::jsonb
			FROM ok, unnest($5::integer[], $6::text[], $7::text[], $8::text[], $9::timestamptz[], $10::timestamptz[], $11::text[],
				$12::text[], $13::text[]) AS r (seq, name, status, result, started_at, finished_at, issues, kind, inputs)
			ON CONFLICT (dispatch_id, seq) DO UPDATE SET name = excluded.name, status = excluded.status, result = excluded.result,
				kind = CASE WHEN excluded.kind = 'task' THEN timeline.kind ELSE excluded.kind END,
				inputs = coalesce(excluded.inputs, timeline.inputs),
				started_at = excluded.started_at, finished_at = excluded.finished_at, issues = excluded.issues
			WHERE timeline.status = 'running' OR excluded.status = 'completed')
		SELECT EXISTS (SELECT 1 FROM auth), coalesce((SELECT steps FROM auth), 0)`,
		k.Dispatch, k.Agent, k.TokenHash, maxSeq, seqs, names, status, results, started, finished, issues, kinds, inputs).Scan(&found, &steps)
	switch {
	case err != nil:
		return badValue(err)
	case !found:
		return ErrNotFound
	case maxSeq > steps+1:
		return refuse(ErrInvalid, "seq %d is not a step of this job, which has %d and the finalize record", maxSeq, steps)
	}
	return nil
}

// StepsOfRun returns the step records of run's dispatches by dispatch id, in seq order. A running
// record of a finished dispatch reads as completed with no result: its step never reported an end.
// Each record has its kind; Inputs is nil for a record that stored none.
func StepsOfRun(ctx context.Context, db DB, run int64) (map[int64][]protocol.TimelineRecord, error) {
	rows, err := db.Query(ctx, `SELECT t.dispatch_id, t.seq, t.name, t.kind, t.inputs,
			CASE WHEN d.status = 'finished' THEN 'completed' ELSE t.status END, coalesce(t.result, ''),
			t.started_at AT TIME ZONE 'UTC', t.finished_at AT TIME ZONE 'UTC', t.issues
		FROM timeline t JOIN dispatches d ON d.id = t.dispatch_id WHERE d.run_id = $1 ORDER BY t.dispatch_id, t.seq`, run)
	if err != nil {
		return nil, err
	}
	out := map[int64][]protocol.TimelineRecord{}
	var id int64
	var r protocol.TimelineRecord
	_, err = pgx.ForEachRow(rows, []any{&id, &r.Seq, &r.Name, &r.Kind, &r.Inputs, &r.Status, &r.Result, &r.StartedAt, &r.FinishedAt, &r.Issues},
		func() error {
			out[id] = append(out[id], r)
			r = protocol.TimelineRecord{}
			return nil
		})
	return out, err
}
