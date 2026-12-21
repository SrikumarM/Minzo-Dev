// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
	"minzo.dev/minzo/migrations"
)

func addPoolResource(pool *pgxpool.Pool, env, p int64) (store.Resource, error) {
	var r store.Resource
	err := store.InTx(ctx, pool, func(tx pgx.Tx) (err error) {
		r, err = store.AddPoolResource(ctx, tx, env, p)
		return err
	})
	return r, err
}

// registerTagged registers agent name in poolName with tags of its own (configure --tags).
func registerTagged(t *testing.T, pool *pgxpool.Pool, token, name, poolName string, tags []string, envs ...protocol.EnvironmentRequest) (store.Registered, string) {
	t.Helper()
	secret, h := auth.NewAgentSecret()
	var r store.Registered
	if err := store.InTx(ctx, pool, func(tx pgx.Tx) (err error) {
		r, err = store.Register(ctx, tx, store.Registration{TokenHash: auth.Hash(token), Name: name, Pool: poolName,
			Environments: envs, SecretHash: h, Tags: tags})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return r, secret
}

// TestPoolResource covers ADR 0067's store: a pool resource has no agent, shares the name space of
// agent resources, expands to one target per agent with the tags that agent registered with, takes
// no tags itself, and blocks the pool's delete.
func TestPoolResource(t *testing.T) {
	pool := storetest.New(t)
	web, other := mustPool(t, pool, "web"), mustPool(t, pool, "other")
	prod := mustEnvironment(t, pool, "platform", "production")
	tok := mustRegToken(t, pool, store.RegToken{Name: "t", AllowedPools: []string{"web", "other"},
		AllowedEnvironments: []string{"platform/production"}})
	agents := map[string]int64{}
	for _, a := range []struct {
		name, pool string
		tags       []string
		envs       []protocol.EnvironmentRequest
	}{{"w-1", "web", nil, nil}, {"w-2", "web", []string{"iis", "blue"}, nil}, {"o-1", "other", nil, []protocol.EnvironmentRequest{env("production", "db")}}} {
		r, secret := registerTagged(t, pool, tok, a.name, a.pool, a.tags, a.envs...)
		if a.name == "w-1" {
			beat(t, pool, secret, nil)
		}
		agents[a.name] = r.AgentID
	}

	res, err := addPoolResource(pool, prod.ID, web.ID)
	if err != nil || res.Kind != "pool" || res.AgentID != 0 || res.Name != "web" || res.PoolID != web.ID || res.Pool != "web" ||
		res.Agents != 2 || res.OnlineAgents != 1 || res.AgentState != "" || len(res.Tags) != 0 {
		t.Fatalf("pool resource %+v, %v", res, err)
	}
	var noAgent bool
	if err := pool.QueryRow(ctx, "SELECT agent_id IS NULL FROM environment_resources WHERE id = $1", res.ID).Scan(&noAgent); err != nil || !noAgent {
		t.Fatalf("pool row has an agent: %v, %v", noAgent, err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO environment_resources (environment_id, name) VALUES ($1, 'none')", prod.ID); err == nil {
		t.Fatal("a row with neither agent nor pool passed the check")
	}
	if _, err := addPoolResource(pool, prod.ID, web.ID); !errors.Is(err, store.ErrConflict) || !strings.Contains(err.Error(), "already a resource") {
		t.Fatalf("pool added twice: err = %v", err)
	}
	clash := mustPool(t, pool, "O-1") // the agent resource o-1's name, in another case
	if _, err := addPoolResource(pool, prod.ID, clash.ID); !errors.Is(err, store.ErrConflict) || !strings.Contains(err.Error(), `named "O-1"`) {
		t.Fatalf("name clash: err = %v", err)
	}
	if _, err := addPoolResource(pool, prod.ID, clash.ID+100); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing pool: err = %v", err)
	}
	if _, err := addPoolResource(pool, prod.ID+100, other.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing environment: err = %v", err)
	}

	rs, err := store.ListResources(ctx, pool, prod.ID, 0, 10)
	if err != nil || len(rs) != 2 || rs[0].Kind != "agent" || rs[0].AgentID != agents["o-1"] || rs[0].PoolID != 0 ||
		rs[0].AgentState != "offline" || rs[1].Kind != "pool" || rs[1].Agents != 2 {
		t.Fatalf("resources %+v, %v", rs, err)
	}

	// Nothing but a registration tags a pool's agents: the tag edit of a resource refuses a pool's.
	if _, err := store.SetResourceTags(ctx, pool, prod.ID, res.ID, []string{"x"}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("tagged a pool resource: err = %v", err)
	}
	if _, err := store.SetResourceTags(ctx, pool, prod.ID+100, res.ID, nil); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("tagged through another environment: err = %v", err)
	}
	pa, err := store.PoolResourceAgents(ctx, pool, prod.ID, res.ID)
	if err != nil || len(pa) != 2 || pa[0].Name != "w-1" || pa[0].State != "idle" || len(pa[0].Tags) != 0 ||
		pa[1].Name != "w-2" || pa[1].State != "offline" || !slices.Equal(pa[1].Tags, []string{"iis", "blue"}) {
		t.Fatalf("pool agents %+v, %v", pa, err)
	}
	if _, err := store.PoolResourceAgents(ctx, pool, prod.ID, rs[0].ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("agents of an agent resource: err = %v", err)
	}

	ts, err := store.EnvironmentTargets(ctx, pool, "platform", "production")
	want := []store.Target{
		{ResourceID: rs[0].ID, Name: "o-1", Tags: []string{"db"}, AgentID: agents["o-1"], PoolID: other.ID, Enabled: true, Kind: "agent", ResourceName: "o-1"},
		{ResourceID: res.ID, Name: "w-1", Tags: []string{}, AgentID: agents["w-1"], PoolID: web.ID, Enabled: true, Online: true, Kind: "pool", ResourceName: "web"},
		{ResourceID: res.ID, Name: "w-2", Tags: []string{"iis", "blue"}, AgentID: agents["w-2"], PoolID: web.ID, Enabled: true, Kind: "pool", ResourceName: "web"},
	}
	if err != nil || !slices.EqualFunc(ts, want, func(a, b store.Target) bool {
		return a.ResourceID == b.ResourceID && a.Name == b.Name && slices.Equal(a.Tags, b.Tags) && a.AgentID == b.AgentID &&
			a.PoolID == b.PoolID && a.Enabled == b.Enabled && a.Online == b.Online && a.Kind == b.Kind && a.ResourceName == b.ResourceName
	}) {
		t.Fatalf("targets %+v, %v; want %+v", ts, err, want)
	}

	// The pool cannot go while it is a resource, forced or not.
	u, err := store.PoolUseOf(ctx, pool, web.ID, "web")
	if err != nil || !u.InUse() || len(u.Environments) != 1 || u.Environments[0] != (store.PoolResource{Project: "platform", Environment: "production", Name: "web"}) {
		t.Fatalf("pool use %+v, %v", u, err)
	}
	if err := store.InTx(ctx, pool, func(tx pgx.Tx) error { return store.DeletePool(ctx, tx, web.ID, "web") }); err == nil {
		t.Fatal("deleted a pool that is a resource")
	}
	if _, err := pool.Exec(ctx, "DELETE FROM pools WHERE id = $1", web.ID); err == nil {
		t.Fatal("deleted a pool row that is a resource")
	}

	gone, err := store.DeleteResource(ctx, pool, prod.ID, res.ID)
	if err != nil || gone.Kind != "pool" || gone.AgentID != 0 || gone.PoolID != web.ID {
		t.Fatalf("deleted %+v, %v", gone, err)
	}
	if u, err := store.PoolUseOf(ctx, pool, web.ID, "web"); err != nil || len(u.Environments) != 0 {
		t.Fatalf("pool use after the resource's delete %+v, %v", u, err)
	}
}

// TestPoolResourceMembership covers ADR 0067's one resource per agent and environment, the agent
// page's memberships, and the agent's tags: a registration replaces them, and one that names the
// environment its pool is a resource of joins through the pool, with no resource of its own.
func TestPoolResourceMembership(t *testing.T) {
	pool := storetest.New(t)
	web := mustPool(t, pool, "web")
	prod := mustEnvironment(t, pool, "platform", "production")
	staging := mustEnvironment(t, pool, "platform", "staging")
	tok := mustRegToken(t, pool, store.RegToken{Name: "t", AllowedPools: []string{"web"},
		AllowedEnvironments: []string{"platform/production", "platform/staging"}})
	w1, _ := registerTagged(t, pool, tok, "w-1", "web", []string{"iis"}, env("staging", "iis"))

	if _, err := addPoolResource(pool, staging.ID, web.ID); !errors.Is(err, store.ErrConflict) ||
		!strings.Contains(err.Error(), `pool "web" has agents that are already resources of this environment: w-1; remove them first`) {
		t.Fatalf("pool added where its agent is a resource: err = %v", err)
	}
	if _, err := addPoolResource(pool, prod.ID, web.ID); err != nil {
		t.Fatal(err)
	}
	memberships := func(id int64) string {
		t.Helper()
		a, err := store.AgentByID(ctx, pool, id)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(a.Environments)
	}
	if got, want := memberships(w1.AgentID), "[{platform production [iis] web} {platform staging [iis] }]"; got != want {
		t.Errorf("w-1 memberships %s, want %s", got, want)
	}
	for _, c := range []struct {
		tags []string
		envs []protocol.EnvironmentRequest
		want string
	}{
		{[]string{"blue"}, []protocol.EnvironmentRequest{env("production", "blue")}, "[{platform production [blue] web}]"},
		{[]string{"green", "eu"}, nil, "[{platform production [green eu] web}]"},
		{nil, nil, "[{platform production [] web}]"},
	} {
		w2, _ := registerTagged(t, pool, tok, "w-2", "web", c.tags, c.envs...)
		if got := memberships(w2.AgentID); got != c.want {
			t.Errorf("registered with %v and %v: memberships %s, want %s", c.tags, c.envs, got, c.want)
		}
		var own int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM environment_resources WHERE agent_id = $1", w2.AgentID).Scan(&own); err != nil || own != 0 {
			t.Errorf("%d resources of its own, %v; want none", own, err)
		}
	}
}

