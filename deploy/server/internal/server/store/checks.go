// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
)

// Check is one stored check of an environment. Config is the normalized config internal/server/checks
// wrote.
type Check struct {
	ID      int64           `json:"id"`
	Ordinal int             `json:"ordinal"`
	Kind    string          `json:"kind"`
	Config  json.RawMessage `json:"config"`
}

// checksJSON aggregates the checks of environment e in ordinal order, as JSON a []Check scans.
const checksJSON = `coalesce((SELECT json_agg(json_build_object('id', c.id, 'ordinal', c.ordinal, 'kind', c.kind,
	'config', c.config) ORDER BY c.ordinal) FROM environment_checks c WHERE c.environment_id = e.id), '[]')`

// fileChecksJSON is checksJSON over the checks of secure file f.
const fileChecksJSON = `coalesce((SELECT json_agg(json_build_object('id', c.id, 'ordinal', c.ordinal, 'kind', c.kind,
	'config', c.config) ORDER BY c.ordinal) FROM secure_file_checks c WHERE c.secure_file_id = f.id), '[]')`

// checkOwner names the table of a kind of object with checks, its alias in checksJSON or
// fileChecksJSON, its checks table and the column that points to it.
type checkOwner struct{ table, alias, agg, checks, key string }

var (
	environmentChecks = checkOwner{"environments", "e", checksJSON, "environment_checks", "environment_id"}
	secureFileChecks  = checkOwner{"secure_files", "f", fileChecksJSON, "secure_file_checks", "secure_file_id"}
)

func (o checkOwner) list(ctx context.Context, db DB, id int64) ([]Check, error) {
	var cs []Check
	err := db.QueryRow(ctx, "SELECT "+o.agg+" FROM "+o.table+" "+o.alias+" WHERE "+o.alias+".id = $1", id).Scan(&cs)
	return cs, one(err)
}

// replace replaces the checks of object id with kinds and their configs, in order from ordinal 1,
// under the object row's lock, and returns the old and the new list. ErrNotFound: no object id.
func (o checkOwner) replace(ctx context.Context, tx pgx.Tx, id int64, kinds, configs []string) (old, stored []Check, err error) {
	if err = tx.QueryRow(ctx, "SELECT 1 FROM "+o.table+" WHERE id = $1 FOR UPDATE", id).Scan(new(int)); err != nil {
		return nil, nil, one(err)
	}
	if old, err = o.list(ctx, tx, id); err != nil {
		return nil, nil, err
	}
	if _, err = tx.Exec(ctx, "DELETE FROM "+o.checks+" WHERE "+o.key+" = $1", id); err != nil {
		return nil, nil, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO `+o.checks+` (`+o.key+`, ordinal, kind, config)
		SELECT $1, o, k, c::jsonb FROM unnest($2::text[], $3::text[]) WITH ORDINALITY AS t(k, c, o)`, id, kinds, configs); err != nil {
		return nil, nil, err
	}
	stored, err = o.list(ctx, tx, id)
	return old, stored, err
}

// ChecksOfEnvironment returns the checks of environment env in order.
func ChecksOfEnvironment(ctx context.Context, db DB, env int64) ([]Check, error) {
	return environmentChecks.list(ctx, db, env)
}

// ReplaceChecks replaces the checks of environment env with kinds and their configs, in order
// from ordinal 1, under the environment row's lock, and returns the old and the new list.
// ErrNotFound: no environment env.
func ReplaceChecks(ctx context.Context, tx pgx.Tx, env int64, kinds, configs []string) (old, stored []Check, err error) {
	return environmentChecks.replace(ctx, tx, env, kinds, configs)
}

// ChecksOfSecureFile returns the checks of secure file id in order.
func ChecksOfSecureFile(ctx context.Context, db DB, id int64) ([]Check, error) {
	return secureFileChecks.list(ctx, db, id)
}

// ReplaceSecureFileChecks is ReplaceChecks for secure file id.
func ReplaceSecureFileChecks(ctx context.Context, tx pgx.Tx, id int64, kinds, configs []string) (old, stored []Check, err error) {
	return secureFileChecks.replace(ctx, tx, id, kinds, configs)
}

// EnvironmentChecks is an environment with its checks in order.
type EnvironmentChecks struct {
	ID     int64
	Name   string
	Checks []Check
}

// ChecksOf returns the environments named names in project, in the order of names, each with its
// current checks, also when it has none. A name with no environment is left out.
func ChecksOf(ctx context.Context, db DB, project string, names []string) ([]EnvironmentChecks, error) {
	rows, err := db.Query(ctx, `SELECT e.id, e.name, `+checksJSON+`
		FROM unnest($2::text[]) WITH ORDINALITY AS n(name, o)
		JOIN environments e ON e.name = n.name JOIN projects p ON p.id = e.project_id AND p.name = $1
		ORDER BY n.o`, project, names)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (EnvironmentChecks, error) {
		var e EnvironmentChecks
		err := row.Scan(&e.ID, &e.Name, &e.Checks)
		return e, err
	})
}
