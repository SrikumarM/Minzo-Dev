-- SPDX-License-Identifier: Apache-2.0
--
-- Milestone M14e: a rerun is a new attempt of a stage inside the same run, retention leases name
-- why a run is kept, a job log has standard steps with a kind and inputs, pipelines can be starred,
-- and the permissions that rerun a stage or retain a run join the catalogue. ADR 0026 records the
-- design. Every M14e schema change is in this one file.
-- Forward only: once applied, an older server refuses to start, so servers upgrade before agents.

-- Adding a column with a default is a metadata change on PostgreSQL 16, but the statements below
-- still take brief locks on busy tables; fail the migration (the server exits and is restarted)
-- rather than queue every reader behind a wait.
SET LOCAL lock_timeout = '10s';

-- Attempts. A stage row is one attempt of a stage; the current rows are the ones that are not
-- superseded. A run reads only current rows in the scheduler, the lists, the outbox, the locks and
-- the approvals. run_jobs keeps its key because each attempt has its own stage row.
ALTER TABLE runs
	ADD COLUMN attempt           integer     NOT NULL DEFAULT 1,
	ADD COLUMN first_finished_at timestamptz;
ALTER TABLE run_stages
	ADD COLUMN attempt       integer     NOT NULL DEFAULT 1,
	ADD COLUMN superseded_at timestamptz;
ALTER TABLE run_stages DROP CONSTRAINT run_stages_run_id_name_key,
	ADD UNIQUE (run_id, name, attempt);
-- One current row per stage: a reader that forgets the superseded filter fails loudly in tests.
CREATE UNIQUE INDEX run_stages_current_key ON run_stages (run_id, name) WHERE superseded_at IS NULL;
ALTER TABLE run_jobs
	ADD COLUMN attempt             integer     NOT NULL DEFAULT 1,
	ADD COLUMN superseded_at       timestamptz,
	ADD COLUMN carried_from_job_id bigint      REFERENCES run_jobs;
CREATE INDEX run_jobs_current_idx ON run_jobs (run_id) WHERE superseded_at IS NULL;
-- Reopening a finished run wakes the scheduler leader for it.
CREATE TRIGGER runs_ci_run_attempt AFTER UPDATE OF attempt ON runs
	FOR EACH ROW WHEN (NEW.attempt > OLD.attempt)
	EXECUTE FUNCTION ci_run_notify();

-- Artifacts per attempt: the rows stay insert-only, only the unique index changes, so a rerun
-- Build can publish a name again. The new index is built before the old one goes.
ALTER TABLE artifacts ADD COLUMN attempt integer NOT NULL DEFAULT 1;
CREATE UNIQUE INDEX artifacts_run_name_attempt_idx ON artifacts (run_id, lower(name), attempt);
DROP INDEX artifacts_run_name_idx;

-- Detailed logs: a step record has a kind and its resolved, masked task inputs; a dispatch keeps
-- the header (pool, agent, OS, image) as it was when the agent claimed the job.
ALTER TABLE timeline
	ADD COLUMN kind   text NOT NULL DEFAULT 'task' CHECK (kind IN ('init', 'checkout', 'task', 'post', 'finalize')),
	ADD COLUMN inputs jsonb;
ALTER TABLE dispatches ADD COLUMN header jsonb;

-- A retention lease a user made: a pin keeps a run's artifacts and logs until it is released. The
-- derived kinds (recent, environment, redeploy source, pinned resource) have no rows.
CREATE TABLE run_leases (
	id                 bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	run_id             bigint      NOT NULL REFERENCES runs,
	kind               text        NOT NULL CHECK (kind = 'pin'),
	created_by_user_id bigint      NOT NULL REFERENCES users,
	note               text        NOT NULL DEFAULT '',
	created_at         timestamptz NOT NULL DEFAULT now(),
	UNIQUE (run_id, created_by_user_id)
);

-- A star is a personal preference of one user on one pipeline. Ids are global, so the pipeline
-- implies its project.
CREATE TABLE pipeline_favourites (
	user_id     bigint      NOT NULL REFERENCES users,
	pipeline_id bigint      NOT NULL REFERENCES pipelines ON DELETE CASCADE,
	created_at  timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (user_id, pipeline_id)
);

-- The new permissions go to every role that holds runs.queue, at the same scope. The role admin
-- has no rows: the checker grants it every catalogue permission.
INSERT INTO role_grants (role_id, permission, scope)
SELECT role_id, 'runs.rerun', scope FROM role_grants WHERE permission = 'runs.queue';
INSERT INTO role_grants (role_id, permission, scope)
SELECT role_id, 'runs.retain', scope FROM role_grants WHERE permission = 'runs.queue';

-- A replica that reads the newer version reloads its role matrix.
UPDATE rbac_state SET version = version + 1;
