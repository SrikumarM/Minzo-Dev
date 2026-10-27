-- SPDX-License-Identifier: Apache-2.0
--
-- Milestone M7: the rows the scheduler leader carries a run through (stages, job instances and the
-- dispatch columns of jobs, deployments and outcome hooks), counters, and the git status outbox.
-- ADR 0015 records the design; docs/deployment-strategies.md and docs/git-hosts.md section 5
-- describe the rules.

-- The scheduler's state of a run. cancel_requested_at and authorized_at are written once, by a user
-- or by an auto-cancel, and wake the scheduler. auto_cancel is the pr.autoCancel of the file that
-- created a pull request run: only this run's own flag decides whether a newer push cancels it.
-- reconcile_failures counts the reconciles that failed in a row. waiting_reason says that all the
-- run still waits for is a person: fork (authorization of a fork run) or manual (a manual stage);
-- the tick leaves such a run alone. status_stale marks a run whose git status recompute failed, so
-- the tick recomputes it, finished or not.
ALTER TABLE runs
	ADD COLUMN cancel_requested_at   timestamptz,
	ADD COLUMN canceled_by_user_id   bigint      REFERENCES users,
	ADD COLUMN authorized_at         timestamptz,
	ADD COLUMN authorized_by_user_id bigint      REFERENCES users,
	ADD COLUMN auto_cancel           boolean     NOT NULL DEFAULT false,
	ADD COLUMN reconcile_failures    integer     NOT NULL DEFAULT 0,
	ADD COLUMN waiting_reason        text        CHECK (waiting_reason IN ('fork', 'manual')),
	ADD COLUMN status_stale          boolean     NOT NULL DEFAULT false;
CREATE INDEX runs_unfinished_idx ON runs (id) WHERE status <> 'completed';
CREATE INDEX runs_status_stale_idx ON runs (id) WHERE status_stale;
-- Status ownership reads the runs of a pipeline on one commit.
CREATE INDEX runs_pipeline_sha_idx ON runs (pipeline_id, source_sha);
-- Auto-cancel reads the runs of a pipeline for one pull request number.
CREATE INDEX runs_pull_number_idx ON runs (pipeline_id, ((pull_request ->> 'number')::integer));

-- One row per stage of a run's Plan, created when the run starts. status is pending, waiting
-- (waiting_reason manual: a manual stage nobody started yet), running or completed.
-- started_by_user_id is the user who started a manual stage; writing it wakes the scheduler.
CREATE TABLE run_stages (
	id                 bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	run_id             bigint      NOT NULL REFERENCES runs,
	name               text        NOT NULL,
	position           integer     NOT NULL,
	status             text        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'waiting', 'running', 'completed')),
	waiting_reason     text        CHECK (waiting_reason IN ('manual')),
	result             text,
	started_by_user_id bigint      REFERENCES users,
	started_at         timestamptz,
	finished_at        timestamptz,
	CHECK ((result IS NULL) = (status <> 'completed')),
	UNIQUE (run_id, name)
);

-- One row per job instance, created when the run starts: a plain job (instance ''), a matrix leg
-- (the leg name) or a parallel slot (the slot number). position and total are the instance's place
-- in its job, for System.JobPositionInPhase and System.TotalJobsInPhase. kind is job, deployment or
-- server. deadline_at is the instance's start plus its timeout. targets is a VM deployment's target
-- snapshot, batch_size its batch size and halted_batch the batch that failed (0: none).
-- server_state holds a server job's progress and step records.
CREATE TABLE run_jobs (
	id           bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	run_id       bigint      NOT NULL REFERENCES runs,
	stage_id     bigint      NOT NULL REFERENCES run_stages,
	name         text        NOT NULL,
	instance     text        NOT NULL DEFAULT '',
	position     integer     NOT NULL,
	total        integer     NOT NULL,
	kind         text        NOT NULL CHECK (kind IN ('job', 'deployment', 'server')),
	status       text        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'running', 'completed')),
	result       text,
	deadline_at  timestamptz,
	issues       jsonb       NOT NULL DEFAULT '[]',
	targets      jsonb,
	batch_size   integer     NOT NULL DEFAULT 0,
	halted_batch integer     NOT NULL DEFAULT 0,
	server_state jsonb       NOT NULL DEFAULT '{}',
	started_at   timestamptz,
	finished_at  timestamptz,
	CHECK ((result IS NULL) = (status <> 'completed')),
	UNIQUE (stage_id, name, instance)
);
CREATE INDEX run_jobs_run_idx ON run_jobs (run_id);

