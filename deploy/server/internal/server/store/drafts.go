// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"
)

// PipelineDraft is a user's uncommitted text of a pipeline's YAML file. Base is the commit the edits
// started from.
type PipelineDraft struct {
	Branch, Base, YAML string
	SavedAt            time.Time
}

// SavePipelineDraft keeps d as user's draft of pipeline, replacing an earlier one, and returns when.
func SavePipelineDraft(ctx context.Context, db DB, user, pipeline int64, d PipelineDraft) (at time.Time, err error) {
	err = db.QueryRow(ctx, `INSERT INTO pipeline_drafts (user_id, pipeline_id, branch, base, yaml) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (user_id, pipeline_id) DO UPDATE SET branch = excluded.branch, base = excluded.base, yaml = excluded.yaml, saved_at = now()
		RETURNING saved_at`, user, pipeline, d.Branch, d.Base, d.YAML).Scan(&at)
	return at, err
}

// PipelineDraftOf returns user's draft of pipeline, or ErrNotFound.
func PipelineDraftOf(ctx context.Context, db DB, user, pipeline int64) (d PipelineDraft, err error) {
	err = db.QueryRow(ctx, "SELECT branch, base, yaml, saved_at FROM pipeline_drafts WHERE user_id = $1 AND pipeline_id = $2", user, pipeline).
		Scan(&d.Branch, &d.Base, &d.YAML, &d.SavedAt)
	return d, one(err)
}

// DeletePipelineDraft removes user's draft of pipeline, if any.
func DeletePipelineDraft(ctx context.Context, db DB, user, pipeline int64) error {
	_, err := db.Exec(ctx, "DELETE FROM pipeline_drafts WHERE user_id = $1 AND pipeline_id = $2", user, pipeline)
	return err
}

// TemplateDraft is a user's unsaved changes to a template library: the text of each new or changed
// file, nil for a deleted one. Base is the version id they started from, "" for a library without
// versions.
type TemplateDraft struct {
	Base    string
	Changes map[string]*string
	SavedAt time.Time
}

// SaveTemplateDraft keeps d as user's draft of library, replacing an earlier one, and returns when.
func SaveTemplateDraft(ctx context.Context, db DB, user, library int64, d TemplateDraft) (at time.Time, err error) {
	err = db.QueryRow(ctx, `INSERT INTO template_drafts (user_id, library_id, base, changes) VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id, library_id) DO UPDATE SET base = excluded.base, changes = excluded.changes, saved_at = now()
		RETURNING saved_at`, user, library, d.Base, d.Changes).Scan(&at)
	return at, err
}

// TemplateDraftOf returns user's draft of library, or ErrNotFound.
func TemplateDraftOf(ctx context.Context, db DB, user, library int64) (d TemplateDraft, err error) {
	err = db.QueryRow(ctx, "SELECT base, changes, saved_at FROM template_drafts WHERE user_id = $1 AND library_id = $2", user, library).
		Scan(&d.Base, &d.Changes, &d.SavedAt)
	return d, one(err)
}

// DeleteTemplateDraft removes user's draft of library, if any.
func DeleteTemplateDraft(ctx context.Context, db DB, user, library int64) error {
	_, err := db.Exec(ctx, "DELETE FROM template_drafts WHERE user_id = $1 AND library_id = $2", user, library)
	return err
}
