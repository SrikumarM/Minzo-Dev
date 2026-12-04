// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Policy is one level of the retention policy (ADR 0037). A nil field inherits from the next wider
// level (pipeline, project, global, DefaultPolicy); 0 is "no limit".
type Policy struct {
	KeepRuns   *int // newest finished runs of a pipeline to keep
	KeepDays   *int // days after its finish a run is kept
	CacheDays  *int // days after its save a cache entry is kept
	CacheMaxMB *int // size a pipeline's cache may grow to; the least recently used entries go first
	// KeepProdReleases is the project- and global-level default for the newest passing releases a
	// production environment keeps (ADR 0061); an environment's own keep_releases overrides it. It
	// has no meaning at the pipeline level. 0 is "off"; the built-in default is 1.
	KeepProdReleases *int
}

func intp(n int) *int { return &n }

// DefaultPolicy is below the global row: runs are kept for ever, a cache entry 7 days (R14), and a
// production environment keeps its current deployment (KeepProdReleases 1, ADR 0061).
var DefaultPolicy = Policy{KeepRuns: intp(0), KeepDays: intp(0), CacheDays: intp(7), CacheMaxMB: intp(0), KeepProdReleases: intp(1)}

// Over returns p with each nil field taken from parent.
func (p Policy) Over(parent Policy) Policy {
	pick := func(a, b *int) *int {
		if a != nil {
			return a
		}
		return b
	}
	return Policy{pick(p.KeepRuns, parent.KeepRuns), pick(p.KeepDays, parent.KeepDays), pick(p.CacheDays, parent.CacheDays),
		pick(p.CacheMaxMB, parent.CacheMaxMB), pick(p.KeepProdReleases, parent.KeepProdReleases)}
}

// Empty reports whether p sets nothing.
func (p Policy) Empty() bool {
	return p.KeepRuns == nil && p.KeepDays == nil && p.CacheDays == nil && p.CacheMaxMB == nil && p.KeepProdReleases == nil
}

// RetentionScope names the level of a policy: the zero value is the global default, Project alone a
// project, Pipeline (with its Project) a pipeline.
type RetentionScope struct{ Project, Pipeline int64 }

func (s RetentionScope) where() string {
	switch {
	case s.Pipeline != 0:
		return "pipeline_id = $1"
	case s.Project != 0:
		return "project_id = $1"
	}
	return "project_id IS NULL AND pipeline_id IS NULL AND $1::bigint = 0"
}

func (s RetentionScope) key() int64 {
	if s.Pipeline != 0 {
		return s.Pipeline
	}
	return s.Project
}

// PolicyAt returns the policy stored at scope, empty when none is.
func PolicyAt(ctx context.Context, db DB, s RetentionScope) (Policy, error) {
	var p Policy
	err := db.QueryRow(ctx, `SELECT keep_runs, keep_days, cache_days, cache_max_mb, keep_prod_releases FROM retention_policies WHERE `+s.where(), s.key()).
		Scan(&p.KeepRuns, &p.KeepDays, &p.CacheDays, &p.CacheMaxMB, &p.KeepProdReleases)
	if one(err) == ErrNotFound {
		return Policy{}, nil
	}
	return p, err
}

// SetPolicy stores p at scope; an empty p at a project or pipeline removes the override.
func SetPolicy(ctx context.Context, db DB, s RetentionScope, p Policy, user int64) error {
	if p.Empty() && s != (RetentionScope{}) {
		_, err := db.Exec(ctx, `DELETE FROM retention_policies WHERE `+s.where(), s.key())
		return err
	}
	var project, pipeline *int64
	var target string
	switch {
	case s.Pipeline != 0:
		pipeline, target = &s.Pipeline, "(pipeline_id) WHERE pipeline_id IS NOT NULL"
	case s.Project != 0:
		project, target = &s.Project, "(project_id) WHERE project_id IS NOT NULL"
	default:
		target = "((true)) WHERE project_id IS NULL AND pipeline_id IS NULL"
	}
	var by *int64
	if user != 0 {
		by = &user
	}
	_, err := db.Exec(ctx, `INSERT INTO retention_policies (project_id, pipeline_id, keep_runs, keep_days, cache_days, cache_max_mb, keep_prod_releases, updated_by_user_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) ON CONFLICT `+target+` DO UPDATE SET keep_runs = excluded.keep_runs,
		keep_days = excluded.keep_days, cache_days = excluded.cache_days, cache_max_mb = excluded.cache_max_mb,
		keep_prod_releases = excluded.keep_prod_releases, updated_at = now(), updated_by_user_id = excluded.updated_by_user_id`,
		project, pipeline, p.KeepRuns, p.KeepDays, p.CacheDays, p.CacheMaxMB, p.KeepProdReleases, by)
	return err
}

