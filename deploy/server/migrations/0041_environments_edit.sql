-- SPDX-License-Identifier: Apache-2.0
--
-- environments.edit is new. It guards the two routes that change an environment after creation:
-- PATCH /api/environments/{id} for the production flag, and PUT /api/projects/{p}/environments/order
-- for the delivery path. Neither fits environments.checks.edit or environments.resources.edit,
-- which are about an environment's sub-objects.
--
-- It is granted to every role that holds environments.create, at the same scope: whoever may add
-- an environment to a project's delivery path may also say where in it the environment sits and
-- whether a deploy there is a production deploy. Of the built-in roles only Admin holds
-- environments.create, and the role admin has no rows at all -- the checker grants it every
-- catalogue permission -- so this reaches custom roles only. The conflict clause keeps a scope
-- that is already there rather than widening it.
INSERT INTO role_grants (role_id, permission, scope)
SELECT role_id, 'environments.edit', scope FROM role_grants WHERE permission = 'environments.create'
ON CONFLICT (role_id, permission) DO NOTHING;

-- A replica that reads the newer version reloads its role matrix.
UPDATE rbac_state SET version = version + 1;
