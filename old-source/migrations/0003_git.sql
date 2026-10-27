-- SPDX-License-Identifier: Apache-2.0
--
-- Milestone M6: service connections, repositories and pipelines, the per-ref state and work queue
-- that turn webhooks, polls, schedules and finished runs into runs, and the runs. docs/git-hosts.md
-- describes the trigger rules; ADR 0014 records the mirror, proxy and queue design.

-- A service connection of one project. url is the host's base address. auth_enc (the JSON of the
-- auth fields) and webhook_secret_enc are sealed with CI_MASTER_KEY and never stored in plain
-- text. trigger_mode, poll_interval_seconds and report_status are used on the git kinds only. A
-- host rate limit applies to the token, so rate_limited_until holds back every repository of the
-- connection.
CREATE TABLE connections (
	id                    bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	project_id            bigint      NOT NULL REFERENCES projects,
	name                  text        NOT NULL,
	kind                  text        NOT NULL CHECK (kind IN ('github', 'gitlab', 'ms-git-repos', 'generic-git', 'registry', 'generic')),
	url                   text        NOT NULL,
	auth_enc              bytea       NOT NULL,
	webhook_secret_enc    bytea,
	trigger_mode          text        NOT NULL CHECK (trigger_mode IN ('webhook', 'poll', 'both')),
	poll_interval_seconds integer     NOT NULL CHECK (poll_interval_seconds >= 30),
	report_status         boolean     NOT NULL,
	rate_limited_until    timestamptz,
	created_at            timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX connections_project_name_key ON connections (project_id, lower(name));

-- A repository reached through one connection. path is the path under the connection URL as first
-- written. path_key is the path without .git or slashes at either end, lowercase except on
-- generic-git, whose servers may tell case apart. Each row has its own refs, poll state and
-- mirror, so one connection's token never fetches commits that another connection's runs serve.
CREATE TABLE repositories (
	id            bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	connection_id bigint      NOT NULL REFERENCES connections ON DELETE CASCADE,
	path          text        NOT NULL,
	path_key      text        NOT NULL,
	created_at    timestamptz NOT NULL DEFAULT now(),
	UNIQUE (connection_id, path_key)
);

-- A pipeline registered on a repository of a connection of its project. status_key is the
-- connection host, the repository's path_key and the lowercase status name, set only on the kinds
-- that report status, so two pipelines never post the same check to one host repository.
-- variables are the pipeline-settings variables. run_counter numbers the runs under the row lock.
CREATE TABLE pipelines (
	id             bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	project_id     bigint      NOT NULL REFERENCES projects,
	name           text        NOT NULL,
	repository_id  bigint      NOT NULL REFERENCES repositories,
	default_branch text        NOT NULL,
	yaml_path      text        NOT NULL,
	status_name    text        NOT NULL,
	status_key     jsonb       UNIQUE,
	variables      jsonb       NOT NULL DEFAULT '{}',
	run_counter    bigint      NOT NULL DEFAULT 0,
	created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX pipelines_project_name_key ON pipelines (project_id, lower(name));
CREATE INDEX pipelines_repository_idx ON pipelines (repository_id);

-- The rules of a pipeline's file on its default branch: schedules, repository-resource triggers and
-- pipeline-resource triggers, as JSON. sha is the commit they were read from. repository_ids are
-- the repositories its repository triggers name, for the poll set. error says why the last read
-- failed; the previous rules then stay.
CREATE TABLE pipeline_rules (
	pipeline_id    bigint      PRIMARY KEY REFERENCES pipelines,
	sha            text        NOT NULL,
	rules          jsonb       NOT NULL DEFAULT '{}',
	repository_ids bigint[]    NOT NULL DEFAULT '{}',
	error          text,
	updated_at     timestamptz NOT NULL DEFAULT now()
);

-- One row per repository in the poll set (docs/git-hosts.md section 3.1). A repository that enters
-- the set starts unbaselined, and its first poll records state without starting runs. baselined
-- covers branches and tags; pulls_baselined covers pull requests and is set only by a poll whose
-- pull request list read in full, so a failing list does not hold back the branch baseline. A
-- poller holds a row until claimed_until. etag is the pull request list's ETag, sent as
-- If-None-Match.
CREATE TABLE repo_poll_state (
	repository_id   bigint      PRIMARY KEY REFERENCES repositories ON DELETE CASCADE,
	baselined       boolean     NOT NULL DEFAULT false,
	pulls_baselined boolean     NOT NULL DEFAULT false,
	next_poll_at    timestamptz NOT NULL DEFAULT now(),
	claimed_until   timestamptz,
	last_poll_at    timestamptz,
	last_result     text        CHECK (last_result IN ('changed', 'unchanged', 'baseline', 'rate_limited', 'error')),
	last_error      text,
	etag            text        NOT NULL DEFAULT ''
);
CREATE INDEX repo_poll_state_due_idx ON repo_poll_state (next_poll_at);

-- The last recorded state of each branch, tag and pull request (docs/git-hosts.md section 4). name
-- is the full ref name, or the pull request number. sha is the raw ref target (the tag object of an
-- annotated tag), or the pull request head. deleted marks a deleted branch or tag, or a closed pull
-- request. A row the recording lock inserts has no state and no updated_at until a state is
-- recorded, so a reading taken before it is never dropped as late.
CREATE TABLE repo_refs (
	repository_id bigint      NOT NULL REFERENCES repositories ON DELETE CASCADE,
	kind          text        NOT NULL CHECK (kind IN ('branch', 'tag', 'pr')),
	name          text        NOT NULL,
	sha           text,
	deleted       boolean,
	draft         boolean,
	target        text,
	updated_at    timestamptz,
	PRIMARY KEY (repository_id, kind, name)
);

-- The delivery ids each connection received, so a repeated delivery within 10 minutes is ignored
-- on every replica.
CREATE TABLE webhook_deliveries (
	connection_id bigint      NOT NULL REFERENCES connections ON DELETE CASCADE,
	delivery_id   text        NOT NULL,
	received_at   timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (connection_id, delivery_id)
);

-- The work queue. kind is ref (a recorded change), check (an ambiguous delivery, resolved by asking
-- the host), refresh (read one pipeline's default-branch rules), schedule (a cron firing) or
-- run_finished (a run reached a final status). A worker claims a row with SKIP LOCKED and holds it
-- until claimed_until, which also delays a retry. attempts counts the claims. dedup_key queues a
-- schedule minute once, whichever leader evaluates it.
CREATE TABLE trigger_events (
	id            bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	kind          text        NOT NULL CHECK (kind IN ('ref', 'check', 'refresh', 'schedule', 'run_finished')),
	repository_id bigint      REFERENCES repositories ON DELETE CASCADE,
	pipeline_id   bigint      REFERENCES pipelines,
	run_id        bigint,
	payload       jsonb       NOT NULL DEFAULT '{}',
	dedup_key     text        UNIQUE,
	attempts      integer     NOT NULL DEFAULT 0,
	claimed_until timestamptz,
	last_error    text,
	processed_at  timestamptz,
	created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX trigger_events_pending_idx ON trigger_events (id) WHERE processed_at IS NULL;

-- A run of a pipeline. M6 creates runs queued, or completed with result Failed when the pipeline
-- could not be compiled: plan is then NULL and diagnostics say why. M7 runs them. resources holds
-- the pinned repositories and pipeline runs; variables are the queue-time variables. A run is
-- unique per trigger event, pipeline and branch, so a retried event creates nothing twice and one
-- schedule firing still builds each branch it selects.
CREATE TABLE runs (
	id                   bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	pipeline_id          bigint      NOT NULL REFERENCES pipelines,
	number               bigint      NOT NULL,
	build_number         text        NOT NULL,
	name                 text        NOT NULL,
	status               text        NOT NULL CHECK (status IN ('queued', 'running', 'completed')),
	result               text,
	reason               text        NOT NULL,
	source_branch        text        NOT NULL,
	source_sha           text        NOT NULL,
	resources            jsonb       NOT NULL DEFAULT '{}',
	parameters           jsonb       NOT NULL DEFAULT '{}',
	variables            jsonb       NOT NULL DEFAULT '{}',
	plan                 jsonb,
	diagnostics          jsonb       NOT NULL DEFAULT '[]',
	pull_request         jsonb,
	trigger_event_id     bigint      REFERENCES trigger_events ON DELETE SET NULL,
	requested_by_user_id bigint      REFERENCES users,
	requested_for        text        NOT NULL DEFAULT '',
	created_at           timestamptz NOT NULL DEFAULT now(),
	started_at           timestamptz,
	finished_at          timestamptz,
	CHECK ((result IS NULL) = (status <> 'completed')),
	UNIQUE (pipeline_id, number),
	UNIQUE (trigger_event_id, pipeline_id, source_branch)
);
CREATE INDEX runs_pipeline_branch_idx ON runs (pipeline_id, source_branch);
ALTER TABLE trigger_events ADD FOREIGN KEY (run_id) REFERENCES runs;

-- $(Rev:r) counters: per pipeline, the build number with the Rev token removed.
CREATE TABLE run_name_counters (
	pipeline_id bigint NOT NULL REFERENCES pipelines,
	name        text   NOT NULL,
	counter     bigint NOT NULL,
	PRIMARY KEY (pipeline_id, name)
);

-- Per schedule and branch, the commit and run of that schedule's last run there, for always: false
-- and batch: true. schedule_key hashes the schedule's cron, branches, display name and position.
CREATE TABLE schedule_state (
	pipeline_id  bigint NOT NULL REFERENCES pipelines,
	schedule_key text   NOT NULL,
	branch       text   NOT NULL,
	last_sha     text   NOT NULL,
	last_run_id  bigint NOT NULL REFERENCES runs,
	PRIMARY KEY (pipeline_id, schedule_key, branch)
);

-- A dispatch the scheduler (M7) creates belongs to a run; the git proxy serves only those, and
-- finds the dispatch by its job token.
ALTER TABLE dispatches ADD COLUMN run_id bigint REFERENCES runs;
CREATE INDEX dispatches_job_token_idx ON dispatches (job_token_hash) WHERE job_token_hash IS NOT NULL;
