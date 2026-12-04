-- SPDX-License-Identifier: Apache-2.0
--
-- Give each Organization-preferences tab its own permission, so a role can grant them apart
-- (rebrand). The view cascade (rbac.View and the editor's viewOf) takes the area from the first
-- dot-segment, so each new id has its own first segment or it folds back into its host:
--
--   Branding splits off org.*: it becomes branding.view and branding.manage, so a role can manage
--   brandings (and apply them, through the new /api/org/active-branding route) without the
--   appearance and regional defaults that stay org.view and org.settings.manage.
--
--   The sign-in policy splits off auth.*: it becomes security.view and security.manage, so the
--   Security tab is grantable apart from the Single sign-on tab, which keeps auth.view/auth.manage.
--
--   The MFA tab stops borrowing users.view: it becomes mfa.view (list each user's two-step status,
--   GET /api/mfa/users) and mfa.manage (reset and resync other users' two-step). These are seeded
--   to no built-in role: Admin holds every permission with no rows, and an operator grants the new
--   mfa permissions to any other role deliberately. No role but Admin could change another user's
--   two-step before this, so none loses access.
--
-- Admin holds every permission with no rows, so it needs no row here.
SET LOCAL lock_timeout = '10s';

-- Rename the branding action in place, keeping each role's scope.
UPDATE role_grants SET permission = 'branding.manage' WHERE permission = 'org.branding.manage';

-- Give the new views to every role that could already reach each feature, so none loses access.
-- (All are non-ownable, stored at 'all'.)
INSERT INTO role_grants (role_id, permission, scope)
SELECT role_id, 'branding.view', 'all' FROM role_grants WHERE permission IN ('org.view', 'branding.manage')
ON CONFLICT (role_id, permission) DO NOTHING;

INSERT INTO role_grants (role_id, permission, scope)
SELECT role_id, 'security.view', 'all' FROM role_grants WHERE permission = 'auth.view'
ON CONFLICT (role_id, permission) DO NOTHING;

INSERT INTO role_grants (role_id, permission, scope)
SELECT role_id, 'security.manage', 'all' FROM role_grants WHERE permission = 'auth.manage'
ON CONFLICT (role_id, permission) DO NOTHING;

-- Every replica reloads its role matrix on the next request (plan R25).
UPDATE rbac_state SET version = version + 1;
