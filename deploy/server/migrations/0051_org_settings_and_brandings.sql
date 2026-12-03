-- SPDX-License-Identifier: Apache-2.0
--
-- The organization tier (rebrand R2–R4): a set of selectable brandings and a one-row settings
-- document that holds the application identity, the appearance and regional defaults with their
-- per-field locks, and which branding is active and which is the default.
--
-- A branding is token data applied at the CSS-variable layer (the app.css custom properties). It
-- stores only the tokens it changes, as overrides merged onto app.css at runtime, so a branding
-- that leaves a token out inherits the shipped value and a token added in a later release needs no
-- backfill. 'Minzo default' is the shipped look, so its override maps are empty.

SET LOCAL lock_timeout = '10s';

CREATE TABLE brandings (
	id                 bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	name               text        NOT NULL CHECK (length(name) BETWEEN 1 AND 60),
	-- the seeded row (Minzo default) cannot be deleted; a custom one can
	is_seeded          boolean     NOT NULL DEFAULT false,
	font               text        NOT NULL DEFAULT 'geist' CHECK (font IN ('geist', 'montserrat', 'system')),
	radius             text        NOT NULL DEFAULT '10px' CHECK (radius ~ '^[0-9]{1,2}px$'),
	-- token overrides only (keys are app.css custom-property names without the leading --)
	light              jsonb       NOT NULL DEFAULT '{}'::jsonb,
	dark               jsonb       NOT NULL DEFAULT '{}'::jsonb,
	created_by_user_id bigint      REFERENCES users (id) ON DELETE SET NULL,
	created_at         timestamptz NOT NULL DEFAULT now(),
	updated_at         timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX brandings_name_key ON brandings (lower(name));

INSERT INTO brandings (name, is_seeded, font, radius, light, dark) VALUES
	('Minzo default', true, 'geist', '10px', '{}'::jsonb, '{}'::jsonb);

-- A one-row table: id is fixed true, so there is exactly one settings document for the install.
CREATE TABLE org_settings (
	id                  boolean     PRIMARY KEY DEFAULT true CHECK (id),
	app_name            text        NOT NULL DEFAULT 'Minzo Dev' CHECK (length(app_name) BETWEEN 1 AND 60),
	-- the logo is stored in the row (served same-origin at GET /api/org/logo), not in object
	-- storage: the bucket is an external host the Content-Security-Policy's img-src does not allow
	logo                bytea,
	logo_type           text        CHECK (logo_type IS NULL OR logo_type IN ('image/png', 'image/jpeg', 'image/webp')),
	-- NULL means "the seeded Minzo default"; deleting the chosen branding sets this null, and the
	-- read path resolves null to Minzo default. (A constant default cannot name a generated id, and
	-- a column default may not be a subquery, so the fallback lives in the query, not the schema.)
	active_branding_id  bigint      REFERENCES brandings (id) ON DELETE SET NULL,
	default_branding_id bigint      REFERENCES brandings (id) ON DELETE SET NULL,
	-- {theme,font,landingPage,timeZone,timeFormat,dateFormat,timestamps}: the org defaults
	defaults            jsonb       NOT NULL DEFAULT '{}'::jsonb,
	-- {timeZone,timeFormat,dateFormat,timestamps,theme,font,landingPage}: true = users cannot override
	locks               jsonb       NOT NULL DEFAULT '{}'::jsonb,
	updated_at          timestamptz NOT NULL DEFAULT now(),
	updated_by_user_id  bigint      REFERENCES users (id) ON DELETE SET NULL
);

INSERT INTO org_settings (id, app_name, active_branding_id, default_branding_id, defaults, locks)
SELECT true, 'Minzo Dev', b.id, b.id,
	'{"theme":"system","font":"org","landingPage":"dashboard","timeZone":"","timeFormat":"auto","dateFormat":"medium","timestamps":"relative"}'::jsonb,
	'{"timeZone":true,"timeFormat":true,"dateFormat":true,"timestamps":true,"theme":false,"font":false,"landingPage":false}'::jsonb
FROM brandings b WHERE lower(b.name) = 'minzo default';