// Built-in artifact-retention defaults, used when the admin has not set them. There is no artifact
// env var: a NULL column in retention_settings means these apply. (Log retention keeps its
// MZ_LOG_RETENTION_DAYS fallback, resolved by the caller.)
const (
	DefaultArtifactRetentionDays = 30
	DefaultArtifactKeepRuns      = 10
)

// LogRetentionDays returns the admin-set log-retention window and whether one is set. When it is
// not (NULL or no row), the caller falls back to MZ_LOG_RETENTION_DAYS. 0 means keep log lines for
// ever.
func LogRetentionDays(ctx context.Context, db DB) (days int, set bool, err error) {
	var d *int
	err = db.QueryRow(ctx, "SELECT days FROM retention_settings WHERE one").Scan(&d)
	if one(err) == ErrNotFound {
		return 0, false, nil
	}
	if err != nil || d == nil {
		return 0, false, err
	}
	return *d, true, nil
}

// SetLogRetentionDays stores the log-retention window (days >= 0; 0 keeps log lines for ever). It
// leaves the artifact columns untouched.
func SetLogRetentionDays(ctx context.Context, db DB, days int, user int64) error {
	_, err := db.Exec(ctx, `INSERT INTO retention_settings (one, days, updated_by_user_id) VALUES (true, $1, $2)
		ON CONFLICT (one) DO UPDATE SET days = excluded.days, updated_at = now(), updated_by_user_id = excluded.updated_by_user_id`,
		days, by(user))
	return err
}

// ArtifactRetention returns the artifact-retention window (days; 0 keeps artifacts for ever) and
// the number of newest successful runs per pipeline that keep their artifacts. Either falls back to
// its built-in default when the admin has not set it (NULL or no row).
func ArtifactRetention(ctx context.Context, db DB) (days, keep int, err error) {
	var d, k *int
	err = db.QueryRow(ctx, "SELECT artifact_days, artifact_keep_runs FROM retention_settings WHERE one").Scan(&d, &k)
	if err != nil && one(err) != ErrNotFound {
		return 0, 0, err
	}
	days, keep = DefaultArtifactRetentionDays, DefaultArtifactKeepRuns
	if d != nil {
		days = *d
	}
	if k != nil {
		keep = *k
	}
	return days, keep, nil
}

// SetArtifactRetention stores the artifact-retention window and kept-runs count. It leaves the log
// column untouched.
func SetArtifactRetention(ctx context.Context, db DB, days, keep int, user int64) error {
	_, err := db.Exec(ctx, `INSERT INTO retention_settings (one, artifact_days, artifact_keep_runs, updated_by_user_id) VALUES (true, $1, $2, $3)
		ON CONFLICT (one) DO UPDATE SET artifact_days = excluded.artifact_days, artifact_keep_runs = excluded.artifact_keep_runs,
			updated_at = now(), updated_by_user_id = excluded.updated_by_user_id`,
		days, keep, by(user))
	return err
}

// by is the updater's id as a nullable column value: nil for the system (user 0).
func by(user int64) *int64 {
	if user == 0 {
		return nil
	}
	return &user
}

