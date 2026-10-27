// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// PruneCandidates returns, in id order, up to limit ids above after of the runs that finished more
// than days ago and hold artifacts not pruned yet, leaving out what a rollback may need (R31) and
// what a person keeps: a run that holds a derived lease (derivedLeases: one of the newest keep
// successful runs of its pipeline, an environment's deployment, a redeploy source, a pinned
// resource), a run with a pin (ADR 0026), and a run that is not completed.
func PruneCandidates(ctx context.Context, db DB, days, keep int, after int64, limit int) ([]int64, error) {
	rows, err := db.Query(ctx, `WITH `+derivedLeases("")+`,
		blocked AS (SELECT run_id FROM held UNION SELECT run_id FROM run_leases UNION SELECT id FROM runs WHERE status <> 'completed')
		SELECT DISTINCT a.run_id FROM artifacts a JOIN runs r ON r.id = a.run_id
		WHERE a.pruned_at IS NULL AND r.finished_at < now() - make_interval(days => $1) AND a.run_id > $3
			AND NOT EXISTS (SELECT 1 FROM blocked WHERE blocked.run_id = a.run_id)
		ORDER BY a.run_id LIMIT $4`, days, keep, after, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// PruneRun prunes the artifacts of run in tx and marks their objects due for deletion now, unless,
// read after the caller's LockRun, run holds a pin, is a redeploy source, or a run that is a
// redeploy source or not completed pins it. A redeploy locks its source run too, so none can start
// from artifacts being pruned. It returns the keys it pruned.
func PruneRun(ctx context.Context, tx pgx.Tx, run int64) ([]string, error) {
	var guarded bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM run_leases WHERE run_id = $1)
		OR EXISTS (SELECT 1 FROM runs WHERE redeploy_of_run_id = $1)
		OR EXISTS (SELECT 1 FROM runs p, jsonb_each(p.resources) e WHERE jsonb_typeof(e.value -> 'run') = 'number'
			AND (e.value ->> 'run')::bigint = $1
			AND (p.status <> 'completed' OR EXISTS (SELECT 1 FROM runs s WHERE s.redeploy_of_run_id = p.id)))`, run).Scan(&guarded)
	if err != nil || guarded {
		return nil, err
	}
	rows, err := tx.Query(ctx, "SELECT admin_prune($1)", run)
	if err != nil {
		return nil, err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(keys) == 0 {
		return keys, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO object_deletions (object_key, due_at) SELECT k, now() FROM unnest($1::text[]) k
		ON CONFLICT (object_key) DO UPDATE SET due_at = least(object_deletions.due_at, now())`, keys)
	return keys, err
}
