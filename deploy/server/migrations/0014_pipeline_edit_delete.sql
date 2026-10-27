-- SPDX-License-Identifier: Apache-2.0
--
-- Pipeline edit and delete: two new permissions, granted to every role that may move pipelines
-- into folders, at the same scope, so whoever manages a pipeline today can also edit or delete it.
-- The role admin has no rows: the checker grants it every catalogue permission.
INSERT INTO role_grants (role_id, permission, scope)
SELECT role_id, 'pipelines.edit', scope FROM role_grants WHERE permission = 'pipelines.move'
ON CONFLICT DO NOTHING;
INSERT INTO role_grants (role_id, permission, scope)
SELECT role_id, 'pipelines.delete', scope FROM role_grants WHERE permission = 'pipelines.move'
ON CONFLICT DO NOTHING;

-- A replica that reads the newer version reloads its role matrix.
UPDATE rbac_state SET version = version + 1;
