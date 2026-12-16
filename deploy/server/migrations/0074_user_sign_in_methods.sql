-- SPDX-License-Identifier: Apache-2.0
--
-- How each user may sign in: with a local password, through single sign-on, or both (ADR 0070). It
-- replaces auth_settings.require_sso, which no code reads any more; the column is dropped later.

SET LOCAL lock_timeout = '10s';

ALTER TABLE users
	ADD COLUMN local_login boolean NOT NULL DEFAULT true,
	ADD COLUMN sso_login   boolean NOT NULL DEFAULT false;

-- Everyone keeps the ways in they have today. Local: a password, unless the setting refuses it. Single
-- sign-on: a linked account, no local way in, or an account a provider may link by its email, which
-- until now left out global roles and accounts with two-step sign-in.
UPDATE users u SET local_login = w.local, sso_login = NOT w.local OR w.sso
FROM (SELECT x.id,
		x.password_hash <> '' AND NOT (
			(SELECT require_sso FROM auth_settings) AND EXISTS (SELECT 1 FROM oidc_providers WHERE enabled)
			AND NOT EXISTS (SELECT 1 FROM user_roles r WHERE r.user_id = x.id AND r.role_id = 'admin' AND r.project_id IS NULL)) AS local,
		EXISTS (SELECT 1 FROM user_identities i WHERE i.user_id = x.id) OR (
			EXISTS (SELECT 1 FROM oidc_providers WHERE link_by_email)
			AND NOT EXISTS (SELECT 1 FROM user_roles r WHERE r.user_id = x.id AND r.project_id IS NULL)
			AND NOT EXISTS (SELECT 1 FROM user_mfa m WHERE m.user_id = x.id AND m.confirmed_at IS NOT NULL)) AS sso
	FROM users x WHERE x.deleted_at IS NULL) w
WHERE w.id = u.id;

-- Without a local sign-in there is no password to choose. The password itself stays: turning Local on
-- again replaces it.
UPDATE users SET must_change_password = false, otp_expires_at = NULL WHERE NOT local_login AND must_change_password;

ALTER TABLE users ADD CONSTRAINT users_sign_in_check CHECK (local_login OR sso_login);
