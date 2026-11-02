# ADR 0045: A user's preferences are one server-held document

> Status: Accepted 2026-11-02.

Theme, time display, log view and landing page were fixed by the browser or kept in browser
storage per device. A user on a VDI whose Windows reports "reduce motion" could not get the
running spinner back, and changing browser or machine lost every choice.

**Decision.** One row per user in `user_preferences` (migration `0028`): `user_id` and a `data`
jsonb document, `ON DELETE CASCADE` with the user. `GET /api/me/preferences` returns the stored
document over the defaults; `PUT` replaces it after the server validates every field (enums, the
page sizes 25/50/100, a zone-name shape, an email address). The routes live under `/api/me` and take
no user id, so a caller can only reach their own row, and a PUT is audited as
`user.preferences_update`. No permission is needed beyond being signed in.

**Applying them.** The SPA reads the document with the rest of the session at start
(`session.prefs`). `theme` and `motion` become `data-theme` and `data-motion` on the root element,
which the tokens and the reduced-motion rules in `app.css` key on; `Time`, the log clock, the log
view's initial wrap, timestamps and font size, the run lists' page size, the sidebar's starting
state and the post-sign-in landing page read the same object. A copy in browser storage is applied
before the first paint so the page does not flash the wrong theme; the server's document wins once
it loads.

**Why a document and not columns.** The settings are read and written together, none is queried in
SQL, and a new one needs no migration. The cost is that the database does not constrain the values;
the API does, and a stored value an older server wrote that is no longer valid falls back to its
default when the client reads it.

**Alternatives.** Browser storage only: rejected, it is per device and lost with the profile.
Columns on `users`: rejected, every new preference would be a migration of the hottest table. A
`key/value` table: rejected, it lets a client write keys the server does not know.

**Not done.** `notifyRunFailed`, `notifyRunSucceeded` and `notifyEmail` are stored but nothing sends
to a user: notifications are project channels ([ADR 0036](0036-notifications.md)). TD-271.
