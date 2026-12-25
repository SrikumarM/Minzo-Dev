-- SPDX-License-Identifier: Apache-2.0
--
-- A change that waits for approval keeps the Content-Type of its call, so a file upload, such as a
-- new content for a secure file, can be made again on the last approval. Old rows hold JSON, which
-- needs no header: the empty default fits them.
SET LOCAL lock_timeout = '10s';
ALTER TABLE approval_requests ADD COLUMN content_type text NOT NULL DEFAULT '';
