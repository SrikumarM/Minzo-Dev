-- SPDX-License-Identifier: Apache-2.0
--
-- Milestone M4: users, projects, roles and permissions, sessions, API tokens, login limits and
-- the audit log. docs/rbac.md describes the roles and the permission matrix seeded at the end.

CREATE TABLE users (
	id                   bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	username             text        NOT NULL,
	email                text        NOT NULL DEFAULT '',
	display_name         text        NOT NULL DEFAULT '',
	password_hash        text        NOT NULL,
	must_change_password boolean     NOT NULL DEFAULT false,
	disabled             boolean     NOT NULL DEFAULT false,
	created_at           timestamptz NOT NULL DEFAULT now(),
	updated_at           timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX users_username_key ON users (lower(username));

-- Project names are lowercase by rule, so a plain unique constraint is case-insensitive.
CREATE TABLE projects (
	id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	name       text        NOT NULL UNIQUE,
	created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE roles (
	id   text PRIMARY KEY,
	name text NOT NULL
);

-- global_only: judged on the global role only, because the objects have no project.
CREATE TABLE permissions (
	id          text    PRIMARY KEY,
	global_only boolean NOT NULL
);

CREATE TABLE role_permissions (
	role_id       text NOT NULL REFERENCES roles,
	permission_id text NOT NULL REFERENCES permissions,
	PRIMARY KEY (role_id, permission_id)
);

-- At most one global role and one role per project for each user.
CREATE TABLE user_roles (
	id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	user_id    bigint      NOT NULL REFERENCES users,
	role_id    text        NOT NULL REFERENCES roles,
	project_id bigint      REFERENCES projects,
	created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX user_roles_global_key ON user_roles (user_id) WHERE project_id IS NULL;
CREATE UNIQUE INDEX user_roles_project_key ON user_roles (user_id, project_id) WHERE project_id IS NOT NULL;

-- id_hash is the SHA-256 of the cookie value; expires_at is 7 days after login.
CREATE TABLE sessions (
	id_hash      bytea       PRIMARY KEY,
	user_id      bigint      NOT NULL REFERENCES users,
	created_at   timestamptz NOT NULL DEFAULT now(),
	last_seen_at timestamptz NOT NULL DEFAULT now(),
	expires_at   timestamptz NOT NULL
);
CREATE INDEX sessions_user_idx ON sessions (user_id);

-- token_hash is the SHA-256 of the token value, which is shown once and never stored.
CREATE TABLE api_tokens (
	id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	user_id      bigint      NOT NULL REFERENCES users,
	name         text        NOT NULL,
	token_hash   bytea       NOT NULL UNIQUE,
	created_at   timestamptz NOT NULL DEFAULT now(),
	expires_at   timestamptz NOT NULL,
	last_used_at timestamptz
);
CREATE INDEX api_tokens_user_idx ON api_tokens (user_id);

-- One row per rate-limit key, counting attempts in a one-minute window.
CREATE TABLE login_attempts (
	key          text        PRIMARY KEY,
	window_start timestamptz NOT NULL,
	count        integer     NOT NULL
);

CREATE TABLE audit_log (
	id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	at            timestamptz NOT NULL DEFAULT now(),
	actor_user_id bigint      REFERENCES users,
	action        text        NOT NULL,
	target_type   text        NOT NULL DEFAULT '',
	target_id     text        NOT NULL DEFAULT '',
	data          jsonb       NOT NULL DEFAULT '{}'
);
CREATE INDEX audit_log_action_idx ON audit_log (action, id);
CREATE INDEX audit_log_actor_idx ON audit_log (actor_user_id, id);
CREATE INDEX audit_log_target_idx ON audit_log (target_type, target_id, id);

INSERT INTO roles (id, name) VALUES
	('admin', 'Admin'),
	('release_manager', 'Release Manager'),
	('developer', 'Developer'),
	('viewer', 'Viewer');

INSERT INTO permissions (id, global_only) VALUES
	('users.manage', true),
	('projects.manage', true),
	('connections.manage', false),
	('secrets.manage', false),
	('tasks.import', true),
	('pools.manage', true),
	('agents.manage', true),
	('regtokens.manage', true),
	('environments.manage', false),
	('pipelines.manage', false),
	('runs.queue', false),
	('runs.cancel', false),
	('releases.approve', false),
	('runs.redeploy', false),
	('*.read', false);

INSERT INTO role_permissions (role_id, permission_id)
SELECT 'admin', id FROM permissions;

INSERT INTO role_permissions (role_id, permission_id) VALUES
	('release_manager', 'runs.queue'),
	('release_manager', 'runs.cancel'),
	('release_manager', 'releases.approve'),
	('release_manager', 'runs.redeploy'),
	('release_manager', '*.read'),
	('developer', 'pipelines.manage'),
	('developer', 'runs.queue'),
	('developer', 'runs.cancel'),
	('developer', '*.read'),
	('viewer', '*.read');
