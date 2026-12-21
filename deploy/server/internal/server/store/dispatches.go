// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"minzo.dev/minzo/internal/protocol"
)

// failSet finishes a dispatch as Failed with one issue; $1 is its code and $2 its message.
const failSet = `status = 'finished', result = 'Failed', finished_at = now(), job_token_hash = NULL,
	issues = issues || jsonb_build_array(jsonb_build_object('type', 'error', 'code', $1::text, 'message', $2::text))`

// failWhere fails the dispatches matching where, whose own parameters start at $3.
func failWhere(ctx context.Context, db DB, code, msg, where string, args ...any) (int64, error) {
	tag, err := db.Exec(ctx, "UPDATE dispatches SET "+failSet+" WHERE "+where, append([]any{code, msg}, args...)...)
	return tag.RowsAffected(), err
}

// NewDispatch is a job queued for one agent of a pool. The scheduler creates one per job instance,
// and a deployment one per hook and target.
type NewDispatch struct {
	PoolID                int64
	RunID                 *int64
	PinnedAgentID         *int64
	Demands               []string
	TimeoutMinutes        int // 0: 60
	CancelTimeoutMinutes  int // 0: 5
	Message               map[string]any
	JobID                 *int64               // the job instance
	Hook                  string               // "": job; lifecycle, on_failure or on_success
	BatchNo               int                  // a VM deployment's batch, from 1; 0: not batched
	EnvironmentResourceID *int64               // a VM deployment's target resource
	TargetName            string               // a VM deployment's target name; "": no target
	WaitUntil             *time.Time           // how long a queued outcome hook waits for its agent
	StageEnvironments     []int64              // the environments its stage deploys to; nil: any agent of the pool may take it
	ForkEnvironments      []int64              // a fork run's: the environments its stage deploys to, never nil; nil: not a fork run's
	SecretRefs            map[string]SecretRef // the sources of the job's secret variables, by variable name; nil: none
	ConnectionRefs        map[string]string    // the connections the job's steps name, as kind by name; nil: none
}

// SecretRef names the source of one secret variable of a dispatch, never its value (KTD5): a
// variable of a group of the run's project, or a secret output of a dispatch of the same run.
type SecretRef struct {
	Group    string `json:"group,omitempty"`
	Dispatch int64  `json:"dispatch,omitempty"`
	Step     string `json:"step,omitempty"`
	Name     string `json:"name"`
}

// CreateDispatch queues d and returns its id. ErrConflict: the job instance already has a
// dispatch for d's hook and target; the transaction is then aborted.
func CreateDispatch(ctx context.Context, db DB, d NewDispatch) (int64, error) {
	return insertDispatch(ctx, db, d, "queued", "", nil)
}

// InsertFinished inserts d already finished with result and issue, such as a Skipped later batch
// or a target removed before its batch (Failed). Give such a row no pinned agent or resource, so
// one deleted since the target snapshot cannot fail the insert. It neither offers work to agents
// nor wakes the scheduler. ErrConflict as CreateDispatch.
func InsertFinished(ctx context.Context, db DB, d NewDispatch, result string, issue protocol.Issue) (int64, error) {
	return insertDispatch(ctx, db, d, "finished", result, []protocol.Issue{issue})
}

