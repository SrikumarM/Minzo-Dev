-- SPDX-License-Identifier: Apache-2.0
--
-- A partial index on artifacts over the unpruned rows. Every artifact pass reads
-- store.PruneCandidates, whose selective predicate is a.pruned_at IS NULL (store/prune.go): it
-- joins artifacts to the runs that finished long enough ago and holds only the rows not pruned
-- yet. The existing artifacts indexes lead with run_id (unique, over all rows) or dispatch_id;
-- none is partial on pruned_at, so the candidate query read every artifact row, pruned ones
-- included, and filtered them, and the work grew with the whole table while the unpruned set it
-- wants stays small once retention catches up (with SET enable_seqscan=off the planner read every
-- row through artifacts_run_name_attempt_idx and filtered pruned_at; this partial index turns that
-- into an index-only scan of the unpruned rows).
--
-- Led by run_id so the join to runs still seeks, and partial on pruned_at IS NULL so the index
-- holds only the rows a pass considers; a pruned row leaves the index, keeping it to the live set.
--
-- Lock: CREATE INDEX takes SHARE on artifacts. Reads go on; inserts and updates wait for the whole
-- build, and lock_timeout bounds only the wait for the lock, not how long it is held. CREATE INDEX
-- CONCURRENTLY, which would not block them, cannot be used here: the migration runner wraps each
-- file in one transaction (internal/server/store/migrate.go) and PostgreSQL refuses CONCURRENTLY
-- inside one. IF NOT EXISTS is the way out for an operator whose artifacts table is too large to
-- block: build artifacts_unpruned_idx CONCURRENTLY by hand before upgrading, check that
-- pg_index.indisvalid is true for it, and this statement becomes a no-op.
SET LOCAL lock_timeout = '10s';

CREATE INDEX IF NOT EXISTS artifacts_unpruned_idx ON artifacts (run_id) WHERE pruned_at IS NULL;
