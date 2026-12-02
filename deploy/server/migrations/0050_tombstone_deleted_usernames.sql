-- SPDX-License-Identifier: Apache-2.0
--
-- Free the usernames of already-deleted users (TD-286, ADR 0052). Until now a delete kept the users
-- row with its plain username, so no new account could take the name back ("username is taken").
-- DeleteUser now removes a user that history does not name, and keeps one it does as a tombstone
-- whose username is suffixed with "#<id>". Apply that same suffix to the rows deleted before this
-- change, so their plain names become free.
--
-- "#" is not a legal username character (A-Z, a-z, 0-9, ., _, -), so a suffixed name can never clash
-- with a live user, and the id keeps every tombstone unique under users_username_key. Rows deleted
-- after this migration are already suffixed, and none carries "#" yet, so this runs once cleanly.
SET LOCAL lock_timeout = '10s';

UPDATE users SET username = username || '#' || id WHERE deleted_at IS NOT NULL;
