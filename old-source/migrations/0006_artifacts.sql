-- SPDX-License-Identifier: Apache-2.0
--
-- Milestone M9: artifacts, the deletion schedule of objects in the bucket, and the link from a
-- redeploy run to its source run. ADR 0017 records the design; docs/api/agent-protocol.md
-- describes the routes.
-- Forward only: once applied, an older server refuses to start, so servers upgrade before agents.

-- The runs and dispatches statements below wait for a lock on busy tables. Fail the migration (the
-- server exits and is restarted) rather than queue every reader behind that wait.
SET LOCAL lock_timeout = '10s';

-- One row per artifact of a run: the object that holds its archive, the archive's sha256 and size
-- as committed, and when retention pruned it. Rows are never changed or deleted (see the trigger),
-- so a run or dispatch that holds artifacts is never deleted either.
CREATE TABLE artifacts (
	id          bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	run_id      bigint      NOT NULL REFERENCES runs,
	dispatch_id bigint      NOT NULL REFERENCES dispatches,
	name        text        NOT NULL CHECK (name <> '' AND octet_length(name) <= 255),
	object_key  text        NOT NULL UNIQUE,
	sha256      text        NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
	size        bigint      NOT NULL CHECK (size >= 0),
	properties  jsonb       NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(properties) = 'object'),
	created_at  timestamptz NOT NULL DEFAULT now(),
	pruned_at   timestamptz
);
-- A name is unique in its run without case: it becomes a folder on Windows agents too.
CREATE UNIQUE INDEX artifacts_run_name_idx ON artifacts (run_id, lower(name));
CREATE INDEX artifacts_dispatch_idx ON artifacts (dispatch_id);

-- Every DELETE, TRUNCATE and UPDATE of artifacts raises, except an update by admin_prune that only
-- sets pruned_at once.
CREATE FUNCTION artifacts_immutable() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	-- Nested: OLD and NEW are not set for every operation.
	IF TG_OP = 'UPDATE' THEN
		IF current_setting('ci.artifact_prune', true) = 'on' AND OLD.pruned_at IS NULL AND NEW.pruned_at IS NOT NULL
			AND to_jsonb(OLD) - 'pruned_at' = to_jsonb(NEW) - 'pruned_at' THEN
			RETURN NEW;
		END IF;
	END IF;
	RAISE EXCEPTION 'artifacts are immutable' USING ERRCODE = 'restrict_violation';
END
$$;
CREATE TRIGGER artifacts_immutable BEFORE UPDATE OR DELETE ON artifacts
	FOR EACH ROW EXECUTE FUNCTION artifacts_immutable();
CREATE TRIGGER artifacts_no_truncate BEFORE TRUNCATE ON artifacts
	FOR EACH STATEMENT EXECUTE FUNCTION artifacts_immutable();

-- admin_prune marks the artifacts of run pruned and returns their object keys. The flag is local
-- to the transaction and switched off again, so no later statement can use it.
CREATE FUNCTION admin_prune(run bigint) RETURNS SETOF text LANGUAGE plpgsql AS $$
BEGIN
	PERFORM set_config('ci.artifact_prune', 'on', true);
	RETURN QUERY UPDATE artifacts SET pruned_at = now() WHERE run_id = run AND pruned_at IS NULL RETURNING object_key;
	PERFORM set_config('ci.artifact_prune', 'off', true);
END
$$;

-- Objects to delete from the bucket once due: an upload not committed in time, or a pruned
-- artifact. The leader's daily sweep deletes the object, then the row.
CREATE TABLE object_deletions (
	object_key text        PRIMARY KEY,
	due_at     timestamptz NOT NULL
);
CREATE INDEX object_deletions_due_idx ON object_deletions (due_at);

-- Uploads a dispatch started, for the cap of protocol.MaxDispatchUploads.
ALTER TABLE dispatches ADD COLUMN upload_count integer NOT NULL DEFAULT 0;

-- A redeploy run names its source run; reason Redeploy stays the marker the scheduler reads. NO
-- ACTION, never SET NULL: a redeploy run must never turn into a build run.
ALTER TABLE runs
	ADD COLUMN redeploy_of_run_id bigint REFERENCES runs,
	ADD CHECK ((reason = 'Redeploy') = (redeploy_of_run_id IS NOT NULL)),
	ADD CHECK (redeploy_of_run_id <> id);
CREATE INDEX runs_redeploy_of_idx ON runs (redeploy_of_run_id) WHERE redeploy_of_run_id IS NOT NULL;
