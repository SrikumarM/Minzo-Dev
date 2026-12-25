// SPDX-License-Identifier: Apache-2.0

package store

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/protocol"
)

// Agent is a registered agent as admins and readers see it.
type Agent struct {
	ID                     int64
	PoolID                 int64
	Pool                   string
	Name                   string
	Hostname               string
	OS                     string
	Arch                   string
	Version                string
	UpdateRequestedVersion string
	UpdateStatus           string
	UpdateError            string
	State                  string // idle, busy, offline or disabled
	Enabled                bool
	LastHeartbeatAt        *time.Time
	CurrentDispatchID      *int64
	SystemCapabilities     map[string]string
	UserCapabilities       map[string]string
	Environments           []Membership
	RegisteredAt           time.Time
	RegisteredBy           *int64 // the registration token that last registered it
	Owner                  *int64 // the creator of that token: the agent's owner by plan R18
}

// Membership is an agent's resource in an environment: its own, with that resource's tags, or its
// pool's (ADR 0067), with the agent's tags.
type Membership struct {
	Project     string   `json:"project"`
	Environment string   `json:"environment"`
	Tags        []string `json:"tags"`
	Pool        string   `json:"pool,omitempty"` // the pool, when the agent is a resource there through it
}

const agentCols = `a.id, a.pool_id, p.name, a.name, a.hostname, a.os, a.arch, a.version, ` + agentState + `, a.enabled,
	a.last_heartbeat_at, (SELECT d.id FROM dispatches d WHERE d.agent_id = a.id AND d.status = 'running'),
	a.system_capabilities, a.user_capabilities, coalesce(a.update_requested_version, ''), a.update_status, a.update_error,
	coalesce((SELECT jsonb_agg(jsonb_build_object('project', pr.name, 'environment', e.name,
			'tags', CASE WHEN r.pool_id IS NULL THEN r.tags ELSE a.tags END,
			'pool', CASE WHEN r.pool_id IS NOT NULL THEN p.name END) ORDER BY pr.name, e.name)
		FROM environment_resources r JOIN environments e ON e.id = r.environment_id JOIN projects pr ON pr.id = e.project_id
		WHERE r.agent_id = a.id OR r.pool_id = a.pool_id), '[]'),
	a.registered_at, a.registration_token_id, (SELECT t.created_by FROM registration_tokens t WHERE t.id = a.registration_token_id)
	FROM agents a JOIN pools p ON p.id = a.pool_id`

func scanAgent(row pgx.Row) (Agent, error) {
	var a Agent
	err := row.Scan(&a.ID, &a.PoolID, &a.Pool, &a.Name, &a.Hostname, &a.OS, &a.Arch, &a.Version, &a.State, &a.Enabled,
		&a.LastHeartbeatAt, &a.CurrentDispatchID, &a.SystemCapabilities, &a.UserCapabilities, &a.UpdateRequestedVersion,
		&a.UpdateStatus, &a.UpdateError, &a.Environments, &a.RegisteredAt,
		&a.RegisteredBy, &a.Owner)
	return a, err
}

// AgentFilter limits an agents list. Empty or nil fields do not limit it.
type AgentFilter struct {
	Pool         string // pool name
	State        string
	RegisteredBy *int64 // the registration token that last registered the agent
	Owner        *int64 // a user: only agents a token they created registered (plan R18)
}