func insertDispatch(ctx context.Context, db DB, d NewDispatch, status, result string, issues []protocol.Issue) (int64, error) {
	if d.TimeoutMinutes == 0 {
		d.TimeoutMinutes = 60
	}
	if d.CancelTimeoutMinutes == 0 {
		d.CancelTimeoutMinutes = 5
	}
	if d.Message == nil {
		d.Message = map[string]any{}
	}
	if issues == nil {
		issues = []protocol.Issue{}
	}
	var refs, conns any // SQL NULL without refs
	if len(d.SecretRefs) > 0 {
		refs = d.SecretRefs
	}
	if len(d.ConnectionRefs) > 0 {
		conns = d.ConnectionRefs
	}
	var id int64
	err := db.QueryRow(ctx, `INSERT INTO dispatches (pool_id, run_id, pinned_agent_id, demands, timeout_minutes,
			cancel_timeout_minutes, message, job_id, hook, batch_no, environment_resource_id, target_name, wait_until,
			status, result, issues, finished_at, fork_environments, secret_refs, connection_refs, stage_environments)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, coalesce(nullif($9, ''), 'job'), $10, $11, nullif($12, ''), $13, $14,
			nullif($15, ''), $16, CASE WHEN $14 = 'finished' THEN now() END, $17, $18, $19, $20) RETURNING id`,
		d.PoolID, d.RunID, d.PinnedAgentID, nonNil(d.Demands), d.TimeoutMinutes, d.CancelTimeoutMinutes, d.Message,
		d.JobID, d.Hook, d.BatchNo, d.EnvironmentResourceID, d.TargetName, d.WaitUntil, status, result, issues,
		d.ForkEnvironments, refs, conns, d.StageEnvironments).Scan(&id)
	return id, conflict(err)
}

// Dispatch is a dispatch row.
type Dispatch struct {
	ID                    int64
	PoolID                int64 // 0: its pool was deleted after it finished
	RunID                 *int64
	PinnedAgentID         *int64
	AgentID               *int64
	Status                string
	Result                *string
	Issues                []protocol.Issue
	ClaimedAt             *time.Time
	StartedAt             *time.Time
	CancelRequestedAt     *time.Time
	TimeoutAt             *time.Time
	FinishedAt            *time.Time
	JobID                 *int64
	Hook                  string // job, lifecycle, on_failure or on_success
	BatchNo               int    // 0: not batched
	EnvironmentResourceID *int64 // nil once the resource is deleted
	TargetName            string // "": no target
	Outputs               map[string]string
	WaitUntil             *time.Time
	TimeoutMinutes        int
	CancelTimeoutMinutes  int
	CreatedAt             time.Time
	Header                json.RawMessage // what the claim saw of the pool and agent (ADR 0026); nil: claimed before it was kept
}

const dispatchCols = `id, coalesce(pool_id, 0), run_id, pinned_agent_id, agent_id, status, result, issues, claimed_at, started_at,
	cancel_requested_at, timeout_at, finished_at, job_id, hook, batch_no, environment_resource_id,
	coalesce(target_name, ''), outputs, wait_until, timeout_minutes, cancel_timeout_minutes, created_at, header FROM dispatches`

func scanDispatch(row pgx.Row) (Dispatch, error) {
	var d Dispatch
	err := row.Scan(&d.ID, &d.PoolID, &d.RunID, &d.PinnedAgentID, &d.AgentID, &d.Status, &d.Result, &d.Issues,
		&d.ClaimedAt, &d.StartedAt, &d.CancelRequestedAt, &d.TimeoutAt, &d.FinishedAt, &d.JobID, &d.Hook, &d.BatchNo,
		&d.EnvironmentResourceID, &d.TargetName, &d.Outputs, &d.WaitUntil, &d.TimeoutMinutes, &d.CancelTimeoutMinutes,
		&d.CreatedAt, &d.Header)
	return d, one(err)
}

// DispatchWait is why a queued dispatch has no agent yet: its pool, the pool's enabled and online
// agents, how many queued dispatches of the pool are ahead of it, the agent it is pinned to, and
// what each busy agent of the pool runs. A busy run outside the waiting run's project carries no
// run, pipeline or build number, so a run page never names another project's work.
type DispatchWait struct {
	Pool   string     `json:"pool"`
	Agents int        `json:"agents"`
	Online int        `json:"online"`
	Ahead  int        `json:"ahead"`
	Pinned string     `json:"pinned,omitempty"`
	Busy   []BusyWith `json:"busy"`
}

// BusyWith is one busy agent and the run it works on; RunID is 0 for another project's run.
type BusyWith struct {
	Agent       string `json:"agent"`
	RunID       int64  `json:"runId,omitempty"`
	BuildNumber string `json:"buildNumber,omitempty"`
	Pipeline    string `json:"pipeline,omitempty"`
}

