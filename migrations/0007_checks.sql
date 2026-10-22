-- SPDX-License-Identifier: Apache-2.0
--
-- Milestone M10: the checks of an environment, approvals and their decisions, environment locks,
-- the approval and lock waiting reasons, and the fork rule of the claim. ADR 0018 records the
-- design; docs/environments-and-approvals.md describes the rules.
-- Forward only: once applied, an older server refuses to start, so servers upgrade before agents.

-- The runs, run_stages and dispatches statements below wait for a lock on busy tables. Fail the
-- migration (the server exits and is restarted) rather than queue every reader behind that wait.
SET LOCAL lock_timeout = '10s';

-- The checks of an environment, evaluated in ordinal order. config is the normalized config that
-- internal/server/checks wrote, so the gate reads what GET returns. An environment has at most one
-- check of each kind.
CREATE TABLE environment_checks (
	id             bigint  GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	environment_id bigint  NOT NULL REFERENCES environments,
	ordinal        integer NOT NULL CHECK (ordinal >= 1),
	kind           text    NOT NULL CHECK (kind IN ('branch_control', 'required_template', 'approval', 'exclusive_lock')),
	config         jsonb   NOT NULL CHECK (jsonb_typeof(config) = 'object'),
	UNIQUE (environment_id, ordinal),
	UNIQUE (environment_id, kind)
);

-- An approval of a run: kind environment holds one stage at an environment's approval check; kind
-- manual holds one step (its index in the Plan job) of a ManualApproval@1 server job instance.
-- config is the snapshot of the check's config or the step's inputs taken at creation, so a later
-- check edit does not change a pending approval. The requester is the run's, never copied here.
CREATE TABLE approvals (
	id             bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	run_id         bigint      NOT NULL REFERENCES runs,
	stage_id       bigint      NOT NULL REFERENCES run_stages,
	kind           text        NOT NULL CHECK (kind IN ('environment', 'manual')),
	environment_id bigint      REFERENCES environments,
	job_id         bigint      REFERENCES run_jobs,
	step           integer,
	status         text        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'rejected', 'expired', 'canceled')),
	config         jsonb       NOT NULL CHECK (jsonb_typeof(config) = 'object'),
	created_at     timestamptz NOT NULL DEFAULT now(),
	expires_at     timestamptz NOT NULL,
	CHECK ((kind = 'environment') = (environment_id IS NOT NULL)),
	CHECK ((kind = 'manual') = (job_id IS NOT NULL AND step IS NOT NULL)),
	-- A repeated create by a new or overlapping leader fails its transaction.
	UNIQUE (job_id, step)
);
CREATE UNIQUE INDEX approvals_stage_environment_key ON approvals (stage_id, environment_id)
	WHERE kind = 'environment' AND status <> 'canceled';
-- The inbox reads newest first, by status; a run's end cancels its pending approvals.
CREATE INDEX approvals_status_idx ON approvals (status, id);
CREATE INDEX approvals_run_idx ON approvals (run_id) WHERE status = 'pending';

-- One decision per user and approval; the primary key makes a second one a conflict.
CREATE TABLE approval_decisions (
	approval_id bigint      NOT NULL REFERENCES approvals,
	user_id     bigint      NOT NULL REFERENCES users,
	decision    text        NOT NULL CHECK (decision IN ('approve', 'reject')),
	comment     text        NOT NULL DEFAULT '',
	created_at  timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (approval_id, user_id)
);

-- The holder of an environment's exclusive lock, one row per held lock: the primary key keeps one
-- holder per environment. Waiters are run_stages rows with waiting_reason lock.
CREATE TABLE environment_locks (
	environment_id bigint      PRIMARY KEY REFERENCES environments,
	stage_id       bigint      NOT NULL REFERENCES run_stages,
	run_id         bigint      NOT NULL REFERENCES runs,
	acquired_at    timestamptz NOT NULL DEFAULT now()
);

-- approval: all the run waits for is an approval (plus manual stages and the stages after them).
ALTER TABLE runs DROP CONSTRAINT runs_waiting_reason_check,
	ADD CONSTRAINT runs_waiting_reason_check CHECK (waiting_reason IN ('fork', 'manual', 'approval'));

-- A stage that waits for an approval or a lock names the environment it waits on, and only then.
ALTER TABLE run_stages DROP CONSTRAINT run_stages_waiting_reason_check,
	ADD CONSTRAINT run_stages_waiting_reason_check CHECK (waiting_reason IN ('manual', 'approval', 'lock')),
	ADD COLUMN waiting_environment_id bigint REFERENCES environments,
	ADD CHECK ((waiting_environment_id IS NOT NULL) = coalesce(waiting_reason IN ('approval', 'lock'), false));
-- The lock queue, read on every tick by each stage that waits for a lock.
CREATE INDEX run_stages_lock_wait_idx ON run_stages (waiting_environment_id, run_id, id)
	WHERE status = 'waiting' AND waiting_reason = 'lock';

-- A fork run's dispatch holds the ids of the environments its stage deploys to (empty: none); the
-- claim refuses an agent that is a resource of any other environment. NULL: not a fork run's.
-- M7 let a fork run's queued dispatch exist only for a plain job, so it gets the empty set.
ALTER TABLE dispatches ADD COLUMN fork_environments bigint[];
UPDATE dispatches d SET fork_environments = '{}' FROM runs r
	WHERE r.id = d.run_id AND d.status = 'queued' AND r.pull_request @> '{"isFork": true}';
