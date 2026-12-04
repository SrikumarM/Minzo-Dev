-- SPDX-License-Identifier: Apache-2.0
--
-- Email (SMTP) settings move from the MZ_SMTP_* environment variables into the database, so an
-- admin configures outgoing email in Organization preferences instead of on the server host. A
-- one-row table, like org_settings: id is fixed true, so there is exactly one config per install.
-- The password is sealed by the application (secrets.SMTPPasswordPurpose) before it reaches the row,
-- so it is never stored in the clear. host '' means email is not configured.

SET LOCAL lock_timeout = '10s';

CREATE TABLE email_settings (
	id                 boolean     PRIMARY KEY DEFAULT true CHECK (id),
	host               text        NOT NULL DEFAULT '',
	port               int         NOT NULL DEFAULT 587 CHECK (port BETWEEN 1 AND 65535),
	tls                text        NOT NULL DEFAULT 'starttls' CHECK (tls IN ('starttls', 'tls', 'none')),
	mail_from          text        NOT NULL DEFAULT '',
	username           text        NOT NULL DEFAULT '',
	-- the SMTP password, sealed by the application; NULL means no authentication
	password_enc       bytea,
	-- true once the row has been written, by the one-time MZ_SMTP_* import or by an admin. The import
	-- runs only while this is false, so clearing the host in the UI is never undone by a restart.
	initialized        boolean     NOT NULL DEFAULT false,
	updated_at         timestamptz NOT NULL DEFAULT now(),
	updated_by_user_id bigint      REFERENCES users (id) ON DELETE SET NULL
);

INSERT INTO email_settings (id) VALUES (true);
