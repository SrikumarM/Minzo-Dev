-- SPDX-License-Identifier: Apache-2.0
--
-- Milestone M14b: roles as sets of All or Own grants over the product's permission catalogue,
-- robot tokens, item creators, pipeline folders, run commit subjects and the audit hash chain.
-- ADR 0022 records the design; docs/rbac.md describes the roles. Every M14b schema change is in
-- this one file (plan KTD2).
-- Forward only: once applied, an older server refuses to start, so servers upgrade before agents.

-- The agents, runs and audit_log statements below wait for a lock on busy tables. Fail the
-- migration (the server exits and is restarted) rather than queue every reader behind that wait.
SET LOCAL lock_timeout = '10s';

-- Roles. The catalogue is a Go slice (internal/server/rbac), so a grant names a catalogue id.
-- scope is all or own; a permission whose area is not ownable is stored as all. The role admin
-- has no rows: the checker grants it every catalogue permission at All, including later ones.
ALTER TABLE roles
	ADD COLUMN description text        NOT NULL DEFAULT '',
	ADD COLUMN created_at  timestamptz NOT NULL DEFAULT now();

CREATE TABLE role_grants (
	role_id    text NOT NULL REFERENCES roles ON DELETE CASCADE,
	permission text NOT NULL,
	scope      text NOT NULL CHECK (scope IN ('all', 'own')),
	PRIMARY KEY (role_id, permission)
);

-- One row. Every role create, update or delete increments version in its transaction; a replica
-- that reads a newer version with the user reloads its role matrix (R25).
CREATE TABLE rbac_state (
	one     boolean PRIMARY KEY DEFAULT true CHECK (one),
	version bigint  NOT NULL
);
INSERT INTO rbac_state (version) VALUES (1);

-- Each seeded permission becomes the catalogue permissions of the plan's R32 table, at All, so no
-- role gains or loses access. *.read is every .view permission except regtokens.view and
-- robots.view, plus audit.verify.
INSERT INTO role_grants (role_id, permission, scope)
SELECT rp.role_id, m.new, 'all'
FROM role_permissions rp JOIN (VALUES
	('*.read', 'dashboard.view'), ('*.read', 'pipelines.view'), ('*.read', 'runs.view'), ('*.read', 'approvals.view'),
	('*.read', 'environments.view'), ('*.read', 'connections.view'), ('*.read', 'variablegroups.view'),
	('*.read', 'securefiles.view'), ('*.read', 'pools.view'), ('*.read', 'agents.view'), ('*.read', 'tasks.view'),
	('*.read', 'guide.view'), ('*.read', 'users.view'), ('*.read', 'roles.view'), ('*.read', 'projects.view'),
	('*.read', 'audit.view'), ('*.read', 'audit.verify'),
	('users.manage', 'users.create'), ('users.manage', 'users.edit'), ('users.manage', 'users.disable'),
	('users.manage', 'users.resetpassword'), ('users.manage', 'users.tokens'), ('users.manage', 'roles.create'),
	('users.manage', 'roles.edit'), ('users.manage', 'roles.delete'),
	('projects.manage', 'projects.create'),
	('connections.manage', 'connections.create'), ('connections.manage', 'connections.edit'),
	('connections.manage', 'connections.delete'),
	('secrets.manage', 'variablegroups.create'), ('secrets.manage', 'variablegroups.edit'),
	('secrets.manage', 'variablegroups.delete'), ('secrets.manage', 'securefiles.upload'),
	('secrets.manage', 'securefiles.delete'),
	('tasks.import', 'tasks.import'),
	('pools.manage', 'pools.create'),
	('agents.manage', 'agents.edit'), ('agents.manage', 'agents.delete'),
	('regtokens.manage', 'regtokens.view'), ('regtokens.manage', 'regtokens.create'),
	('regtokens.manage', 'regtokens.revoke'), ('regtokens.manage', 'robots.view'), ('regtokens.manage', 'robots.create'),
	('regtokens.manage', 'robots.rotate'), ('regtokens.manage', 'robots.revoke'),
	('environments.manage', 'environments.create'), ('environments.manage', 'environments.checks.edit'),
	('environments.manage', 'environments.resources.edit'),
	('pipelines.manage', 'pipelines.create'), ('pipelines.manage', 'pipelines.move'),
	('runs.queue', 'runs.queue'), ('runs.queue', 'runs.authorize'), ('runs.queue', 'runs.stage.start'),
	('runs.cancel', 'runs.cancel'),
	('releases.approve', 'approvals.decide'),
	('runs.redeploy', 'runs.redeploy')
) AS m(old, new) ON m.old = rp.permission_id
WHERE rp.role_id <> 'admin';