// DispatchWaits returns the DispatchWait of each queued dispatch of run, by dispatch id.
func DispatchWaits(ctx context.Context, db DB, run int64) (map[int64]DispatchWait, error) {
	rows, err := db.Query(ctx, `SELECT d.id, p.name, coalesce(pa.name, ''),
			(SELECT count(*) FROM agents a WHERE a.pool_id = d.pool_id AND a.enabled),
			(SELECT count(*) FROM agents a WHERE a.pool_id = d.pool_id AND a.enabled AND a.online),
			(SELECT count(*) FROM dispatches q WHERE q.pool_id = d.pool_id AND q.status = 'queued' AND q.id < d.id),
			coalesce((SELECT jsonb_agg(jsonb_build_object('agent', a.name,
					'runId', CASE WHEN bp.project_id = me.project_id THEN br.id ELSE 0 END,
					'buildNumber', CASE WHEN bp.project_id = me.project_id THEN br.build_number ELSE '' END,
					'pipeline', CASE WHEN bp.project_id = me.project_id THEN bp.name ELSE '' END) ORDER BY a.name)
				FROM dispatches b JOIN agents a ON a.id = b.agent_id
				LEFT JOIN runs br ON br.id = b.run_id LEFT JOIN pipelines bp ON bp.id = br.pipeline_id
				WHERE b.status = 'running' AND a.pool_id = d.pool_id), '[]')
		FROM dispatches d JOIN pools p ON p.id = d.pool_id LEFT JOIN agents pa ON pa.id = d.pinned_agent_id
		JOIN runs r ON r.id = d.run_id JOIN pipelines me ON me.id = r.pipeline_id
		WHERE d.run_id = $1 AND d.status = 'queued'`, run)
	if err != nil {
		return nil, err
	}
	out := map[int64]DispatchWait{}
	var id int64
	var w DispatchWait
	_, err = pgx.ForEachRow(rows, []any{&id, &w.Pool, &w.Pinned, &w.Agents, &w.Online, &w.Ahead, &w.Busy}, func() error {
		out[id] = w
		w = DispatchWait{}
		return nil
	})
	return out, err
}

// DispatchesOfRun returns the dispatches of run in id order.
func DispatchesOfRun(ctx context.Context, db DB, run int64) ([]Dispatch, error) {
	rows, err := db.Query(ctx, "SELECT "+dispatchCols+" WHERE run_id = $1 ORDER BY id", run)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Dispatch, error) { return scanDispatch(row) })
}

// ArtifactCountsOfRun returns how many artifacts each dispatch of run published, by dispatch id;
// a dispatch with none has no entry.
func ArtifactCountsOfRun(ctx context.Context, db DB, run int64) (map[int64]int, error) {
	rows, err := db.Query(ctx, "SELECT dispatch_id, count(*)::integer FROM artifacts WHERE run_id = $1 GROUP BY dispatch_id", run)
	if err != nil {
		return nil, err
	}
	out := map[int64]int{}
	var id int64
	var n int
	_, err = pgx.ForEachRow(rows, []any{&id, &n}, func() error { out[id] = n; return nil })
	return out, err
}

// PoolNameByID returns the name of pool id. ErrNotFound: no such pool.
func PoolNameByID(ctx context.Context, db DB, id int64) (string, error) {
	var name string
	err := db.QueryRow(ctx, "SELECT name FROM pools WHERE id = $1", id).Scan(&name)
	return name, one(err)
}

// SetDispatchMessage stores msg as the job message of dispatch id. The scheduler completes the
// message after the insert, because the message names the dispatch. ErrNotFound: no such dispatch.
func SetDispatchMessage(ctx context.Context, db DB, id int64, msg any) error {
	return affected(db.Exec(ctx, "UPDATE dispatches SET message = $2 WHERE id = $1", id, msg))
}

// CancelQueued finishes the dispatches among ids that are still queued as Canceled, with msg as a
// warning, and returns how many it finished. A dispatch an agent claimed meanwhile is left alone.
func CancelQueued(ctx context.Context, db DB, ids []int64, msg string) (int64, error) {
	tag, err := db.Exec(ctx, `UPDATE dispatches SET status = 'finished', result = 'Canceled', finished_at = now(),
			issues = issues || jsonb_build_array(jsonb_build_object('type', 'warning', 'message', $2::text))
		WHERE id = ANY($1) AND status = 'queued'`, ids, msg)
	return tag.RowsAffected(), err
}

