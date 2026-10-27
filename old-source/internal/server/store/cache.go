// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// CacheEntry is a cache_entries row: the archive a PipelineCache@1 step saved under Key in Scope,
// the full branch ref of the saving run (R12, KTD6).
type CacheEntry struct {
	ID         int64
	PipelineID int64
	Scope      string
	Key        string
	ObjectKey  string
	Size       int64
	CreatedAt  time.Time
}

const cacheCols = `id, pipeline_id, scope, key, object_key, size, created_at`

func scanCacheEntry(row pgx.Row) (CacheEntry, error) {
	var e CacheEntry
	err := row.Scan(&e.ID, &e.PipelineID, &e.Scope, &e.Key, &e.ObjectKey, &e.Size, &e.CreatedAt)
	return e, one(err)
}

// FindCache returns the entry of pipeline in scope whose key is key or, with prefix, the newest
// whose key starts with key (R12). ErrNotFound: none.
func FindCache(ctx context.Context, db DB, pipeline int64, scope, key string, prefix bool) (CacheEntry, error) {
	match := `key = $3`
	if prefix {
		// ~>=~ lets the text_pattern_ops index bound the range; starts_with decides.
		match = `key ~>=~ $3 AND starts_with(key, $3) ORDER BY created_at DESC, id DESC LIMIT 1`
	}
	return scanCacheEntry(db.QueryRow(ctx, `SELECT `+cacheCols+` FROM cache_entries WHERE pipeline_id = $1 AND scope = $2 AND `+match,
		pipeline, scope, key))
}

// NewCacheEntry is a cache upload to record.
type NewCacheEntry struct {
	PipelineID int64
	Scope, Key string
	ObjectKey  string
	Size       int64
}

// MarkCacheSave starts the save of e by dispatch k: it reports true when the scope already holds
// e.Key, which the first save keeps (R13), and otherwise marks e.ObjectKey for deletion once the
// upload may no longer be committed, as MarkUpload does. ErrNotFound: the gate refused k.
func MarkCacheSave(ctx context.Context, db DB, k JobKey, e NewCacheEntry) (bool, error) {
	var found, held bool
	err := db.QueryRow(ctx, `WITH `+jobGate+`,
		held AS (SELECT 1 FROM cache_entries WHERE pipeline_id = $4 AND scope = $5 AND key = $6),
		mark AS (INSERT INTO object_deletions (object_key, due_at) SELECT $7, now() + make_interval(secs => $8) FROM auth
			WHERE NOT EXISTS (SELECT 1 FROM held)
			ON CONFLICT (object_key) DO UPDATE SET due_at = greatest(object_deletions.due_at, excluded.due_at))
		SELECT EXISTS (SELECT 1 FROM auth), EXISTS (SELECT 1 FROM held)`,
		k.Dispatch, k.Agent, k.TokenHash, e.PipelineID, e.Scope, e.Key, e.ObjectKey, uploadGrace(e.Size).Seconds()).Scan(&found, &held)
	switch {
	case err != nil:
		return false, badValue(err)
	case !found:
		return false, ErrNotFound
	}
	return held, nil
}

// CommitCache records the upload of dispatch k as entry e, provided its deletion mark is not due
// yet, and removes the mark (KTD6). It reports false when nothing changed: this upload was
// committed already, or another save of the key won, whose object stays marked so the sweep
// deletes it. ErrNotFound: the gate refused k. A *Refusal with ErrExpired: the mark came due or is
// gone; the key is then marked due now.
func CommitCache(ctx context.Context, db DB, k JobKey, e NewCacheEntry) (bool, error) {
	var found, inserted, marked, committed bool
	err := db.QueryRow(ctx, `WITH `+jobGate+`,
		mark AS (SELECT object_key FROM object_deletions WHERE object_key = $4 AND due_at > now() FOR UPDATE),
		ins AS (INSERT INTO cache_entries (pipeline_id, scope, key, object_key, size)
			SELECT $5, $6, $7, mark.object_key, $8 FROM auth, mark ON CONFLICT DO NOTHING RETURNING object_key),
		del AS (DELETE FROM object_deletions d USING ins WHERE d.object_key = ins.object_key)
		SELECT EXISTS (SELECT 1 FROM auth), EXISTS (SELECT 1 FROM ins), EXISTS (SELECT 1 FROM mark),
			EXISTS (SELECT 1 FROM cache_entries WHERE object_key = $4)`,
		k.Dispatch, k.Agent, k.TokenHash, e.ObjectKey, e.PipelineID, e.Scope, e.Key, e.Size).Scan(&found, &inserted, &marked, &committed)
	switch {
	case err != nil:
		return false, badValue(err)
	case !found:
		return false, ErrNotFound
	case inserted:
		return true, nil
	case marked || committed:
		return false, nil
	}
	if _, err := db.Exec(ctx, `INSERT INTO object_deletions (object_key, due_at) VALUES ($1, now())
		ON CONFLICT (object_key) DO UPDATE SET due_at = least(object_deletions.due_at, now())`, e.ObjectKey); err != nil {
		return false, err
	}
	return false, refuse(ErrExpired, "the upload expired before commit; the cache is saved by a later run")
}

// ExpireCache deletes the cache entries saved more than days ago and marks their objects due for
// deletion now, so the sweep deletes them (R14). It returns how many entries it deleted.
func ExpireCache(ctx context.Context, db DB, days int) (int64, error) {
	tag, err := db.Exec(ctx, `WITH gone AS (DELETE FROM cache_entries WHERE created_at < now() - make_interval(days => $1)
		RETURNING object_key)
		INSERT INTO object_deletions (object_key, due_at) SELECT object_key, now() FROM gone
		ON CONFLICT (object_key) DO UPDATE SET due_at = least(object_deletions.due_at, now())`, days)
	return tag.RowsAffected(), err
}
