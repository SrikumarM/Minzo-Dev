-- SPDX-License-Identifier: Apache-2.0
--
-- Indexes on notification_deliveries.run_id and .agent_id, the two ON DELETE CASCADE foreign keys
-- that had none (0024_notifications.sql). PostgreSQL does not index a foreign key for you, and the
-- cascade from runs and agents has no other way in: deleting one run (the run delete route and the
-- retention pruner) or one agent fired a referential-integrity check that scanned the whole
-- deliveries table once per deleted row, so a retention pass over thousands of runs scanned it
-- thousands of times. channel_id already has notification_deliveries_channel_idx; these two close
-- the gap for the other two cascades (confirmed a Seq Scan with SET enable_seqscan=off).
--
-- Lock: CREATE INDEX takes SHARE on notification_deliveries. Reads go on; inserts and updates wait
-- for the whole build, and lock_timeout bounds only the wait for the lock, not how long it is
-- held. CREATE INDEX CONCURRENTLY, which would not block them, cannot be used here: the migration
-- runner wraps each file in one transaction (internal/server/store/migrate.go) and PostgreSQL
-- refuses CONCURRENTLY inside one. IF NOT EXISTS is the way out for an operator whose deliveries
-- table is too large to block: build the two indexes CONCURRENTLY by hand before upgrading, check
-- that pg_index.indisvalid is true for each, and these statements become no-ops.
SET LOCAL lock_timeout = '10s';

CREATE INDEX IF NOT EXISTS notification_deliveries_run_idx ON notification_deliveries (run_id);
CREATE INDEX IF NOT EXISTS notification_deliveries_agent_idx ON notification_deliveries (agent_id);
