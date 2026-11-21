# Single sign-on and two-step sign-in

Minzo Dev can sign people in through an OpenID Connect provider, such as Microsoft Entra ID,
Keycloak, Okta or Google, and can ask local accounts for a code from an authenticator app after the
password. Both are built into the server ([ADR 0048](adr/0048-oidc-sso-and-totp-mfa.md)). The routes
are in [api/rest.md](api/rest.md#single-sign-on-and-second-factor).

## Contents

- [Before you start](#before-you-start)
- [Add a provider](#add-a-provider)
- [Microsoft Entra ID](#microsoft-entra-id)
- [Keycloak](#keycloak)
- [Okta](#okta)
- [Google](#google)
- [Users, links and roles](#users-links-and-roles)
- [Require single sign-on](#require-single-sign-on)
- [Two-step sign-in for local accounts](#two-step-sign-in-for-local-accounts)
- [What is checked](#what-is-checked)
- [Troubleshooting](#troubleshooting)

## Before you start

- `CI_PUBLIC_URL` must be set to the address people open Minzo Dev at, such as
  `https://ci.example.com`. The provider sends the browser back to
  **`<CI_PUBLIC_URL>/api/auth/oidc/callback`**, for example
  `https://ci.example.com/api/auth/oidc/callback`. Register exactly that redirect URI with the
  provider. Administration › Sign-in › Providers shows it with a Copy button.
- The server must reach the provider's issuer URL over https. A provider on a private network or
  on the same host is refused unless its "Allow an issuer on a private or loopback address" box is
  ticked. Link-local addresses (cloud metadata) are always refused. Provider calls do not use
  `HTTPS_PROXY`.
- Administration › Sign-in › Providers needs `auth.view` to see and `auth.manage` to change. Only Admin holds
  them by default.

## Add a provider

On **Administration › Sign-in › Providers**, select **Add provider** and fill in:

| Field | What to enter |
| --- | --- |
| Name | A name for the list, such as Corp. |
| Issuer URL | The provider's issuer: the https address that serves `/.well-known/openid-configuration`. It must match the `issuer` in that document exactly, trailing slash included. |
| Client ID, Client secret | From the app registration at the provider. The secret is stored encrypted with `CI_MASTER_KEY` and never shown again; leave it empty when editing to keep it. |
| Scopes | `openid profile email` by default. `openid` is required. |
| Button label | Optional. Empty shows "Sign in with <Name>". |
| Allowed email domains | Optional. When set, only a verified email in one of them signs in. |
| Create a user on first sign-in | Makes an account for someone the provider signs in who has none here yet. Off: an admin must create or link the account first. |
| Link to an existing user with the same verified email | On a person's first sign-in, links them to the one local user with that email. Only when the provider says the email is verified. |
| Group claim and group mappings | Optional. See [Users, links and roles](#users-links-and-roles). |

Then select **Test** in the row's menu. It fetches the discovery document and reports the sign-in,
token and key addresses, or the reason it failed. Sign out and check the button on the sign-in page.

## Microsoft Entra ID

1. In the Entra admin centre, **App registrations › New registration**. Supported account types:
   this organisation only. Redirect URI: platform **Web**,
   `https://ci.example.com/api/auth/oidc/callback`.
2. **Certificates & secrets › New client secret**. Copy the value.
3. Issuer URL: `https://login.microsoftonline.com/<tenant id>/v2.0`, with your tenant's id. Do not
   use `common` or `organizations`: their discovery document names a placeholder issuer that no
   token matches.
4. For group mappings, **Token configuration › Add groups claim**, security groups. Group claim:
   `groups`. Entra sends group **object ids**, not names, so map ids. A user in more than 200 groups
   gets no `groups` claim; Minzo Dev then leaves their roles as they are. App roles, in the claim
   `roles`, avoid both problems.
5. Entra often leaves out `email_verified`. Linking by email and allowed domains need it, so with
   Entra rely on "Create a user on first sign-in" and link the accounts by hand if needed.

## Keycloak

1. In the realm, **Clients › Create client**, OpenID Connect, client authentication **On**, standard
   flow only. Valid redirect URI: `https://ci.example.com/api/auth/oidc/callback`.
2. **Credentials** tab: copy the client secret.
3. Issuer URL: `https://keycloak.example.com/realms/<realm>`.
4. For groups, add a **Group Membership** mapper to the client's dedicated scope, claim name
   `groups`, "Full group path" off, "Add to ID token" on.

## Okta

1. **Applications › Create App Integration**, OIDC, **Web Application**. Sign-in redirect URI:
   `https://ci.example.com/api/auth/oidc/callback`. Grant type: authorization code.
2. Copy the client id and secret.
3. Issuer URL: your authorization server, such as `https://example.okta.com/oauth2/default`, or the
   org server `https://example.okta.com`.
4. For groups, add a `groups` claim to the ID token on the authorization server (filter by a
   regex such as `.*`), and add `groups` to the scopes if your server requires it.

## Google

1. In Google Cloud, **APIs & Services › Credentials › Create credentials › OAuth client ID**, type
   **Web application**. Authorised redirect URI: `https://ci.example.com/api/auth/oidc/callback`.
2. Issuer URL: `https://accounts.google.com`.
3. Google sends no group claim, so leave group mappings empty and give roles in Minzo Dev. Use
   "Allowed email domains" with your Workspace domain, since any Google account can otherwise sign
   in.

## Users, links and roles

A person is matched by the provider's issuer and their subject (`sub`), which never change. A first
sign-in with no match links to an existing user by verified email (if allowed), or creates a user
(if allowed), or is refused with "There is no account for you here yet". A created user's name
comes from `preferred_username`, or the email before the `@`, with `-2`, `-3` added when it is
taken. It has no password, so it can sign in only through a provider, and it starts with no role
unless a mapping gives one.

**Group mappings** map a group from the group claim to a role, global or in one project. A user
holds one role per scope, so in each scope the first mapping in the list whose group the token
names wins. The mappings apply at every sign-in: a role a mapping gave is changed or removed when
the groups change, and a role an admin gave by hand is never touched. A token without the group
claim changes nothing. The last enabled global Admin is never removed. Group changes take effect at
the next sign-in, not during a session.

Deleting a provider keeps its users; the roles its mappings gave become ordinary roles. Adding a
provider with the same issuer again finds the same users.

Disabling a user in Minzo Dev stops their sign-in through any provider. Removing a person at the
provider stops new sign-ins; a session they already have lasts until it is idle for
`CI_SESSION_TTL` or reaches its 7-day lifetime.

## Require single sign-on

"Require single sign-on for everyone but global Admins" refuses password sign-in to every user who
is not a global Admin, while at least one provider is enabled. Admins keep their password as the
way in when the provider is down. API tokens keep working.

## Two-step sign-in for local accounts

Anyone who signs in with a password can turn on two-step sign-in on **My account**: scan the QR
code with an authenticator app (any app that supports time-based codes), type the code it shows,
and save the ten recovery codes, which are shown once. Signing in then asks for the 6-digit code
after the password. Each code works once, and codes from one step before or after the current one
are accepted for clock drift. A recovery code signs in once if the device is lost.

The app labels the entry **Minzo Dev**. A phone enrolled before the rename from AgentHall keeps
showing the old label and its codes keep working, because the shared secret is unchanged; the label
changes only when the person enrols again.

"Require two-step sign-in for local accounts" makes every user who signs in with a password set it
up before they can do anything else. It does not apply to people who sign in through a provider:
the provider decides whether to ask for a second factor, so require one there.

### When codes are refused or the device is lost

([ADR 0051](adr/0051-two-step-resync-and-self-reset.md))

- **Codes refused because the phone's clock is off.** Use **Resync**: type the code the app shows
  now, wait for the next one, and type that too. The server finds how far the clock is off, up to
  10 minutes either way, and follows it from then on. Resync is on **My account > Two-step
  sign-in**, and on the sign-in code step after a refused code. An admin can also resync a user
  under **Users > MFA > Resync**, typing two codes the user reads out. Codes already
  used never resync, so a phone whose clock was set back works again once real time passes the
  last code it used.
- **Phone lost or replaced, codes at hand.** Sign in with a recovery code if needed, then use
  **My account > Two-step sign-in > Reset**. It asks for your password and a current code or an
  unused recovery code, removes the old key and recovery codes, and ends your other sessions. Set
  it up again on the new phone; when two-step sign-in is required, set-up opens straight away.
- **No device and no recovery codes.** An admin with "Reset passwords" uses **Reset** on the MFA tab
  of Users after checking who is asking. It also ends the user's sessions.
  The user then signs in with the password alone and sets it up again.

The admin resync and reset refuse your own account: an admin uses My account like everyone else.
Every set-up, resync, turn-off and reset is in the audit log.

API tokens are not affected by two-step sign-in.

## What is checked

- The flow is the authorisation code flow with PKCE (S256), `state` and `nonce`. The state, nonce
  and code verifier travel in an encrypted cookie, `__Host-ci_oidc`, for at most ten minutes.
- The ID token must be signed with RS256, PS256 or ES256 by a key the provider publishes. `none`
  and HS256 are refused. Issuer, audience, authorised party, expiry and issue time (60 seconds of
  clock skew) and nonce are checked.
- Every sign-in, failed sign-in and provider change is in the audit log. Failures record a reason
  code, never token contents.

## Troubleshooting

| Message on the sign-in page | Cause |
| --- | --- |
| The sign-in took too long or was started in another tab | More than ten minutes passed, or cookies are blocked. Try again. |
| The sign-in provider did not let you in | The provider returned an error, often because the user is not assigned to the app. |
| The sign-in provider could not be reached or refused the request | Discovery or the code exchange failed: wrong issuer, wrong secret, a redirect URI that does not match, or a private address without "allow". The server log has the detail. |
| The sign-in provider sent an answer that did not pass the checks | Most often the issuer URL differs from the token's `iss`, or the server's clock is off. |
| Your email address is not in a domain allowed to sign in here | Allowed email domains is set, and the email is outside them or not verified. |
| There is no account for you here yet | Create users on first sign-in is off and no account is linked. |
