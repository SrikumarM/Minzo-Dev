# ADR 0048: OpenID Connect single sign-on and TOTP second factor, built into the server

> Status: Accepted 2026-11-06.

Sign-in was local only: argon2id passwords, sessions and API tokens (ADR 0012). Every install kept
a second user store, nobody was offboarded when they left the company directory, and a stolen
password was enough to sign in (TD-10).

**Decision.** The server speaks OpenID Connect to one or more identity providers, and local
accounts can add a time-based one-time code (RFC 6238). Both are built in, not a loadable plugin:
sign-in is the trust root, and a plugin would need the master key and the session table.

**Providers.** Administration › Sign-in lists the providers (`oidc_providers`, migration `0030`) and
holds the two sign-in settings (`auth_settings`, one row). Two new Global permissions,
`auth.view` and `auth.manage`, are held by Admin only. A provider has a display name, an https
issuer URL, a client id, a client secret sealed with `CI_MASTER_KEY` (purpose
`oidc.clientSecret`, never returned), scopes, a button label, an enabled flag, allowed email
domains, a group claim name, group-to-role mappings (an existing role, global or in one project),
"create users on first sign-in", "link to an existing user by verified email", and "allow a
private or loopback issuer". **Test** fetches the discovery document and reports the endpoints.

**Flow.** Authorization Code with PKCE (S256), `state` and `nonce`, all on the server.

1. `POST /api/auth/oidc/{id}/start` (public, CSRF header) makes the state, nonce and PKCE verifier,
   seals them with the provider id, the `next` path and a 10-minute expiry into the cookie
   `__Host-ci_oidc` (purpose `oidc.login`), and answers the authorization URL. The SPA navigates to
   it. Nothing is stored in the database, so any replica can finish the flow.
2. The provider redirects to `GET /api/auth/oidc/callback`. That route is mounted outside the route
   table, like the webhook route, because a redirect carries no `X-Requested-With`. The state cookie
   is `SameSite=Lax`: a Strict cookie is not sent on the provider's cross-site redirect back.
3. The server checks `state` against the cookie in constant time, deletes the cookie, exchanges the
   code at the token endpoint (`client_secret_basic`, or `client_secret_post` when discovery lists
   only that), and verifies the ID token.
4. It finds or creates the user, applies the group mappings, starts an ordinary session and
   redirects to `next`. A failure redirects to `/login?sso_error=<code>`; the code maps to a plain
   sentence in the UI. Token contents and provider error text never reach the URL or the audit log.

**ID token verification uses the standard library only.** RS256 and PS256 (`crypto/rsa`, PSS salt
equal to the hash) and ES256 (`crypto/ecdsa`, the raw 64-byte R‖S form). `none` and every HS* are
refused, the algorithm must match the key type, and `jku`, `jwk` and `x5u` headers are ignored. The
checks: `iss` equals the configured issuer exactly, `aud` contains the client id, `azp` equals it
when present and is required when `aud` has several values, `exp` and `iat` within 60 seconds of
skew, and `nonce` equals the sealed one. Discovery is cached for an hour, and its `issuer` must equal
the configured issuer. JWKS is cached and fetched again when a token names an unknown `kid`, at most
once a minute per provider, so forged kids cannot make the server fetch in a loop.

**Fetching.** Discovery, JWKS and the token endpoint go through one HTTP client: https only, no
redirects, no environment proxy, timeouts, and a dial guard on the resolved address. The guard
refuses loopback, link-local (cloud metadata), private, unspecified and multicast addresses unless
the provider's "allow a private or loopback issuer" is on. It is the notification guard
(`notify.guard`) with private ranges added; the notification path keeps its own rule (TD-248).

**Mapping users.** A user is found by `(issuer, subject)` in `user_identities`. A first sign-in with
no identity links to the local user with the same email only when the provider's "link by email" is
on and the token's `email_verified` is true. Otherwise, with "create users" on, a user is created
with the `preferred_username` (or the email's local part), suffixed `-2`, `-3` on a clash, and an
empty password hash, which never matches (`CheckPassword` checks an empty hash against a dummy).
Otherwise the sign-in is refused. A disabled user is refused. "Allowed email domains", when set,
needs a verified email in one of them.

**Group mappings.** Assignments an IdP mapping granted are recorded in `user_roles.source =
'oidc:<provider id>'` (a new column; hand-made rows keep `''`). A user holds one role per
scope (global, or one project), so in each scope the first mapping in the list whose group the
token names wins. Each sign-in sets that role in scopes where the user has none or one this provider
recorded, removes recorded rows whose group is gone, and never touches an assignment an admin made
by hand. A token
without the group claim changes nothing: Google sends none, and Entra ID omits it when the user is in
too many groups. Removing the last enabled global Admin is skipped.

**Require SSO.** With "require SSO for non-admins" on and at least one enabled provider, password
sign-in is refused for users without the global Admin role. Admins keep the password as break-glass.

**TOTP.** RFC 6238 with SHA-1, 6 digits, 30-second steps and one step of drift either way. The
20-byte secret is sealed (purpose `mfa.totp`) in `user_mfa`. Enrolment on My account shows a QR code
drawn in the browser as an SVG path (a byte-mode encoder in `web/src/lib/qr.js`, no dependency, no
`data:` URL), the `otpauth://` URI and the base32 secret, then needs one code to confirm. Ten
recovery codes of 80 random bits are shown once and stored as SHA-256 hashes; each works once.

**MFA at sign-in.** When the password is right and the user has a confirmed second factor, the
login answers `{"mfaRequired": true, "mfaToken": ...}` and no cookie. The token is sealed (purpose
`mfa.pending`) with the user id, a fingerprint of the password hash and a 5-minute expiry; it is not
a session. `POST /api/auth/mfa` takes the token and a code or a recovery code. Every attempt counts
against the same `login_attempts` limits as a password. A step at or before the last accepted step
is refused (`UPDATE ... WHERE last_step < $step`), so a code works once. "Require MFA for local
accounts" makes the gates answer `403 mfa_enrolment_required` to every route but the enrolment and
pending routes until the user enrols, as `password_change_required` does. An admin with
`users.resetpassword` can reset a user's second factor (audited). API tokens are unaffected.
Users who sign in through a provider skip the local second factor: their provider enforces its own.

**Audit.** `auth.login` (with `"via": "oidc"` and the provider), `auth.login_failed` (with a reason
code), `auth.mfa_failed`, `auth.oidc_provider_create|update|delete`, `auth.settings_update`,
`user.mfa_enrol`, `user.mfa_disable`, `user.mfa_reset`, `user.identity_link`, `user.create` for an
auto-created user, and `role.assign` and `role.revoke` (with `"via": "oidc"`) for a mapping change.

**Alternatives.** A loadable plugin: rejected above. An OIDC library: no new dependencies are
allowed, and the verification needed is about 300 lines. SAML: OIDC covers Entra ID, Keycloak,
Okta and Google, which are the providers asked for. WebAuthn: stronger than TOTP but needs
attestation handling and a larger UI; TOTP works with every authenticator app. Storing the flow
state in a table: a sealed cookie needs no cleanup and works across replicas.

**Consequences.** Offboarding in the directory ends future sign-ins; existing sessions end at their
idle timeout (TD-277). Group changes apply at the next sign-in, not live (TD-278). The provider list
lives in the database, so a restore brings it back with the backup.
