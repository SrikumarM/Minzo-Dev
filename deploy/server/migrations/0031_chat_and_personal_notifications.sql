-- SPDX-License-Identifier: Apache-2.0
-- Chat notification kinds and personal notifications (ADR 0049).
--
-- A webhook channel's format becomes its kind: json is the generic webhook, slack and teams are
-- their own kinds, and discord, googlechat and telegram join them. The URL stays sealed; a
-- Telegram channel's URL is the bot's sendMessage URL, which holds the token, and chat_id says
-- where it posts. The host rules of each kind apply when a URL is set, so a channel converted here
-- keeps its URL whatever its host.
-- The checks of 0024 that tie the kind to the format (named by PostgreSQL) go first.
ALTER TABLE notification_channels DROP CONSTRAINT notification_channels_kind_check,
	DROP CONSTRAINT notification_channels_check;
UPDATE notification_channels SET kind = CASE format WHEN 'json' THEN 'webhook' ELSE format END WHERE kind = 'webhook';
ALTER TABLE notification_channels DROP COLUMN format;
ALTER TABLE notification_channels
	ADD COLUMN chat_id text,
	ADD CHECK (kind IN ('email', 'webhook', 'slack', 'teams', 'discord', 'googlechat', 'telegram')),
	ADD CHECK ((kind <> 'email') = (url_enc IS NOT NULL)),
	ADD CHECK ((kind = 'telegram') = (chat_id IS NOT NULL));

-- A personal channel belongs to a user instead of a project: it gets the events of the runs that
-- user queued. Its one subscription (pipeline_id NULL) holds the events it gets.
ALTER TABLE notification_channels
	ALTER COLUMN project_id DROP NOT NULL,
	ADD COLUMN user_id bigint REFERENCES users ON DELETE CASCADE,
	ADD CHECK ((project_id IS NULL) <> (user_id IS NULL));
CREATE UNIQUE INDEX notification_channels_user_name_key ON notification_channels (user_id, lower(name)) WHERE user_id IS NOT NULL;
CREATE INDEX notification_channels_user_idx ON notification_channels (user_id) WHERE user_id IS NOT NULL;

-- The saved choices of My account > Preferences (0028) become a personal email channel, and leave
-- the preferences document.
WITH p AS (
	SELECT user_id, data->>'notifyEmail' AS email,
		array_remove(ARRAY[CASE WHEN (data->>'notifyRunFailed')::boolean THEN 'run.failed' END,
			CASE WHEN (data->>'notifyRunSucceeded')::boolean THEN 'run.succeeded' END], NULL) AS events
	FROM user_preferences WHERE coalesce(data->>'notifyEmail', '') <> ''
), c AS (
	INSERT INTO notification_channels (user_id, name, kind, recipients, created_by_user_id)
	SELECT user_id, 'Email', 'email', ARRAY[email], user_id FROM p WHERE cardinality(events) > 0
	RETURNING id, user_id
)
INSERT INTO notification_subscriptions (channel_id, events) SELECT c.id, p.events FROM c JOIN p USING (user_id);
UPDATE user_preferences SET data = data - 'notifyRunFailed' - 'notifyRunSucceeded' - 'notifyEmail';
