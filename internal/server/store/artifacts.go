// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Artifact is an artifact row.
type Artifact struct {
	ID         int64
	RunID      int64
	DispatchID int64
	Name       string
	ObjectKey  string
	SHA256     string
	Size       int64
	Properties json.RawMessage
	CreatedAt  time.Time
	PrunedAt   *time.Time
	Stage      string // the stage of the job that published it; "": none (plan R71)
}

const artifactCols = `id, run_id, dispatch_id, name, object_key, sha256, size, properties, created_at, pruned_at,
	coalesce((SELECT s.name FROM dispatches d JOIN run_jobs j ON j.id = d.job_id JOIN run_stages s ON s.id = j.stage_id
		WHERE d.id = artifacts.dispatch_id), '')`

func scanArtifact(row pgx.Row) (Artifact, error) {
	var a Artifact
	err := row.Scan(&a.ID, &a.RunID, &a.DispatchID, &a.Name, &a.ObjectKey, &a.SHA256, &a.Size, &a.Properties, &a.CreatedAt, &a.PrunedAt, &a.Stage)
	return a, err
}

var (
	// ErrExpired: the upload's deletion mark came due before the commit, so the object may be gone.
	ErrExpired = errors.New("expired")
	// ErrPublished: the run already holds an artifact of that name (R5). It comes as a *Published.
	ErrPublished = errors.New("published")
)

// Published is the refusal of a second publish of a name: CommittedBy is the dispatch that holds it
// and SHA256 the archive it committed.
type Published struct {
	Refusal
	CommittedBy int64
	SHA256      string
}

func published(name string, by int64, sha string) error {
	return &Published{Refusal{Err: ErrPublished, Msg: "artifact '" + name + "' is already published in this run"}, by, sha}
}

// uploadGrace is how long after a URL expires its upload stays in the bucket uncommitted: an hour,
// or the time a slow agent needs to send size at 1 MiB/s, whichever is longer.
func uploadGrace(size int64) time.Duration {
	return protocol.ArtifactURLTTL + max(time.Hour, time.Duration(size>>20)*time.Second)
}

// MarkUpload records that dispatch k starts an upload of artifact name to key, of size bytes: it
// counts the upload and marks key for deletion once the upload may no longer be committed
// (uploadGrace). ErrNotFound: the gate refused k. *Published: the run holds name already. A
// *Refusal with ErrTooLarge: the dispatch started protocol.MaxDispatchUploads uploads, or the run
// holds protocol.MaxRunArtifacts artifacts.
func MarkUpload(ctx context.Context, db DB, k JobKey, name, key string, size int64) error {
	var (
		found, ok   bool
		by          *int64
		sha         *string
		uploads, ar int64
	)
	err := db.QueryRow(ctx, `WITH `+jobGate+`,
		taken AS (SELECT a.dispatch_id, a.sha256 FROM artifacts a, auth WHERE a.run_id = auth.run_id AND lower(a.name) = lower($4)),
		counts AS (SELECT (SELECT upload_count FROM dispatches WHERE id = auth.id) AS uploads,
			(SELECT count(*) FROM artifacts a WHERE a.run_id = auth.run_id) AS arts FROM auth),
		ok AS (SELECT auth.id FROM auth, counts WHERE NOT EXISTS (SELECT 1 FROM taken) AND counts.uploads < $7 AND counts.arts < $8),
		up AS (UPDATE dispatches d SET upload_count = d.upload_count + 1 FROM ok WHERE d.id = ok.id),
		mark AS (INSERT INTO object_deletions (object_key, due_at) SELECT $5, now() + make_interval(secs => $6) FROM ok
			ON CONFLICT (object_key) DO UPDATE SET due_at = greatest(object_deletions.due_at, excluded.due_at))
		SELECT EXISTS (SELECT 1 FROM auth), EXISTS (SELECT 1 FROM ok), (SELECT dispatch_id FROM taken),
			(SELECT sha256 FROM taken), coalesce((SELECT uploads FROM counts), 0), coalesce((SELECT arts FROM counts), 0)`,
		k.Dispatch, k.Agent, k.TokenHash, name, key, uploadGrace(size).Seconds(), protocol.MaxDispatchUploads,
		protocol.MaxRunArtifacts).Scan(&found, &ok, &by, &sha, &uploads, &ar)
	switch {
	case err != nil:
		return badValue(err)
	case !found:
		return ErrNotFound
	case by != nil:
		return published(name, *by, *sha)
	case !ok && uploads >= protocol.MaxDispatchUploads:
		return refuse(ErrTooLarge, "a job may start at most %d artifact uploads", protocol.MaxDispatchUploads)
	case !ok:
		return refuse(ErrTooLarge, "a run may hold at most %d artifacts", protocol.MaxRunArtifacts)
	}
	return nil
}