// ListAgents returns up to limit agents matching f with an id above after, in id order.
func ListAgents(ctx context.Context, db DB, f AgentFilter, after int64, limit int) ([]Agent, error) {
	rows, err := db.Query(ctx, "SELECT "+agentCols+` WHERE a.id > $1 AND ($2 = '' OR lower(p.name) = lower($2))
		AND ($3 = '' OR (`+agentState+`) = $3) AND ($4::bigint IS NULL OR a.registration_token_id = $4)
		AND ($5::bigint IS NULL OR `+OwnedAgentSQL("a", "$5")+`) ORDER BY a.id LIMIT $6`,
		after, f.Pool, f.State, f.RegisteredBy, f.Owner, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var as []Agent
	for rows.Next() {
		a, err := scanAgent(rows)
		if err != nil {
			return nil, err
		}
		as = append(as, a)
	}
	return as, rows.Err()
}

// AgentByID returns agent id.
func AgentByID(ctx context.Context, db DB, id int64) (Agent, error) {
	a, err := scanAgent(db.QueryRow(ctx, "SELECT "+agentCols+" WHERE a.id = $1", id))
	return a, one(err)
}

// UpdateAgent sets enabled and replaces the user capabilities; a nil argument leaves that field
// unchanged.
func UpdateAgent(ctx context.Context, db DB, id int64, enabled *bool, userCaps map[string]string) error {
	return affected(db.Exec(ctx, `UPDATE agents SET enabled = coalesce($2, enabled),
		user_capabilities = coalesce($3::jsonb, user_capabilities) WHERE id = $1`, id, enabled, nullMap(userCaps)))
}

// RequestAgentUpdate asks an agent to install version on its next idle heartbeat.
func RequestAgentUpdate(ctx context.Context, db DB, id int64, version string) error {
	return affected(db.Exec(ctx, `UPDATE agents SET update_requested_version = $2, update_status = 'pending',
		update_error = '', update_requested_at = now(), update_finished_at = NULL WHERE id = $1`, id, version))
}

// FailAgentUpdate ends the request of agent id for version with why, so the agent takes jobs again.
func FailAgentUpdate(ctx context.Context, db DB, id int64, version, why string) error {
	_, err := db.Exec(ctx, `UPDATE agents SET update_requested_version = NULL, update_status = 'failed', update_error = $3,
		update_failed_version = $2, update_finished_at = now() WHERE id = $1 AND update_requested_version = $2`, id, version, why)
	return err
}

// RequestPoolUpdate asks every agent of pool id for which target answers a version to update to
// it, and returns how many it asked.
func RequestPoolUpdate(ctx context.Context, tx pgx.Tx, poolID int64, target func(os, arch, version string) (string, bool)) (int64, error) {
	rows, err := tx.Query(ctx, `SELECT id, os, arch, version FROM agents WHERE pool_id = $1 FOR UPDATE`, poolID)
	if err != nil {
		return 0, err
	}
	want := map[int64]string{}
	for rows.Next() {
		var id int64
		var os, arch, v string
		if err := rows.Scan(&id, &os, &arch, &v); err != nil {
			rows.Close()
			return 0, err
		}
		if to, ok := target(os, arch, v); ok {
			want[id] = to
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for id, v := range want {
		if err := RequestAgentUpdate(ctx, tx, id, v); err != nil {
			return 0, err
		}
	}
	return int64(len(want)), nil
}

// DeleteAgent deletes agent id with its resources. The dispatch it runs and the queued ones pinned
// to it fail with AgentLost first, so none is left running without an agent or becomes claimable
// by another agent.
func DeleteAgent(ctx context.Context, tx pgx.Tx, id int64) error {
	if err := one(tx.QueryRow(ctx, "SELECT id FROM agents WHERE id = $1 FOR UPDATE", id).Scan(&id)); err != nil {
		return err
	}
	if _, err := failWhere(ctx, tx, protocol.IssueAgentLost, "the agent was deleted before the job finished",
		"(agent_id = $3 AND status = 'running') OR (pinned_agent_id = $3 AND status = 'queued')", id); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "DELETE FROM agents WHERE id = $1", id)
	return err
}

// AgentKey is what an agent call needs about the agent its secret belongs to.
type AgentKey struct {
	ID                 int64
	PoolID             int64
	OS                 string
	Arch               string
	Enabled            bool
	SystemCapabilities map[string]string
	UserCapabilities   map[string]string
	SealKey            []byte // the X25519 public key its claims' secrets are sealed to; nil: none
}

// AgentBySecret returns the agent whose secret has hash, or ErrNotFound.
func AgentBySecret(ctx context.Context, db DB, hash []byte) (AgentKey, error) {
	var k AgentKey
	err := db.QueryRow(ctx, `SELECT id, pool_id, os, arch, enabled AND update_requested_version IS NULL,
		system_capabilities, user_capabilities, seal_key FROM agents WHERE secret_hash = $1`, hash).
		Scan(&k.ID, &k.PoolID, &k.OS, &k.Arch, &k.Enabled, &k.SystemCapabilities, &k.UserCapabilities, &k.SealKey)
	return k, one(err)
}

// AgentByAccess returns an agent for an unexpired short-lived access token.
func AgentByAccess(ctx context.Context, db DB, hash []byte) (AgentKey, error) {
	var k AgentKey
	err := db.QueryRow(ctx, `SELECT id, pool_id, os, arch, enabled AND update_requested_version IS NULL,
		system_capabilities, user_capabilities, seal_key FROM agents
		WHERE access_hash = $1 AND access_expires_at > now()`, hash).
		Scan(&k.ID, &k.PoolID, &k.OS, &k.Arch, &k.Enabled, &k.SystemCapabilities, &k.UserCapabilities, &k.SealKey)
	return k, one(err)
}

// SetSealKey stores the seal key of agent id when it has none, and reports whether it did. The
// same key again changes nothing; another key is ErrConflict, so whoever holds the agent's bearer
// cannot swap in a key of their own: only a registration replaces it.
func SetSealKey(ctx context.Context, tx pgx.Tx, id int64, key []byte) (bool, error) {
	var old []byte
	if err := one(tx.QueryRow(ctx, `SELECT seal_key FROM agents WHERE id = $1 FOR UPDATE`, id).Scan(&old)); err != nil {
		return false, err
	}
	switch {
	case old == nil:
		_, err := tx.Exec(ctx, `UPDATE agents SET seal_key = $2 WHERE id = $1`, id, key)
		return err == nil, err
	case bytes.Equal(old, key):
		return false, nil
	}
	return false, ErrConflict
}

// IssueAgentAccess verifies a non-replayed assertion and stores the new access token hash.
func IssueAgentAccess(ctx context.Context, tx pgx.Tx, claims protocol.AgentTokenClaims, signature, accessHash []byte,
	now time.Time) error {
	var public []byte
	var last *time.Time
	if err := one(tx.QueryRow(ctx, `SELECT public_key, last_assertion_at FROM agents WHERE id = $1 FOR UPDATE`, claims.AgentID).
		Scan(&public, &last)); err != nil {
		return err
	}
	iat, exp := time.Unix(claims.IAT, 0), time.Unix(claims.Exp, 0)
	if len(public) != ed25519.PublicKeySize || exp.Before(now.Add(-time.Minute)) || iat.After(now.Add(time.Minute)) ||
		exp.After(iat.Add(5*time.Minute)) || !exp.After(iat) || last != nil && !iat.After(*last) {
		return ErrRefused
	}
	b, _ := json.Marshal(claims)
	if !ed25519.Verify(ed25519.PublicKey(public), b, signature) {
		return ErrRefused
	}
	_, err := tx.Exec(ctx, `UPDATE agents SET access_hash = $2, access_expires_at = $3,
		last_assertion_at = $4 WHERE id = $1`, claims.AgentID, accessHash, now.Add(time.Hour), iat)
	return err
}

// SetAgentKey upgrades a legacy bearer-secret agent to public-key authentication.
func SetAgentKey(ctx context.Context, db DB, id int64, secretHash, public []byte) error {
	if len(public) != ed25519.PublicKeySize {
		return ErrRefused
	}
	return affected(db.Exec(ctx, `UPDATE agents SET public_key = $3, secret_hash = NULL,
		access_hash = NULL, access_expires_at = NULL, last_assertion_at = NULL
		WHERE id = $1 AND secret_hash = $2`, id, secretHash, public))
}

// Errors of a refused registration, besides ErrNotFound (missing pool or environment) and
// ErrConflict (resource name taken).
var (
	// ErrRefused: the registration token is unknown, revoked, expired or used up.
	ErrRefused = errors.New("refused")
	// ErrTakeover: an own-agents-only token tried to register an agent name that another token
	// registered (plan R37). The agent sees the ErrRefused message.
	ErrTakeover = fmt.Errorf("%w: the agent name was registered by another token", ErrRefused)
	// ErrOutOfScope: the pool or an environment is not allowed by the token.
	ErrOutOfScope = errors.New("out of scope")
	// ErrAmbiguous: a bare environment name matches several of the token's environments.
	ErrAmbiguous = errors.New("ambiguous")
)

// Refusal is a refused registration with the message the agent is shown.
type Refusal struct {
	Err error
	Msg string
}

func (r *Refusal) Error() string { return r.Msg }
func (r *Refusal) Unwrap() error { return r.Err }

func refuse(err error, format string, args ...any) error {
	return &Refusal{Err: err, Msg: fmt.Sprintf(format, args...)}
}

// Registration is one agent registering with a token.
type Registration struct {
	TokenHash    []byte
	Name         string
	Pool         string
	Environments []protocol.EnvironmentRequest
	Hostname     string
	OS           string
	Arch         string
	Version      string
	Capabilities map[string]string
	SecretHash   []byte
	PublicKey    []byte
	SealKey      []byte   // nil: none; a re-registration replaces or clears the earlier one
	Tags         []string // the agent's own; they replace those of an earlier registration
}

// Registered describes a successful registration.
type Registered struct {
	AgentID   int64
	Name      string
	Again     bool // an existing agent of that name was registered again
	TokenID   int64
	TokenName string
	// OwnAgentsOnly: the token may re-register only an agent name it registered itself.
	OwnAgentsOnly bool
	PoolID        int64
	Pool          string // the pool's stored spelling
	PoolCreated   bool
	Environments  []string // project/environment
}

// unknownToken is the message of a refused token, and of one refused an agent name it does not
// own.
const unknownToken = "the registration token is unknown, revoked, expired or used up"

// Register registers r in one transaction (ADR 0013, ADR 0022). It locks the token row, so
// concurrent uses of one token count exactly, then the agent row, which it creates or takes over
// by name. An own-agents-only token takes over only an agent it registered itself (plan R37,
// ADR 0056).
func Register(ctx context.Context, tx pgx.Tx, r Registration) (Registered, error) {
	var out Registered
	var pools, envs []string
	var auto, hold bool
	err := tx.QueryRow(ctx, `SELECT id, name, own_agents_only, allowed_pools, allowed_environments, auto_create, start_disabled
		FROM registration_tokens WHERE token_hash = $1 AND revoked_at IS NULL AND expires_at > now()
		AND (max_uses IS NULL OR uses < max_uses) FOR UPDATE`, r.TokenHash).Scan(&out.TokenID, &out.TokenName,
		&out.OwnAgentsOnly, &pools, &envs, &auto, &hold)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, refuse(ErrRefused, unknownToken)
	}
	if err != nil {
		return out, err
	}
	if !slices.ContainsFunc(pools, func(p string) bool { return strings.EqualFold(p, r.Pool) }) {
		return out, refuse(ErrOutOfScope, "pool %q is not allowed by this registration token", r.Pool)
	}
	if out.PoolID, out.Pool, out.PoolCreated, err = registerPool(ctx, tx, r.Pool, auto); err != nil {
		return out, err
	}

	type join struct {
		id   int64
		name string
		tags []string
	}
	var joins []join
	ids := []int64{} // never nil: NOT x = ANY(NULL) would match nothing below
	out.Environments = []string{}
	for _, e := range r.Environments {
		q, err := resolveEnvironment(envs, e.Name)
		if err != nil {
			return out, err
		}
		project, env, _ := strings.Cut(q, "/")
		var id int64
		err = tx.QueryRow(ctx, `SELECT e.id FROM environments e JOIN projects p ON p.id = e.project_id
			WHERE p.name = $1 AND e.name = $2`, project, env).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return out, refuse(ErrNotFound, "environment %q does not exist", q)
		}
		if err != nil {
			return out, err
		}
		joins = append(joins, join{id, q, e.Tags})
		ids = append(ids, id)
		out.Environments = append(out.Environments, q)
	}
	// One resource per agent and environment: where its pool is one, the agent is there through it,
	// with its own tags, and gets no resource of its own (ADR 0067).
	// The share lock waits for an AddPoolResource of the pool, which holds the row FOR UPDATE, and
	// keeps one from starting, so the check (a statement of its own, to see that commit) is race-free.
	if _, err := tx.Exec(ctx, "SELECT 1 FROM pools WHERE id = $1 FOR KEY SHARE", out.PoolID); err != nil {
		return out, err
	}
	rows, err := tx.Query(ctx, "SELECT environment_id FROM environment_resources WHERE pool_id = $1 AND environment_id = ANY($2)", out.PoolID, ids)
	if err != nil {
		return out, err
	}
	viaPool, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return out, err
	}
	joins = slices.DeleteFunc(joins, func(j join) bool { return slices.Contains(viaPool, j.id) })

	caps := r.Capabilities
	if caps == nil {
		caps = map[string]string{}
	}
	var inserted bool
	// The own-agents-only rule sits in the upsert's WHERE, which judges the existing row once it is locked,
	// so a concurrent first registration of the name cannot slip past it. A refused takeover
	// updates nothing and returns no row.
	err = tx.QueryRow(ctx, `INSERT INTO agents (pool_id, name, hostname, os, arch, version, secret_hash, public_key, enabled, system_capabilities,
			registration_token_id, tags, seal_key)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NOT $9::boolean, $10, $11, $13, $14)
		ON CONFLICT (pool_id, lower(name)) DO UPDATE SET hostname = EXCLUDED.hostname, os = EXCLUDED.os,
			arch = EXCLUDED.arch, version = EXCLUDED.version, secret_hash = EXCLUDED.secret_hash, public_key = EXCLUDED.public_key,
			seal_key = EXCLUDED.seal_key,
			access_hash = NULL, access_expires_at = NULL, last_assertion_at = NULL,
			enabled = agents.enabled AND NOT $9::boolean, online = false, offline_at = now(), reported_state = 'idle',
			system_capabilities = EXCLUDED.system_capabilities, registration_token_id = EXCLUDED.registration_token_id,
			tags = EXCLUDED.tags
		WHERE NOT $12::boolean OR agents.registration_token_id = $11
		RETURNING id, name, xmax = 0`,
		out.PoolID, r.Name, r.Hostname, r.OS, r.Arch, r.Version, nullBytes(r.SecretHash), nullBytes(r.PublicKey), hold, caps, out.TokenID,
		out.OwnAgentsOnly, nonNil(r.Tags), nullBytes(r.SealKey)).
		Scan(&out.AgentID, &out.Name, &inserted)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, refuse(ErrTakeover, unknownToken)
	}
	if err != nil {
		return out, err
	}
	out.Again = !inserted
	if out.Again {
		// The old process can no longer complete what it was running.
		if _, err := failWhere(ctx, tx, protocol.IssueAgentLost, "the agent was registered again before the job finished",
			"agent_id = $3 AND status = 'running'", out.AgentID); err != nil {
			return out, err
		}
	}

	if _, err := tx.Exec(ctx, "DELETE FROM environment_resources WHERE agent_id = $1 AND NOT environment_id = ANY($2)", out.AgentID, ids); err != nil {
		return out, err
	}
	for _, j := range joins {
		_, err := tx.Exec(ctx, `INSERT INTO environment_resources (environment_id, agent_id, name, tags) VALUES ($1, $2, $3, $4)
			ON CONFLICT (environment_id, agent_id) DO UPDATE SET tags = EXCLUDED.tags`, j.id, out.AgentID, out.Name, nonNil(j.tags))
		if errors.Is(conflict(err), ErrConflict) {
			return out, refuse(ErrConflict, "environment %q already has a resource named %q", j.name, out.Name)
		}
		if err != nil {
			return out, err
		}
	}
	_, err = tx.Exec(ctx, "UPDATE registration_tokens SET uses = uses + 1, last_used_at = now() WHERE id = $1", out.TokenID)
	return out, err
}

