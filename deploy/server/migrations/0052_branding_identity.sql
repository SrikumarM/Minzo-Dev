-- SPDX-License-Identifier: Apache-2.0
--
-- Per-branding application identity. Each branding now carries its own application name and logo, so
-- switching the active branding switches the product name, the browser-tab title and the mark along
-- with the palette. The public identity read path takes the name and logo from the active branding;
-- org_settings.app_name and its logo stay as the pre-branding fallback and are no longer edited from
-- the UI.

SET LOCAL lock_timeout = '10s';

ALTER TABLE brandings
	ADD COLUMN app_name  text  NOT NULL DEFAULT 'Minzo Dev' CHECK (length(app_name) BETWEEN 1 AND 60),
	-- the logo is stored in the row (served same-origin at GET /api/org/brandings/{id}/logo), like the
	-- org logo: the object-storage bucket is a host the Content-Security-Policy's img-src does not allow
	ADD COLUMN logo      bytea,
	ADD COLUMN logo_type text  CHECK (logo_type IS NULL OR logo_type IN ('image/png', 'image/jpeg', 'image/webp'));
