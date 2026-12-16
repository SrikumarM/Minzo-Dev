-- SPDX-License-Identifier: Apache-2.0
--
-- Approval for every critical change (ADR 0071): the delete requests of 0071 become approval requests,
-- which hold any call of the API, not only a DELETE. A kind names an action, such as user.create. The
-- body may carry a secret, so it is sealed, and cleared when the request closes; result is what the
-- call answered when that holds a one-time secret, sealed until the person who asked reads it once.

SET LOCAL lock_timeout = '10s';

ALTER TABLE delete_requests RENAME TO approval_requests;
ALTER TABLE delete_request_decisions RENAME TO approval_request_decisions;
ALTER INDEX delete_requests_pending_key RENAME TO approval_requests_pending_key;
ALTER TABLE approval_requests DROP CONSTRAINT delete_requests_status_check;
DROP INDEX approval_requests_pending_key;

-- The body of a waiting delete is not sealed and its path is not known, so it must be asked for again.
UPDATE approval_requests SET status = 'canceled', closed_at = now() WHERE status = 'pending';
UPDATE approval_requests SET status = CASE status WHEN 'deleted' THEN 'done' ELSE status END, kind = kind || '.delete',
	details = jsonb_build_array(jsonb_build_object('action', kind || '.delete', 'targetType', kind, 'targetId', target_id::text, 'data', details));

ALTER TABLE approval_requests RENAME COLUMN details TO events; -- the audit events the change writes
ALTER TABLE approval_requests
	DROP COLUMN target_id,
	DROP COLUMN force,
	DROP COLUMN body,
	ADD COLUMN method text NOT NULL DEFAULT 'DELETE',
	ADD COLUMN path   text NOT NULL DEFAULT '', -- with the query; '' on a row older than this migration
	ADD COLUMN body   bytea,
	ADD COLUMN result bytea,
	ADD CONSTRAINT approval_requests_status_check CHECK (status IN ('pending', 'done', 'rejected', 'canceled', 'expired'));
ALTER TABLE approval_requests ALTER COLUMN method DROP DEFAULT, ALTER COLUMN path DROP DEFAULT;
-- The name is in the key for the calls that add something: they share one path.
CREATE UNIQUE INDEX approval_requests_pending_key ON approval_requests (kind, path, name) WHERE status = 'pending';

-- Adding and deleting a user and changing a user's roles need approval from the start, like the deletes.
ALTER TABLE org_settings RENAME COLUMN delete_approvals TO approvals_needed;
ALTER TABLE org_settings RENAME COLUMN delete_approval_kinds TO approval_kinds;
UPDATE org_settings SET approval_kinds = ARRAY(SELECT k || '.delete' FROM unnest(approval_kinds) k) || '{user.create,user.delete,user.roles}';
ALTER TABLE org_settings ALTER COLUMN approval_kinds
	SET DEFAULT '{project.delete,pipeline.delete,environment.delete,pool.delete,user.create,user.delete,user.roles}';

UPDATE role_grants SET permission = 'requests.' || split_part(permission, '.', 2)
WHERE permission IN ('deletions.view', 'deletions.approve', 'deletions.manage');
-- A role that can make one of the changes sees its own requests.
INSERT INTO role_grants (role_id, permission, scope)
SELECT DISTINCT role_id, 'requests.view', 'own' FROM role_grants
WHERE permission IN ('agents.delete', 'agents.edit', 'auth.manage', 'backups.manage', 'binaries.manage', 'connections.create',
	'connections.edit', 'environments.checks.edit', 'environments.create', 'environments.edit', 'environments.resources.edit',
	'mfa.manage', 'notifications.edit', 'org.settings.manage', 'pipelines.create', 'pipelines.edit', 'pipelines.folders.delete',
	'pools.create', 'projects.create', 'regtokens.create', 'regtokens.renew', 'regtokens.revoke', 'regtokens.rotate',
	'retention.edit', 'retentiondefaults.edit', 'roles.create', 'roles.delete', 'roles.edit', 'runs.delete', 'security.manage',
	'templates.create', 'templates.edit', 'users.create', 'users.disable', 'users.edit', 'users.resetpassword',
	'variablegroups.create', 'variablegroups.edit')
ON CONFLICT (role_id, permission) DO NOTHING;

-- Every replica reloads its role matrix on the next request (plan R25).
UPDATE rbac_state SET version = version + 1;
