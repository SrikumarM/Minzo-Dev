// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// MaxPinsPerPipeline is how many pins the runs of one pipeline may hold at once (ADR 0026).
const MaxPinsPerPipeline = 100

// ErrTooMany: a pipeline holds MaxPinsPerPipeline pins, or a user holds the most favourites.
var ErrTooMany = errors.New("too many")

// Lease kinds. A pin is stored in run_leases; the others are derived by derivedLeases.
const (
	LeasePin             = "pin"
	LeaseRecent          = "recent"
	LeaseEnvironment     = "environment"
	LeaseEnvironmentKeep = "environment_keep"
	LeaseRedeploySource  = "redeploy_source"
)

// derivedLeases is the one definition of why a run keeps its artifacts and logs besides a pin,
// shared by the pruner (PruneCandidates) and the leases screen (RunLeases), so the screen cannot
// disagree with the pruner. It returns the CTEs `guard` (the runs whose resource pins count) and
// `held` (run_id, kind, by_run_id, ref), to follow WITH, using $2 as the number of newest
// successful runs a pipeline keeps. one is "" for every run, or an SQL expression naming one run
// id, which narrows each CTE to what can hold that run.
//
//   - recent: the newest $2 selectable Succeeded runs of the pipeline (R31).
//   - environment: ref is the environment; the newest run of its pipeline whose started deployment
//     jobs to it all passed (rank 1, the current deployment), and for each environment resource, or
//     each agent of one that is a pool, the run of its newest passed lifecycle dispatch.
//   - environment_keep: ranks 2..N of the same ranking, the extra releases ADR 0061 keeps. n is the
//     effective N per (pipeline, environment): environments.keep_releases, else keep_prod_releases
//     at the project then the global level when the environment is production, else 1. Rank 1 is
//     always included (as environment), so N=1 (the default) yields no environment_keep rows and
//     the pre-ADR behaviour is unchanged; N=0 still keeps the current deployment.
//   - redeploy_source: by_run_id is the redeploy run.
//   - pinned_resource: by_run_id is the kept, redeploy-source or unfinished run that pins it as a
//     pipeline resource.
//
// held has a fifth column n: the effective N on an environment_keep row, NULL otherwise.
func derivedLeases(one string) string {
	pipeline, after := "", ""
	eq := func(string) string { return "true" }
	if one != "" {
		pipeline = ` AND r.pipeline_id = (SELECT pipeline_id FROM runs WHERE id = ` + one + `)`
		eq = func(col string) string { return col + ` = ` + one }
		after = ` AND p.id > ` + one // a run only pins an earlier run
	}
	return `keep AS (SELECT id FROM (SELECT r.id, row_number() OVER (PARTITION BY r.pipeline_id ORDER BY r.id DESC) AS n
			FROM runs r WHERE r.result = 'Succeeded' AND ` + selectable + pipeline + `) k WHERE n <= $2),
		guard AS (SELECT id FROM keep UNION SELECT redeploy_of_run_id FROM runs WHERE redeploy_of_run_id IS NOT NULL
			UNION SELECT id FROM runs WHERE status <> 'completed'),
		env_rel AS (
			SELECT ok.run_id, ok.env,
				row_number() OVER (PARTITION BY ok.pipeline_id, ok.env ORDER BY ok.run_id DESC) AS rn,
				coalesce(en.keep_releases, CASE WHEN en.production THEN coalesce(jp.keep_prod_releases, gp.keep_prod_releases) END, 1) AS keep_n
			FROM (
				SELECT j.run_id, r.pipeline_id, j.environment AS env FROM run_jobs j JOIN runs r ON r.id = j.run_id
				WHERE j.kind = 'deployment' AND j.started_at IS NOT NULL AND j.superseded_at IS NULL` + pipeline + `
				GROUP BY j.run_id, r.pipeline_id, j.environment
				HAVING bool_and(coalesce(j.result IN ('Succeeded', 'SucceededWithIssues'), false))) ok
			JOIN pipelines pl ON pl.id = ok.pipeline_id
			LEFT JOIN environments en ON en.project_id = pl.project_id AND en.name = ok.env
			LEFT JOIN retention_policies jp ON jp.project_id = pl.project_id
			LEFT JOIN retention_policies gp ON gp.project_id IS NULL AND gp.pipeline_id IS NULL),
		held AS (
			SELECT id AS run_id, 'recent' AS kind, NULL::bigint AS by_run_id, NULL::text AS ref, NULL::bigint AS n FROM keep WHERE ` + eq("id") + `
			UNION ALL SELECT redeploy_of_run_id, 'redeploy_source', id, NULL, NULL FROM runs
				WHERE redeploy_of_run_id IS NOT NULL AND ` + eq("redeploy_of_run_id") + `
			UNION ALL SELECT (e.value ->> 'run')::bigint, 'pinned_resource', p.id, NULL, NULL
				FROM runs p JOIN guard g ON g.id = p.id, jsonb_each(p.resources) e
				WHERE jsonb_typeof(e.value -> 'run') = 'number' AND ` + eq("(e.value ->> 'run')::bigint") + after + `
			UNION ALL SELECT run_id, CASE WHEN rn = 1 THEN 'environment' ELSE 'environment_keep' END, NULL, env, keep_n
				FROM env_rel WHERE (rn = 1 OR rn <= keep_n) AND ` + eq("run_id") + `
			UNION ALL SELECT DISTINCT l.run_id, 'environment', NULL::bigint, en.name, NULL::bigint FROM environment_resources er
				JOIN environments en ON en.id = er.environment_id
				-- each agent of a pool resource is a target of its own (ADR 0067)
				LEFT JOIN agents ag ON ag.pool_id = er.pool_id,
				LATERAL (SELECT d.run_id FROM dispatches d WHERE d.environment_resource_id = er.id AND d.hook = 'lifecycle'
					AND (er.pool_id IS NULL OR d.target_name = ag.name)
					AND d.result IN ('Succeeded', 'SucceededWithIssues') AND d.run_id IS NOT NULL ORDER BY d.id DESC LIMIT 1) l
				WHERE ` + eq("l.run_id") + `)`
}

