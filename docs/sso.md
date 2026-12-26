# Single sign-on and two-step sign-in

Minzo Dev can sign people in through an OpenID Connect provider, such as Microsoft Entra ID,
Keycloak, Okta or Google, or through a provider that speaks plain OAuth 2.0 with no OpenID Connect
at all, and can ask local accounts for a code from an authenticator app after the password. All of
it is built into the server (ADR 0048,
ADR 0063). The routes are in
[api/rest.md](api/rest.md#single-sign-on-and-second-factor).

Every provider has a **protocol**, chosen when you add it:

| Protocol | When to choose it | What you enter |
| --- | --- | --- |
| OpenID Connect | The provider serves `/.well-known/openid-configuration` and signs an ID token. Most do. | One issuer URL. |
| OAuth 2.0 | The provider has no discovery document and returns no ID token. It gives an access token to read the account with. | Three endpoints and the names of the fields its userinfo response carries. |

A provider's protocol cannot be changed once it is added: the accounts linked to it are recorded
under it. Add a provider of the other protocol instead.

## Contents

- [Before you start](#before-you-start)
- [Add a provider](#add-a-provider)
- [A provider without OpenID Connect](#a-provider-without-openid-connect)
- [Microsoft Entra ID](#microsoft-entra-id)
- [Keycloak](#keycloak)
- [Okta](#okta)
- [Google](#google)
- [Users, links and roles](#users-links-and-roles)
- [Choose how each user signs in](#choose-how-each-user-signs-in)
- [Two-step sign-in for local accounts](#two-step-sign-in-for-local-accounts)
- [What is checked](#what-is-checked)
- [Troubleshooting](#troubleshooting)

## Before you start

- `MZ_PUBLIC_URL` must be set to the address people open Minzo Dev at, such as
  `https://ci.example.com`. The provider sends the browser back to
  **`<MZ_PUBLIC_URL>/api/auth/oidc/callback`**, for example
  `https://ci.example.com/api/auth/oidc/callback`. Register exactly that redirect URI with the
  provider. Organization preferences › Single sign-on shows it with a Copy button.
- The server must reach the provider's issuer URL, or an OAuth 2.0 provider's three endpoints,
  over https. A provider on a private network or on the same host is refused unless its "Allow an
  issuer on a private or loopback address" box is ticked. Link-local addresses (cloud metadata) are always refused. Provider calls do not use
  `HTTPS_PROXY`.
- The Single sign-on tab needs `auth.view` to see and `auth.manage` to change. Only Admin holds
  them by default.

## Add a provider

On **Organization preferences › Single sign-on**, select **Add provider** and fill in:

| Field | What to enter |
| --- | --- |
| Name | A name for the list, such as Corp. |
| Protocol | OpenID Connect, or OAuth 2.0 for a provider without a discovery document; see [A provider without OpenID Connect](#a-provider-without-openid-connect). |
| Issuer URL | The provider's issuer: the https address that serves `/.well-known/openid-configuration`. It must match the `issuer` in that document exactly, trailing slash included. |
| Client ID, Client secret | From the app registration at the provider. The secret is stored encrypted with `MZ_MASTER_KEY` and never shown again; leave it empty when editing to keep it. A new issuer or token URL needs the secret again. |
| Scopes | `openid profile email` by default. `openid` is required for OpenID Connect; an OAuth 2.0 provider asks for whatever it needs instead, such as `profile email`. |
| Button label | Optional. Empty shows "Sign in with <Name>". |
| Allowed email domains | Optional. When set, only a verified email in one of them signs in. |
| Create a user on first sign-in | Makes an account for someone the provider signs in who has none here yet. Off: an admin must create or link the account first. |
| Link to an existing user with the same verified email | On a person's first sign-in, links them to the one user with that email. Only when the provider says the email is verified, and the user has [single sign-on turned on](#choose-how-each-user-signs-in). |
| Group claim and group mappings | Optional. See [Users, links and roles](#users-links-and-roles). |

Then select **Test** in the provider's row. For an OpenID Connect provider it fetches the discovery
document and reports the sign-in, token and key addresses, or the reason it failed. For an OAuth 2.0
provider it reports the endpoints you entered and says that nothing was fetched: there is no
discovery document, and calling the endpoints without a person's sign-in proves nothing. Sign out
and check the button on the sign-in page.

## A provider without OpenID Connect

Choose the protocol **OAuth 2.0** for a provider that has no discovery document and returns no ID
token. Instead of one issuer you enter where each step happens, and which fields of the provider's
userinfo response carry the account:

| Field | What to enter |
| --- | --- |
| Authorization URL | Where the browser is sent to sign in, such as `https://portal.example/oauth/authorize`. |
| Token URL | Where the authorization code is exchanged, such as `https://portal.example/oauth/token`. |
| Userinfo URL | Where the signed-in account is read with the access token. |
| Client authentication | How the client secret reaches the token endpoint: the `Authorization` header (`client_secret_basic`, the usual) or the form body (`client_secret_post`). |
| Account id field | Required. The field that never changes for a person, such as `sub` or `id`. A number is read as its digits. |
| Email field, Display name field, Username field | The fields holding those details, such as `mail`, `full_name`, `login`. Leave one empty and that detail is not read. |
| Count the email this provider sends as verified | See below. Off by default. |

Two things to know before you rely on it.

**The userinfo URL and the account id field name the accounts.** A person signed in by an OAuth 2.0
provider is recorded under `oauth2:<userinfo URL>#<account id field>`, which cannot collide with an
OpenID Connect issuer. Change either one and the provider's next sign-ins are new people, because they
are looked up under the new name. That is deliberate, and it is what changing an OpenID Connect issuer
does too: an account has to be filed under whatever answers who its owner is. If it were not, anyone
who can edit providers could point userinfo at a server of their own, or read the id from a field
people can edit, and be let in as the people the real provider had linked.

**An email is unverified unless you say otherwise.** A userinfo response rarely says whether the
address is confirmed. Allowed email domains and "Link to an existing user with the same verified
email" both need a verified address, so with the switch off they refuse the sign-in. Turn the switch
on only for a provider that sends addresses it has confirmed itself: whoever can set their own
address at the provider can otherwise claim the matching user here.

Everything else is the same as for an OpenID Connect provider: the sign-in uses the authorization
code flow with PKCE, the group field and group mappings work the same way (read from the userinfo
response), and the users, links, roles and sessions are the same.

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
taken. It signs in through single sign-on only, and it starts with no role unless a mapping gives
one.

**Group mappings** map a group from the group claim to a role, global or in one project. Every
mapping whose group the token names gives its role, next to the roles given by hand, and the roles
[add up](rbac.md#project-scoped-vs-global-roles) (ADR 0072). The mappings apply at every sign-in:
leaving a group removes only the role its mapping gave, and a role an admin gave by hand is never
touched, also when a group gives the same one. A token without the group claim changes nothing.
Deleting a mapping, also the last one, takes its role back at each person's next sign-in. The last
enabled global Admin is never removed. Group changes take effect at the next sign-in, not during a
session.

A role that can only be given globally, or only in projects ([rbac.md](rbac.md#roles)), can only be mapped
there. While a mapping gives a role in a place, the role cannot be changed to one that does not allow it.

Deleting a provider keeps its users; the roles its mappings gave become ordinary roles. Adding a
provider with the same issuer again finds the same users.

Disabling a user in Minzo Dev stops their sign-in through any provider. Removing a person at the
provider stops new sign-ins; a session they already have lasts until it passes the idle timeout (12
hours by default) or the lifetime (7 days by default) of the sign-in policy, on
Organization preferences › Security.

## Choose how each user signs in

Every user has two options, set in **User management › Users** when the user is created and changed later with
**Edit** (ADR 0070). At least one is on; to stop someone signing in at all, disable the user.

| SSO | Local | What the person does |
|---|---|---|
| on | off | Signs in with the provider's button. No password of any kind, and a password sign-in is refused. |
| off | on | Signs in with a username and password. You hand them a one-time password, and they choose their own at the first sign-in. The provider's button answers "Your account does not use single sign-on". |
| on | on | Either. They choose their own password at the first sign-in, whichever way it is; after single sign-on the page does not ask for the one-time password. |

A new user starts with SSO alone when a provider is enabled, else with Local alone. A usual setup is
SSO alone for most people, and both for administrators, whose password is then the way in when the
provider is down.

**SSO needs an email** that no other user has: the first sign-in finds the user by it, when the provider
has "Link to an existing user with the same verified email" on. After that the link counts, not the
email. Whoever the provider confirms as the owner of the email gets the account, also that of an
administrator, so turn SSO on for administrators only with a provider whose emails you trust. For the same reason only
someone who holds every permission of the Admin role can save an enabled provider with that switch on, or one that speaks OAuth 2.0.

Every provider uses the same redirect URI, so an enabled provider can be sent the sign-in codes of people
who meant to use another one. So only someone who holds every permission of the Admin role can add a
provider, turn one on, or change the issuer, the endpoints or "allow private" of one, also while it is
off. Anyone with `auth.manage` can still change its other settings, or turn it off. A provider that names
itself in its answer (RFC 9207, the `iss` parameter) must name the provider the sign-in started with,
and one whose discovery document says it always does so must send it; otherwise the sign-in fails
before the code is used.

Changing the options later needs `users.edit` and `users.resetpassword`, from a signed-in browser:

| Change | What happens |
|---|---|
| Local on | You get a one-time password to hand over. The person stays signed in and chooses a password at their next click. API tokens keep working. |
| Local off | The password is deleted, and sessions that began with it end. |
| SSO on | The provider's button works for them. |
| SSO off | Sessions that began with it end. The link to the provider's account is kept for when it is turned on again. |

A one-time password that nobody used in time (72 hours by default) stops working. Someone who also has
SSO then goes straight in with it; for the password, reset it on Users.

If nobody can sign in, for example because every administrator has SSO alone and the provider is down, run
`minzo-server bootstrap-admin --username <name> --force` on the server: it turns that user's Local
on and prints a one-time password ([configuration.md](configuration.md#server)).

Someone with both options keeps a working password after they leave your directory. Disable them here
too.

## Two-step sign-in for local accounts

Anyone who signs in with a password can turn on two-step sign-in on **My account**: scan the QR
code with an authenticator app (any app that supports time-based codes), type the code it shows,
and save the ten recovery codes, which are shown once. Signing in then asks for the 6-digit code
after the password. Each code works once, and codes from one step before or after the current one
are accepted for clock drift. A recovery code signs in once if the device is lost.

The app labels the entry **Minzo Dev**. The label is fixed when the person enrols and changes only
when they enrol again; the shared secret does not depend on it.

"Require two-step sign-in for local accounts", on Organization preferences › MFA (changing it needs
`mfa.manage`), makes every user who signs in with a password set it
up before they can do anything else. It does not apply to people who sign in through a provider:
the provider decides whether to ask for a second factor, so require one there.

### When codes are refused or the device is lost

(ADR 0051)

- **Codes refused because the phone's clock is off.** Use **Resync**: type the code the app shows
  now, wait for the next one, and type that too. The server finds how far the clock is off, up to
  10 minutes either way, and follows it from then on. Resync is on **My account > Two-step
  sign-in**, and on the sign-in code step after a refused code. An admin with `mfa.manage` can also resync a user
  under **Organization preferences > MFA**, typing two codes the user reads out. Codes already
  used never resync, so a phone whose clock was set back works again once real time passes the
  last code it used.
- **Phone lost or replaced, codes at hand.** Sign in with a recovery code if needed, then use
  **My account > Two-step sign-in > Reset**. It asks for your password and a current code or an
  unused recovery code, removes the old key and recovery codes, and ends your other sessions. Set
  it up again on the new phone; when two-step sign-in is required, set-up opens straight away.
- **No device and no recovery codes.** An admin with `mfa.manage` uses **Reset** on
  Organization preferences > MFA after checking who is asking. It also ends the user's sessions.
  The user then signs in with the password alone and sets it up again.

The admin resync and reset refuse your own account: an admin uses My account like everyone else.
Every set-up, resync, turn-off and reset is in the audit log.

API tokens never ask for a code. While two-step sign-in is required, the tokens of an account with a
local password that still has to set it up are refused until it does.

## What is checked

- The flow is the authorisation code flow with PKCE (S256), `state` and, for OpenID Connect, `nonce`. The state, nonce
  and code verifier travel in an encrypted cookie, `__Host-mz_oidc`, for at most ten minutes.
- The ID token of an OpenID Connect provider must be signed with RS256, PS256 or ES256 by a key the provider publishes. `none`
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
