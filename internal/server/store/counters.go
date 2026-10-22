// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// Counter returns the value of counter(prefix, seed) for run of pipeline (docs/expressions.md): the
// value the run already got, or else the pipeline's next value for prefix, seed for the first one,
// which it then keeps for the run. Run it in the reconcile transaction, so a rolled-back reconcile
// uses no number.
func Counter(ctx context.Context, tx pgx.Tx, pipeline, run int64, prefix string, seed int64) (int64, error) {
	var v int64
	err := tx.QueryRow(ctx, "SELECT value FROM run_counter_values WHERE run_id = $1 AND prefix = $2", run, prefix).Scan(&v)
	if !errors.Is(err, pgx.ErrNoRows) {
		return v, err
	}
	err = tx.QueryRow(ctx, `WITH c AS (INSERT INTO pipeline_counters (pipeline_id, prefix, value) VALUES ($1, $2, $3)
			ON CONFLICT (pipeline_id, prefix) DO UPDATE SET value = pipeline_counters.value + 1 RETURNING value)
		INSERT INTO run_counter_values (run_id, prefix, value) SELECT $4, $2, value FROM c RETURNING value`,
		pipeline, prefix, seed, run).Scan(&v)
	return v, err
}