// FlagRunning asks the agents to cancel the dispatches among ids that are running and not asked
// yet, through their heartbeat, and returns how many it flagged.
func FlagRunning(ctx context.Context, db DB, ids []int64) (int64, error) {
	tag, err := db.Exec(ctx, `UPDATE dispatches SET cancel_requested_at = now()
		WHERE id = ANY($1) AND status = 'running' AND cancel_requested_at IS NULL`, ids)
	return tag.RowsAffected(), err
}

// ExpireOutcomeHooks ends the queued outcome hook dispatches of run whose agent did not claim them
// by wait_until (R17): on_failure as Skipped with a warning, on_success as Failed with AgentLost.
// It returns how many it ended.
func ExpireOutcomeHooks(ctx context.Context, db DB, run int64) (int64, error) {
	tag, err := db.Exec(ctx, `UPDATE dispatches SET status = 'finished', finished_at = now(),
			result = CASE hook WHEN 'on_failure' THEN 'Skipped' ELSE 'Failed' END,
			issues = issues || jsonb_build_array(CASE hook
				WHEN 'on_failure' THEN jsonb_build_object('type', 'warning', 'code', $2::text,
					'message', 'on.failure did not run: its agent did not come back within the job timeout')
				ELSE jsonb_build_object('type', 'error', 'code', $2::text,
					'message', 'on.success did not run: its agent did not come back within the job timeout') END)
		WHERE run_id = $1 AND status = 'queued' AND hook IN ('on_failure', 'on_success') AND wait_until < now()`,
		run, protocol.IssueAgentLost)
	return tag.RowsAffected(), err
}

// DispatchByID returns dispatch id.
func DispatchByID(ctx context.Context, db DB, id int64) (Dispatch, error) {
	return scanDispatch(db.QueryRow(ctx, "SELECT "+dispatchCols+" WHERE id = $1", id))
}

// RunningDispatchByToken returns the running dispatch whose job token has hash, or ErrNotFound.
func RunningDispatchByToken(ctx context.Context, db DB, hash []byte) (Dispatch, error) {
	return scanDispatch(db.QueryRow(ctx, "SELECT "+dispatchCols+" WHERE job_token_hash = $1 AND status = 'running'", hash))
}

// VerifyJobKey reports ErrNotFound unless k authorizes a job report: a running dispatch k.Dispatch
// on agent k.Agent whose job token hash matches. It is run as a cheap read before a handler decrypts
// a dispatch's secrets to build the log masker, so an agent holding a valid agent credential but no
// claim on the dispatch cannot trigger that decryption of another project's secrets by presenting
// any job token for any dispatch id (AP4). It tests the same authorization Complete allows (status
// running, agent and token), not the stricter started_at the log and timeline writes add, so it
// never refuses a report the following write would accept.
func VerifyJobKey(ctx context.Context, db DB, k JobKey) error {
	var ok int
	err := db.QueryRow(ctx, `SELECT 1 FROM dispatches WHERE id = $1 AND agent_id = $2 AND job_token_hash = $3
		AND status = 'running'`, k.Dispatch, k.Agent, k.TokenHash).Scan(&ok)
	return one(err)
}

// Candidate is a queued dispatch an agent may be able to run.
type Candidate struct {
	ID      int64
	Demands []string
}

