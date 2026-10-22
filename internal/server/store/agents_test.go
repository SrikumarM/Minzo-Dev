// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func mustPool(t *testing.T, db store.DB, name string) store.Pool {
	t.Helper()
	p, err := store.CreatePool(ctx, db, name, "", false)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func mustEnvironment(t *testing.T, db store.DB, project, name string) store.Environment {
	t.Helper()
	if _, err := store.CreateProject(ctx, db, project); err != nil && !errors.Is(err, store.ErrConflict) {
		t.Fatal(err)
	}
	e, err := store.CreateEnvironment(ctx, db, project, name)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// mustRegToken stores t, expiring in a day, and returns its value.
func mustRegToken(t *testing.T, db store.DB, rt store.RegToken) string {
	t.Helper()
	if rt.ExpiresAt.IsZero() {
		rt.ExpiresAt = time.Now().Add(24 * time.Hour)
	}
	if rt.AllowedEnvironments == nil {
		rt.AllowedEnvironments = []string{}
	}
	v, h := auth.NewRegToken()
	if _, err := store.CreateRegToken(ctx, db, rt, h); err != nil {
		t.Fatal(err)
	}
	return v
}

// register registers name in pool with token and returns the outcome and the agent's secret.
func register(pool *pgxpool.Pool, token, name, poolName string, envs ...protocol.EnvironmentRequest) (store.Registered, string, error) {
	secret, h := auth.NewAgentSecret()
	var out store.Registered
	err := store.InTx(ctx, pool, func(tx pgx.Tx) error {
		var err error
		out, err = store.Register(ctx, tx, store.Registration{TokenHash: auth.Hash(token), Name: name, Pool: poolName,
			Environments: envs, OS: "Linux", Arch: "X64", Version: "dev", Capabilities: map[string]string{"git": "/usr/bin/git"},
			SecretHash: h})
		return err
	})
	return out, secret, err
}

func mustRegister(t *testing.T, pool *pgxpool.Pool, token, name, poolName string, envs ...protocol.EnvironmentRequest) (store.Registered, string) {
	t.Helper()
	r, secret, err := register(pool, token, name, poolName, envs...)
	if err != nil {
		t.Fatal(err)
	}
	return r, secret
}

func env(name string, tags ...string) protocol.EnvironmentRequest {
	return protocol.EnvironmentRequest{Name: name, Tags: tags}
}

// TestRegisterScope covers AE1: the token decides the pool and environments.
func TestRegisterScope(t *testing.T) {
	pool := storetest.New(t)
	mustPool(t, pool, "windows-iis-prod")
	mustEnvironment(t, pool, "platform", "production")
	mustEnvironment(t, pool, "payments", "production")
	tok := mustRegToken(t, pool, store.RegToken{Name: "fleet", AllowedPools: []string{"windows-iis-prod", "auto"},
		AllowedEnvironments: []string{"platform/production", "platform/missing"}})

	for _, c := range []struct {
		pool string
		envs []protocol.EnvironmentRequest
		want error
	}{
		{"linux-docker-prod", nil, store.ErrOutOfScope},
		{"auto", nil, store.ErrNotFound}, // listed, but the token may not create it
		{"windows-iis-prod", []protocol.EnvironmentRequest{env("staging")}, store.ErrOutOfScope},
		{"windows-iis-prod", []protocol.EnvironmentRequest{env("payments/production")}, store.ErrOutOfScope},
		{"windows-iis-prod", []protocol.EnvironmentRequest{env("missing")}, store.ErrNotFound},
	} {
		if _, _, err := register(pool, tok, "web-01", c.pool, c.envs...); !errors.Is(err, c.want) {
			t.Errorf("pool %s envs %v: err = %v, want %v", c.pool, c.envs, err, c.want)
		}
	}

	r, _ := mustRegister(t, pool, tok, "web-01", "windows-iis-prod", env("production", "iis", "web"))
	if r.Again || r.PoolCreated || !slices.Equal(r.Environments, []string{"platform/production"}) {
		t.Fatalf("registered %+v", r)
	}
	a, err := store.AgentByID(ctx, pool, r.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	want := []store.Membership{{Project: "platform", Environment: "production", Tags: []string{"iis", "web"}}}
	if a.Name != "web-01" || a.State != "offline" || !a.Enabled || !slices.EqualFunc(a.Environments, want, func(x, y store.Membership) bool {
		return x.Project == y.Project && x.Environment == y.Environment && slices.Equal(x.Tags, y.Tags)
	}) {
		t.Fatalf("agent %+v", a)
	}
	var uses int
	pool.QueryRow(ctx, "SELECT uses FROM registration_tokens WHERE name = 'fleet'").Scan(&uses)
	if uses != 1 {
		t.Fatalf("uses = %d, want 1 (refused attempts count nothing)", uses)
	}
}

func TestRegisterAmbiguousEnvironmentAndAutoCreate(t *testing.T) {
	pool := storetest.New(t)
	mustEnvironment(t, pool, "platform", "production")
	mustEnvironment(t, pool, "payments", "production")
	tok := mustRegToken(t, pool, store.RegToken{Name: "t", AllowedPools: []string{"new-pool"}, AutoCreate: true,
		AllowedEnvironments: []string{"platform/production", "payments/production"}})
	if _, _, err := register(pool, tok, "a", "new-pool", env("production")); !errors.Is(err, store.ErrAmbiguous) {
		t.Fatalf("bare name matching two entries: err = %v", err)
	}
	r, _ := mustRegister(t, pool, tok, "a", "new-pool", env("payments/production"))
	if !r.PoolCreated || r.Environments[0] != "payments/production" {
		t.Fatalf("registered %+v", r)
	}
	var auto bool
	pool.QueryRow(ctx, "SELECT auto_created FROM pools WHERE name = 'new-pool'").Scan(&auto)
	if !auto {
		t.Fatal("pool not marked auto_created")
	}
}

// TestRegisterTokenLimits covers AE2: a use limit holds under concurrent registrations, and a
// revoked or expired token is refused.
func TestRegisterTokenLimits(t *testing.T) {
	pool := storetest.New(t)
	mustPool(t, pool, "p")
	one := 1
	tok := mustRegToken(t, pool, store.RegToken{Name: "once", AllowedPools: []string{"p"}, MaxUses: &one})
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range 2 {
		wg.Go(func() { _, _, errs[i] = register(pool, tok, "m"+string(rune('a'+i)), "p") })
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) || !errors.Is(errors.Join(errs...), store.ErrRefused) {
		t.Fatalf("errs = %v, want exactly one ErrRefused", errs)
	}

	revoked := mustRegToken(t, pool, store.RegToken{Name: "revoked", AllowedPools: []string{"p"}})
	var id int64
	pool.QueryRow(ctx, "SELECT id FROM registration_tokens WHERE name = 'revoked'").Scan(&id)
	if err := store.RevokeRegToken(ctx, pool, id); err != nil {
		t.Fatal(err)
	}
	if err := store.RevokeRegToken(ctx, pool, id); err != nil {
		t.Fatalf("second revoke: %v", err)
	}
	if _, _, err := register(pool, revoked, "x", "p"); !errors.Is(err, store.ErrRefused) {
		t.Fatalf("revoked token: err = %v", err)
	}
	expired := mustRegToken(t, pool, store.RegToken{Name: "expired", AllowedPools: []string{"p"}})
	pool.Exec(ctx, "UPDATE registration_tokens SET expires_at = now() - interval '1 second' WHERE name = 'expired'")
	if _, _, err := register(pool, expired, "x", "p"); !errors.Is(err, store.ErrRefused) {
		t.Fatalf("expired token: err = %v", err)
	}
}

// TestReregister covers AE3: a known name keeps its id, gets a new secret and loses its running
// dispatch; a hold token disables it, and a normal token never enables a disabled agent.
func TestReregister(t *testing.T) {
	pool := storetest.New(t)
	p := mustPool(t, pool, "windows-iis-prod")
	mustEnvironment(t, pool, "platform", "production")
	mustEnvironment(t, pool, "platform", "staging")
	tok := mustRegToken(t, pool, store.RegToken{Name: "t", AllowedPools: []string{"windows-iis-prod"},
		AllowedEnvironments: []string{"platform/production", "platform/staging"}})
	hold := mustRegToken(t, pool, store.RegToken{Name: "hold", AllowedPools: []string{"windows-iis-prod"}, StartDisabled: true,
		AllowedEnvironments: []string{"platform/staging"}})

	first, oldSecret := mustRegister(t, pool, tok, "web-01", "windows-iis-prod", env("production"))
	caps := map[string]string{"iis": "10"}
	if err := store.UpdateAgent(ctx, pool, first.AgentID, nil, caps); err != nil {
		t.Fatal(err)
	}
	d := runningDispatch(t, pool, p.ID, first.AgentID)

	again, newSecret := mustRegister(t, pool, hold, "WEB-01", "windows-iis-prod", env("staging"))
	if !again.Again || again.AgentID != first.AgentID || again.Name != "web-01" {
		t.Fatalf("re-registered %+v", again)
	}
	if _, err := store.AgentBySecret(ctx, pool, auth.Hash(oldSecret)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("old secret: err = %v", err)
	}
	k, err := store.AgentBySecret(ctx, pool, auth.Hash(newSecret))
	if err != nil || k.Enabled || k.UserCapabilities["iis"] != "10" {
		t.Fatalf("new secret: %+v, %v", k, err)
	}
	a, _ := store.AgentByID(ctx, pool, first.AgentID)
	if len(a.Environments) != 1 || a.Environments[0].Environment != "staging" {
		t.Fatalf("memberships %+v, want only staging", a.Environments)
	}
	if got := mustDispatch(t, pool, d); got.Status != "finished" || got.Issues[0].Code != protocol.IssueAgentLost {
		t.Fatalf("running dispatch %+v", got)
	}

	// A normal token keeps the agent disabled.
	mustRegister(t, pool, tok, "web-01", "windows-iis-prod")
	if a, _ := store.AgentByID(ctx, pool, first.AgentID); a.Enabled || a.State != "offline" {
		t.Fatalf("agent %+v, want still disabled", a)
	}
}

func TestRegisterResourceNameClash(t *testing.T) {
	pool := storetest.New(t)
	mustPool(t, pool, "a")
	mustPool(t, pool, "b")
	mustEnvironment(t, pool, "platform", "production")
	tok := mustRegToken(t, pool, store.RegToken{Name: "t", AllowedPools: []string{"a", "b"}, AllowedEnvironments: []string{"platform/production"}})
	mustRegister(t, pool, tok, "web-01", "a", env("production"))
	if _, _, err := register(pool, tok, "Web-01", "b", env("production")); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("second web-01 in one environment: err = %v", err)
	}
}

// TestDeleteAgent covers AS3: the running and pinned dispatches fail and the secret stops working.
func TestDeleteAgent(t *testing.T) {
	pool := storetest.New(t)
	p := mustPool(t, pool, "p")
	tok := mustRegToken(t, pool, store.RegToken{Name: "t", AllowedPools: []string{"p"}})
	r, secret := mustRegister(t, pool, tok, "a", "p")
	running := runningDispatch(t, pool, p.ID, r.AgentID)
	pinned, err := store.CreateDispatch(ctx, pool, store.NewDispatch{PoolID: p.ID, PinnedAgentID: &r.AgentID})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.InTx(ctx, pool, func(tx pgx.Tx) error { return store.DeleteAgent(ctx, tx, r.AgentID) }); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{running, pinned} {
		if d := mustDispatch(t, pool, id); d.Status != "finished" || d.Issues[0].Code != protocol.IssueAgentLost || d.PinnedAgentID != nil {
			t.Errorf("dispatch %d: %+v", id, d)
		}
	}
	if _, err := store.AgentBySecret(ctx, pool, auth.Hash(secret)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("secret after delete: err = %v", err)
	}
	if err := store.InTx(ctx, pool, func(tx pgx.Tx) error { return store.DeleteAgent(ctx, tx, r.AgentID) }); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("second delete: err = %v", err)
	}
}

