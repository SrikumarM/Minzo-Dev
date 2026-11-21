-- SPDX-License-Identifier: Apache-2.0
--
-- OpenID Connect sign-in and the TOTP second factor (ADR 0048). auth.view and auth.manage are held
-- by the role admin only (it holds every catalogue permission), so no grant is added here.
-- Forward only: once applied, an older server refuses to start, so servers upgrade before agents.

-- The sign-in settings: one row.
CREATE TABLE auth_settings (
	id          boolean PRIMARY KEY DEFAULT true CHECK (id),
	-- password sign-in is refused for non-admins while an enabled provider exists
	require_sso boolean NOT NULL DEFAULT false,
	-- local accounts must enrol a second factor before they can use anything else
	require_mfa boolean NOT NULL DEFAULT false,
	updated_at  timestamptz NOT NULL DEFAULT now()
);
INSERT INTO auth_settings DEFAULT VALUES;

CREATE TABLE oidc_providers (
	id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	name            text NOT NULL UNIQUE CHECK (length(name) BETWEEN 1 AND 100),
	issuer          text NOT NULL CHECK (length(issuer) BETWEEN 9 AND 500),
	client_id       text NOT NULL CHECK (length(client_id) BETWEEN 1 AND 500),
	-- sealed with MZ_MASTER_KEY, purpose oidc.clientSecret
	client_secret   bytea NOT NULL,
	scopes          text NOT NULL DEFAULT 'openid profile email' CHECK (length(scopes) <= 500),
	button_label    text NOT NULL DEFAULT '' CHECK (length(button_label) <= 100),
	enabled         boolean NOT NULL DEFAULT true,
	allowed_domains text[] NOT NULL DEFAULT '{}',
	group_claim     text NOT NULL DEFAULT '' CHECK (length(group_claim) <= 100),
	-- [{"group": ..., "role": ..., "project": ""}], first match per scope wins
	group_roles     jsonb NOT NULL DEFAULT '[]',
	auto_create     boolean NOT NULL DEFAULT false,
	link_by_email   boolean NOT NULL DEFAULT false,
	allow_private   boolean NOT NULL DEFAULT false,
	created_at      timestamptz NOT NULL DEFAULT now(),
	updated_at      timestamptz NOT NULL DEFAULT now()
);

-- A provider's account, by the token's iss and sub. It outlives its provider row, so a provider
-- added again with the same issuer finds its users again.
CREATE TABLE user_identities (
	issuer        text NOT NULL,
	subject       text NOT NULL,
	user_id       bigint NOT NULL REFERENCES users ON DELETE CASCADE,
	created_at    timestamptz NOT NULL DEFAULT now(),
	last_login_at timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (issuer, subject)
);
CREATE INDEX user_identities_user_idx ON user_identities (user_id);

-- How a session started: 'password' or 'oidc'. An oidc session is not asked for the local second
-- factor; the provider enforces its own.
ALTER TABLE sessions ADD COLUMN via text NOT NULL DEFAULT 'password' CHECK (via IN ('password', 'oidc'));

-- Which assignments a provider's group mapping made ('oidc:<id>'); '' for one an admin made.
ALTER TABLE user_roles ADD COLUMN source text NOT NULL DEFAULT '';

CREATE TABLE user_mfa (
	user_id      bigint PRIMARY KEY REFERENCES users ON DELETE CASCADE,
	-- sealed with MZ_MASTER_KEY, purpose mfa.totp
	secret       bytea NOT NULL,
	-- null until the user confirms enrolment with a first code
	confirmed_at timestamptz,
	-- the last accepted time step; a code at or before it is a replay
	last_step    bigint NOT NULL DEFAULT 0
);

CREATE TABLE user_mfa_recovery (
	user_id   bigint NOT NULL REFERENCES users ON DELETE CASCADE,
	code_hash bytea NOT NULL,
	used_at   timestamptz,
	PRIMARY KEY (user_id, code_hash)
);
