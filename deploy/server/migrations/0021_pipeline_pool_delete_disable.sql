-- SPDX-License-Identifier: Apache-2.0
--
-- After v1: force delete of a pipeline with its runs, delete of one run, delete of a pool, and
-- pipeline disable.
-- docs/api/rest.md describes the routes.
-- Forward only: once applied, an older server refuses to start, so servers upgrade before agents.

-- The pipelines and dispatches statements below wait for a lock on busy tables. Fail the migration
-- (the server exits and is restarted) rather than queue every reader behind that wait.
SET LOCAL lock_timeout = '10s';

-- A disabled pipeline starts no run: triggers are ignored and a queue is refused.
ALTER TABLE pipelines ADD COLUMN enabled boolean NOT NULL DEFAULT true;

-- A deleted pool leaves the finished dispatches of its runs in place, without a pool. A queued or
-- running dispatch blocks the delete, so only history loses its pool.
-- NOT VALID skips the scan of every dispatch under the lock: the old key already held for every
-- existing row, and new rows are checked as always.
ALTER TABLE dispatches ALTER COLUMN pool_id DROP NOT NULL,
	DROP CONSTRAINT dispatches_pool_id_fkey,
	ADD FOREIGN KEY (pool_id) REFERENCES pools ON DELETE SET NULL NOT VALID;

-- A run delete removes rows by these keys, and a pool delete's agent deletes clear the dispatch
-- columns that name the agents' resources; without an index each would scan its table per row.
CREATE INDEX run_jobs_carried_from_idx ON run_jobs (carried_from_job_id) WHERE carried_from_job_id IS NOT NULL;
CREATE INDEX trigger_events_run_idx ON trigger_events (run_id) WHERE run_id IS NOT NULL;
CREATE INDEX approvals_run_all_idx ON approvals (run_id);
CREATE INDEX approvals_stage_idx ON approvals (stage_id);
CREATE INDEX environment_locks_run_idx ON environment_locks (run_id);
CREATE INDEX environment_locks_stage_idx ON environment_locks (stage_id);
CREATE INDEX schedule_state_last_run_idx ON schedule_state (last_run_id);
CREATE INDEX dispatches_environment_resource_idx ON dispatches (environment_resource_id) WHERE environment_resource_id IS NOT NULL;
CREATE INDEX dispatches_agent_idx ON dispatches (agent_id) WHERE agent_id IS NOT NULL;
CREATE INDEX dispatches_pinned_agent_idx ON dispatches (pinned_agent_id) WHERE pinned_agent_id IS NOT NULL;

-- Artifacts stay immutable, except for admin_prune's update and admin_delete_artifacts' delete:
-- the update trigger keeps its function, and a delete now runs a guard of its own.
DROP TRIGGER artifacts_immutable ON artifacts;
CREATE TRIGGER artifacts_immutable BEFORE UPDATE ON artifacts
	FOR EACH ROW EXECUTE FUNCTION artifacts_immutable();
CREATE FUNCTION artifacts_delete_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	IF current_setting('ci.artifact_delete', true) = 'on' THEN
		RETURN OLD;
	END IF;
	RAISE EXCEPTION 'artifacts are immutable' USING ERRCODE = 'restrict_violation';
END
$$;
CREATE TRIGGER artifacts_no_delete BEFORE DELETE ON artifacts
	FOR EACH ROW EXECUTE FUNCTION artifacts_delete_guard();

-- admin_delete_artifacts deletes the artifacts of runs, for a run or pipeline delete, and returns
-- the object keys of those not pruned yet (a pruned one's object is queued already). The flag is
-- local to the transaction and switched off again, so no later statement can use it.
CREATE FUNCTION admin_delete_artifacts(runs bigint[]) RETURNS SETOF text LANGUAGE plpgsql AS $$
BEGIN
	PERFORM set_config('ci.artifact_delete', 'on', true);
	RETURN QUERY DELETE FROM artifacts WHERE run_id = ANY(runs) AND pruned_at IS NULL RETURNING object_key;
	DELETE FROM artifacts WHERE run_id = ANY(runs);
	PERFORM set_config('ci.artifact_delete', 'off', true);
END
$$;

-- pools.delete goes to every role that may create pools, at the same scope. The role admin has no
-- rows: the checker grants it every catalogue permission.
INSERT INTO role_grants (role_id, permission, scope)
SELECT role_id, 'pools.delete', scope FROM role_grants WHERE permission = 'pools.create'
ON CONFLICT DO NOTHING;

-- runs.delete has no rows: only the role admin, which holds every catalogue permission, may delete
-- run history until an admin grants it to another role.

-- A replica that reads the newer version reloads its role matrix.
UPDATE rbac_state SET version = version + 1;
