// SPDX-License-Identifier: Apache-2.0

package store

import "context"

// Role is one seeded role with the permissions it grants.
type Role struct {
	ID          string
	Name        string
	Permissions []string
}

// Matrix returns the seeded roles in a fixed order and the permissions judged on the global role
// only.
func Matrix(ctx context.Context, db DB) (roles []Role, globalOnly []string, err error) {
	rows, err := db.Query(ctx, `SELECT r.id, r.name, coalesce(array_agg(rp.permission_id ORDER BY rp.permission_id)
			FILTER (WHERE rp.permission_id IS NOT NULL), '{}')
		FROM roles r LEFT JOIN role_permissions rp ON rp.role_id = r.id
		GROUP BY r.id, r.name
		ORDER BY array_position(ARRAY['admin', 'release_manager', 'developer', 'viewer'], r.id), r.id`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r Role
		if err := rows.Scan(&r.ID, &r.Name, &r.Permissions); err != nil {
			return nil, nil, err
		}
		roles = append(roles, r)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	err = db.QueryRow(ctx, "SELECT coalesce(array_agg(id ORDER BY id), '{}') FROM permissions WHERE global_only").Scan(&globalOnly)
	return roles, globalOnly, err
}