-- A dispatch of the scheduler belongs to a job instance. hook is job for a plain job; a deployment
-- has its lifecycle dispatch and its on_failure or on_success outcome hook dispatches. A VM
-- deployment's dispatch names its batch (from 1; 0: not batched), its target resource and the
-- target's name; target_name never changes, so the claim and the timeline still know the target
-- after the resource or its agent is deleted. outputs are the output variables the agent reported.
-- wait_until is how long a queued outcome hook waits for its agent.
ALTER TABLE dispatches
	ADD COLUMN job_id                  bigint      REFERENCES run_jobs,
	ADD COLUMN hook                    text        NOT NULL DEFAULT 'job' CHECK (hook IN ('job', 'lifecycle', 'on_failure', 'on_success')),
	ADD COLUMN batch_no                integer     NOT NULL DEFAULT 0,
	ADD COLUMN environment_resource_id bigint      REFERENCES environment_resources ON DELETE SET NULL,
	ADD COLUMN target_name             text,
	ADD COLUMN outputs                 jsonb       NOT NULL DEFAULT '{}',
	ADD COLUMN wait_until              timestamptz;
-- A repeated create of one instance's dispatch for one hook and target fails, so a step repeated
-- by a new leader creates nothing twice.
CREATE UNIQUE INDEX dispatches_job_hook_target_key ON dispatches (job_id, hook, target_name) NULLS NOT DISTINCT
	WHERE job_id IS NOT NULL;
CREATE INDEX dispatches_run_idx ON dispatches (run_id) WHERE run_id IS NOT NULL;

-- counter(prefix, seed) of docs/expressions.md: value is the last number the pipeline gave out for
-- prefix. run_counter_values keeps the number each run got, so every job of the run reads the same.
CREATE TABLE pipeline_counters (
	pipeline_id bigint NOT NULL REFERENCES pipelines,
	prefix      text   NOT NULL,
	value       bigint NOT NULL,
	PRIMARY KEY (pipeline_id, prefix)
);
CREATE TABLE run_counter_values (
	run_id bigint NOT NULL REFERENCES runs,
	prefix text   NOT NULL,
	value  bigint NOT NULL,
	PRIMARY KEY (run_id, prefix)
);

