# ADR 0033: Agents sign in with Ed25519 keys and short-lived access tokens

> Status: Accepted 2026-10-30.

New agents generate an Ed25519 key during `configure`. The private PKCS#8 PEM stays in `agent.key`;
the server stores only the public key. An agent signs a five-minute assertion and exchanges it for
a one-hour `cat_` access token. Assertion timestamps increase, which prevents replay. Existing
`cas_` installations authenticate once to `POST /api/agent/v1/key`, save their key, and the server
removes the legacy secret without requiring re-registration. Job tokens remain unchanged.

`configure` also records `poolId`, saves PATH and explicitly requested environment variables in
`env.json`, and resolves a relative work folder beside the executable.
