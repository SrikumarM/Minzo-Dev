-- SPDX-License-Identifier: Apache-2.0
--
-- When a verified webhook delivery last reached the connection, so the Connections screen can warn
-- that a webhook-only connection has never been called (the host may not reach this server).
ALTER TABLE connections ADD COLUMN webhook_last_at timestamptz;
