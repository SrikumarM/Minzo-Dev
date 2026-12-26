// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// NewEvent is work for the trigger queue. Kind is ref, check, refresh, schedule, run_finished or
// run_waiting (a run now waits only for a manual stage). A zero id field is unset.
type NewEvent struct {
	Kind         string
	RepositoryID int64
	PipelineID   int64
	RunID        int64
	Payload      any    // stored as JSON; nil: {}
	DedupKey     string // "": none
}

// TriggerEvent is a claimed queue row.
type TriggerEvent struct {
	ID           int64
	Kind         string
	RepositoryID int64
	PipelineID   int64
	RunID        int64
	Payload      json.RawMessage
	Attempts     int // claims so far, this one included
	CreatedAt    time.Time
}

// QueueEvent queues e and returns its id. ErrConflict: an event with e.DedupKey is already queued;
// the transaction stays usable.
func QueueEvent(ctx context.Context, db DB, e NewEvent) (int64, error) {
	var id int64
	err := db.QueryRow(ctx, `INSERT INTO trigger_events (kind, repository_id, pipeline_id, run_id, payload, dedup_key)
		VALUES ($1, nullif($2::bigint, 0), nullif($3::bigint, 0), nullif($4::bigint, 0), coalesce($5::jsonb, '{}'),
			nullif($6, ''))
		ON CONFLICT (dedup_key) DO NOTHING RETURNING id`,
		e.Kind, e.RepositoryID, e.PipelineID, e.RunID, e.Payload, e.DedupKey).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrConflict
	}
	return id, err
}

// ClaimEvent claims the oldest unprocessed event that no worker holds and that waits for no retry,
// until lease, and counts the attempt. ErrNotFound: none.
func ClaimEvent(ctx context.Context, db DB, lease time.Duration) (TriggerEvent, error) {
	var e TriggerEvent
	err := db.QueryRow(ctx, `WITH next AS (
			SELECT id FROM trigger_events WHERE processed_at IS NULL AND (claimed_until IS NULL OR claimed_until < now())
			ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED)
		UPDATE trigger_events e SET claimed_until = now() + make_interval(secs => $1), attempts = attempts + 1
		FROM next WHERE e.id = next.id
		RETURNING e.id, e.kind, coalesce(e.repository_id, 0), coalesce(e.pipeline_id, 0), coalesce(e.run_id, 0), e.payload,
			e.attempts, e.created_at`, lease.Seconds()).Scan(&e.ID, &e.Kind, &e.RepositoryID, &e.PipelineID, &e.RunID,
		&e.Payload, &e.Attempts, &e.CreatedAt)
	return e, one(err)
}

// RenewEvent extends the claim of unprocessed event id to lease from now.
func RenewEvent(ctx context.Context, db DB, id int64, lease time.Duration) error {
	return affected(db.Exec(ctx, `UPDATE trigger_events SET claimed_until = now() + make_interval(secs => $2)
		WHERE id = $1 AND processed_at IS NULL`, id, lease.Seconds()))
}

// CompleteEvent marks event id processed, with msg as its error when not "".
func CompleteEvent(ctx context.Context, db DB, id int64, msg string) error {
	return affected(db.Exec(ctx, `UPDATE trigger_events SET processed_at = now(), claimed_until = NULL,
		last_error = nullif($2, '') WHERE id = $1`, id, msg))
}

// RetryEvent releases event id with error msg; no worker claims it again before after. A check
// retries until its host answers, so its attempts stay at 6 or below here (the wait is at its
// longest by then): only claims that never reach this, such as those that stop the server, count
// past that toward the worker's limit.
func RetryEvent(ctx context.Context, db DB, id int64, after time.Duration, msg string) error {
	return affected(db.Exec(ctx, `UPDATE trigger_events SET claimed_until = now() + make_interval(secs => $2),
		last_error = $3, attempts = CASE WHEN kind = 'check' THEN least(attempts, 6) ELSE attempts END
		WHERE id = $1 AND processed_at IS NULL`, id, after.Seconds(), msg))
}

// RecordDelivery records webhook delivery id of connection conn and reports whether it is new: an
// id seen in the last 10 minutes is not. Run it in the transaction that records the delivery's
// changes, so a delivery that failed can be delivered again.
func RecordDelivery(ctx context.Context, db DB, conn int64, id string) (bool, error) {
	tag, err := db.Exec(ctx, `INSERT INTO webhook_deliveries (connection_id, delivery_id) VALUES ($1, $2)
		ON CONFLICT (connection_id, delivery_id) DO UPDATE SET received_at = now()
		WHERE webhook_deliveries.received_at < now() - interval '10 minutes'`, conn, id)
	return tag.RowsAffected() == 1, err
}
