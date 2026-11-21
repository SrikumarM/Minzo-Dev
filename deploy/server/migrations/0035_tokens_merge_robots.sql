-- SPDX-License-Identifier: Apache-2.0
--
-- Robots merge into registration tokens (ADR 0056). A robot was a registration_tokens row with
-- kind = 'robot': no expiry, no auto-create, and the rule that it may re-register only an agent
-- name it registered itself. That rule becomes the own_agents_only column, which any token can
-- carry, and the kind column goes, so there is one concept with one screen and one permission
-- family.
--
-- Every migrated robot gets a 365-day expiry, which is a deliberate change of behaviour: its
-- value keeps working, but a year after this upgrade an autoscaler booting a new VM gets 401
-- unless someone extends or rotates the token first (docs/configuration.md).
--
-- The audit log is a hash chain, so its historical robot.create, robot.edit, robot.rotate and
-- robot.revoke rows and their robotId and robotName data fields are left exactly as they are.

ALTER TABLE registration_tokens ADD COLUMN own_agents_only boolean NOT NULL DEFAULT false;

-- One statement, because registration_tokens_expiry_check is judged on the finished row: setting
-- the kind before the expiry, or the other way round, would break the check in between.
UPDATE registration_tokens
	SET kind = 'token', own_agents_only = true, expires_at = now() + interval '365 days'
	WHERE kind = 'robot';

ALTER TABLE registration_tokens
	DROP CONSTRAINT registration_tokens_expiry_check,
	DROP CONSTRAINT registration_tokens_robot_pools_check,
	DROP COLUMN kind,
	ALTER COLUMN expires_at SET NOT NULL;

-- The four robots.* permissions leave the catalogue, so a role holding one of them maps to the
-- Tokens permission that now does the same job. regtokens.rotate is new. robots.revoke maps to
-- regtokens.renew as well, so a role that could only revoke what its robots became can still
-- extend their new expiry instead of watching them die.
--
-- The conflict clause keeps the narrower of the two scopes, so no grant widens: a role already
-- holding regtokens.view at Own does not reach every token because it also held robots.view at
-- All.
INSERT INTO role_grants (role_id, permission, scope)
SELECT g.role_id, m.new, g.scope
FROM role_grants g JOIN (VALUES
	('robots.view', 'regtokens.view'),
	('robots.create', 'regtokens.create'),
	('robots.rotate', 'regtokens.rotate'),
	('robots.revoke', 'regtokens.revoke'),
	('robots.revoke', 'regtokens.renew')
) AS m(old, new) ON m.old = g.permission
ON CONFLICT (role_id, permission) DO UPDATE SET scope = 'own' WHERE EXCLUDED.scope = 'own';

-- Mandatory, not tidy-up: api/roles.go refuses to save a role that holds a permission outside the
-- catalogue, so leaving these rows would make every affected role uneditable.
DELETE FROM role_grants WHERE permission LIKE 'robots.%';

UPDATE rbac_state SET version = version + 1;
