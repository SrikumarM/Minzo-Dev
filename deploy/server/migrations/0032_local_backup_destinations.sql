-- SPDX-License-Identifier: Apache-2.0
-- Local backup destinations (ADR 0050).
--
-- A destination has a type: s3, every destination so far, or local, a folder named by path under
-- the server's CI_BACKUP_DIR. The S3 columns keep their '' default and are empty for a local
-- destination, so a row's type says which columns it uses. The check of 0029 on the bucket's
-- length (named by PostgreSQL) gives way to one check per type. The table holds a few rows, so
-- the new check's scan takes no time.
-- Forward only: once applied, an older server refuses to start.
ALTER TABLE backup_destinations
	DROP CONSTRAINT backup_destinations_bucket_check,
	ADD COLUMN type text NOT NULL DEFAULT 's3' CHECK (type IN ('s3', 'local')),
	ADD COLUMN path text NOT NULL DEFAULT '',
	ADD CONSTRAINT backup_destinations_type_fields CHECK (
		(type = 's3' AND length(bucket) BETWEEN 3 AND 63 AND path = '')
		OR (type = 'local' AND bucket = '' AND prefix = '' AND region = '' AND endpoint = ''
			AND length(path) BETWEEN 1 AND 200));
