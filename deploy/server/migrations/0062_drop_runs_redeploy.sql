-- SPDX-License-Identifier: Apache-2.0
--
-- Drop the runs.redeploy permission. Its two routes, POST /api/runs/{id}/redeploy and the
-- environment rollback (which went through the same path), are gone: a redeploy made a new run
-- with a new id for every press, and "Rerun this stage" on the original run already deploys the
-- same artifacts and commits in place. Earlier redeploy runs stay as history (redeploy_of_run_id
-- is kept).
--
-- The permission left the catalogue, and the role editor sends every grant a role holds, so a
-- leftover row would make each save of that role fail with "unknown permission". Admin holds every
-- permission with no rows, so this reaches release_manager and custom roles only.
SET LOCAL lock_timeout = '10s';

DELETE FROM role_grants WHERE permission = 'runs.redeploy';

UPDATE rbac_state SET version = version + 1;
