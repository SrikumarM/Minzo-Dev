// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Pipeline is a registered pipeline.
type Pipeline struct {
	ID            int64
	Project       string
	Name          string
	ConnectionID  int64
	Connection    string
	RepositoryID  int64
	Repo          string // the repository path
	DefaultBranch string
	YAMLPath      string
	StatusName    string
	Variables     map[string]string // pipeline-settings variables
	RulesError    string            // why the last read of the default-branch rules failed, or what is wrong in them
	CreatedAt     time.Time
	Folder        string // its /-separated folder path; "": the root (plan R63)
	// CreatedByUserID is its creator, who owns it (plan R18); nil: none.
	CreatedByUserID *int64
	Enabled         bool // false: disabled, so no run starts (CreateRun)
}

const pipelineCols = `p.id, pj.name, p.name, c.id, c.name, r.id, r.path, p.default_branch, p.yaml_path, p.status_name,
	p.variables, coalesce(pr.error, ''), p.created_at, p.folder, p.created_by_user_id, p.enabled
	FROM pipelines p JOIN projects pj ON pj.id = p.project_id JOIN repositories r ON r.id = p.repository_id
	JOIN connections c ON c.id = r.connection_id LEFT JOIN pipeline_rules pr ON pr.pipeline_id = p.id`

// scanPipeline scans a row of pipelineCols, after the columns extra scans into.
func scanPipeline(row pgx.Row, extra ...any) (Pipeline, error) {
	var p Pipeline
	err := row.Scan(append(extra, &p.ID, &p.Project, &p.Name, &p.ConnectionID, &p.Connection, &p.RepositoryID, &p.Repo,
		&p.DefaultBranch, &p.YAMLPath, &p.StatusName, &p.Variables, &p.RulesError, &p.CreatedAt, &p.Folder, &p.CreatedByUserID, &p.Enabled)...)
	return p, err
}

func scanPipelines(rows pgx.Rows, err error) ([]Pipeline, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ps []Pipeline
	for rows.Next() {
		p, err := scanPipeline(rows)
		if err != nil {
			return nil, err
		}
		ps = append(ps, p)
	}
	return ps, rows.Err()
}

// statusKey is the SQL for the status key of a pipeline with status name name on repository r of
// connection c: the host, the path key and the lowercase name, on the kinds that report status
// only, so two pipelines never post the same check to one host repository.
func statusKey(name string) string {
	return `CASE WHEN c.kind IN ('github', 'gitlab', 'ms-git-repos') THEN jsonb_build_array(
		lower(substring(c.url FROM '^[^:]+://(?:[^@/]*@)?([^/?#]*)')), r.path_key, lower(` + name + `)) END`
}

// NewPipeline is a pipeline to register.
type NewPipeline struct {
	Project         string
	Name            string
	RepositoryID    int64
	DefaultBranch   string
	YAMLPath        string
	StatusName      string
	Variables       map[string]string
	Folder          string
	CreatedByUserID int64 // 0: none
}

// CreatePipeline registers p. ErrNotFound: the project is missing, or the repository does not
// belong to a connection of it. ErrConflict: the name is taken in the project in any case, or
// another pipeline posts the same status name to the same host repository.
func CreatePipeline(ctx context.Context, db DB, p NewPipeline) (Pipeline, error) {
	if p.Variables == nil {
		p.Variables = map[string]string{}
	}
	var id int64
	err := db.QueryRow(ctx, `INSERT INTO pipelines (project_id, name, repository_id, default_branch, yaml_path, status_name,
			status_key, variables, folder, created_by_user_id)
		SELECT pj.id, $2, r.id, $4, $5, $6, `+statusKey("$6")+`, $7, $8, nullif($9::bigint, 0)
		FROM projects pj JOIN connections c ON c.project_id = pj.id JOIN repositories r ON r.connection_id = c.id
		WHERE pj.name = $1 AND r.id = $3 RETURNING id`,
		p.Project, p.Name, p.RepositoryID, p.DefaultBranch, p.YAMLPath, p.StatusName, p.Variables, p.Folder, p.CreatedByUserID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Pipeline{}, ErrNotFound
	}
	if err != nil {
		return Pipeline{}, conflict(err)
	}
	return PipelineByID(ctx, db, id)
}