// Lease is one reason a run keeps its artifacts and logs.
type Lease struct {
	ID        *int64 // the pin's id; nil for a derived lease
	Kind      string
	ByRunID   int64      // redeploy_source and pinned_resource: the run that holds it
	ByNumber  int64      // that run's number in its pipeline
	Ref       string     // environment and environment_keep: its name
	CreatedAt *time.Time // a pin's
	UserID    int64      // a pin's creator
	User      string     // that user's display name, else username
	Note      string
	Keep      int64 // environment_keep: the effective N kept for the environment (ADR 0061); 0 otherwise
}

const pinCols = `SELECT l.id, 'pin', 0, 0, '', l.created_at, l.created_by_user_id,
	coalesce(nullif(u.display_name, ''), u.username), l.note, 0 FROM run_leases l JOIN users u ON u.id = l.created_by_user_id`

func scanLease(row pgx.CollectableRow) (Lease, error) {
	var l Lease
	err := row.Scan(&l.ID, &l.Kind, &l.ByRunID, &l.ByNumber, &l.Ref, &l.CreatedAt, &l.UserID, &l.User, &l.Note, &l.Keep)
	return l, err
}

// RunLeases returns the leases of run id: its pins in id order, then its derived leases, with
// keep as the number of newest successful runs a pipeline keeps.
func RunLeases(ctx context.Context, db DB, id int64, keep int) ([]Lease, error) {
	rows, err := db.Query(ctx, pinCols+" WHERE l.run_id = $1 ORDER BY l.id", id)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, scanLease)
	if err != nil {
		return nil, err
	}
	rows, err = db.Query(ctx, `WITH `+derivedLeases("$1::bigint")+`
		SELECT NULL::bigint, h.kind, coalesce(h.by_run_id, 0), coalesce(b.number, 0), coalesce(h.ref, ''),
			NULL::timestamptz, 0::bigint, '', '', coalesce(h.n, 0)
		FROM held h LEFT JOIN runs b ON b.id = h.by_run_id WHERE h.run_id = $1
		ORDER BY array_position(ARRAY['environment', 'environment_keep', 'redeploy_source', 'pinned_resource', 'recent'], h.kind), h.by_run_id, h.ref`,
		id, keep)
	if err != nil {
		return nil, err
	}
	derived, err := pgx.CollectRows(rows, scanLease)
	return append(out, derived...), err
}