// EffectivePolicy returns the policy that applies at scope: its own fields over the wider levels
// over DefaultPolicy. inherited ignores the level's own fields: what clearing them would give.
func EffectivePolicy(ctx context.Context, db DB, s RetentionScope) (effective, inherited Policy, err error) {
	inherited = DefaultPolicy
	levels := []RetentionScope{{}}
	if s.Project != 0 {
		levels = append(levels, RetentionScope{Project: s.Project})
	}
	if s.Pipeline != 0 {
		levels = append(levels, s)
	}
	for _, l := range levels {
		if l == s {
			break
		}
		p, err := PolicyAt(ctx, db, l)
		if err != nil {
			return effective, inherited, err
		}
		inherited = p.Over(inherited)
	}
	own, err := PolicyAt(ctx, db, s)
	return own.Over(inherited), inherited, err
}

// effPolicy is the one SQL definition of the policy in force for each pipeline, shared by the run
// pruner, its dry run and the cache passes, so none can disagree. It defines the CTE eff
// (pipeline_id, keep_runs, keep_days, cache_days, cache_max_mb); cacheDays is the SQL for the
// default cache age.
func effPolicy(cacheDays string) string {
	return `eff AS (SELECT p.id AS pipeline_id,
			coalesce(pp.keep_runs, jp.keep_runs, gp.keep_runs, 0) AS keep_runs,
			coalesce(pp.keep_days, jp.keep_days, gp.keep_days, 0) AS keep_days,
			coalesce(pp.cache_days, jp.cache_days, gp.cache_days, ` + cacheDays + `) AS cache_days,
			coalesce(pp.cache_max_mb, jp.cache_max_mb, gp.cache_max_mb, 0) AS cache_max_mb
		FROM pipelines p
		LEFT JOIN retention_policies pp ON pp.pipeline_id = p.id
		LEFT JOIN retention_policies jp ON jp.project_id = p.project_id
		LEFT JOIN retention_policies gp ON gp.project_id IS NULL AND gp.pipeline_id IS NULL)`
}