// targetOf is the membership test of R18 as an SQL condition on a dispatches row: it has no
// target, or its target is still a resource of agent (an SQL expression), as the agent itself or
// as an agent of the pool resource's pool (ADR 0067), whose row lookup ends with lock. It tests
// target_name, which never changes, because deleting the resource clears environment_resource_id:
// a target whose resource is gone fails the test until the watchdog fails the dispatch with
// TargetRemoved.
// It also holds the fork rule (R35, KTD10): a fork run's dispatch only for an agent that is a
// resource of no environment outside fork_environments, itself or through its pool. That part
// takes no row lock: the claim's FOR SHARE on the agent row orders it against Register, which
// upserts that row before it rewrites the agent's environments, and against AddPoolResource,
// which locks the pool's row and its agents' rows before it adds the pool.
// shortcut: a fork deployment to a VM that also belongs to another environment is not left out
// when its targets are snapshotted, so it fails at the watchdog's next pass, after other targets of
// its batch may have run; fail it at the snapshot if fork deployments to shared VMs are seen (TD-62).
func targetOf(agent, lock string) string {
	return `((dispatches.target_name IS NULL OR EXISTS (SELECT 1 FROM environment_resources r
		WHERE r.id = dispatches.environment_resource_id
			AND (r.agent_id = ` + agent + ` OR r.pool_id = (SELECT pool_id FROM agents WHERE id = ` + agent + `)) ` + lock + `))
		AND (dispatches.fork_environments IS NULL OR ` + forkAllows(agent, "dispatches.fork_environments") + `))`
}

// forkAllows is the fork rule as an SQL condition: agent (an SQL expression) is a resource of no
// environment outside envs (an SQL bigint[] expression), neither itself nor through its pool.
func forkAllows(agent, envs string) string {
	return `NOT EXISTS (SELECT 1 FROM environment_resources f
		WHERE (f.agent_id = ` + agent + ` OR f.pool_id = (SELECT pool_id FROM agents WHERE id = ` + agent + `))
		AND NOT f.environment_id = ANY(` + envs + `))`
}

// plainAllows is the plain job rule (ADR 0074) as an SQL condition on a dispatches row: a dispatch
// without a target goes only to an agent (an SQL expression) that is a resource of no environment
// its stage does not deploy to, whose checks the run never passed, unless its pool allows plain
// jobs. The claim's lock on the agent row orders it as it orders the fork rule. It is not part of
// targetOf, whose watchdog step would report such a dispatch as a removed target.
// shortcut: a job queued while its pool still had an agent for it waits when the last one joins an
// environment, as for a pool without agents; the queue timeout of TD-48 would end both.
func plainAllows(agent string) string {
	return `(dispatches.stage_environments IS NULL OR dispatches.target_name IS NOT NULL
		OR (SELECT allow_plain_jobs FROM pools WHERE id = dispatches.pool_id)
		OR ` + forkAllows(agent, "dispatches.stage_environments") + `)`
}

// poolServes is the project rule of a pool (ADR 0075) as an SQL condition on a dispatches row: its
// pool serves every project, or the project of its run. A dispatch without a run has no project.
const poolServes = `(dispatches.run_id IS NULL OR EXISTS (SELECT 1 FROM pools po WHERE po.id = dispatches.pool_id
	AND (po.all_projects OR EXISTS (SELECT 1 FROM pool_projects pp JOIN pipelines pl ON pl.project_id = pp.project_id
		JOIN runs r ON r.pipeline_id = pl.id WHERE pp.pool_id = po.id AND r.id = dispatches.run_id))))`

// QueuedCandidates returns up to limit queued dispatches of pool, oldest first, that are
// unpinned or pinned to agent, have no target or one that is still agent's resource, and that the
// fork, plain job and project rules let it take. It takes no locks.
func QueuedCandidates(ctx context.Context, db DB, pool, agent int64, limit int) ([]Candidate, error) {
	rows, err := db.Query(ctx, `SELECT id, demands FROM dispatches WHERE pool_id = $1 AND status = 'queued'
		AND (pinned_agent_id IS NULL OR pinned_agent_id = $2) AND `+targetOf("$2", "")+` AND `+plainAllows("$2")+` AND `+poolServes+` ORDER BY id LIMIT $3`,
		pool, agent, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Candidate])
}

// Claimed is a claimed dispatch: its id, its job message with the envelope added, and the sources
// of its secrets and its connection refs, each nil when it has none and for a fork run's dispatch
// (R14, KTD8; R25, R27).
type Claimed struct {
	ID             int64
	Message        json.RawMessage
	SecretRefs     map[string]SecretRef
	ConnectionRefs map[string]string
}

