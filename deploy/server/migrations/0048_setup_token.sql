-- SPDX-License-Identifier: Apache-2.0
--
-- The first-run setup token (ADR 0062): the one credential that turns a brand-new install into its
-- first global Admin through /signup, so nobody needs a shell on the server host. Only the hash is
-- stored, as for every other credential the server issues.

CREATE TABLE setup_token (
	id          bigint      PRIMARY KEY GENERATED ALWAYS AS IDENTITY,
	token_hash  bytea       NOT NULL,
	created_at  timestamptz NOT NULL DEFAULT now(),
	expires_at  timestamptz NOT NULL,
	used_at     timestamptz
);

-- No unique constraint on token_hash: the rows are history, and minting already serializes on the
-- bootstrap advisory lock. A reader takes the newest row that is neither used nor expired.
--
-- The table stays after the install is claimed, holding the used row: it is the record of how the
-- first administrator was made, next to that claim's auth.setup_admin audit row.