// PipelineByID returns pipeline id.
func PipelineByID(ctx context.Context, db DB, id int64) (Pipeline, error) {
	p, err := scanPipeline(db.QueryRow(ctx, "SELECT "+pipelineCols+" WHERE p.id = $1", id))
	return p, one(err)
}

// PipelineByName returns the pipeline of project named name, in any case.
func PipelineByName(ctx context.Context, db DB, project, name string) (Pipeline, error) {
	p, err := scanPipeline(db.QueryRow(ctx, "SELECT "+pipelineCols+" WHERE pj.name = $1 AND lower(p.name) = lower($2)",
		project, name))
	return p, one(err)
}

// LockPipeline returns pipeline id and locks its row until tx ends. Run creation takes this lock,
// so checks made after it, such as the batch check, hold until the run commits. Take it before
// NextRev and CreateRun. The lock is FOR NO KEY UPDATE: run creations wait for each other, while
// inserts that only reference the pipeline, such as the scheduler's counter and outbox rows, do
// not wait for it (KTD15).
func LockPipeline(ctx context.Context, tx pgx.Tx, id int64) (Pipeline, error) {
	p, err := scanPipeline(tx.QueryRow(ctx, "SELECT "+pipelineCols+" WHERE p.id = $1 FOR NO KEY UPDATE OF p", id))
	return p, one(err)
}

// MovePipeline sets the folder of pipeline id. ErrNotFound: no such pipeline.
func MovePipeline(ctx context.Context, db DB, id int64, folder string) error {
	return affected(db.Exec(ctx, "UPDATE pipelines SET folder = $2 WHERE id = $1", id, folder))
}

// ConnectionCreator returns the creator of connection id, who owns it (plan R18); nil: none.
func ConnectionCreator(ctx context.Context, db DB, id int64) (*int64, error) {
	var by *int64
	err := db.QueryRow(ctx, "SELECT created_by_user_id FROM connections WHERE id = $1", id).Scan(&by)
	return by, one(err)
}

// ListPipelines returns up to limit pipelines of project that vis sees, with an id above after, in
// id order.
func ListPipelines(ctx context.Context, db DB, project string, vis Visibility, after int64, limit int) ([]Pipeline, error) {
	where, args := vis.Where("pj.name", "p", OwnedPipelineSQL, 4)
	return scanPipelines(db.Query(ctx, "SELECT "+pipelineCols+" WHERE pj.name = $1 AND p.id > $2 AND "+where+" ORDER BY p.id LIMIT $3",
		append([]any{project, after, limit}, args...)...))
}

// LastRuns returns the newest run that runs sees of each pipeline of ids by pipeline id; a
// pipeline with no such run has no entry.
func LastRuns(ctx context.Context, db DB, ids []int64, runs Visibility) (map[int64]Run, error) {
	where, args := runs.Where("pj.name", "r", OwnedRunSQL, 2)
	rows, err := db.Query(ctx, `SELECT lr.* FROM unnest($1::bigint[]) q(id) CROSS JOIN LATERAL (SELECT `+runListCols+`
		WHERE r.pipeline_id = q.id AND `+where+` ORDER BY r.id DESC LIMIT 1) lr`, append([]any{ids}, args...)...)
	if err != nil {
		return nil, err
	}
	rs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Run, error) { return scanRun(row) })
	out := make(map[int64]Run, len(rs))
	for _, r := range rs {
		out[r.PipelineID] = r
	}
	return out, err
}

// Failing is a pipeline whose newest counted run failed.
type Failing struct {
	Pipeline Pipeline
	RunID    int64     // its newest failed run
	Streak   int       // counted failures since its newest counted run that did not fail
	Since    time.Time // when the oldest of those failures finished
}

