-- SPDX-License-Identifier: Apache-2.0
--
-- A permission for deleting an environment. Until now an environment could be created, edited, and
-- have its checks and resources changed, but never deleted on its own; give the new action to every
-- role that may already edit environments, at the same scope, which keeps the two together in the
-- role editor and adds the action to no one else.
--
-- environments.delete cascades with environments.view (rbac.View takes the area from the first
-- dot-segment), which a deleter needs to reach the screen. Of the built-in roles only Admin holds
-- environments.edit, and the admin role has no rows -- the checker grants it every catalogue
-- permission -- so this reaches custom roles only. The conflict clause keeps a scope already there
-- rather than widening it.
SET LOCAL lock_timeout = '10s';

INSERT INTO role_grants (role_id, permission, scope)
SELECT role_id, 'environments.delete', scope FROM role_grants WHERE permission = 'environments.edit'
ON CONFLICT (role_id, permission) DO NOTHING;

-- Every replica reloads its role matrix on the next request (plan R25).
UPDATE rbac_state SET version = version + 1;