func TestPoolCounts(t *testing.T) {
	pool := storetest.New(t)
	p := mustPool(t, pool, "p")
	tok := mustRegToken(t, pool, store.RegToken{Name: "t", AllowedPools: []string{"p"}})
	ids := map[string]int64{}
	for _, n := range []string{"idle", "busy", "offline", "disabled"} {
		r, _ := mustRegister(t, pool, tok, n, "p")
		ids[n] = r.AgentID
	}
	pool.Exec(ctx, "UPDATE agents SET online = true, offline_at = NULL, last_heartbeat_at = now() WHERE name <> 'offline'")
	pool.Exec(ctx, "UPDATE agents SET enabled = false WHERE name = 'disabled'")
	runningDispatch(t, pool, p.ID, ids["busy"])
	ps, err := store.ListPools(ctx, pool, 0, 10)
	if err != nil || len(ps) != 1 || ps[0].Agents != (store.AgentCounts{Idle: 1, Busy: 1, Offline: 1, Disabled: 1}) {
		t.Fatalf("pools %+v, %v", ps, err)
	}
	busy, err := store.ListAgents(ctx, pool, "p", "busy", 0, 10)
	if err != nil || len(busy) != 1 || busy[0].ID != ids["busy"] || busy[0].CurrentDispatchID == nil {
		t.Fatalf("busy agents %+v, %v", busy, err)
	}
}

// runningDispatch creates a dispatch in pool already running on agent.
func runningDispatch(t *testing.T, db store.DB, pool, agent int64) int64 {
	t.Helper()
	id, err := store.CreateDispatch(ctx, db, store.NewDispatch{PoolID: pool})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `UPDATE dispatches SET status = 'running', agent_id = $2, claimed_at = now(),
		timeout_at = now() + interval '1 hour' WHERE id = $1`, id, agent); err != nil {
		t.Fatal(err)
	}
	return id
}

func mustDispatch(t *testing.T, db store.DB, id int64) store.Dispatch {
	t.Helper()
	d, err := store.DispatchByID(ctx, db, id)
	if err != nil {
		t.Fatal(err)
	}
	return d
}