// FailingPipelines returns the failing pipelines of project that pipes sees, newest failure first
// (KTD11), judged on the runs that runs sees. A counted run is completed, built the default branch,
// is not a redeploy, did not end Canceled, and was not stopped by a check: Failed with a plan and
// no job instance Failed.
func FailingPipelines(ctx context.Context, db DB, project string, pipes, runs Visibility) ([]Failing, error) {
	seen, args := runs.Where("pj.name", "r", OwnedRunSQL, 2)
	visible, pargs := pipes.Where("pj.name", "p", OwnedPipelineSQL, 5)
	rows, err := db.Query(ctx, `WITH counted AS (
			SELECT r.pipeline_id, r.id, r.result = 'Failed' AS failed, r.finished_at FROM runs r
			JOIN pipelines p ON p.id = r.pipeline_id JOIN projects pj ON pj.id = p.project_id
			WHERE pj.name = $1 AND r.status = 'completed' AND r.redeploy_of_run_id IS NULL AND r.result <> 'Canceled'
				AND r.source_branch = CASE WHEN p.default_branch LIKE 'refs/%' THEN p.default_branch
					ELSE 'refs/heads/' || p.default_branch END
				AND NOT (r.result = 'Failed' AND r.plan IS NOT NULL
					AND NOT EXISTS (SELECT FROM run_jobs j WHERE j.run_id = r.id AND j.superseded_at IS NULL AND j.result = 'Failed'))
				AND `+seen+`
		), ok AS (
			SELECT pipeline_id, max(id) AS id FROM counted WHERE NOT failed GROUP BY pipeline_id
		), streak AS (
			SELECT c.pipeline_id, max(c.id) AS run_id, count(*) AS n, min(c.finished_at) AS since FROM counted c
			LEFT JOIN ok ON ok.pipeline_id = c.pipeline_id
			WHERE c.failed AND c.id > coalesce(ok.id, 0)
			GROUP BY c.pipeline_id
		)
		SELECT s.run_id, s.n, s.since, `+pipelineCols+` JOIN streak s ON s.pipeline_id = p.id WHERE `+visible+`
		ORDER BY s.run_id DESC`, append(append([]any{project}, args...), pargs...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Failing, error) {
		var f Failing
		var err error
		f.Pipeline, err = scanPipeline(row, &f.RunID, &f.Streak, &f.Since)
		return f, err
	})
}

// PipelinesForRepository returns, in id order, the pipelines a change of repository repo concerns:
// those registered on it and those whose rules name it in a repository trigger.
func PipelinesForRepository(ctx context.Context, db DB, repo int64) ([]Pipeline, error) {
	return scanPipelines(db.Query(ctx, "SELECT "+pipelineCols+` WHERE p.repository_id = $1 OR $1 = ANY(pr.repository_ids)
		ORDER BY p.id`, repo))
}

// Rules are the rules of a pipeline's file on its default branch.
type Rules struct {
	PipelineID    int64
	SHA           string          // the commit they were read from; "": never read
	Rules         json.RawMessage // as the trigger worker wrote them
	RepositoryIDs []int64         // named by repository triggers
	Error         string          // why the last read failed (Rules are then the previous ones), or problems in the rules read
}

const rulesCols = "pipeline_id, sha, rules, repository_ids, coalesce(error, '') FROM pipeline_rules"

// RulesOf returns the rules of pipeline id, or zero Rules when none were read yet.
func RulesOf(ctx context.Context, db DB, id int64) (Rules, error) {
	r := Rules{PipelineID: id}
	err := db.QueryRow(ctx, "SELECT "+rulesCols+" WHERE pipeline_id = $1", id).Scan(&r.PipelineID, &r.SHA, &r.Rules,
		&r.RepositoryIDs, &r.Error)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, nil
	}
	return r, err
}

// ListRules returns the rules of every pipeline that has some, in pipeline order.
func ListRules(ctx context.Context, db DB) ([]Rules, error) {
	rows, err := db.Query(ctx, "SELECT "+rulesCols+" ORDER BY pipeline_id")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Rules])
}

// SetRules stores rules, read at sha, as pipeline id's rules and clears the error. repos are the
// repositories its repository triggers name. Sync the poll set afterwards.
func SetRules(ctx context.Context, db DB, id int64, sha string, rules any, repos []int64) error {
	if repos == nil {
		repos = []int64{}
	}
	_, err := db.Exec(ctx, `INSERT INTO pipeline_rules (pipeline_id, sha, rules, repository_ids) VALUES ($1, $2, $3, $4)
		ON CONFLICT (pipeline_id) DO UPDATE SET sha = $2, rules = $3, repository_ids = $4, error = NULL, updated_at = now()`,
		id, sha, rules, repos)
	return err
}

