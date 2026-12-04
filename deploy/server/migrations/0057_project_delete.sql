-- SPDX-License-Identifier: Apache-2.0
--
-- A permission for deleting a project. Until now a project could only ever be created, so there is
-- no role to carry the new action: give it to every role that may already create projects, which
-- keeps the two together in the role editor and adds the action to no one else.
--
-- The view cascade (rbac.View and the editor's viewOf) takes the area from the first dot-segment,
-- so projects.delete cascades with projects.view, which is what a deleter needs to reach the
-- screen.
SET LOCAL lock_timeout = '10s';

-- projects.delete is not ownable, so it is stored at 'all'.
INSERT INTO role_grants (role_id, permission, scope)
SELECT role_id, 'projects.delete', 'all' FROM role_grants WHERE permission = 'projects.create'
ON CONFLICT (role_id, permission) DO NOTHING;

-- Every replica reloads its role matrix on the next request (plan R25).
UPDATE rbac_state SET version = version + 1;
