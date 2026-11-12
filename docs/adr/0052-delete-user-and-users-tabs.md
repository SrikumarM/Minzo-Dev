# ADR 0052: Deleting a user keeps the row, and Users holds the MFA and SSO tabs

> Status: Accepted 2026-11-12.

Administration > Users had no delete: a user who left was disabled and stayed in the list for
good. Two-step sign-in was managed from each user's overflow menu, and single sign-on was a
separate sidebar item, Administration > Sign-in. The user asked for a delete, for icon buttons
instead of text links and overflow menus, and for one Users item with the tabs Users, MFA and SSO.

## Decision

- **A delete keeps the row.** `DELETE /api/users/{id}` marks `users.deleted_at` (migration 0034,
  a nullable column, no rewrite), disables the account, clears its email and password, and
  deletes its roles, sessions, API tokens, sign-in identities, second factor and recovery codes,
  stars and personal notification channels. Runs, approval decisions, leases, uploads and audit
  rows keep pointing at the row, so history still names the user. A hard delete is not possible
  without losing that history: several foreign keys to `users` are `NOT NULL` without
  `ON DELETE` (approval decisions, run leases, favourites), and nulling an audit row's actor would
  break the audit chain's hashes.
- A deleted user leaves `GET /api/users`, is `404` on every `/api/users/{id}` route (`UserByID`
  skips it), and cannot sign in (disabled, no password, no identities). The username stays taken
  (TD-286). The bootstrap command, which finds a user by name, can still recover a deleted Admin
  account: enabling a user clears `deleted_at`, and no other path reaches a deleted user.
- **Permission and guards.** The route needs `users.disable`, from a signed-in session, and the
  disable guards: the caller covers every grant the user holds and every approver role the user
  holds. Deleting yourself is `409 own_account`; deleting the last enabled global Admin is
  `409 last_admin`. The body must carry `{"confirm": "<username>"}` (`400 confirm_mismatch`
  otherwise), the confirm the other danger deletes use. Audit `user.delete` with the username and
  roles. No new permission: a delete locks the account out like a disable, and a new catalogue
  entry would need a seed migration and a role review for every installation.
- **Tabs.** The Users item has the routes `/admin/users`, `/admin/users/mfa` and
  `/admin/users/sso`. Users and MFA show with `users.view`, SSO with `auth.view`; a holder of
  `auth.view` alone sees the item, linked to SSO. `/admin/sign-in` redirects to the SSO tab, so
  bookmarks keep working.
- **MFA tab.** It lists every user's two-step sign-in. `GET /api/users` adds `mfaEnrolledAt` and
  `recoveryCodesLeft` to a user with a confirmed factor, read with one query per page; the
  per-request user read (`userCols`) is unchanged. Its actions are the existing admin routes of
  ADR 0051: Resync and Reset (`users.resetpassword`, `409 own_account` on yourself). Reset is the
  turn-off: there is no separate admin "turn off".
- **Icon buttons.** Row actions in Users, Roles, Database backups and the SSO providers are
  `ui/IconButton.jsx`: a lucide glyph with its action as aria-label and tooltip. The other
  screens keep their overflow menus for now (TD-287).

## Consequences

- An installation cannot run an older server after migration 0034, as with every migration.
- A deleted user cannot be restored from the UI; an admin creates a new account under another
  name.
- The audit log's actor of a deleted user's old rows still resolves to the kept row.

## Alternatives considered

| Option | Why not |
|---|---|
| Hard delete with `ON DELETE SET NULL` on every foreign key | Needs `NOT NULL` dropped on several history columns and loses who approved or retained a run; audit rows cannot change without breaking the chain |
| Rename the username to free it | The audit log and history show the username; a renamed tombstone would read as a different person |
| A new `users.delete` permission | A seed migration and a role review for one action that already has the disable guards |