// Claim gives the agent the oldest still-queued dispatch among ids and returns it, with the
// stored message and the envelope added, and keeps a header of the pool and agent on the dispatch
// (pool, agent, agentId, os, arch, agentVersion, image when the job has a container, capabilities
// as a count), so it outlives the agent and the pool (ADR 0026, TD-123). The agent row is locked and must still
// hold secretHash and be enabled and online, so a disable, delete, re-registration or offline
// mark that committed since the poll began wins. A dispatch with a target also needs its resource
// row, locked, to still be the agent's, so a resource removal that committed first wins too.
// ErrNotFound means no claim: the agent may not claim, every match was taken, or the agent
// already runs a dispatch.
func Claim(ctx context.Context, tx pgx.Tx, agent int64, secretHash []byte, ids []int64, tokenHash []byte, token string) (Claimed, error) {
	var c Claimed
	if err := one(tx.QueryRow(ctx, `SELECT id FROM agents WHERE id = $1
		AND (secret_hash = $2 OR (access_hash = $2 AND access_expires_at > now())) AND enabled AND online
		AND update_requested_version IS NULL
		FOR SHARE`, agent, secretHash).Scan(&agent)); err != nil {
		return c, err
	}
	// shortcut: a job's timeout starts at the claim, so time waiting in the queue counts against no
	// limit and a job for a pool without agents waits forever; add a queue timeout when users ask
	// for one (TD-48).
	err := tx.QueryRow(ctx, `WITH next AS (
			SELECT id FROM dispatches WHERE id = ANY($1) AND status = 'queued'
				AND (pinned_agent_id IS NULL OR pinned_agent_id = $2) AND `+targetOf("$2", "FOR SHARE")+`
				AND `+plainAllows("$2")+` AND `+poolServes+`
			ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED)
		UPDATE dispatches d SET status = 'running', agent_id = $2, claimed_at = now(), started_at = NULL,
			cancel_requested_at = NULL, job_token_hash = $3, timeout_at = now() + make_interval(mins => d.timeout_minutes),
			header = (SELECT jsonb_strip_nulls(jsonb_build_object('pool', p.name, 'agent', a.name, 'agentId', a.id, 'os', a.os,
					'arch', a.arch, 'agentVersion', a.version, 'image', d.message -> 'container' ->> 'image',
					'capabilities', (SELECT count(*) FROM jsonb_object_keys(a.system_capabilities || a.user_capabilities))))
				FROM agents a JOIN pools p ON p.id = a.pool_id WHERE a.id = $2)
		FROM next WHERE d.id = next.id
		RETURNING d.id, d.message || jsonb_build_object('protocol', $4::text, 'dispatchId', d.id, 'jobToken', $5::text,
			'timeoutInMinutes', d.timeout_minutes, 'cancelTimeoutInMinutes', d.cancel_timeout_minutes),
			CASE WHEN d.fork_environments IS NULL THEN d.secret_refs END,
			CASE WHEN d.fork_environments IS NULL THEN d.connection_refs END`,
		ids, agent, tokenHash, protocol.Version, token).Scan(&c.ID, &c.Message, &c.SecretRefs, &c.ConnectionRefs)
	if err = conflict(err); errors.Is(err, ErrConflict) { // the agent already runs a dispatch (TD-19)
		return Claimed{}, ErrNotFound
	}
	return c, one(err)
}

// FailClaimed fails dispatch id, just claimed in tx, with an error issue of code and msg.
func FailClaimed(ctx context.Context, tx pgx.Tx, id int64, code, msg string) error {
	_, err := failWhere(ctx, tx, code, msg, "id = $3", id)
	return err
}

// timedOut is true when the Canceled result $4 only reports the dispatch's own timeout (R50): it
// passed timeout_at, any cancel request it has came at or after timeout_at, and it has no run with
// a cancel request (a dispatch without a run has none).
const timedOut = `$4 = 'Canceled' AND timeout_at < now() AND (cancel_requested_at IS NULL OR cancel_requested_at >= timeout_at)
	AND NOT EXISTS (SELECT 1 FROM runs r WHERE r.id = dispatches.run_id AND r.cancel_requested_at IS NOT NULL)`

