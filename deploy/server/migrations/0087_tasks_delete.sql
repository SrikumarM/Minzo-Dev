-- SPDX-License-Identifier: Apache-2.0
--
-- tasks.delete is new: it deletes an imported plugin task version, or a task with all its versions
-- (DELETE /api/tasks/{id}/versions/{version}, DELETE /api/tasks/{id}). It is granted to every role
-- that holds tasks.import, as 0037 did for the agent versions, so whoever could import a bundle can
-- take a bad one back. The conflict clause keeps a grant that is already there.
INSERT INTO role_grants (role_id, permission, scope)
SELECT role_id, 'tasks.delete', scope FROM role_grants WHERE permission = 'tasks.import'
ON CONFLICT (role_id, permission) DO NOTHING;

UPDATE rbac_state SET version = version + 1;