-- The new built-in roles and their default grants (R21). User is the everyday team member with
-- Developer's grants; Own reaches only the user's own pipelines, runs and approvals.
INSERT INTO roles (id, name) VALUES
	('user', 'User'),
	('own', 'Own');
INSERT INTO role_grants (role_id, permission, scope) VALUES
	('user', 'dashboard.view', 'all'), ('user', 'pipelines.view', 'all'), ('user', 'runs.view', 'all'),
	('user', 'approvals.view', 'all'), ('user', 'environments.view', 'all'), ('user', 'connections.view', 'all'),
	('user', 'variablegroups.view', 'all'), ('user', 'securefiles.view', 'all'), ('user', 'pools.view', 'all'),
	('user', 'agents.view', 'all'), ('user', 'tasks.view', 'all'), ('user', 'guide.view', 'all'),
	('user', 'users.view', 'all'), ('user', 'roles.view', 'all'), ('user', 'projects.view', 'all'),
	('user', 'audit.view', 'all'), ('user', 'audit.verify', 'all'),
	('user', 'pipelines.create', 'all'), ('user', 'pipelines.move', 'all'), ('user', 'runs.queue', 'all'),
	('user', 'runs.cancel', 'all'), ('user', 'runs.authorize', 'all'), ('user', 'runs.stage.start', 'all'),
	('own', 'dashboard.view', 'own'), ('own', 'pipelines.view', 'own'), ('own', 'pipelines.move', 'own'),
	('own', 'runs.view', 'own'), ('own', 'runs.queue', 'own'), ('own', 'runs.cancel', 'own'),
	('own', 'runs.stage.start', 'own'), ('own', 'approvals.view', 'own'),
	('own', 'pipelines.create', 'all'), ('own', 'tasks.view', 'all'), ('own', 'guide.view', 'all');

DROP TABLE role_permissions;
DROP TABLE permissions;

-- Robots are registration tokens of kind robot: they never expire and never auto-create pools
-- (R34, R36). last_used_at is the newest registration; rotated_at the newest rotate.
ALTER TABLE registration_tokens
	ADD COLUMN kind         text        NOT NULL DEFAULT 'token' CHECK (kind IN ('token', 'robot')),
	ADD COLUMN last_used_at timestamptz,
	ADD COLUMN rotated_at   timestamptz,
	ALTER COLUMN expires_at DROP NOT NULL,
	ADD CONSTRAINT registration_tokens_expiry_check CHECK ((kind = 'token') = (expires_at IS NOT NULL)),
	ADD CONSTRAINT registration_tokens_robot_pools_check CHECK (kind = 'token' OR NOT auto_create);

-- The token or robot that last registered the agent: its owner by R18, and the robot that may
-- re-register it (R37). Earlier agents take it from their newest registration audit row.
ALTER TABLE agents ADD COLUMN registration_token_id bigint REFERENCES registration_tokens;
UPDATE agents a SET registration_token_id = t.id
	FROM (SELECT DISTINCT ON (target_id) target_id, (data->>'registrationTokenId')::bigint AS token_id
		FROM audit_log WHERE target_type = 'agent' AND action IN ('agent.register', 'agent.reregister')
		ORDER BY target_id, id DESC) r
	JOIN registration_tokens t ON t.id = r.token_id
	WHERE r.target_id = a.id::text;

-- The creator of each item, its owner by R18. Earlier items take the actor of their create audit
-- row; an item with none has no owner (R19). folder is the pipeline's /-separated path, '' at the
-- root (R63).
ALTER TABLE pipelines
	ADD COLUMN created_by_user_id bigint REFERENCES users,
	ADD COLUMN folder             text   NOT NULL DEFAULT '';