// PinRun gives user a pin on run, with note, and reports whether the pin is new: a repeat returns
// the user's existing pin. ErrNotFound: no such run. ErrConflict: the run is not completed.
// ErrTooMany: the run's pipeline holds MaxPinsPerPipeline pins. Take LockRun first; the count and
// the insert run under an advisory lock of the pipeline, so pins of different runs cannot pass the cap together.
func PinRun(ctx context.Context, db DB, run, user int64, note string) (Lease, bool, error) {
	if l, err := userPin(ctx, db, run, user); !errors.Is(err, ErrNotFound) {
		return l, false, err
	}
	var pipeline int64
	var status string
	if err := one(db.QueryRow(ctx, "SELECT pipeline_id, status FROM runs WHERE id = $1", run).Scan(&pipeline, &status)); err != nil {
		return Lease{}, false, err
	}
	if status != "completed" {
		return Lease{}, false, ErrConflict
	}
	var l Lease
	err := capLock(ctx, db, lockPinsClass, pipeline, func(db DB) error {
		var n int
		if err := db.QueryRow(ctx, "SELECT count(*) FROM run_leases l JOIN runs r ON r.id = l.run_id WHERE r.pipeline_id = $1",
			pipeline).Scan(&n); err != nil {
			return err
		}
		if n >= MaxPinsPerPipeline {
			return ErrTooMany
		}
		if _, err := db.Exec(ctx, "INSERT INTO run_leases (run_id, kind, created_by_user_id, note) VALUES ($1, 'pin', $2, $3)",
			run, user, cut(note, 0)); err != nil {
			return err
		}
		var err error
		l, err = userPin(ctx, db, run, user)
		return err
	})
	return l, err == nil, err
}

func userPin(ctx context.Context, db DB, run, user int64) (Lease, error) {
	rows, err := db.Query(ctx, pinCols+" WHERE l.run_id = $1 AND l.created_by_user_id = $2", run, user)
	if err != nil {
		return Lease{}, err
	}
	l, err := pgx.CollectOneRow(rows, scanLease)
	return l, one(err)
}

// PinByID returns pin id of run. ErrNotFound: the run has no such pin.
func PinByID(ctx context.Context, db DB, run, id int64) (Lease, error) {
	rows, err := db.Query(ctx, pinCols+" WHERE l.run_id = $1 AND l.id = $2", run, id)
	if err != nil {
		return Lease{}, err
	}
	l, err := pgx.CollectOneRow(rows, scanLease)
	return l, one(err)
}

// ReleasePin deletes pin id of run. ErrNotFound: the run has no such pin.
func ReleasePin(ctx context.Context, db DB, run, id int64) error {
	return affected(db.Exec(ctx, "DELETE FROM run_leases WHERE run_id = $1 AND id = $2", run, id))
}

// PinnedRuns returns the runs of ids that hold a pin, as a set.
func PinnedRuns(ctx context.Context, db DB, ids []int64) (map[int64]bool, error) {
	rows, err := db.Query(ctx, "SELECT DISTINCT run_id FROM run_leases WHERE run_id = ANY($1)", ids)
	if err != nil {
		return nil, err
	}
	pinned, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	out := make(map[int64]bool, len(pinned))
	for _, id := range pinned {
		out[id] = true
	}
	return out, err
}
