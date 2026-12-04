-- SPDX-License-Identifier: Apache-2.0
--
-- Split two UI features off the permission they borrowed, so a role can grant each on its own
-- (rebrand part B). The view cascade (rbac.View and the editor's viewOf) takes the area from the
-- first dot-segment, so each new id needs its own first segment or it collapses back into the host:
--
--   Agent binaries rode agents.view (list) and agents.versions (upload/delete). It becomes
--   binaries.view and binaries.manage, so a role can open the binaries screen without seeing the
--   agent fleet.
--
--   The global default retention policy rode retention.defaults.edit -- an edit permission with no
--   view of its own, whose first segment "retention" also mis-cascaded a grant of it into the
--   project retention.view. It becomes retentiondefaults.view and retentiondefaults.edit.
--
-- The Two-step tab keeps users.view: it is a lens over GET /api/users plus users.resetpassword,
-- not a feature that could stand on a permission of its own.
SET LOCAL lock_timeout = '10s';

-- Rename the actions in place, keeping each role's scope.
UPDATE role_grants SET permission = 'binaries.manage'        WHERE permission = 'agents.versions';
UPDATE role_grants SET permission = 'retentiondefaults.edit' WHERE permission = 'retention.defaults.edit';

-- Give the new view to every role that could already reach the feature, so no one loses access.
-- binaries.view is not ownable, so it is stored at 'all'.
INSERT INTO role_grants (role_id, permission, scope)
SELECT role_id, 'binaries.view', 'all' FROM role_grants WHERE permission = 'agents.view'
ON CONFLICT (role_id, permission) DO NOTHING;

INSERT INTO role_grants (role_id, permission, scope)
SELECT role_id, 'retentiondefaults.view', 'all' FROM role_grants WHERE permission = 'retentiondefaults.edit'
ON CONFLICT (role_id, permission) DO NOTHING;

-- Every replica reloads its role matrix on the next request (plan R25).
UPDATE rbac_state SET version = version + 1;