-- The git status outbox (docs/git-hosts.md section 5.4): one row per connection, repository,
-- commit, status name and target. pull_number is 0 for the commit target, or the pull request an
-- ms-git-repos pull request status is posted to. run_id is the run that owned the status at its
-- last change. state is the platform state; description, link and ref (GitLab's ref) are posted
-- with it. Each change of the computed status raises state_version and makes the row due; a worker
-- that posted version v sets delivered_version to v only while the row is still at v, so the row
-- is undelivered while delivered_version < state_version. delivered_state and
-- delivered_description are what the host last accepted. A worker holds a row until
-- claimed_until. attempts and first_failed_at count the tries of the current version; stopped_at
-- marks a delivery that gave up. last_error and last_error_at are the row's newest failure.
CREATE TABLE git_status_outbox (
	id                    bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	connection_id         bigint      NOT NULL REFERENCES connections ON DELETE CASCADE,
	repository_id         bigint      NOT NULL REFERENCES repositories ON DELETE CASCADE,
	pipeline_id           bigint      NOT NULL REFERENCES pipelines ON DELETE CASCADE,
	sha                   text        NOT NULL,
	status_name           text        NOT NULL,
	pull_number           integer     NOT NULL DEFAULT 0,
	run_id                bigint      REFERENCES runs ON DELETE SET NULL,
	state                 text        NOT NULL CHECK (state IN ('pending', 'running', 'succeeded', 'failed', 'canceled', 'neutral')),
	description           text        NOT NULL,
	link                  text        NOT NULL DEFAULT '',
	ref                   text        NOT NULL DEFAULT '',
	state_version         bigint      NOT NULL DEFAULT 1,
	delivered_version     bigint      NOT NULL DEFAULT 0,
	delivered_state       text        NOT NULL DEFAULT '',
	delivered_description text        NOT NULL DEFAULT '',
	attempts              integer     NOT NULL DEFAULT 0,
	due_at                timestamptz NOT NULL DEFAULT now(),
	claimed_until         timestamptz,
	first_failed_at       timestamptz,
	stopped_at            timestamptz,
	last_error            text        NOT NULL DEFAULT '',
	last_error_at         timestamptz,
	updated_at            timestamptz NOT NULL DEFAULT now(),
	UNIQUE (connection_id, repository_id, sha, status_name, pull_number)
);
CREATE INDEX git_status_outbox_due_idx ON git_status_outbox (due_at)
	WHERE delivered_version < state_version AND stopped_at IS NULL;
CREATE INDEX git_status_outbox_repository_idx ON git_status_outbox (repository_id, pull_number);
CREATE INDEX git_status_outbox_run_idx ON git_status_outbox (run_id) WHERE run_id IS NOT NULL;

-- The neutral pass of a pull request whose path filters excluded it (docs/git-hosts.md section
-- 5.2). No run exists; for status ownership it counts as that pull request's result on sha from
-- created_at, which a repeated pass moves forward.
CREATE TABLE pull_neutral_passes (
	pipeline_id bigint      NOT NULL REFERENCES pipelines ON DELETE CASCADE,
	pull_number integer     NOT NULL,
	sha         text        NOT NULL,
	created_at  timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (pipeline_id, pull_number, sha)
);

-- run_waiting: a run now waits only for a person (a manual stage), so the batch release that
-- waits for it runs (KTD14).
ALTER TABLE trigger_events DROP CONSTRAINT trigger_events_kind_check,
	ADD CONSTRAINT trigger_events_kind_check
		CHECK (kind IN ('ref', 'check', 'refresh', 'schedule', 'run_finished', 'run_waiting'));

-- Wakes the scheduler leader for one run (ADR 0015): a dispatch of the run finished, whoever
-- finished it; the run was created; a cancel or an authorization was written; a manual stage was
-- started. A dispatch inserted already finished, such as a skipped later batch, wakes nothing: the
-- reconcile that inserts it is the run's own.
CREATE FUNCTION ci_run_notify() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	IF TG_TABLE_NAME = 'runs' THEN
		PERFORM pg_notify('ci_run', NEW.id::text);
	ELSE
		PERFORM pg_notify('ci_run', NEW.run_id::text);
	END IF;
	RETURN NULL;
END
$$;
CREATE TRIGGER dispatches_ci_run AFTER UPDATE OF status ON dispatches
	FOR EACH ROW WHEN (NEW.status = 'finished' AND OLD.status <> 'finished' AND NEW.run_id IS NOT NULL)
	EXECUTE FUNCTION ci_run_notify();
CREATE TRIGGER runs_ci_run_insert AFTER INSERT ON runs
	FOR EACH ROW EXECUTE FUNCTION ci_run_notify();
CREATE TRIGGER runs_ci_run_update AFTER UPDATE OF cancel_requested_at, authorized_at ON runs
	FOR EACH ROW WHEN ((OLD.cancel_requested_at IS NULL AND NEW.cancel_requested_at IS NOT NULL)
		OR (OLD.authorized_at IS NULL AND NEW.authorized_at IS NOT NULL))
	EXECUTE FUNCTION ci_run_notify();
CREATE TRIGGER run_stages_ci_run AFTER UPDATE OF started_by_user_id ON run_stages
	FOR EACH ROW WHEN (OLD.started_by_user_id IS NULL AND NEW.started_by_user_id IS NOT NULL)
	EXECUTE FUNCTION ci_run_notify();
