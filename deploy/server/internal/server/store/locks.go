// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
)

// Environment locks (ADR 0018 "Exclusive lock"): environment_locks holds one row per held lock,
// and the stages that wait for one are run_stages rows with waiting_reason lock. Only the leader's
// reconcile writes lock rows.

// Release cancels the pending approvals of stage of run, or of the whole run when stage is 0, and
// deletes the lock rows they hold (KTD6).
func Release(ctx context.Context, db DB, run, stage int64) error {
	if _, err := db.Exec(ctx, `UPDATE approvals SET status = 'canceled'
		WHERE run_id = $1 AND ($2::bigint = 0 OR stage_id = $2) AND status = 'pending'`, run, stage); err != nil {
		return err
	}
	_, err := db.Exec(ctx, "DELETE FROM environment_locks WHERE run_id = $1 AND ($2::bigint = 0 OR stage_id = $2)", run, stage)
	return err
}

// LockAvailable reports whether stage of run may take the lock of environment env: no stage holds
// it, and no stage of an unfinished run without a cancel request, with a smaller (run, stage),
// waits for it (KTD5).
func LockAvailable(ctx context.Context, db DB, env, run, stage int64) (bool, error) {
	var ok bool
	err := db.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM environment_locks WHERE environment_id = $1)
		AND NOT EXISTS (SELECT 1 FROM runs r JOIN run_stages s ON s.run_id = r.id
			WHERE r.status <> 'completed' AND r.cancel_requested_at IS NULL AND s.superseded_at IS NULL AND s.status = 'waiting'
				AND s.waiting_reason = 'lock' AND s.waiting_environment_id = $1 AND (s.run_id, s.id) < ($2, $3))`,
		env, run, stage).Scan(&ok)
	return ok, err
}

// TakeLocks inserts the lock rows of envs for stage of run in one statement. A lock another stage
// holds fails it with a unique violation, which aborts the transaction (R15).
func TakeLocks(ctx context.Context, db DB, envs []int64, run, stage int64) error {
	_, err := db.Exec(ctx, `INSERT INTO environment_locks (environment_id, stage_id, run_id)
		SELECT unnest($1::bigint[]), $3, $2`, envs, run, stage)
	return err
}

// CancelLockWaiters requests a cancel, with no actor, of the unfinished runs of pipeline older than
// run whose stages wait for the lock of environment env, other than runs holding a lock, skipping
// rows another transaction locks (runLatest, R16).
func CancelLockWaiters(ctx context.Context, db DB, pipeline, env, run int64) error {
	_, err := db.Exec(ctx, `UPDATE runs SET cancel_requested_at = now(), canceled_by_user_id = NULL WHERE id IN (
		SELECT r.id FROM runs r JOIN run_stages s ON s.run_id = r.id
		WHERE r.pipeline_id = $1 AND r.id < $3 AND r.status <> 'completed' AND r.cancel_requested_at IS NULL
			AND s.superseded_at IS NULL AND s.status = 'waiting' AND s.waiting_reason = 'lock' AND s.waiting_environment_id = $2
			AND NOT EXISTS (SELECT 1 FROM environment_locks l WHERE l.run_id = r.id)
		FOR UPDATE OF r SKIP LOCKED)`, pipeline, env, run)
	return err
}