// registerPool returns the id and stored spelling of the pool that name matches without case,
// creating it as typed when auto allows.
func registerPool(ctx context.Context, tx pgx.Tx, name string, auto bool) (id int64, stored string, created bool, err error) {
	err = tx.QueryRow(ctx, "SELECT id, name FROM pools WHERE lower(name) = lower($1)", name).Scan(&id, &stored)
	if !errors.Is(err, pgx.ErrNoRows) {
		return id, stored, false, err
	}
	if !auto {
		return 0, "", false, refuse(ErrNotFound, "pool %q does not exist", name)
	}
	err = tx.QueryRow(ctx, "INSERT INTO pools (name, auto_created) VALUES ($1, true) ON CONFLICT (lower(name)) DO NOTHING RETURNING id", name).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) { // created by a concurrent registration
		err = tx.QueryRow(ctx, "SELECT id, name FROM pools WHERE lower(name) = lower($1)", name).Scan(&id, &stored)
		return id, stored, false, err
	}
	return id, name, err == nil, err
}

// resolveEnvironment returns the project/environment of the token's allowed list that name
// means. A qualified name must be listed; a bare one must match exactly one entry.
func resolveEnvironment(allowed []string, name string) (string, error) {
	if strings.Contains(name, "/") {
		if i := slices.IndexFunc(allowed, func(a string) bool { return strings.EqualFold(a, name) }); i >= 0 {
			return allowed[i], nil
		}
		return "", refuse(ErrOutOfScope, "environment %q is not allowed by this registration token", name)
	}
	var found []string
	for _, a := range allowed {
		if _, env, _ := strings.Cut(a, "/"); strings.EqualFold(env, name) {
			found = append(found, a)
		}
	}
	switch len(found) {
	case 0:
		return "", refuse(ErrOutOfScope, "environment %q is not allowed by this registration token", name)
	case 1:
		return found[0], nil
	}
	return "", refuse(ErrAmbiguous, "environment %q matches %s; qualify it as project/name", name, strings.Join(found, ", "))
}