ALTER TABLE environments ADD COLUMN created_by_user_id bigint REFERENCES users;
ALTER TABLE connections ADD COLUMN created_by_user_id bigint REFERENCES users;
ALTER TABLE variable_groups ADD COLUMN created_by_user_id bigint REFERENCES users;
UPDATE pipelines x SET created_by_user_id = a.actor_user_id FROM audit_log a
	WHERE a.action = 'pipeline.create' AND a.target_type = 'pipeline' AND a.target_id = x.id::text;
UPDATE environments x SET created_by_user_id = a.actor_user_id FROM audit_log a
	WHERE a.action = 'environment.create' AND a.target_type = 'environment' AND a.target_id = x.id::text;
UPDATE connections x SET created_by_user_id = a.actor_user_id FROM audit_log a
	WHERE a.action = 'connection.create' AND a.target_type = 'connection' AND a.target_id = x.id::text;
UPDATE variable_groups x SET created_by_user_id = a.actor_user_id FROM audit_log a
	WHERE a.action = 'variablegroup.create' AND a.target_type = 'variablegroup' AND a.target_id = x.id::text;

-- The commit subject the run's display name carries, '' when it carries none (R66). Earlier runs
-- take what follows the build number in their name.
ALTER TABLE runs ADD COLUMN source_message text NOT NULL DEFAULT '';
UPDATE runs SET source_message = substr(name, length(build_number) + 2)
	WHERE starts_with(name, build_number || ' ');

-- The audit hash chain (R40): the sealer sets seq, prev_hash and hash once, together, on each
-- committed row; a row without them is unsealed.
ALTER TABLE audit_log
	ADD COLUMN seq       bigint UNIQUE,
	ADD COLUMN prev_hash bytea,
	ADD COLUMN hash      bytea,
	-- All three or none; the length tests are NULL, so pass, on an unsealed row.
	ADD CONSTRAINT audit_log_chain_check CHECK ((seq IS NULL) = (prev_hash IS NULL) AND (seq IS NULL) = (hash IS NULL)
		AND seq >= 1 AND octet_length(prev_hash) = 32 AND octet_length(hash) = 32);
CREATE INDEX audit_log_unsealed_idx ON audit_log (id) WHERE seq IS NULL;

-- Every DELETE, TRUNCATE and UPDATE of audit_log raises, except the sealer's write of the chain
-- fields on an unsealed row that changes no other column (R44).
CREATE FUNCTION audit_log_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	-- Nested: OLD and NEW are not set for every operation.
	IF TG_OP = 'UPDATE' THEN
		IF OLD.seq IS NULL AND NEW.seq IS NOT NULL
			AND to_jsonb(OLD) - '{seq,prev_hash,hash}'::text[] = to_jsonb(NEW) - '{seq,prev_hash,hash}'::text[] THEN
			RETURN NEW;
		END IF;
	END IF;
	RAISE EXCEPTION 'audit log rows cannot be changed or deleted' USING ERRCODE = 'restrict_violation';
END
$$;
CREATE TRIGGER audit_log_append_only BEFORE UPDATE OR DELETE ON audit_log
	FOR EACH ROW EXECUTE FUNCTION audit_log_append_only();
CREATE TRIGGER audit_log_no_truncate BEFORE TRUNCATE ON audit_log
	FOR EACH STATEMENT EXECUTE FUNCTION audit_log_append_only();

-- The result of the last chain verify, which GET /api/audit/chain returns (R45, R48); no row: not
-- yet checked. count is the sealed rows verified. A pass sets the head (sequence, hash, time); a
-- break sets its kind (for example hash mismatch, previous-hash mismatch, sequence gap or a missing
-- anchor) and, where known, its sequence and row id.
CREATE TABLE audit_chain_state (
	one          boolean     PRIMARY KEY DEFAULT true CHECK (one),
	checked_at   timestamptz NOT NULL,
	ok           boolean     NOT NULL,
	count        bigint      NOT NULL,
	head_seq     bigint,
	head_hash    bytea,
	head_at      timestamptz,
	break_kind   text,
	break_seq    bigint,
	break_row_id bigint,
	CHECK (ok = (break_kind IS NULL))
);