// Complete finishes dispatch id with result, issues and outputs (nil: none). A Canceled result
// that only reports the dispatch's timeout is stored as Failed with a TimedOut issue. The dispatch
// must be running on agent with the job token of tokenHash; otherwise it returns ErrNotFound and
// changes nothing.
func Complete(ctx context.Context, db DB, id, agent int64, tokenHash []byte, result string, issues []protocol.Issue, outputs map[string]string) error {
	issues = cleanIssues(issues, 0)
	clean := map[string]string{}
	for k, v := range outputs {
		clean[noNUL(k)] = noNUL(v)
	}
	return badValue(affected(db.Exec(ctx, `UPDATE dispatches SET status = 'finished', outputs = $6,
			result = CASE WHEN `+timedOut+` THEN 'Failed' ELSE $4 END,
			issues = issues || $5::jsonb || CASE WHEN `+timedOut+` THEN jsonb_build_array(jsonb_build_object('type', 'error',
				'code', $7::text, 'message', 'the job did not finish within its timeout')) ELSE '[]' END,
			finished_at = now(), started_at = coalesce(started_at, now()), job_token_hash = NULL
		WHERE id = $1 AND agent_id = $2 AND job_token_hash = $3 AND status = 'running'`,
		id, agent, tokenHash, result, issues, clean, protocol.IssueTimedOut)))
}

// JobKey names a dispatch as an agent reports on it: its id, the calling agent and the hash of
// the job token the agent sent.
type JobKey struct {
	Dispatch  int64
	Agent     int64
	TokenHash []byte
}

// jobGate is the auth CTE of every job report write (KTD14): dispatch $1, running and started on
// agent $2 with job token hash $3, with its run and the step count of its message. It locks the
// row, so a finish that commits first empties it and none commits while the write runs. FOR NO
// KEY UPDATE rather than FOR SHARE: the log write updates the row, and two writers holding a
// share lock would deadlock there, and the per-dispatch caps hold only when writers queue.
const jobGate = `auth AS MATERIALIZED (SELECT id, run_id, log_line_count,
		CASE jsonb_typeof(message -> 'steps') WHEN 'array' THEN jsonb_array_length(message -> 'steps') ELSE 0 END AS steps
	FROM dispatches WHERE id = $1 AND agent_id = $2 AND job_token_hash = $3 AND status = 'running' AND started_at IS NOT NULL
	FOR NO KEY UPDATE)`

// Errors of a job report write the agent must not retry, besides ErrNotFound (the job token is
// not valid for a running, started dispatch of the agent). They come as a *Refusal with the
// message the agent is shown.
var (
	// ErrInvalid: a value breaks a rule, such as a name over 256 characters or a step the job
	// does not have.
	ErrInvalid = errors.New("invalid")
	// ErrTooLarge: the write would pass a cap of the dispatch.
	ErrTooLarge = errors.New("too large")
)

// badValue turns a data exception (SQLSTATE class 22) or a program limit (class 54) into
// ErrInvalid, so a value PostgreSQL cannot store is dropped by the agent instead of retried.
func badValue(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && (strings.HasPrefix(pe.Code, "22") || strings.HasPrefix(pe.Code, "54")) {
		return refuse(ErrInvalid, "the server cannot store a value of this request: %s", pe.Message)
	}
	return err
}

// noNUL replaces NUL, which PostgreSQL text and jsonb cannot hold, with U+FFFD.
func noNUL(s string) string { return strings.ReplaceAll(s, "\x00", "\uFFFD") }

