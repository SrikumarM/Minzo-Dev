# ADR 0063: Sign in with a plain OAuth 2.0 provider, beside OpenID Connect

**Status:** Accepted (2026-12-02). Extends [ADR 0048](0048-oidc-sso-and-totp-mfa.md) (OpenID Connect sign-in and the TOTP second factor) and keeps its sign-in policy from [ADR 0057](0057-sign-in-screen-and-policy.md). Guide: [sso.md](../sso.md). Routes: [api/rest.md](../api/rest.md#single-sign-on-and-second-factor).

## Context

Single sign-on under ADR 0048 is OpenID Connect and nothing else. A provider row holds an issuer URL, and every sign-in starts by fetching `<issuer>/.well-known/openid-configuration`; the callback accepts exactly one identity, an ID token signed RS256, PS256 or ES256 by a key from the issuer's JWKS, and `none` and the HMAC algorithms are refused by design. The only outbound calls are discovery, JWKS and the token endpoint.

Plenty of identity providers are OAuth 2.0 and stop there. They serve no discovery document, return no `id_token` from the token endpoint, and hand the client an access token to read the account with at a userinfo or profile endpoint. Some sign their own tokens with the client secret (HS256), which is not an OpenID Connect ID token and is not safe to treat as one. Against such a provider there was nothing an administrator could type into the form that would work: the issuer check refuses a non-discovery URL, and even past it the callback has no ID token to verify.

The gap is narrow and it is not the flow. The authorization code exchange with PKCE, the state cookie, the user matching, the group mappings, the session and the audit trail are all protocol-neutral already. What differs is two steps: **how the provider is found** (a discovery document, or endpoints someone types) and **how the person is identified** (a signed ID token, or a userinfo response read over a bearer token).

## Decision

A provider row has a **kind**: `oidc`, which is ADR 0048 unchanged, or `oauth2`. A request that names no kind is `oidc`, so every stored provider and every existing API caller keeps working.

An `oauth2` row stores what discovery would otherwise answer — `auth_url`, `token_url`, `userinfo_url` and `token_auth` (`client_secret_basic` or `client_secret_post`) — and the names of the userinfo fields that carry the account: `sub_claim` (required), `email_claim`, `name_claim`, `username_claim`. Providers disagree on those names, so they are per provider rather than assumed. The sign-in presents the access token at the userinfo endpoint, reads the response under that mapping, renames it to the OpenID Connect names the rest of the server already reads (`sub`, `email`, `email_verified`, `name`, `preferred_username`), and hands it to the same user, link, group and session code as before. Numbers read as their digits, because a provider that keys accounts by a numeric id is common.

Three things the two kinds deliberately do not share:

1. **The identity namespace.** `user_identities` is keyed on `(issuer, subject)` and outlives the provider row. An issuer an administrator types for an `oauth2` provider could equal a real OpenID Connect issuer, and then a userinfo `sub` would land on an account an ID token had linked — a takeover by configuration. The server sets an `oauth2` row's issuer to `"oauth2:" + userinfo_url` instead, on every save. It can never equal an https issuer, and it is bound to the address that answers who a person is, exactly as an OpenID Connect namespace is bound to the issuer: a holder of `auth.manage` who repoints userinfo at a server of their own gets a new namespace rather than the accounts the real provider linked, so they cannot hand themselves a session as one of those people. The kind of a stored provider cannot be changed either: a different kind is a different provider.
2. **A verified email.** A userinfo response rarely says whether the address is confirmed, and both the allowed domains and the link-by-email match depend on `email_verified`. An unconfirmed address therefore counts as **unverified**, which refuses those two paths, unless the administrator turns on `trust_email` for that provider. The default refuses a sign-in rather than trusting a provider with an account match; the privileged and MFA-protected link guard of ADR 0048 is unchanged.
3. **The nonce.** It binds an ID token to the attempt, and there is no ID token, so the authorization request omits it. The state cookie and the PKCE verifier still bind the attempt.

The userinfo call goes through the same guarded client as discovery and the token exchange: https only, timeouts, no redirects, no environment proxy, and the dial guard that always refuses link-local, multicast and unspecified addresses and refuses loopback and private ones unless the row allows them.

**Test** on an `oauth2` provider reports the stored endpoints and says it fetched nothing, because there is no discovery document and calling the authorization, token or userinfo endpoint without a person's code proves nothing.

## Consequences

- A provider needs a userinfo-style endpoint. One that answers only a self-signed token and has no endpoint to read the account from still cannot sign anyone in.
- HS256 is still refused everywhere. A token signed with the client secret is forgeable by every party holding that secret, so it is not accepted as an identity; such a provider is configured as `oauth2` and read through userinfo instead.
- Changing a provider's userinfo URL makes its next sign-ins new people, because the accounts were recorded under the old one. This is the same consequence as changing an OpenID Connect issuer, and for the same reason.
- An administrator typing three endpoints has no discovery document to check them against, so a typo shows up at the first sign-in rather than at Test. The endpoints are checked for https, a host, no user info and no fragment when saved.
- Group mappings still apply at sign-in only, now reading the userinfo response under the group field's name (TD-278 unchanged).
- `sessions.via` stays `'password'` or `'oidc'`; an `oauth2` session is an SSO session and is recorded as `oidc`, so the "do not ask an SSO session for the local second factor" rule needed no change. The audit rows carry `kind`.

## Alternatives rejected

- **Accept HS256 ID tokens for such providers.** It would have been a smaller diff and a worse system: no JWKS, a shared secret as the signing key, and an identity anyone with the client secret can mint.
- **Reuse the issuer field as the OAuth 2.0 namespace.** One typed string, one collision, one account takeover.
- **A "scopes need not include openid" switch alone.** It addresses the save-time refusal and none of the callback: there is still no ID token to verify.
