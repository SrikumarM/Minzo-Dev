-- SPDX-License-Identifier: Apache-2.0
--
-- An index on runs.created_at, which the dashboard's window sums over (GET /api/runs/stats). Every
-- index on runs so far leads with pipeline_id or is partial on id, and the stats window has no
-- other predicate the planner can seek on: the project reaches a run through pipelines, so it is a
-- join, not a column of runs. The window therefore scanned every run of the projects it covered,
-- and the scan grew with the run table (TD-290).
--
-- Not composite. runs carries no project_id, so there is no column to lead with; pipeline_id is
-- not in the stats predicate at all, and an index led by it would not serve a window over every
-- project.
--
-- Lock: CREATE INDEX takes SHARE on runs. Reads go on; inserts and updates wait for the whole
-- build, and lock_timeout bounds only the wait for the lock, not how long it is held. CREATE INDEX
-- CONCURRENTLY, which would not block them, cannot be used here: the migration runner wraps each
-- file in one transaction (internal/server/store/migrate.go) and PostgreSQL refuses CONCURRENTLY
-- inside one. IF NOT EXISTS is the way out for an operator whose runs table is too large to block:
-- build runs_created_at_idx CONCURRENTLY by hand before upgrading, check that pg_index.indisvalid
-- is true for it, and this statement becomes a no-op.
SET LOCAL lock_timeout = '10s';

CREATE INDEX IF NOT EXISTS runs_created_at_idx ON runs (created_at);
