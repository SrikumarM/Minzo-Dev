-- SPDX-License-Identifier: Apache-2.0
-- Notifications (ADR 0036): per-project channels (email, webhook), subscriptions to run, approval,
-- deployment and agent events, and the queue the delivery workers drain.

-- A webhook's URL is a credential, so it is stored sealed (secrets.NotificationURLPurpose) and the
-- API never returns it. An email channel's recipients are plain: they are what the screen shows.
CREATE TABLE notification_channels (
	id                 bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	project_id         bigint      NOT NULL REFERENCES projects,
	name               text        NOT NULL,
	kind               text        NOT NULL CHECK (kind IN ('email', 'webhook')),
	format             text        CHECK (format IN ('teams', 'slack', 'json')),
	url_enc            bytea,
	recipients         text[]      NOT NULL DEFAULT '{}',
	enabled            boolean     NOT NULL DEFAULT true,
	created_by_user_id bigint      REFERENCES users,
	created_at         timestamptz NOT NULL DEFAULT now(),
	CHECK ((kind = 'webhook') = (format IS NOT NULL AND url_enc IS NOT NULL)),
	CHECK ((kind = 'email') = (cardinality(recipients) > 0))
);
CREATE UNIQUE INDEX notification_channels_name_key ON notification_channels (project_id, lower(name));

-- One subscription per channel and scope: pipeline_id NULL is the whole project.
CREATE TABLE notification_subscriptions (
	id          bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	channel_id  bigint      NOT NULL REFERENCES notification_channels ON DELETE CASCADE,
	pipeline_id bigint      REFERENCES pipelines ON DELETE CASCADE,
	events      text[]      NOT NULL CHECK (cardinality(events) > 0
		AND events <@ ARRAY['run.failed', 'run.succeeded', 'approval.waiting', 'deployment.finished', 'agent.offline']),
	created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX notification_subscriptions_scope_key ON notification_subscriptions (channel_id, coalesce(pipeline_id, 0));

-- The delivery queue, drained like git_status_outbox (SKIP LOCKED claim, attempts, due_at). A row
-- names its subject; the worker reads the facts it sends when it sends them. ref_id is the
-- approval or the job instance. data holds what only the emitter knows.
CREATE TABLE notification_deliveries (
	id            bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	channel_id    bigint      NOT NULL REFERENCES notification_channels ON DELETE CASCADE,
	event         text        NOT NULL,
	run_id        bigint      REFERENCES runs ON DELETE CASCADE,
	agent_id      bigint      REFERENCES agents ON DELETE CASCADE,
	ref_id        bigint,
	data          jsonb       NOT NULL DEFAULT '{}',
	attempts      integer     NOT NULL DEFAULT 0,
	due_at        timestamptz NOT NULL DEFAULT now(),
	claimed_until timestamptz,
	delivered_at  timestamptz,
	stopped_at    timestamptz,
	last_error    text        NOT NULL DEFAULT '',
	last_error_at timestamptz,
	created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX notification_deliveries_due_idx ON notification_deliveries (due_at, id)
	WHERE delivered_at IS NULL AND stopped_at IS NULL;
CREATE INDEX notification_deliveries_channel_idx ON notification_deliveries (channel_id, id);

-- Roles that hold connections.view or connections.edit at All get the notification permissions
-- (they are not ownable, so an Own grant is not carried over).
INSERT INTO role_grants (role_id, permission, scope)
SELECT role_id, 'notifications.view', 'all' FROM role_grants WHERE permission = 'connections.view' AND scope = 'all'
ON CONFLICT DO NOTHING;
INSERT INTO role_grants (role_id, permission, scope)
SELECT role_id, 'notifications.edit', 'all' FROM role_grants WHERE permission = 'connections.edit' AND scope = 'all'
ON CONFLICT DO NOTHING;
UPDATE rbac_state SET version = version + 1;
