-- SPDX-License-Identifier: Apache-2.0
--
-- A user may hold several roles globally and several in each project, and they add up (ADR 0072). One
-- role is still held once in each place.

SET LOCAL lock_timeout = '10s';

DROP INDEX user_roles_global_key;
DROP INDEX user_roles_project_key;
CREATE UNIQUE INDEX user_roles_global_key ON user_roles (user_id, role_id) WHERE project_id IS NULL;
CREATE UNIQUE INDEX user_roles_project_key ON user_roles (user_id, project_id, role_id) WHERE project_id IS NOT NULL;
