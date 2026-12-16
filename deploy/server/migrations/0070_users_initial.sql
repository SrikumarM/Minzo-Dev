-- SPDX-License-Identifier: Apache-2.0
--
-- initial marks the account the installation started with, made by the first-run setup or by
-- bootstrap-admin. It cannot disable or delete itself; another global Admin can. On an existing
-- installation that is the first account ever made, while it is still there.

SET LOCAL lock_timeout = '10s';

ALTER TABLE users ADD COLUMN initial boolean NOT NULL DEFAULT false;
UPDATE users SET initial = true WHERE id = (SELECT min(id) FROM users);
CREATE UNIQUE INDEX users_initial_idx ON users (initial) WHERE initial;
