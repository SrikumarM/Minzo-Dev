-- SPDX-License-Identifier: Apache-2.0
--
-- Plain OAuth 2.0 sign-in beside OpenID Connect (ADR 0060). An OIDC provider is found by its
-- issuer's discovery document and identifies the user with a signed ID token; an OAuth 2.0
-- provider has no discovery and no ID token, so its three endpoints are typed by hand and the
-- user's details come from its userinfo response, under the claim names the admin gives.
--
-- oidc_providers holds one row per provider (tens at most), so every column added here takes a
-- constant default and no row is rewritten.

ALTER TABLE oidc_providers
	-- 'oidc': issuer discovery and an ID token. 'oauth2': the endpoints below and userinfo.
	ADD COLUMN kind           text NOT NULL DEFAULT 'oidc' CHECK (kind IN ('oidc', 'oauth2')),
	ADD COLUMN auth_url       text NOT NULL DEFAULT '' CHECK (length(auth_url) <= 400),
	ADD COLUMN token_url      text NOT NULL DEFAULT '' CHECK (length(token_url) <= 400),
	ADD COLUMN userinfo_url   text NOT NULL DEFAULT '' CHECK (length(userinfo_url) <= 400),
	-- how the client authenticates at the token endpoint; OIDC reads this from discovery instead
	ADD COLUMN token_auth     text NOT NULL DEFAULT 'client_secret_basic'
		CHECK (token_auth IN ('client_secret_basic', 'client_secret_post')),
	-- which userinfo fields carry the account; the defaults are the OpenID Connect names
	ADD COLUMN sub_claim      text NOT NULL DEFAULT 'sub' CHECK (length(sub_claim) BETWEEN 1 AND 100),
	ADD COLUMN email_claim    text NOT NULL DEFAULT 'email' CHECK (length(email_claim) <= 100),
	ADD COLUMN name_claim     text NOT NULL DEFAULT 'name' CHECK (length(name_claim) <= 100),
	ADD COLUMN username_claim text NOT NULL DEFAULT 'preferred_username' CHECK (length(username_claim) <= 100),
	-- userinfo rarely says whether the email is verified; with this off it counts as unverified,
	-- so the allowed domains and the link-by-email match refuse the sign-in rather than trust it
	ADD COLUMN trust_email    boolean NOT NULL DEFAULT false;

-- An OAuth 2.0 row cannot sign anyone in without all three endpoints.
ALTER TABLE oidc_providers ADD CONSTRAINT oidc_providers_oauth2_endpoints CHECK (
	kind <> 'oauth2' OR (auth_url <> '' AND token_url <> '' AND userinfo_url <> ''));
