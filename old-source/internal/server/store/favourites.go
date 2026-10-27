// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// MaxFavourites is how many pipelines one user may star (ADR 0026).
const MaxFavourites = 200

// Favourite stars pipeline for user. A pipeline already starred changes nothing. ErrTooMany: the
// user stars MaxFavourites pipelines already.
func Favourite(ctx context.Context, db DB, user, pipeline int64) error {
	return capLock(ctx, db, lockFavouritesClass, user, func(db DB) error {
		var starred, n int
		if err := db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE pipeline_id = $2), count(*) FROM pipeline_favourites
			WHERE user_id = $1`, user, pipeline).Scan(&starred, &n); err != nil {
			return err
		}
		if starred == 0 && n >= MaxFavourites {
			return ErrTooMany
		}
		_, err := db.Exec(ctx, "INSERT INTO pipeline_favourites (user_id, pipeline_id) VALUES ($1, $2) ON CONFLICT DO NOTHING", user, pipeline)
		return err
	})
}

// Unfavourite removes the star of user on pipeline, if any.
func Unfavourite(ctx context.Context, db DB, user, pipeline int64) error {
	_, err := db.Exec(ctx, "DELETE FROM pipeline_favourites WHERE user_id = $1 AND pipeline_id = $2", user, pipeline)
	return err
}

// FavouriteIDs returns the pipelines user stars, as a set.
func FavouriteIDs(ctx context.Context, db DB, user int64) (map[int64]bool, error) {
	rows, err := db.Query(ctx, "SELECT pipeline_id FROM pipeline_favourites WHERE user_id = $1", user)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	out := make(map[int64]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out, err
}