// Beat is one heartbeat.
type Beat struct {
	AgentID       int64 // 0: the credential alone names the agent
	SecretHash    []byte
	Status        string
	DispatchID    *int64            // the dispatch the agent reports running
	Capabilities  map[string]string // nil: unchanged
	LostAfter     time.Duration     // how old an unreported claim must be before it is requeued or failed
	Version       string
	UpdateVersion string
	UpdateStatus  string
	UpdateError   string
}

// BeatResult is the server's side of a heartbeat.
type BeatResult struct {
	AgentID       int64
	Enabled       bool
	Cancel        []int64
	UpdateVersion string
	UpdateStatus  string
}

// Heartbeat records b: the agent is online now. A dispatch the agent reports is started; one that
// no longer runs on this agent (finished, requeued or failed since the claim) is put in Cancel, so
// the agent drops it instead of running it. A running dispatch the agent does not report, claimed
// or started more than LostAfter ago, was lost: requeued (still pinned) when no work started on
// it, or Canceled instead when it or its run has a cancel request; failed with AgentLost when work
// had started. A missing agent returns ErrNotFound.
func Heartbeat(ctx context.Context, tx pgx.Tx, b Beat) (BeatResult, error) {
	var out BeatResult
	err := tx.QueryRow(ctx, `UPDATE agents SET last_heartbeat_at = now(), online = true, offline_at = NULL,
		reported_state = $3, system_capabilities = coalesce($4::jsonb, system_capabilities),
		version = CASE WHEN $5 <> '' THEN $5 ELSE version END,
		update_status = CASE WHEN $6 <> '' AND update_requested_version = $8 THEN $6 WHEN update_requested_version = $5 THEN 'done'
			WHEN update_requested_version IS NOT NULL AND update_requested_version <> $5 AND update_status = 'pending' THEN 'updating'
			ELSE update_status END,
		update_requested_version = CASE WHEN update_requested_version = $5 OR ($6 = 'failed' AND update_requested_version = $8) THEN NULL ELSE update_requested_version END,
		update_error = CASE WHEN $6 <> '' AND update_requested_version = $8 THEN $7 WHEN update_requested_version = $5 THEN '' ELSE update_error END,
		update_finished_at = CASE WHEN ($6 IN ('done','failed') AND update_requested_version = $8) OR update_requested_version = $5 THEN now() ELSE update_finished_at END,
		-- Which version the update failed on. update_requested_version is cleared by the line
		-- above, so without this nothing records what failed and a version whose binary does not
		-- start looks unused on its row (ADR 0058).
		update_failed_version = CASE WHEN $6 = 'failed' AND update_requested_version = $8 THEN $8
			WHEN update_requested_version = $5 THEN NULL ELSE update_failed_version END
		WHERE ($1::bigint = 0 OR id = $1) AND (secret_hash = $2 OR (access_hash = $2 AND access_expires_at > now()))
		RETURNING id, enabled, coalesce(update_requested_version, ''), update_status`,
		b.AgentID, b.SecretHash, b.Status, nullMap(b.Capabilities), b.Version, b.UpdateStatus, b.UpdateError, b.UpdateVersion).
		Scan(&out.AgentID, &out.Enabled, &out.UpdateVersion, &out.UpdateStatus)
	if err != nil {
		return out, one(err)
	}
	owned := true
	if b.DispatchID != nil {
		// The SELECT sees the row as it was before the UPDATE, which leaves its status alone.
		if err := tx.QueryRow(ctx, `WITH start AS (UPDATE dispatches SET started_at = now()
				WHERE id = $1 AND agent_id = $2 AND status = 'running' AND started_at IS NULL)
			SELECT EXISTS (SELECT 1 FROM dispatches WHERE id = $1 AND agent_id = $2 AND status = 'running')`,
			*b.DispatchID, out.AgentID).Scan(&owned); err != nil {
			return out, err
		}
	}
	lost := b.LostAfter.Seconds()
	// A lost claim that it or its run was asked to cancel ends Canceled instead of going back to
	// the queue (R51), so no agent claims a canceled run's work again.
	if _, err := tx.Exec(ctx, `UPDATE dispatches d SET status = 'finished', result = 'Canceled', finished_at = now(),
			job_token_hash = NULL,
			issues = issues || jsonb_build_array(jsonb_build_object('type', 'warning', 'message', 'the job was canceled before it started'))
		WHERE agent_id = $1 AND status = 'running' AND id IS DISTINCT FROM $2 AND started_at IS NULL
			AND claimed_at < now() - make_interval(secs => $3)
			AND (cancel_requested_at IS NOT NULL OR EXISTS (SELECT 1 FROM runs r WHERE r.id = d.run_id AND r.cancel_requested_at IS NOT NULL))`,
		out.AgentID, b.DispatchID, lost); err != nil {
		return out, err
	}
	// A job message that crashes every agent before its start heartbeat would otherwise cycle
	// through the pool for ever (R40).
	if _, err := failWhere(ctx, tx, protocol.IssueAgentLost, "the job was claimed 4 times and never started",
		`agent_id = $3 AND status = 'running' AND id IS DISTINCT FROM $4 AND started_at IS NULL
			AND claimed_at < now() - make_interval(secs => $5) AND requeues >= 3`,
		out.AgentID, b.DispatchID, lost); err != nil {
		return out, err
	}
	if _, err := tx.Exec(ctx, `UPDATE dispatches SET status = 'queued', agent_id = NULL, claimed_at = NULL,
			job_token_hash = NULL, timeout_at = NULL, cancel_requested_at = NULL, requeues = requeues + 1
		WHERE agent_id = $1 AND status = 'running' AND id IS DISTINCT FROM $2 AND started_at IS NULL
			AND claimed_at < now() - make_interval(secs => $3)`, out.AgentID, b.DispatchID, lost); err != nil {
		return out, err
	}
	if _, err := failWhere(ctx, tx, protocol.IssueAgentLost, "the agent stopped reporting the job before it finished",
		"agent_id = $3 AND status = 'running' AND id IS DISTINCT FROM $4 AND started_at < now() - make_interval(secs => $5)",
		out.AgentID, b.DispatchID, lost); err != nil {
		return out, err
	}
	rows, err := tx.Query(ctx, `SELECT id FROM dispatches WHERE agent_id = $1 AND status = 'running'
		AND (cancel_requested_at IS NOT NULL OR timeout_at < now()) ORDER BY id`, out.AgentID)
	if err != nil {
		return out, err
	}
	if out.Cancel, err = pgx.CollectRows(rows, pgx.RowTo[int64]); err != nil {
		return out, err
	}
	if !owned {
		out.Cancel = append(out.Cancel, *b.DispatchID)
	}
	return out, nil
}

// nullMap sends a nil map as SQL NULL, so coalesce keeps the stored value.
func nullMap(m map[string]string) any {
	if m == nil {
		return nil
	}
	return m
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func nullBytes(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return b
}