// cut returns s without NUL, cut to at most n bytes on a rune boundary; n 0: not cut.
func cut(s string, n int) string {
	s = noNUL(s)
	if n == 0 || len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// cutRunes returns s without NUL, cut to at most n characters.
func cutRunes(s string, n int) string {
	s = noNUL(s)
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}

// cleanIssues returns the first n issues (0: all) without NUL, each message cut to
// protocol.MaxIssueMessage bytes, and never nil.
func cleanIssues(issues []protocol.Issue, n int) []protocol.Issue {
	if n > 0 && len(issues) > n {
		issues = issues[:n]
	}
	out := make([]protocol.Issue, len(issues))
	for i, is := range issues {
		out[i] = protocol.Issue{Type: noNUL(is.Type), Code: noNUL(is.Code), Message: cut(is.Message, protocol.MaxIssueMessage),
			SourcePath: noNUL(is.SourcePath), LineNumber: is.LineNumber}
	}
	return out
}

// FailOrphaned fails, with AgentLost, every running dispatch whose agent is offline.
func FailOrphaned(ctx context.Context, db DB) (int64, error) {
	return failWhere(ctx, db, protocol.IssueAgentLost, "the agent went offline before the job finished",
		"status = 'running' AND agent_id IN (SELECT id FROM agents WHERE NOT online)")
}

// FailPinnedToOffline fails, with AgentLost, every queued dispatch pinned to an agent offline
// for longer than after. Outcome hooks are left to wait for their agent until wait_until (R17).
func FailPinnedToOffline(ctx context.Context, db DB, after time.Duration) (int64, error) {
	return failWhere(ctx, db, protocol.IssueAgentLost, "the agent this job is pinned to stayed offline",
		`status = 'queued' AND hook NOT IN ('on_failure', 'on_success')
		AND pinned_agent_id IN (SELECT id FROM agents WHERE NOT online AND offline_at < now() - make_interval(secs => $3))`,
		after.Seconds())
}

// FailPinnedToDisabled fails, with AgentDisabled, every queued lifecycle dispatch pinned to a
// disabled agent (R46).
func FailPinnedToDisabled(ctx context.Context, db DB) (int64, error) {
	return failWhere(ctx, db, protocol.IssueAgentDisabled, "the agent of this deployment target is disabled",
		"status = 'queued' AND hook = 'lifecycle' AND pinned_agent_id IN (SELECT id FROM agents WHERE NOT enabled)")
}

// FailTargetRemoved fails, with TargetRemoved, every queued dispatch whose target is no longer a
// resource of the agent it is pinned to: the resource was removed, or its agent re-registered
// without the environment (R18). It also fails a fork run's dispatch pinned to an agent the fork
// rule now bars (KTD10, TD-62). It is the claim's membership test against the pinned agent.
func FailTargetRemoved(ctx context.Context, db DB) (int64, error) {
	return failWhere(ctx, db, protocol.IssueTargetRemoved, "the deployment target is no longer a resource of its environment on its agent, "+
		"or, for a run from a fork, its agent is now also a resource of an environment the stage does not deploy to",
		"status = 'queued' AND NOT "+targetOf("dispatches.pinned_agent_id", ""))
}

// FailPoolNotAllowed fails, with PoolNotAllowed, every queued dispatch whose pool no longer serves
// the project of its run, which the claim refuses.
func FailPoolNotAllowed(ctx context.Context, db DB) (int64, error) {
	return failWhere(ctx, db, protocol.IssuePoolNotAllowed, "the project of this job may no longer use its pool",
		"status = 'queued' AND NOT "+poolServes)
}

// FlagTimedOut asks the agent to cancel every running dispatch past its timeout.
func FlagTimedOut(ctx context.Context, db DB) (int64, error) {
	tag, err := db.Exec(ctx, `UPDATE dispatches SET cancel_requested_at = now()
		WHERE status = 'running' AND cancel_requested_at IS NULL AND timeout_at < now()`)
	return tag.RowsAffected(), err
}

// FailCancelTimedOut fails, with TimedOut, every running dispatch still running a cancel grace
// after it was asked to cancel.
func FailCancelTimedOut(ctx context.Context, db DB) (int64, error) {
	return failWhere(ctx, db, protocol.IssueTimedOut, "the job did not stop within its cancel grace after it was asked to cancel",
		"status = 'running' AND cancel_requested_at + make_interval(mins => cancel_timeout_minutes) < now()")
}