// RetentionActive reports whether any level of the policy limits runs, so a pass can end at once.
func RetentionActive(ctx context.Context, db DB) (bool, error) {
	var on bool
	err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM retention_policies WHERE keep_runs > 0 OR keep_days > 0)`).Scan(&on)
	return on, err
}

// RetentionCandidates returns, in id order, up to limit ids above after of the finished runs the
// policy deletes now, limited to a project or pipeline when scope names one. A run is a candidate
// when it is outside every limit that is set: older than keep_days (when above 0) and not among the
// newest keep_runs finished runs of its pipeline (when above 0); a policy that sets neither keeps
// the run. It leaves out what a person or a rollback needs: a run that holds a pin, a derived
// lease (derivedLeases with keep 1: the newest successful run of its pipeline, an environment's
// current deployment, a redeploy source, a pinned resource) and any run that is not completed.
// The pruner and the dry run both read this one query.
func RetentionCandidates(ctx context.Context, db DB, scope RetentionScope, after int64, limit int) ([]int64, error) {
	rows, err := db.Query(ctx, `WITH `+derivedLeases("")+`, `+effPolicy("7")+`,
		blocked AS (SELECT run_id FROM held UNION SELECT run_id FROM run_leases),
		ranked AS (SELECT r.id, r.finished_at, e.keep_runs, e.keep_days,
				row_number() OVER (PARTITION BY r.pipeline_id ORDER BY r.id DESC) AS rn
			FROM runs r JOIN eff e ON e.pipeline_id = r.pipeline_id JOIN pipelines p ON p.id = r.pipeline_id
			WHERE r.status = 'completed' AND (e.keep_runs > 0 OR e.keep_days > 0)
				AND ($4::bigint = 0 OR p.project_id = $4) AND ($5::bigint = 0 OR r.pipeline_id = $5))
		SELECT k.id FROM ranked k
		WHERE k.id > $1 AND (k.keep_runs = 0 OR k.rn > k.keep_runs)
			AND (k.keep_days = 0 OR k.finished_at < now() - make_interval(days => k.keep_days))
			AND NOT EXISTS (SELECT 1 FROM blocked b WHERE b.run_id = k.id)
		ORDER BY k.id LIMIT $3`, after, 1, limit, scope.Project, scope.Pipeline)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// PreviewCandidates is the dry run: the candidates of scope if its policy were p, read in a
// transaction that stores p and is rolled back, so it runs the very query the pruner runs. A nil p
// previews the stored policy.
func PreviewCandidates(ctx context.Context, pool *pgxpool.Pool, s RetentionScope, p *Policy, limit int) ([]int64, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	if p != nil {
		if err := SetPolicy(ctx, tx, s, *p, 0); err != nil {
			return nil, err
		}
	}
	if s.Pipeline != 0 {
		s.Project = 0 // the pipeline filter alone narrows
	}
	return RetentionCandidates(ctx, tx, s, 0, limit)
}

// CandidateRun is a run the policy deletes, for the dry-run list.
type CandidateRun struct {
	ID            int64
	Project       string
	Pipeline      string
	Number        int64
	BuildNumber   string
	Result        string
	FinishedAt    *time.Time
	ArtifactBytes int64
}

// CandidateRuns describes the runs of list the caller may see, oldest first, sums the bytes of the
// unpruned artifacts of the ids they may see, and returns how many of ids they may see. retention.view
// alone does not grant sight of other users' runs, so the caller's runs.view visibility is applied
// here as every other run-returning read does (F32).
func CandidateRuns(ctx context.Context, db DB, ids, list []int64, vis Visibility) ([]CandidateRun, int64, int, error) {
	where, va := vis.Where("pj.name", "r", OwnedRunSQL, 2)
	rows, err := db.Query(ctx, `SELECT r.id, pj.name, p.name, r.number, r.build_number, coalesce(r.result, ''), r.finished_at,
			coalesce((SELECT sum(size) FROM artifacts WHERE run_id = r.id AND pruned_at IS NULL), 0)::bigint
		FROM runs r JOIN pipelines p ON p.id = r.pipeline_id JOIN projects pj ON pj.id = p.project_id
		WHERE r.id = ANY($1) AND (`+where+`) ORDER BY r.id`, append([]any{list}, va...)...)
	if err != nil {
		return nil, 0, 0, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[CandidateRun])
	if err != nil {
		return nil, 0, 0, err
	}
	var total int64
	var count int
	err = db.QueryRow(ctx, `SELECT coalesce(sum(a.size), 0)::bigint, count(DISTINCT r.id)
		FROM runs r JOIN pipelines p ON p.id = r.pipeline_id JOIN projects pj ON pj.id = p.project_id
		LEFT JOIN artifacts a ON a.run_id = r.id AND a.pruned_at IS NULL
		WHERE r.id = ANY($1) AND (`+where+`)`, append([]any{ids}, va...)...).Scan(&total, &count)
	return out, total, count, err
}

// ExpireCache deletes the cache entries saved more than their pipeline's cache_days ago
// (defaultDays where the policy sets none; 0: never) and marks their objects due for deletion now,
// so the sweep deletes them (R14). It returns how many entries it deleted.
func ExpireCache(ctx context.Context, db DB, defaultDays int) (int64, error) {
	tag, err := db.Exec(ctx, `WITH `+effPolicy("$1::int")+`,
		gone AS (DELETE FROM cache_entries c USING eff e WHERE e.pipeline_id = c.pipeline_id AND e.cache_days > 0
			AND c.created_at < now() - make_interval(days => e.cache_days) RETURNING c.object_key)
		INSERT INTO object_deletions (object_key, due_at) SELECT object_key, now() FROM gone
		ON CONFLICT (object_key) DO UPDATE SET due_at = least(object_deletions.due_at, now())`, defaultDays)
	return tag.RowsAffected(), err
}

// shortcut: the cap is per pipeline and recency is hourly, add a project-wide cap and an exact use time when cache cost matters per project (TD-253)
// EvictCache deletes, for each pipeline whose cache_max_mb is above 0, the least recently used
// cache entries beyond that size (an entry is used when saved or restored) and marks their objects
// due for deletion now. It returns how many entries it deleted.
func EvictCache(ctx context.Context, db DB) (int64, error) {
	tag, err := db.Exec(ctx, `WITH `+effPolicy("7")+`,
		ranked AS (SELECT c.id, e.cache_max_mb, sum(c.size) OVER (PARTITION BY c.pipeline_id
				ORDER BY coalesce(c.last_used_at, c.created_at) DESC, c.id DESC) AS running
			FROM cache_entries c JOIN eff e ON e.pipeline_id = c.pipeline_id WHERE e.cache_max_mb > 0),
		gone AS (DELETE FROM cache_entries c USING ranked r WHERE c.id = r.id AND r.running > r.cache_max_mb::bigint * 1048576
			RETURNING c.object_key)
		INSERT INTO object_deletions (object_key, due_at) SELECT object_key, now() FROM gone
		ON CONFLICT (object_key) DO UPDATE SET due_at = least(object_deletions.due_at, now())`)
	return tag.RowsAffected(), err
}

// TouchCache marks entry id used now, at most once an hour so a restore does not write every time.
func TouchCache(ctx context.Context, db DB, id int64) error {
	_, err := db.Exec(ctx, `UPDATE cache_entries SET last_used_at = now()
		WHERE id = $1 AND (last_used_at IS NULL OR last_used_at < now() - interval '1 hour')`, id)
	return err
}

// LogLineBytes is the size one stored log line is estimated at: lines are counted
// (dispatches.log_line_count), not measured, so the usage figure for logs is an estimate (ADR 0037).
const LogLineBytes = 100

// PipelineStorage is what one pipeline of a project stores.
type PipelineStorage struct {
	ID            int64
	Name          string
	Runs          int64
	ArtifactBytes int64
	CacheBytes    int64
	LogLines      int64 // stored lines, not purged yet; times LogLineBytes is the estimate
}

// shortcut: sums per request and sizes a log line at LogLineBytes, keep a usage row the writers update and measure octet_length daily when the sums are slow (TD-252)
// ProjectStorage returns the storage of every pipeline of project id, by name. The run count,
// artifact bytes and log lines are scoped to the caller's runs.view visibility, so retention.view
// alone does not expose the volume of other users' runs (F32). Cache entries are keyed by pipeline,
// not by run, so cache bytes carry no run identity and stay unscoped.
func ProjectStorage(ctx context.Context, db DB, project int64, vis Visibility) ([]PipelineStorage, error) {
	where, va := vis.Where("pj.name", "r", OwnedRunSQL, 2)
	rows, err := db.Query(ctx, `SELECT p.id, p.name,
			(SELECT count(*) FROM runs r JOIN projects pj ON pj.id = p.project_id WHERE r.pipeline_id = p.id AND (`+where+`)),
			coalesce((SELECT sum(a.size) FROM artifacts a JOIN runs r ON r.id = a.run_id JOIN projects pj ON pj.id = p.project_id
				WHERE r.pipeline_id = p.id AND a.pruned_at IS NULL AND (`+where+`)), 0)::bigint,
			coalesce((SELECT sum(size) FROM cache_entries WHERE pipeline_id = p.id), 0)::bigint,
			coalesce((SELECT sum(d.log_line_count) FROM dispatches d JOIN runs r ON r.id = d.run_id JOIN projects pj ON pj.id = p.project_id
				WHERE r.pipeline_id = p.id AND d.logs_purged_at IS NULL AND (`+where+`)), 0)::bigint
		FROM pipelines p WHERE p.project_id = $1 ORDER BY lower(p.name), p.id`, append([]any{project}, va...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[PipelineStorage])
}

// ProjectID returns the id of the project stored as name. ErrNotFound: none.
func ProjectID(ctx context.Context, db DB, name string) (int64, error) {
	var id int64
	err := db.QueryRow(ctx, "SELECT id FROM projects WHERE name = $1", name).Scan(&id)
	return id, one(err)
}
