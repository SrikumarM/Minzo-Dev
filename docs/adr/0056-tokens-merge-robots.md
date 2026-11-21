# ADR 0056: Robots merge into registration tokens

> Status: Accepted 2026-11-21. Supersedes the robot parts of [ADR 0022](0022-roles-own-scope-robots-audit-chain-and-guide.md).

## Context

ADR 0022 added robots: rows of `registration_tokens` with `kind = 'robot'`, no expiry, no
auto-create, and one rule of their own — a robot may re-register an agent name only when it
registered that name itself. They answered a real need, an autoscaler whose scale-out must not stop
for an expiry, but the cost grew with every feature since:

- two screens, Tokens and Robots, that differ in one column and one dialog;
- two permission families, `regtokens.*` and `robots.*`, eight permissions for one idea;
- two route sets, two JSON shapes, two store kinds, two halves of the pool delete preview;
- a nullable `expires_at` with two CHECK constraints to keep the two kinds apart, and
  `*time.Time` juggling in every store function that reads a token.

The one genuine difference, "may only re-register its own agents", has nothing to do with expiry.
And a token that never expires is not actually what an operator wants: it is a credential with no
end date in an autoscaler's secret store, which no security review likes.

## Decision

There is one concept, the registration token, and the robot rule becomes a per-token checkbox.

- `registration_tokens` gains `own_agents_only boolean NOT NULL DEFAULT false`. The `kind` column
  and both CHECK constraints go, and `expires_at` becomes `NOT NULL` again.
- Every existing robot becomes a token with `own_agents_only = true` and an expiry **365 days from
  the upgrade**. Its value keeps working; the countdown is new.
- The four `robots.*` permissions leave the catalogue. `regtokens.rotate` is added, and the five
  Tokens permissions are view, create (which also covers the edit), revoke, renew and rotate.
  Migration 0035 maps each `robots.*` grant to its equivalent, keeping the narrower of the two
  scopes so no grant widens, then deletes the `robots.%` rows, because `api/roles.go` refuses to
  save a role holding a permission outside the catalogue.
- `/api/robots*` is removed outright, with no alias. An alias would force the four `robots.*`
  permissions to stay in the catalogue, which is the whole cost being removed; and three of the four
  routes were session-only, so no script could have been calling them.
- Two routes are added to `/api/regtokens`: `PUT /api/regtokens/{id}` (the former robot edit,
  `regtokens.create`, session-only, and it may not carry `expiresAt`) and
  `POST /api/regtokens/{id}/rotate` (`regtokens.rotate`, session-only). Rotate also sets a fresh
  365-day expiry, because a new value on a token that expires tomorrow is of no use to the
  autoscaler it was minted for. `/renew` keeps its route name and is called **Extend expiry** in
  the UI.
- One screen, Tokens. A token's row opens a detail that lists the agents it registered
  (`GET /api/agents?registeredBy={id}`), and the row menu is Edit token, Extend expiry, Rotate
  value, Revoke token. A token under 14 days from expiry is flagged **Expiring soon** beside its
  state, not instead of it, so the state filter keeps comparing one set of labels.

## Consequences

- **Every migrated robot starts a 365-day countdown.** One year after the upgrade, an autoscaler
  booting a new VM gets `401` unless someone extended or rotated its token first. After upgrading,
  an administrator opens Tokens, finds the migrated ones — they are the ones with "Only its own
  agents" on — and extends or rotates them. The expiring-soon flag gives 14 days' notice of a
  once-a-year event, which is thin but is what the design gives.
- **Every old replica must stop before a new one starts.** Migration 0035 drops `kind`, and an old
  replica's `WHERE kind = …` queries error at once.
- **A role that held only `robots.create` gains `regtokens.create`**, which can also auto-create
  pools and mint tokens with the takeover rule off. That follows from the mapping and is a real
  capability gain; it belongs in the release notes.
- `GET /api/pools/{id}/delete-preview` loses its `robots` and `deletedRobots` fields, and
  `pool.delete` audit rows stop carrying them.
- **Audit history is not rewritten.** The log is a hash chain, so the `robot.create`, `robot.edit`,
  `robot.rotate` and `robot.revoke` rows and the `robotId` and `robotName` fields of registrations
  stay exactly as they were written. New rows are `regtoken.*` with `registrationTokenId` and
  `registrationTokenName` always. Any SIEM rule on the old action or field names must be extended
  to the new ones; the old ones keep matching history for ever.
- Agents in the field need no change: the registration route, the request body and the value they
  hold are untouched.
