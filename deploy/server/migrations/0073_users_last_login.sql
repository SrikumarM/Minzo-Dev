-- SPDX-License-Identifier: Apache-2.0
--
-- When and how each user last signed in, for the Users page. The words are those of sessions.via.

SET LOCAL lock_timeout = '10s';

ALTER TABLE users
	ADD COLUMN last_login_at  timestamptz,
	ADD COLUMN last_login_via text CHECK (last_login_via IN ('password', 'oidc'));

-- Sign-ins from before this column are in the audit log; the first-run setup signs its account in too.
UPDATE users u SET last_login_at = a.at, last_login_via = CASE WHEN a.data->>'via' = 'oidc' THEN 'oidc' ELSE 'password' END
FROM (SELECT DISTINCT ON (actor_user_id) actor_user_id, at, data FROM audit_log
	WHERE action IN ('auth.login', 'auth.setup_admin') AND actor_user_id IS NOT NULL
	ORDER BY actor_user_id, id DESC) a
WHERE a.actor_user_id = u.id;
