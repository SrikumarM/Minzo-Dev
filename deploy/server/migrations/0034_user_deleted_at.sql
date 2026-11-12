-- SPDX-License-Identifier: Apache-2.0
-- Deleted users (ADR 0052). A delete keeps the users row, so the runs, approvals, leases and audit
-- rows that name the user keep their foreign keys and their history; it marks the row with
-- deleted_at, disables it, clears its email and password, and deletes its roles and credentials.
-- ADD COLUMN of a nullable column without a default changes only the catalogue: no rewrite, and
-- the ACCESS EXCLUSIVE lock lasts milliseconds.
-- Forward only: once applied, an older server refuses to start.
ALTER TABLE users ADD COLUMN deleted_at timestamptz;
