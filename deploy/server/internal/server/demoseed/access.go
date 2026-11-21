// SPDX-License-Identifier: Apache-2.0

package demoseed

import (
	"time"

	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// deployer is the demo role: some grants at All scope, some at Own.
const deployer = "demo_deployer"

func (s *seeder) roles() {
	if !s.missing("SELECT FROM roles WHERE id = $1", deployer) {
		return
	}
	grants := map[string]string{
		string(rbac.DashboardView): "all", string(rbac.PipelinesView): "all", string(rbac.RunsView): "all",
		string(rbac.EnvironmentsView): "all", string(rbac.ApprovalsView): "all", string(rbac.ApprovalsDecide): "all",
		string(rbac.RunsQueue): "own", string(rbac.RunsCancel): "own",
	}
	must0(store.CreateRole(s.ctx, s.tx, store.Role{ID: deployer, Name: "Demo deployer",
		Description: "Queues and cancels its own runs, approves releases", Grants: grants}))
	s.audit("role.create", "role", deployer, map[string]any{"name": "Demo deployer", "grants": grants})
}

// user makes the demo user name with roles, unless it exists; the roles of an existing user are
// never touched.
func (s *seeder) user(name, display string, disabled bool, roles ...store.Assignment) {
	if !s.missing("SELECT FROM users WHERE lower(username) = lower($1)", name) {
		return
	}
	u := must(store.CreateUser(s.ctx, s.tx, name, name+"@example.invalid", display, s.passwordHash(), false))
	_, _, err := store.ReplaceRoles(s.ctx, s.tx, u.ID, roles)
	must0(err)
	if disabled {
		must0(store.SetDisabled(s.ctx, s.tx, u.ID, true))
	}
	s.audit("user.create", "user", itoa(u.ID), map[string]any{"username": name, "disabled": disabled})
	for _, r := range roles {
		s.audit("role.assign", "user", itoa(u.ID), map[string]any{"role": r.Role, "project": r.Project})
	}
}

// adminUser makes demo.admin before anything else, so every later audit row names it.
func (s *seeder) adminUser() {
	s.user("demo.admin", "Demo Admin", false, store.Assignment{Role: "admin"})
	s.admin = s.id("SELECT id FROM users WHERE username = 'demo.admin'")
}

func (s *seeder) users() {
	global := func(role string) store.Assignment { return store.Assignment{Role: role} }
	in := func(role, project string) store.Assignment { return store.Assignment{Role: role, Project: project} }
	s.user("demo.alice", "Alice Developer", false, global("developer"), in(deployer, "Demo-Platform"))
	s.user("demo.bob", "Bob Release", false, global("viewer"), in("release_manager", "Demo-Shop"))
	s.user("demo.carol", "Carol User", false, global("user"))
	s.user("demo.dave", "Dave Disabled", true, global("viewer"))
	s.user("demo.erin", "Erin Own", false, global("own"))
}

func (s *seeder) pools() {
	for _, p := range []struct{ name, desc string }{
		{"demo-linux", "Linux build and deploy agents"}, {"Demo-Windows", "Windows build agents"}, {"demo-spare", "No agents: work sent here waits"},
	} {
		if s.missing("SELECT FROM pools WHERE lower(name) = lower($1)", p.name) {
			pool := must(store.CreatePool(s.ctx, s.tx, p.name, p.desc, false))
			s.audit("pool.create", "pool", itoa(pool.ID), map[string]any{"name": p.name, "autoCreated": false})
		}
	}
}

func (s *seeder) access() {
	day := 24 * time.Hour
	one := 1
	tokens := []struct {
		name    string
		expires time.Duration
		pools   []string
		envs    []string
		max     *int
		hold    bool // start_disabled: its agents register disabled
		own     bool // own_agents_only: an autoscaler's token, as migration 0035 leaves a robot
		// wasNamed is what this row was called before the token merge, so re-seeding a database
		// the older version seeded finds it and does not add a second, near-identical token.
		wasNamed string
		agents   []demoAgent
	}{
		{name: "Demo CI fleet", expires: 90 * day, pools: []string{"demo-linux"},
			agents: []demoAgent{{name: "build-01", pool: "demo-linux", state: "idle"}, {name: "build-02", pool: "demo-linux", state: "busy"}}},
		{name: "Demo staging rollout", expires: day, pools: []string{"demo-linux"}, hold: true,
			agents: []demoAgent{{name: "build-03", pool: "demo-linux", state: "disabled"}}},
		{name: "Demo old rollout", expires: 30 * day, pools: []string{"Demo-Windows"},
			agents: []demoAgent{{name: "win-02", pool: "Demo-Windows", state: "offline"}}}, // expires below, once its agent registered
		{name: "Demo retired", expires: 30 * day, pools: []string{"demo-spare"}},
		{name: "Demo single use", expires: 60 * day, pools: []string{"demo-linux"}, envs: []string{"Demo-Shop/vm-farm"}, max: &one,
			agents: []demoAgent{{name: "web-01", pool: "demo-linux", state: "idle", envs: []protocol.EnvironmentRequest{{Name: "Demo-Shop/vm-farm", Tags: []string{"web"}}}}}},
		{name: "demo-autoscaler-ci", expires: 365 * day, pools: []string{"Demo-Windows"}, own: true,
			wasNamed: "demo-robot-ci",
			agents:   []demoAgent{{name: "win-01", pool: "Demo-Windows", state: "idle"}}},
		{name: "demo-autoscaler-rotated", expires: 365 * day, pools: []string{"demo-linux"}, own: true,
			wasNamed: "demo-robot-rotated"},
	}
	for _, t := range tokens {
		if !s.missing("SELECT FROM registration_tokens WHERE name = $1 OR name = $2", t.name, t.wasNamed) {
			continue
		}
		rt := store.RegToken{Name: t.name, AllowedPools: t.pools, AllowedEnvironments: nonNil(t.envs), StartDisabled: t.hold,
			OwnAgentsOnly: t.own, ExpiresAt: s.now.Add(t.expires), MaxUses: t.max, CreatedBy: &s.admin}
		_, hash := auth.NewRegToken() // a demo token's value is never needed
		rt = must(store.CreateRegToken(s.ctx, s.tx, rt, hash))
		s.audit("regtoken.create", "regtoken", itoa(rt.ID), map[string]any{"name": t.name, "allowedPools": t.pools, "expiresAt": rt.ExpiresAt})
		for _, a := range t.agents {
			s.agent(hash, a)
		}
		switch t.name {
		case "Demo old rollout":
			must(s.tx.Exec(s.ctx, "UPDATE registration_tokens SET expires_at = $2 WHERE id = $1", rt.ID, s.now.Add(-36*time.Hour)))
		case "Demo retired":
			must0(store.RevokeRegToken(s.ctx, s.tx, rt.ID))
			s.audit("regtoken.revoke", "regtoken", itoa(rt.ID), map[string]any{"name": t.name})
		case "demo-autoscaler-rotated":
			_, newHash := auth.NewRegToken()
			must(store.RotateRegToken(s.ctx, s.tx, rt.ID, newHash, s.now.Add(365*day)))
			s.audit("regtoken.rotate", "regtoken", itoa(rt.ID), map[string]any{"name": t.name})
		}
	}
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// demoAgent is an agent to register and the state it is left in: idle, busy (its running
// dispatch comes with the run history), disabled or offline.
type demoAgent struct {
	name, pool, state string
	envs              []protocol.EnvironmentRequest
}

func (s *seeder) agent(tokenHash []byte, a demoAgent) {
	if !s.missing("SELECT FROM agents g JOIN pools p ON p.id = g.pool_id WHERE lower(p.name) = lower($1) AND lower(g.name) = lower($2)", a.pool, a.name) {
		return
	}
	os, arch := "Linux", "X64"
	if a.pool == "Demo-Windows" {
		os = "Windows"
	}
	_, secret := auth.NewAgentSecret()
	reg, err := store.Register(s.ctx, s.tx, store.Registration{TokenHash: tokenHash, Name: a.name, Pool: a.pool, Environments: a.envs,
		Hostname: a.name + ".demo.invalid", OS: os, Arch: arch, Version: "1.0.0",
		Capabilities: map[string]string{"Agent.OS": os, "Agent.Name": a.name, "git": "2.47"}, SecretHash: secret})
	must0(err)
	// Alive agents have just reported; an offline one went quiet two hours ago. Disabled is the
	// token's start_disabled, so it needs no write here.
	var beat time.Time
	online := a.state != "offline"
	if online {
		beat = s.now
	} else {
		beat = s.now.Add(-2 * time.Hour)
	}
	var offlineAt *time.Time
	if !online {
		offlineAt = &beat
	}
	must(s.tx.Exec(s.ctx, `UPDATE agents SET online = $2, offline_at = $3, last_heartbeat_at = $4, reported_state = 'idle' WHERE id = $1`,
		reg.AgentID, online, offlineAt, beat))
	s.audit("agent.register", "agent", itoa(reg.AgentID), map[string]any{"name": a.name, "pool": a.pool, "registrationTokenId": reg.TokenID})
}
