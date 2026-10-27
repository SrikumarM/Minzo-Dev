-- SPDX-License-Identifier: Apache-2.0
--
-- Milestone M5: pools, registration tokens, agents, environments and their resources, and the
-- dispatch queue agents claim work from. docs/agents.md and docs/api/agent-protocol.md describe
-- them; ADR 0013 records the claim and liveness rules.

-- Pool names are lowercase by rule, so a plain unique constraint is case-insensitive.
CREATE TABLE pools (
	id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	name         text        NOT NULL UNIQUE,
	description  text        NOT NULL DEFAULT '',
	auto_created boolean     NOT NULL DEFAULT false,
	created_at   timestamptz NOT NULL DEFAULT now()
);

-- token_hash is the SHA-256 of the rt_ value, which is shown once. allowed_environments holds
-- project/environment names. max_uses NULL means unlimited.
CREATE TABLE registration_tokens (
	id                   bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	name                 text        NOT NULL,
	token_hash           bytea       NOT NULL UNIQUE,
	allowed_pools        text[]      NOT NULL,
	allowed_environments text[]      NOT NULL DEFAULT '{}',
	auto_create          boolean     NOT NULL DEFAULT false,
	start_disabled       boolean     NOT NULL DEFAULT false,
	expires_at           timestamptz NOT NULL,
	max_uses             integer,
	uses                 integer     NOT NULL DEFAULT 0,
	revoked_at           timestamptz,
	created_by           bigint      REFERENCES users,
	created_at           timestamptz NOT NULL DEFAULT now()
);

-- secret_hash is the SHA-256 of the cas_ secret. An agent is offline from registration until its
-- first heartbeat, so offline_at starts set. reported_state is what the last heartbeat said; the
-- state shown to users is derived from online, enabled and the running dispatch.
CREATE TABLE agents (
	id                  bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	pool_id             bigint      NOT NULL REFERENCES pools,
	name                text        NOT NULL,
	hostname            text        NOT NULL DEFAULT '',
	os                  text        NOT NULL DEFAULT '',
	arch                text        NOT NULL DEFAULT '',
	version             text        NOT NULL DEFAULT '',
	secret_hash         bytea       NOT NULL UNIQUE,
	enabled             boolean     NOT NULL,
	online              boolean     NOT NULL DEFAULT false,
	offline_at          timestamptz DEFAULT now(),
	reported_state      text        NOT NULL DEFAULT 'idle',
	last_heartbeat_at   timestamptz,
	system_capabilities jsonb       NOT NULL DEFAULT '{}',
	user_capabilities   jsonb       NOT NULL DEFAULT '{}',
	registered_at       timestamptz NOT NULL DEFAULT now()
) WITH (fillfactor = 70); -- every heartbeat rewrites the row; free space keeps the updates HOT
CREATE UNIQUE INDEX agents_pool_name_key ON agents (pool_id, lower(name));

-- Environment names are lowercase by rule and unique inside their project.
CREATE TABLE environments (
	id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	project_id bigint      NOT NULL REFERENCES projects,
	name       text        NOT NULL,
	created_at timestamptz NOT NULL DEFAULT now(),
	UNIQUE (project_id, name)
);

-- An agent's membership in an environment. name is the agent's name, unique in the environment
-- ignoring case, so a deployment can address the resource by it.
CREATE TABLE environment_resources (
	id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	environment_id bigint      NOT NULL REFERENCES environments,
	agent_id       bigint      NOT NULL REFERENCES agents ON DELETE CASCADE,
	name           text        NOT NULL,
	tags           text[]      NOT NULL DEFAULT '{}',
	created_at     timestamptz NOT NULL DEFAULT now(),
	UNIQUE (environment_id, agent_id)
);
CREATE UNIQUE INDEX environment_resources_name_key ON environment_resources (environment_id, lower(name));
CREATE INDEX environment_resources_agent_idx ON environment_resources (agent_id);

-- One job for one agent. The scheduler (M7) inserts them; an agent claims a queued one whose
-- demands it meets. message is the job message without the envelope the claim adds. The job token
-- is shown once in the claim and stored as its SHA-256. started_at is set when the agent reports
-- the dispatch, so a lost claim is requeued only when no work can have started.
CREATE TABLE dispatches (
	id                     bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	pool_id                bigint      NOT NULL REFERENCES pools,
	pinned_agent_id        bigint      REFERENCES agents ON DELETE SET NULL,
	agent_id               bigint      REFERENCES agents ON DELETE SET NULL,
	status                 text        NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'finished')),
	result                 text,
	issues                 jsonb       NOT NULL DEFAULT '[]',
	demands                text[]      NOT NULL DEFAULT '{}',
	timeout_minutes        integer     NOT NULL DEFAULT 60 CHECK (timeout_minutes BETWEEN 1 AND 360),
	cancel_timeout_minutes integer     NOT NULL DEFAULT 5 CHECK (cancel_timeout_minutes BETWEEN 1 AND 60),
	message                jsonb       NOT NULL DEFAULT '{}',
	job_token_hash         bytea,
	claimed_at             timestamptz,
	started_at             timestamptz,
	cancel_requested_at    timestamptz,
	timeout_at             timestamptz,
	finished_at            timestamptz,
	created_at             timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX dispatches_queued_idx ON dispatches (pool_id, id) WHERE status = 'queued';
CREATE INDEX dispatches_pinned_idx ON dispatches (pinned_agent_id) WHERE status = 'queued';
-- One job at a time per agent (TD-19).
CREATE UNIQUE INDEX dispatches_running_agent_key ON dispatches (agent_id) WHERE status = 'running';

-- Every insert or requeue of a dispatch wakes the long polls waiting on its pool, on every
-- server replica (ADR 0013).
CREATE FUNCTION dispatches_notify() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	PERFORM pg_notify('ci_dispatch', NEW.pool_id::text);
	RETURN NULL;
END
$$;
CREATE TRIGGER dispatches_notify AFTER INSERT OR UPDATE OF status ON dispatches
	FOR EACH ROW WHEN (NEW.status = 'queued') EXECUTE FUNCTION dispatches_notify();