// NewArtifact is an upload to commit.
type NewArtifact struct {
	Name, ObjectKey, SHA256 string
	Size                    int64
	Properties              json.RawMessage // a JSON object; nil stores {}
}

// CommitArtifact records the upload of dispatch k as an artifact of its run, provided its deletion
// mark is not due yet, and removes the mark (KTD4). It reports false when the same dispatch had
// already committed the same sha256 and size, which changes nothing. ErrNotFound: the gate refused
// k. *Published: another commit holds the name. A *Refusal with ErrExpired: the mark came due or is
// gone, and no artifact holds the name; the key is then marked due now.
func CommitArtifact(ctx context.Context, db DB, k JobKey, a NewArtifact) (bool, error) {
	var found, inserted bool
	err := db.QueryRow(ctx, `WITH `+jobGate+`,
		mark AS (SELECT object_key FROM object_deletions WHERE object_key = $4 AND due_at > now() FOR UPDATE),
		ins AS (INSERT INTO artifacts (run_id, dispatch_id, name, object_key, sha256, size, properties)
			SELECT auth.run_id, auth.id, $5, mark.object_key, $6, $7, coalesce($8::jsonb, '{}') FROM auth, mark
			ON CONFLICT DO NOTHING RETURNING object_key),
		del AS (DELETE FROM object_deletions d USING ins WHERE d.object_key = ins.object_key)
		SELECT EXISTS (SELECT 1 FROM auth), EXISTS (SELECT 1 FROM ins)`,
		k.Dispatch, k.Agent, k.TokenHash, a.ObjectKey, a.Name, a.SHA256, a.Size, a.Properties).Scan(&found, &inserted)
	switch {
	case err != nil:
		return false, badValue(err)
	case !found:
		return false, ErrNotFound
	case inserted:
		return true, nil
	}
	// Nothing inserted: a fresh snapshot tells a repeated commit from a conflict or an expiry.
	held, err := scanArtifact(db.QueryRow(ctx, `SELECT `+artifactCols+` FROM artifacts
		WHERE run_id = (SELECT run_id FROM dispatches WHERE id = $1) AND lower(name) = lower($2)`, k.Dispatch, a.Name))
	switch err = one(err); {
	case err == nil && held.DispatchID == k.Dispatch && held.SHA256 == a.SHA256 && held.Size == a.Size:
		return false, nil
	case err == nil:
		return false, published(held.Name, held.DispatchID, held.SHA256)
	case !errors.Is(err, ErrNotFound):
		return false, err
	}
	if _, err := db.Exec(ctx, `INSERT INTO object_deletions (object_key, due_at) VALUES ($1, now())
		ON CONFLICT (object_key) DO UPDATE SET due_at = least(object_deletions.due_at, now())`, a.ObjectKey); err != nil {
		return false, err
	}
	return false, refuse(ErrExpired, "the upload expired before commit; publish the artifact again")
}

// JobRun returns the run of dispatch k, behind the job gate. ErrNotFound: the gate refused k, or
// the dispatch has no run.
func JobRun(ctx context.Context, db DB, k JobKey) (Run, error) {
	r, err := scanRun(db.QueryRow(ctx, "WITH "+jobGate+" SELECT "+runCols+" WHERE r.id = (SELECT run_id FROM auth)",
		k.Dispatch, k.Agent, k.TokenHash))
	return r, one(err)
}

// RunArtifacts returns the artifacts of run, pruned ones included, by name.
func RunArtifacts(ctx context.Context, db DB, run int64) ([]Artifact, error) {
	rows, err := db.Query(ctx, `SELECT `+artifactCols+` FROM artifacts WHERE run_id = $1 ORDER BY lower(name)`, run)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Artifact, error) { return scanArtifact(row) })
}

// RunArtifact returns the artifact name, in any case, of run. ErrNotFound: none.
func RunArtifact(ctx context.Context, db DB, run int64, name string) (Artifact, error) {
	a, err := scanArtifact(db.QueryRow(ctx, `SELECT `+artifactCols+` FROM artifacts WHERE run_id = $1 AND lower(name) = lower($2)`,
		run, name))
	return a, one(err)
}

// keepSet holds, as id, the newest $2 selectable Succeeded runs of each pipeline (R31).
const keepSet = `keep AS (SELECT id FROM (SELECT r.id, row_number() OVER (PARTITION BY r.pipeline_id ORDER BY r.id DESC) AS n
		FROM runs r WHERE r.result = 'Succeeded' AND ` + selectable + `) k WHERE n <= $2)`

