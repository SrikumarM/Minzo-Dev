-- SPDX-License-Identifier: Apache-2.0
--
-- Save draft in the pipeline and template editors keeps a user's edits in the server until they are
-- committed, saved as a version or discarded. A draft is its user's own: one per pipeline and one per
-- template library. base is the commit or version the edits started from, so the editor can say when
-- somebody else changed the same file since.

SET LOCAL lock_timeout = '10s';

CREATE TABLE pipeline_drafts (
	user_id     bigint      NOT NULL REFERENCES users ON DELETE CASCADE,
	pipeline_id bigint      NOT NULL REFERENCES pipelines ON DELETE CASCADE,
	branch      text        NOT NULL,
	base        text        NOT NULL,
	yaml        text        NOT NULL,
	saved_at    timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (user_id, pipeline_id)
);
CREATE INDEX pipeline_drafts_pipeline_idx ON pipeline_drafts (pipeline_id);

-- changes is {path: text}, with null for a deleted file, as a saved version takes them.
CREATE TABLE template_drafts (
	user_id    bigint      NOT NULL REFERENCES users ON DELETE CASCADE,
	library_id bigint      NOT NULL REFERENCES template_libraries ON DELETE CASCADE,
	base       text        NOT NULL,
	changes    jsonb       NOT NULL,
	saved_at   timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (user_id, library_id)
);
CREATE INDEX template_drafts_library_idx ON template_drafts (library_id);
