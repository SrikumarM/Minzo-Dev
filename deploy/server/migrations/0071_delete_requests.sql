-- SPDX-License-Identifier: Apache-2.0
--
-- Delete approval (ADR 0069): deleting a critical object waits until other people approve it, then
-- the server runs the delete. The object is named by kind and id without a foreign key, because the
-- row stays as history after the object is gone.

SET LOCAL lock_timeout = '10s';

CREATE TABLE delete_requests (
	id                   bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	kind                 text        NOT NULL,
	target_id            bigint      NOT NULL,
	name                 text        NOT NULL,
	project              text        NOT NULL, -- '' for an object that belongs to no project
	force                boolean     NOT NULL,
	body                 text        NOT NULL, -- the body of the DELETE call, sent again on the last approval
	details              jsonb       NOT NULL, -- what the delete removes, as counted when it was asked for
	min_approvals        int         NOT NULL CHECK (min_approvals > 0),
	status               text        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'deleted', 'rejected', 'canceled', 'expired')),
	requested_by_user_id bigint      NOT NULL REFERENCES users,
	created_at           timestamptz NOT NULL DEFAULT now(),
	expires_at           timestamptz NOT NULL DEFAULT now() + interval '7 days',
	closed_at            timestamptz
);
CREATE UNIQUE INDEX delete_requests_pending_key ON delete_requests (kind, target_id) WHERE status = 'pending';

CREATE TABLE delete_request_decisions (
	request_id bigint      NOT NULL REFERENCES delete_requests ON DELETE CASCADE,
	user_id    bigint      NOT NULL REFERENCES users,
	decision   text        NOT NULL CHECK (decision IN ('approve', 'reject')),
	comment    text        NOT NULL,
	created_at timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (request_id, user_id)
);

-- 0 approvals turns the check off.
ALTER TABLE org_settings
	ADD COLUMN delete_approvals int NOT NULL DEFAULT 1 CHECK (delete_approvals BETWEEN 0 AND 3),
	ADD COLUMN delete_approval_kinds text[] NOT NULL DEFAULT '{project,pipeline,environment,pool}';

-- A role that can delete one of these objects sees its own requests. Admin needs no row; it holds
-- the whole catalogue, and is the only role that can approve until a role is given the permission.
INSERT INTO role_grants (role_id, permission, scope)
SELECT DISTINCT role_id, 'deletions.view', 'own' FROM role_grants
WHERE permission IN ('projects.delete', 'pipelines.delete', 'environments.delete', 'pools.delete', 'connections.delete',
	'variablegroups.delete', 'securefiles.delete', 'templates.delete')
ON CONFLICT (role_id, permission) DO NOTHING;

-- Adding a pool to an environment gets a permission of its own. It borrowed pools.create until now,
-- so a role that holds both keeps the action.
INSERT INTO role_grants (role_id, permission, scope)
SELECT a.role_id, 'environments.pools.add', 'all' FROM role_grants a
JOIN role_grants b ON b.role_id = a.role_id AND b.permission = 'pools.create'
WHERE a.permission = 'environments.resources.edit'
ON CONFLICT (role_id, permission) DO NOTHING;

-- Every replica reloads its role matrix on the next request (plan R25).
UPDATE rbac_state SET version = version + 1;
