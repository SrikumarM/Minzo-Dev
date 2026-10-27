// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// Project, pool and environment names are stored as typed and are unique and found without case
// (ADR 0025). The functions below resolve a name typed in any case to its stored spelling once,
// at the edge of the server, so the rest of the code can keep comparing names exactly. Each
// returns the name as it came when no such object exists, so the caller's usual refusal follows.

// spelling returns the one text the query finds, or name when it finds no row.
func spelling(ctx context.Context, db DB, name, query string, args ...any) (string, error) {
	var stored string
	err := db.QueryRow(ctx, query, args...).Scan(&stored)
	if errors.Is(err, pgx.ErrNoRows) {
		return name, nil
	}
	return stored, err
}

// ProjectName returns the stored spelling of project name.
func ProjectName(ctx context.Context, db DB, name string) (string, error) {
	return spelling(ctx, db, name, "SELECT name FROM projects WHERE lower(name) = lower($1)", name)
}

// PoolName returns the stored spelling of pool name.
func PoolName(ctx context.Context, db DB, name string) (string, error) {
	return spelling(ctx, db, name, "SELECT name FROM pools WHERE lower(name) = lower($1)", name)
}

// EnvironmentName returns the stored spelling of environment name in project, which is already in
// its stored spelling.
func EnvironmentName(ctx context.Context, db DB, project, name string) (string, error) {
	return spelling(ctx, db, name, `SELECT e.name FROM environments e JOIN projects p ON p.id = e.project_id
		WHERE p.name = $1 AND lower(e.name) = lower($2)`, project, name)
}

// CanonicalTargets returns pools and environments (project/environment) with each existing one in
// its stored spelling and the others as typed.
func CanonicalTargets(ctx context.Context, db DB, pools, environments []string) (outPools, outEnvs []string, err error) {
	err = db.QueryRow(ctx, `SELECT
		coalesce((SELECT array_agg(coalesce((SELECT p.name FROM pools p WHERE lower(p.name) = lower(n)), n) ORDER BY i)
			FROM unnest($1::text[]) WITH ORDINALITY AS x(n, i)), '{}'),
		coalesce((SELECT array_agg(coalesce((SELECT p.name || '/' || e.name FROM environments e JOIN projects p ON p.id = e.project_id
				WHERE lower(p.name || '/' || e.name) = lower(n)), n) ORDER BY i)
			FROM unnest($2::text[]) WITH ORDINALITY AS x(n, i)), '{}')`, pools, environments).Scan(&outPools, &outEnvs)
	return outPools, outEnvs, err
}