// TestMigrateAgentTags covers migration 0068: an agent starts with the tags of its own resources,
// and tags set on a pool resource or on an agent inside one are dropped.
func TestMigrateAgentTags(t *testing.T) {
	pool, _ := migratedBefore(t, "0068")
	if _, err := pool.Exec(ctx, `
		INSERT INTO projects (name) VALUES ('mig');
		INSERT INTO environments (project_id, name) SELECT p.id, n FROM projects p, unnest('{one,two}'::text[]) n WHERE p.name = 'mig';
		INSERT INTO pools (name) VALUES ('mig-vm'), ('mig-farm');
		INSERT INTO agents (pool_id, name, secret_hash, enabled) SELECT id, name || '-1', name::bytea, true FROM pools WHERE name LIKE 'mig-%';
		INSERT INTO environment_resources (environment_id, agent_id, name, tags)
			SELECT e.id, a.id, a.name, CASE e.name WHEN 'one' THEN '{web,iis}'::text[] ELSE '{web}' END
			FROM environments e, agents a WHERE a.name = 'mig-vm-1' AND e.name IN ('one', 'two');
		INSERT INTO environment_resources (environment_id, pool_id, name, tags)
			SELECT e.id, p.id, p.name, '{browser}' FROM environments e, pools p WHERE e.name = 'one' AND p.name = 'mig-farm';
		INSERT INTO environment_resource_agent_tags (resource_id, agent_id, tags)
			SELECT r.id, a.id, '{browser}' FROM environment_resources r JOIN agents a ON a.pool_id = r.pool_id`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Migrate(ctx, pool, migrations.FS); err != nil {
		t.Fatal(err)
	}
	var vm, farm, vmRow, poolRow []string
	if err := pool.QueryRow(ctx, `SELECT (SELECT tags FROM agents WHERE name = 'mig-vm-1'), (SELECT tags FROM agents WHERE name = 'mig-farm-1'),
		(SELECT r.tags FROM environment_resources r JOIN environments e ON e.id = r.environment_id WHERE r.agent_id IS NOT NULL AND e.name = 'one'),
		(SELECT tags FROM environment_resources WHERE pool_id IS NOT NULL)`).Scan(&vm, &farm, &vmRow, &poolRow); err != nil {
		t.Fatal(err)
	}
	if got, want := fmt.Sprint(vm, farm, vmRow, poolRow), "[iis web] [] [web iis] []"; got != want {
		t.Fatalf("tags %s, want %s", got, want)
	}
}

// TestClaimPoolTarget covers ADR 0067's claim: a target dispatch through a pool resource runs only
// on an agent of that pool, and the fork rule bars the agents of a pool that is a resource of an
// environment outside the fork run's.
func TestClaimPoolTarget(t *testing.T) {
	pool := storetest.New(t)
	p, q := mustPool(t, pool, "p"), mustPool(t, pool, "q")
	prod := mustEnvironment(t, pool, "platform", "production")
	staging := mustEnvironment(t, pool, "platform", "staging")
	tok := mustRegToken(t, pool, store.RegToken{Name: "t", AllowedPools: []string{"p", "q"}})
	agents, secrets := map[string]int64{}, map[string]string{}
	for name, in := range map[string]string{"a-1": "p", "a-2": "p", "q-1": "q"} {
		r, secret := mustRegister(t, pool, tok, name, in)
		beat(t, pool, secret, nil)
		agents[name], secrets[name] = r.AgentID, secret
	}
	res, err := addPoolResource(pool, prod.ID, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	queue := func(d store.NewDispatch) int64 {
		t.Helper()
		id, err := store.CreateDispatch(ctx, pool, d)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	target := func(in store.Pool, agent string) int64 {
		return queue(store.NewDispatch{PoolID: in.ID, PinnedAgentID: ptr(agents[agent]), Hook: "lifecycle",
			EnvironmentResourceID: &res.ID, TargetName: agent})
	}
	mine, stray := target(p, "a-1"), target(q, "q-1") // q-1 is not an agent of the pool resource's pool

	if got := candidates(t, pool, p.ID, agents["a-1"]); !slices.Equal(got, []int64{mine}) {
		t.Fatalf("a-1 offered %v, want [%d]", got, mine)
	}
	if got := candidates(t, pool, q.ID, agents["q-1"]); len(got) != 0 {
		t.Fatalf("q-1 offered %v", got)
	}
	if got := claim(t, pool, agents["q-1"], secrets["q-1"], stray); got != 0 {
		t.Fatalf("q-1 claimed %d through another pool's resource", got)
	}
	if got := claim(t, pool, agents["a-1"], secrets["a-1"], mine); got != mine {
		t.Fatalf("a-1 claimed %d, want %d", got, mine)
	}
	if n, err := store.FailTargetRemoved(ctx, pool); err != nil || n != 1 {
		t.Fatalf("failed %d, %v; want 1", n, err)
	}
	if d := mustDispatch(t, pool, stray); d.Status != "finished" || d.Issues[0].Code != protocol.IssueTargetRemoved {
		t.Fatalf("stray target %+v, want failed with TargetRemoved", d)
	}

	// A fork job of staging: p is a resource of production, so a-2 may not run it; q-1 may.
	fork := queue(store.NewDispatch{PoolID: p.ID, ForkEnvironments: []int64{staging.ID}})
	if got := claim(t, pool, agents["a-2"], secrets["a-2"], fork); got != 0 {
		t.Fatalf("a-2, an agent of a production pool, claimed the fork job %d", got)
	}
	forkQ := queue(store.NewDispatch{PoolID: q.ID, ForkEnvironments: []int64{staging.ID}})
	if got := claim(t, pool, agents["q-1"], secrets["q-1"], forkQ); got != forkQ {
		t.Fatalf("q-1 claimed %d, want the fork job %d", got, forkQ)
	}
	for _, c := range []struct {
		envs []int64
		want bool
	}{{[]int64{staging.ID}, false}, {[]int64{prod.ID}, true}} {
		if ok, err := store.PoolHasAgentFor(ctx, pool, p.ID, c.envs, true); err != nil || ok != c.want {
			t.Errorf("PoolHasAgentFor(p, %v) = %v, %v; want %v", c.envs, ok, err, c.want)
		}
	}
}