// SetRulesError records that pipeline id's file at sha could not be read; its rules stay.
func SetRulesError(ctx context.Context, db DB, id int64, sha, msg string) error {
	_, err := db.Exec(ctx, `INSERT INTO pipeline_rules (pipeline_id, sha, error) VALUES ($1, $2, $3)
		ON CONFLICT (pipeline_id) DO UPDATE SET sha = $2, error = $3, updated_at = now()`, id, sha, msg)
	return err
}

// ScheduleState is the last run a schedule started on a branch.
type ScheduleState struct {
	LastSHA         string
	LastRunID       int64
	LastRunFinished bool
}

// ScheduleStateOf returns the state of schedule key of pipeline id on branch, or the zero
// ScheduleState when the schedule never ran there. A last run whose only unfinished work is a
// manual stage or an approval counts as finished (AS1, KTD7).
func ScheduleStateOf(ctx context.Context, db DB, id int64, key, branch string) (ScheduleState, error) {
	var s ScheduleState
	err := db.QueryRow(ctx, `SELECT s.last_sha, s.last_run_id,
			r.status = 'completed' OR coalesce(r.waiting_reason IN ('manual', 'approval'), false) FROM schedule_state s
		JOIN runs r ON r.id = s.last_run_id WHERE s.pipeline_id = $1 AND s.schedule_key = $2 AND s.branch = $3`,
		id, key, branch).Scan(&s.LastSHA, &s.LastRunID, &s.LastRunFinished)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	return s, err
}

// SetScheduleState records run, at sha, as the last run of schedule key of pipeline id on branch.
// Write it in the run's transaction.
func SetScheduleState(ctx context.Context, db DB, id int64, key, branch, sha string, run int64) error {
	_, err := db.Exec(ctx, `INSERT INTO schedule_state (pipeline_id, schedule_key, branch, last_sha, last_run_id)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (pipeline_id, schedule_key, branch) DO UPDATE SET last_sha = $4, last_run_id = $5`, id, key, branch, sha, run)
	return err
}

// UpdatePipelineSettings renames pipeline id and sets its YAML path and default branch. ErrConflict:
// another pipeline of the project has the name, in any case.
func UpdatePipelineSettings(ctx context.Context, tx pgx.Tx, id int64, name, yamlPath, defaultBranch string) error {
	_, err := tx.Exec(ctx, `UPDATE pipelines SET name = $2, yaml_path = $3, default_branch = $4 WHERE id = $1`,
		id, name, yamlPath, defaultBranch)
	return conflict(err)
}

// DeletePipeline deletes pipeline id, which must have no runs, with the rows that only describe
// it: its rules, schedules, counters, cache entries and trigger events. The cache entries' objects
// are marked due for deletion now. ErrConflict: the pipeline has runs, whose history this does not
// remove (ForceDeletePipeline does). The caller holds the pipeline's row lock, so no run starts
// meanwhile.
func DeletePipeline(ctx context.Context, tx pgx.Tx, id int64) error {
	var runs bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM runs WHERE pipeline_id = $1)`, id).Scan(&runs); err != nil {
		return err
	}
	if runs {
		return ErrConflict
	}
	if _, err := tx.Exec(ctx, `WITH gone AS (DELETE FROM cache_entries WHERE pipeline_id = $1 RETURNING object_key)
		INSERT INTO object_deletions (object_key, due_at) SELECT object_key, now() FROM gone
		ON CONFLICT (object_key) DO UPDATE SET due_at = least(object_deletions.due_at, now())`, id); err != nil {
		return err
	}
	for _, table := range []string{"trigger_events", "pipeline_rules", "run_name_counters", "schedule_state", "pipeline_counters"} {
		if _, err := tx.Exec(ctx, "DELETE FROM "+table+" WHERE pipeline_id = $1", id); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `DELETE FROM pipelines WHERE id = $1`, id)
	return err
}
