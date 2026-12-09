// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Branding is one named look: a font, a corner radius and the light and dark token overrides it
// writes onto the shipped app.css variables (rebrand R4). The seeded rows cannot be deleted.
type Branding struct {
	ID       int64           `json:"id,string"`
	Name     string          `json:"name"`
	AppName  string          `json:"appName"`
	IsSeeded bool            `json:"isSeeded"`
	HasLogo  bool            `json:"hasLogo"`
	Font     string          `json:"font"`
	Radius   string          `json:"radius"`
	Light    json.RawMessage `json:"light"`
	Dark     json.RawMessage `json:"dark"`
}

// OrgSettings is the one-row organization document (rebrand R2–R4): the application identity, the
// appearance and regional defaults with their per-field locks, and the active and default branding.
type OrgSettings struct {
	AppName           string          `json:"appName"`
	HasLogo           bool            `json:"hasLogo"`
	LogoType          string          `json:"logoType,omitempty"`
	ActiveBrandingID  int64           `json:"activeBrandingId,string"`
	DefaultBrandingID int64           `json:"defaultBrandingId,string"`
	Defaults          json.RawMessage `json:"defaults"`
	Locks             json.RawMessage `json:"locks"`
}

func isUnique(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}

// ListBrandings returns every branding, the seeded ones first, then by name.
func ListBrandings(ctx context.Context, db DB) ([]Branding, error) {
	rows, err := db.Query(ctx, `SELECT id, name, app_name, is_seeded, logo IS NOT NULL, font, radius, light, dark FROM brandings
		ORDER BY is_seeded DESC, lower(name)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Branding{}
	for rows.Next() {
		var b Branding
		if err := rows.Scan(&b.ID, &b.Name, &b.AppName, &b.IsSeeded, &b.HasLogo, &b.Font, &b.Radius, &b.Light, &b.Dark); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// GetBranding returns one branding, ErrNotFound if it does not exist.
func GetBranding(ctx context.Context, db DB, id int64) (Branding, error) {
	var b Branding
	err := db.QueryRow(ctx, `SELECT id, name, app_name, is_seeded, logo IS NOT NULL, font, radius, light, dark FROM brandings WHERE id = $1`, id).
		Scan(&b.ID, &b.Name, &b.AppName, &b.IsSeeded, &b.HasLogo, &b.Font, &b.Radius, &b.Light, &b.Dark)
	if errors.Is(err, pgx.ErrNoRows) {
		return b, ErrNotFound
	}
	return b, err
}

// CreateBranding inserts a custom branding and returns its id. A name taken in any case is ErrConflict.
func CreateBranding(ctx context.Context, db DB, b Branding, byUser int64) (int64, error) {
	var id int64
	err := db.QueryRow(ctx, `INSERT INTO brandings (name, app_name, font, radius, light, dark, created_by_user_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`, b.Name, b.AppName, b.Font, b.Radius, b.Light, b.Dark, byUser).Scan(&id)
	if isUnique(err) {
		return 0, ErrConflict
	}
	return id, err
}

// UpdateBranding changes a branding's name, font, radius and token maps. Seeded rows may be edited
// (their palettes are not frozen), but the name stays unique.
func UpdateBranding(ctx context.Context, db DB, b Branding) error {
	tag, err := db.Exec(ctx, `UPDATE brandings SET name = $2, app_name = $3, font = $4, radius = $5, light = $6, dark = $7, updated_at = now()
		WHERE id = $1`, b.ID, b.Name, b.AppName, b.Font, b.Radius, b.Light, b.Dark)
	if isUnique(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteBranding removes a custom branding. A seeded row is ErrConflict; a row still set as the
// active or default branding falls back to Minzo default through the column's ON DELETE SET DEFAULT.
func DeleteBranding(ctx context.Context, db DB, id int64) error {
	tag, err := db.Exec(ctx, `DELETE FROM brandings WHERE id = $1 AND NOT is_seeded`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		// either it does not exist, or it is seeded
		var seeded bool
		if e := db.QueryRow(ctx, `SELECT is_seeded FROM brandings WHERE id = $1`, id).Scan(&seeded); errors.Is(e, pgx.ErrNoRows) {
			return ErrNotFound
		} else if e != nil {
			return e
		}
		return ErrConflict
	}
	return nil
}

// BrandingLogo returns one branding's logo bytes and media type, both empty when none is set;
// ErrNotFound when the branding does not exist.
func BrandingLogo(ctx context.Context, db DB, id int64) ([]byte, string, error) {
	var data []byte
	var typ *string
	err := db.QueryRow(ctx, `SELECT logo, logo_type FROM brandings WHERE id = $1`, id).Scan(&data, &typ)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	if typ == nil {
		return nil, "", err
	}
	return data, *typ, err
}

// SetBrandingLogo stores a branding's logo bytes and media type, or clears both when data is nil.
// ErrNotFound when the branding does not exist.
func SetBrandingLogo(ctx context.Context, db DB, id int64, data []byte, typ string) error {
	var t *string
	var d []byte
	if data != nil {
		t, d = &typ, data
	}
	tag, err := db.Exec(ctx, `UPDATE brandings SET logo = $2, logo_type = $3, updated_at = now() WHERE id = $1`, id, d, t)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// GetOrgSettings returns the single settings row.
func GetOrgSettings(ctx context.Context, db DB) (OrgSettings, error) {
	var s OrgSettings
	var logoType *string
	// A null active/default branding (its row was deleted) resolves to the seeded Minzo default.
	err := db.QueryRow(ctx, `SELECT app_name, logo IS NOT NULL, logo_type,
		COALESCE(active_branding_id, (SELECT id FROM brandings WHERE is_seeded AND lower(name) = 'minzo default')),
		COALESCE(default_branding_id, (SELECT id FROM brandings WHERE is_seeded AND lower(name) = 'minzo default')),
		defaults, locks FROM org_settings WHERE id`).
		Scan(&s.AppName, &s.HasLogo, &logoType, &s.ActiveBrandingID, &s.DefaultBrandingID, &s.Defaults, &s.Locks)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, ErrNotFound
	}
	if logoType != nil {
		s.LogoType = *logoType
	}
	return s, err
}

// UpdateOrgSettings replaces the identity, defaults, locks and branding selection. It does not
// touch the logo; SetLogo does that.
func UpdateOrgSettings(ctx context.Context, db DB, s OrgSettings, byUser int64) error {
	tag, err := db.Exec(ctx, `UPDATE org_settings SET app_name = $1, active_branding_id = $2, default_branding_id = $3,
		defaults = $4, locks = $5, updated_at = now(), updated_by_user_id = $6 WHERE id`,
		s.AppName, s.ActiveBrandingID, s.DefaultBrandingID, s.Defaults, s.Locks, byUser)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// MCPEnabled reports whether POST /api/mcp is served (migration 0063). It is read on every MCP
// call, so a change in Organization preferences applies at once on every replica.
func MCPEnabled(ctx context.Context, db DB) (bool, error) {
	var on bool
	err := db.QueryRow(ctx, `SELECT mcp_enabled FROM org_settings WHERE id`).Scan(&on)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrNotFound
	}
	return on, err
}

// SetMCPEnabled turns the MCP endpoint on or off. byUser 0 is the server itself (the one-time
// MZ_MCP_ENABLED import).
func SetMCPEnabled(ctx context.Context, db DB, on bool, byUser int64) error {
	tag, err := db.Exec(ctx, `UPDATE org_settings SET mcp_enabled = $1, updated_at = now(), updated_by_user_id = NULLIF($2, 0) WHERE id`, on, byUser)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SetActiveBranding points the active branding at id, re-skinning every screen; SetDefaultBranding
// sets the organization default. Each is a narrow write of the one column (rebrand), so a holder of
// branding.manage can apply a branding without touching the appearance and regional defaults. col is
// a fixed literal, never caller input.
func SetActiveBranding(ctx context.Context, db DB, id, byUser int64) error {
	return setBranding(ctx, db, "active_branding_id", id, byUser)
}

func SetDefaultBranding(ctx context.Context, db DB, id, byUser int64) error {
	return setBranding(ctx, db, "default_branding_id", id, byUser)
}

func setBranding(ctx context.Context, db DB, col string, id, byUser int64) error {
	tag, err := db.Exec(ctx, `UPDATE org_settings SET `+col+` = $1, updated_at = now(), updated_by_user_id = $2 WHERE id`, id, byUser)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// Logo returns the stored logo bytes and its media type, both empty when none is set.
func Logo(ctx context.Context, db DB) ([]byte, string, error) {
	var data []byte
	var typ *string
	err := db.QueryRow(ctx, `SELECT logo, logo_type FROM org_settings WHERE id`).Scan(&data, &typ)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	if typ == nil {
		return nil, "", err
	}
	return data, *typ, err
}

// SetLogo stores the logo bytes and media type, or clears both when data is nil.
func SetLogo(ctx context.Context, db DB, data []byte, typ string, byUser int64) error {
	var t *string
	var d []byte
	if data != nil {
		t, d = &typ, data
	}
	_, err := db.Exec(ctx, `UPDATE org_settings SET logo = $1, logo_type = $2, updated_at = now(), updated_by_user_id = $3 WHERE id`, d, t, byUser)
	return err
}