// PruneCandidates returns, in id order, up to limit ids above after of the runs that finished more
// than days ago and hold artifacts not pruned yet, leaving out what a rollback may need (R31): a
// redeploy source, the newest keep selectable Succeeded runs of each pipeline, and a run pinned as
// a pipeline resource by one of those or by a run that is not completed.
func PruneCandidates(ctx context.Context, db DB, days, keep int, after int64, limit int) ([]int64, error) {
	rows, err := db.Query(ctx, `WITH `+keepSet+`,
		guard AS (SELECT id FROM keep UNION SELECT redeploy_of_run_id FROM runs WHERE redeploy_of_run_id IS NOT NULL
			UNION SELECT id FROM runs WHERE status <> 'completed'),
		pinned AS (SELECT (e.value ->> 'run')::bigint AS id FROM runs p JOIN guard g ON g.id = p.id, jsonb_each(p.resources) e
			WHERE jsonb_typeof(e.value -> 'run') = 'number')
		SELECT DISTINCT a.run_id FROM artifacts a JOIN runs r ON r.id = a.run_id
		WHERE a.pruned_at IS NULL AND r.finished_at < now() - make_interval(days => $1) AND a.run_id > $3
			AND NOT EXISTS (SELECT 1 FROM guard WHERE guard.id = a.run_id)
			AND NOT EXISTS (SELECT 1 FROM pinned WHERE pinned.id = a.run_id)
		ORDER BY a.run_id LIMIT $4`, days, keep, after, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// PruneRun prunes the artifacts of run in tx and marks their objects due for deletion now, unless,
// read after the caller's LockRun, run is a redeploy source or a run that is a redeploy source or
// not completed pins it. A redeploy locks its source run too, so none can start from artifacts
// being pruned. It returns the keys it pruned.
func PruneRun(ctx context.Context, tx pgx.Tx, run int64) ([]string, error) {
	var guarded bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM runs WHERE redeploy_of_run_id = $1)
		OR EXISTS (SELECT 1 FROM runs p, jsonb_each(p.resources) e WHERE jsonb_typeof(e.value -> 'run') = 'number'
			AND (e.value ->> 'run')::bigint = $1
			AND (p.status <> 'completed' OR EXISTS (SELECT 1 FROM runs s WHERE s.redeploy_of_run_id = p.id)))`, run).Scan(&guarded)
	if err != nil || guarded {
		return nil, err
	}
	rows, err := tx.Query(ctx, "SELECT admin_prune($1)", run)
	if err != nil {
		return nil, err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(keys) == 0 {
		return keys, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO object_deletions (object_key, due_at) SELECT k, now() FROM unnest($1::text[]) k
		ON CONFLICT (object_key) DO UPDATE SET due_at = least(object_deletions.due_at, now())`, keys)
	return keys, err
}

// sweepAge is how long past due a deletion mark waits for the sweep, so a commit that read the mark
// just before it came due has finished.
const sweepAge = 5 * time.Minute

// DueDeletions returns up to limit keys, above after in key order, whose deletion mark is more than
// sweepAge past due.
func DueDeletions(ctx context.Context, db DB, after string, limit int) ([]string, error) {
	rows, err := db.Query(ctx, `SELECT object_key FROM object_deletions WHERE due_at < now() - make_interval(secs => $1)
		AND object_key > $2 ORDER BY object_key LIMIT $3`, sweepAge.Seconds(), after, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// SweepDeletion deletes the object of key with del and then its mark, in one short transaction
// that holds the mark: a mark another sweep holds, or that is no longer due, is left alone. A key an
// unpruned artifact or a cache entry holds loses its mark but keeps its object (KTD6). When del
// fails the mark stays for the next sweep and the error is returned.
func SweepDeletion(ctx context.Context, pool *pgxpool.Pool, key string, del func(context.Context, string) error) error {
	return InTx(ctx, pool, func(tx pgx.Tx) error {
		var held bool
		err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM artifacts WHERE object_key = $1 AND pruned_at IS NULL)
				OR EXISTS (SELECT 1 FROM cache_entries WHERE object_key = $1)
			FROM object_deletions WHERE object_key = $1 AND due_at < now() - make_interval(secs => $2) FOR UPDATE SKIP LOCKED`,
			key, sweepAge.Seconds()).Scan(&held)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return err
		}
		if !held {
			if err := del(ctx, key); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, "DELETE FROM object_deletions WHERE object_key = $1", key)
		return err
	})
}
