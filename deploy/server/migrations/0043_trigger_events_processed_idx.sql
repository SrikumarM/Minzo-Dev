-- SPDX-License-Identifier: Apache-2.0
--
-- A partial index on trigger_events.processed_at. The housekeeping sweep (store.DeleteExpired,
-- store/sessions.go) deletes processed events older than 30 days every few minutes:
-- DELETE FROM trigger_events WHERE processed_at < now() - interval '30 days'. The only indexes on
-- the table lead with id (trigger_events_pending_idx, partial on processed_at IS NULL) or with
-- run_id, neither of which serves a range on processed_at, so the sweep scanned the whole table
-- each run (confirmed a Seq Scan with SET enable_seqscan=off).
--
-- Partial on processed_at IS NOT NULL: a NULL processed_at is a pending event, which the sweep's
-- predicate never matches, and pending events are the churn the other partial index already
-- serves. Leaving them out keeps this index to the processed rows the delete actually ranges over.
--
-- Lock: CREATE INDEX takes SHARE on trigger_events. Reads go on; inserts and updates wait for the
-- whole build, and lock_timeout bounds only the wait for the lock, not how long it is held. CREATE
-- INDEX CONCURRENTLY, which would not block them, cannot be used here: the migration runner wraps
-- each file in one transaction (internal/server/store/migrate.go) and PostgreSQL refuses
-- CONCURRENTLY inside one. IF NOT EXISTS is the way out for an operator whose trigger_events table
-- is too large to block: build trigger_events_processed_idx CONCURRENTLY by hand before upgrading,
-- check that pg_index.indisvalid is true for it, and this statement becomes a no-op.
SET LOCAL lock_timeout = '10s';

CREATE INDEX IF NOT EXISTS trigger_events_processed_idx ON trigger_events (processed_at) WHERE processed_at IS NOT NULL;
