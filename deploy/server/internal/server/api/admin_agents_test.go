// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

func in(d time.Duration) string { return time.Now().Add(d).UTC().Format(time.RFC3339) }

func decodeList[T any](t *testing.T, r resp) ([]T, *string) {
	t.Helper()
	var l struct {
		Items      []T
		NextCursor *string
	}
	if err := json.Unmarshal(r.want(http.StatusOK).Body.Bytes(), &l); err != nil {
		t.Fatal(err)
	}
	return l.Items, l.NextCursor
}

// TestRegTokens covers R1, R2, the revoke side of AE2 and plan AE8.
func TestRegTokens(t *testing.T) {
	e := newEnv(t)
	tok := e.token(e.user("admin", global("admin"))) // API tokens may create registration tokens
	store.CreatePool(ctx, e.pool, "q", "", false)
	store.CreateProject(ctx, e.pool, "platform")
	store.CreateEnvironment(ctx, e.pool, "platform", "production")
	create := func(body map[string]any) resp {
		return e.do(req{method: "POST", path: "/api/regtokens", bearer: tok, body: body})
	}
	for name, body := range map[string]map[string]any{
		"bare environment": {"name": "t", "allowedPools": []string{"p"}, "allowedEnvironments": []string{"production"}, "expiresAt": in(time.Hour)},
		"400 days":         {"name": "t", "allowedPools": []string{"p"}, "expiresAt": in(400 * 24 * time.Hour)},
		"past":             {"name": "t", "allowedPools": []string{"p"}, "expiresAt": in(-time.Minute)},
		"no expiry":        {"name": "t", "allowedPools": []string{"p"}},
		"no pools":         {"name": "t", "allowedPools": []string{}, "expiresAt": in(time.Hour)},
		"bad pool":         {"name": "t", "allowedPools": []string{"Bad Pool"}, "expiresAt": in(time.Hour)},
		"zero uses":        {"name": "t", "allowedPools": []string{"p"}, "expiresAt": in(time.Hour), "maxUses": 0},
		"no name":          {"name": "", "allowedPools": []string{"p"}, "expiresAt": in(time.Hour)},
	} {
		if got := create(body); got.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, got.Code, got.Body.String())
		}
	}
	// Named pools and environments must exist, except the pools of a token that may create them.
	for _, c := range []struct {
		pools, envs []string
		msg         string
	}{
		{[]string{"q", "p"}, nil, `pool \"p\" does not exist`},
		{[]string{"q"}, []string{"platform/qa"}, `environment \"platform/qa\" does not exist`},
	} {
		body := map[string]any{"name": "t", "allowedPools": c.pools, "allowedEnvironments": c.envs, "expiresAt": in(time.Hour)}
		if got := create(body); got.Code != http.StatusBadRequest || !strings.Contains(got.Body.String(), c.msg) {
			t.Errorf("%v %v: %d %s", c.pools, c.envs, got.Code, got.Body.String())
		}
	}

	var made regTokenJSON
	json.Unmarshal(create(map[string]any{"name": "fleet", "allowedPools": []string{"p", "p"}, "autoCreate": true,
		"allowedEnvironments": []string{"platform/production"}, "expiresAt": in(24 * time.Hour), "maxUses": 2}).
		want(http.StatusCreated).Body.Bytes(), &made)
	if !strings.HasPrefix(made.Token, "mz_") || !slices.Equal(made.AllowedPools, []string{"p"}) {
		t.Fatalf("created %+v", made)
	}
	e.register(made.Token, "web-01", "p").want(http.StatusOK) // creates pool p

	list := func() []regTokenJSON {
		r := e.do(req{method: "GET", path: "/api/regtokens", bearer: tok})
		if strings.Contains(r.Body.String(), `"token"`) || strings.Contains(r.Body.String(), made.Token) {
			t.Fatalf("the list shows a token value: %s", r.Body.String())
		}
		items, _ := decodeList[regTokenJSON](t, r)
		return items
	}
	if l := list(); len(l) != 1 || l[0].Uses != 1 || *l[0].MaxUses != 2 || l[0].RevokedAt != nil || l[0].ExpiresAt != made.ExpiresAt {
		t.Fatalf("list %+v", l)
	}

	// AE2: revoking refuses the token from that moment; revoking again still answers 204.
	revoke := func(id int64) resp {
		return e.do(req{method: "POST", path: "/api/regtokens/" + itoa(id) + "/revoke", bearer: tok})
	}
	revoke(made.ID).want(http.StatusNoContent)
	if got := e.register(made.Token, "web-02", "p"); got.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token: %d %s", got.Code, got.Body.String())
	}
	first := list()[0].RevokedAt
	revoke(made.ID).want(http.StatusNoContent)
	if again := list()[0].RevokedAt; first == nil || *again != *first {
		t.Fatalf("revoked at %v, then %v", first, again)
	}
	revoke(999).want(http.StatusNotFound)

	if len(e.audits("regtoken.create")) != 1 || len(e.audits("regtoken.revoke")) != 2 {
		t.Fatal("missing regtoken audit rows")
	}
	if p := e.audits("pool.create"); len(p) != 1 || p[0].Data["autoCreated"] != true || p[0].Data["registrationTokenId"] != float64(made.ID) {
		t.Fatalf("pool.create %+v", p)
	}
	if b, _ := json.Marshal(e.audits("")); strings.Contains(string(b), made.Token) {
		t.Fatal("the token value reached the audit log")
	}
}

// TestPoolsAndAgents covers R3, R4, R5 and AS3.
func TestPoolsAndAgents(t *testing.T) {
	e := newEnv(t)
	tok := e.token(e.user("admin", global("admin")))
	call := func(method, path string, body any) resp {
		return e.do(req{method: method, path: path, bearer: tok, body: body})
	}
	call("POST", "/api/pools", map[string]string{"name": "linux", "description": "Linux hosts"}).want(http.StatusCreated)
	call("POST", "/api/pools", map[string]string{"name": "linux"}).want(http.StatusConflict)
	call("POST", "/api/pools", map[string]string{"name": "Linux Hosts"}).want(http.StatusBadRequest)
	call("POST", "/api/pools", map[string]string{"name": "windows"}).want(http.StatusCreated)

	rt := e.regToken(store.RegToken{Name: "t", AllowedPools: []string{"linux", "windows"}})
	idle, idleSecret := e.agent(rt, "idle", "linux")
	held, heldSecret := e.agent(rt, "held", "linux")
	e.agent(rt, "silent", "linux")
	busy, busySecret := e.agent(rt, "busy", "linux")
	e.agent(rt, "win", "windows")
	beat := protocol.HeartbeatRequest{Status: protocol.StatusIdle}
	for _, s := range []string{idleSecret, heldSecret, busySecret} {
		e.heartbeat(s, beat).want(http.StatusOK)
	}
	call("PATCH", "/api/agents/"+itoa(held), map[string]any{"enabled": false}).want(http.StatusOK)
	linux := e.poolID("linux")
	running, _ := store.CreateDispatch(ctx, e.pool, store.NewDispatch{PoolID: linux})
	e.do(req{method: "GET", path: agentAPI + "/jobs/next?wait=1", bearer: busySecret}).want(http.StatusOK)

	pools, _ := decodeList[poolJSON](t, call("GET", "/api/pools", nil))
	if len(pools) != 2 || pools[0].Agents != (agentCountsJSON{Idle: 1, Busy: 1, Offline: 1, Disabled: 1}) || pools[0].Description != "Linux hosts" {
		t.Fatalf("pools %+v", pools)
	}
	if as, _ := decodeList[agentJSON](t, call("GET", "/api/agents?pool=linux&status=idle", nil)); len(as) != 1 || as[0].ID != idle {
		t.Fatalf("idle agents %+v", as)
	}
	if as, _ := decodeList[agentJSON](t, call("GET", "/api/agents?pool=LINUX&status=idle", nil)); len(as) != 1 || as[0].ID != idle {
		t.Fatalf("idle agents of pool LINUX %+v", as)
	}
	if as, _ := decodeList[agentJSON](t, call("GET", "/api/agents?status=busy", nil)); len(as) != 1 || *as[0].CurrentDispatchID != running {
		t.Fatalf("busy agents %+v", as)
	}
	call("GET", "/api/agents?status=online", nil).want(http.StatusBadRequest)
	page1, cursor := decodeList[agentJSON](t, call("GET", "/api/agents?limit=3", nil))
	page2, end := decodeList[agentJSON](t, call("GET", "/api/agents?limit=3&cursor="+*cursor, nil))
	if len(page1) != 3 || len(page2) != 2 || end != nil || page2[0].ID != page1[2].ID+1 {
		t.Fatalf("pages %d then %d, end %v", len(page1), len(page2), end)
	}
	if a := page1[0]; a.Name != "idle" || a.Pool != "linux" || a.OS != "Linux" || a.Capabilities["Agent.ComputerName"] != "IDLE" || a.LastHeartbeatAt == nil {
		t.Fatalf("agent %+v", a)
	}

	// PATCH replaces the user capabilities as a whole; an empty map clears them.
	patch := func(body any) agentJSON {
		var a agentJSON
		json.Unmarshal(call("PATCH", "/api/agents/"+itoa(idle), body).want(http.StatusOK).Body.Bytes(), &a)
		return a
	}
	patch(map[string]any{"userCapabilities": map[string]string{"iis": "10", "psql": "16"}})
	if a := patch(map[string]any{"userCapabilities": map[string]string{"psql": "17"}}); !maps.Equal(a.UserCapabilities, map[string]string{"psql": "17"}) {
		t.Fatalf("replaced %v", a.UserCapabilities)
	}
	if a := patch(map[string]any{"enabled": false}); a.Enabled || a.Status != "disabled" || a.UserCapabilities["psql"] != "17" {
		t.Fatalf("disabled %+v", a)
	}
	if a := patch(map[string]any{"userCapabilities": map[string]string{}}); len(a.UserCapabilities) != 0 || a.Enabled {
		t.Fatalf("cleared %+v", a)
	}
	call("PATCH", "/api/agents/"+itoa(idle), map[string]any{}).want(http.StatusBadRequest)
	call("PATCH", "/api/agents/"+itoa(idle), map[string]any{"userCapabilities": map[string]string{"Docker": "1", "docker": "2"}}).want(http.StatusBadRequest)
	call("PATCH", "/api/agents/999", map[string]any{"enabled": true}).want(http.StatusNotFound)
	if len(e.audits("agent.update")) != 5 {
		t.Fatalf("%d agent.update rows", len(e.audits("agent.update")))
	}

	// AS3: deleting fails the running dispatch and the queued one pinned to the agent.
	pinned, _ := store.CreateDispatch(ctx, e.pool, store.NewDispatch{PoolID: linux, PinnedAgentID: &busy})
	call("DELETE", "/api/agents/"+itoa(busy), nil).want(http.StatusNoContent)
	for _, id := range []int64{running, pinned} {
		if d, _ := store.DispatchByID(ctx, e.pool, id); d.Status != "finished" || d.Issues[0].Code != protocol.IssueAgentLost {
			t.Fatalf("dispatch %d after delete: %+v", id, d)
		}
	}
	if got := e.heartbeat(busySecret, beat); got.Code != http.StatusUnauthorized {
		t.Fatalf("deleted agent's secret: %d", got.Code)
	}
	call("DELETE", "/api/agents/"+itoa(busy), nil).want(http.StatusNotFound)
	if d := e.audits("agent.delete"); len(d) != 1 || d[0].Data["name"] != "busy" || d[0].Data["pool"] != "linux" {
		t.Fatalf("agent.delete %+v", d)
	}
}

// TestPoolSettings covers ADR 0074 and 0075: PATCH changes the settings of a pool and audits what changed.
func TestPoolSettings(t *testing.T) {
	e := newEnv(t)
	tok := e.token(e.user("admin", global("admin")))
	patch := func(id string, body any) resp {
		return e.do(req{method: "PATCH", path: "/api/pools/" + id, bearer: tok, body: body})
	}
	e.do(req{method: "POST", path: "/api/pools", bearer: tok, body: map[string]string{"name": "linux"}}).want(http.StatusCreated)
	id := itoa(e.poolID("linux"))
	patch(id, map[string]any{}).want(http.StatusBadRequest)
	patch(id, map[string]any{"name": "other"}).want(http.StatusBadRequest)
	patch("999", map[string]any{"allowPlainJobs": true}).want(http.StatusNotFound)
	var p poolJSON
	json.Unmarshal(patch(id, map[string]any{"allowPlainJobs": true}).want(http.StatusOK).Body.Bytes(), &p)
	if !p.AllowPlainJobs || p.Name != "linux" {
		t.Fatalf("pool %+v", p)
	}
	if l, _ := decodeList[poolJSON](t, e.do(req{method: "GET", path: "/api/pools", bearer: tok})); !l[0].AllowPlainJobs {
		t.Fatalf("pools %+v", l)
	}
	// A pool serves every project until it is limited; sending projects alone keeps allProjects.
	if !p.AllProjects || len(p.Projects) != 0 {
		t.Fatalf("pool %+v, want one for all projects", p)
	}
	for _, name := range []string{"api", "Web"} {
		if _, err := store.CreateProject(ctx, e.pool, name); err != nil {
			t.Fatal(err)
		}
	}
	json.Unmarshal(patch(id, map[string]any{"allProjects": false, "projects": []string{"web", "api"}}).want(http.StatusOK).Body.Bytes(), &p)
	if p.AllProjects || !slices.Equal(p.Projects, []string{"api", "Web"}) || !p.AllowPlainJobs {
		t.Fatalf("limited pool %+v", p)
	}
	if got := patch(id, map[string]any{"projects": []string{"nope"}}); got.Code < 400 || got.Code >= 500 {
		t.Fatalf("an unknown project: %d %s", got.Code, got.Body)
	}
	json.Unmarshal(patch(id, map[string]any{"projects": []string{}}).want(http.StatusOK).Body.Bytes(), &p)
	if p.AllProjects || len(p.Projects) != 0 {
		t.Fatalf("pool %+v, want one for no project", p)
	}
	a := e.audits("pool.update")
	if len(a) != 3 || a[0].Data["name"] != "linux" || a[0].Data["old"].(map[string]any)["allowPlainJobs"] != false {
		t.Fatalf("pool.update %+v", a)
	}
}

// TestEnvironmentsAPI covers R6 and AS12.
func TestEnvironmentsAPI(t *testing.T) {
	e := newEnv(t)
	admin := e.token(e.user("admin", global("admin")))
	adminA := e.token(e.user("admin.a", store.Assignment{Role: "admin", Project: "a"}))
	devA := e.token(e.user("dev.a", store.Assignment{Role: "developer", Project: "a"}))
	store.CreateProject(ctx, e.pool, "b")
	as := func(tok, method, path string, body any) resp {
		return e.do(req{method: method, path: path, bearer: tok, body: body})
	}
	var prod environmentJSON
	json.Unmarshal(as(admin, "POST", "/api/environments", map[string]string{"project": "b", "name": "production"}).
		want(http.StatusCreated).Body.Bytes(), &prod)
	as(admin, "POST", "/api/environments", map[string]string{"project": "b", "name": "production"}).want(http.StatusConflict)
	as(admin, "POST", "/api/environments", map[string]string{"project": "nope", "name": "production"}).want(http.StatusNotFound)
	as(admin, "POST", "/api/environments", map[string]string{"project": "b", "name": "Production"}).want(http.StatusConflict) // names ignore case
	as(admin, "POST", "/api/environments", map[string]string{"project": "b", "name": "bad name"}).want(http.StatusBadRequest)
	as(adminA, "POST", "/api/environments", map[string]string{"project": "a", "name": "staging"}).want(http.StatusCreated)
	as(adminA, "POST", "/api/environments", map[string]string{"project": "b", "name": "staging"}).want(http.StatusNotFound)
	as(devA, "POST", "/api/environments", map[string]string{"project": "a", "name": "test"}).want(http.StatusForbidden)

	if es, _ := decodeList[environmentJSON](t, as(devA, "GET", "/api/environments", nil)); len(es) != 1 || es[0].Project != "a" {
		t.Fatalf("dev.a sees %+v", es)
	}
	if es, _ := decodeList[environmentJSON](t, as(admin, "GET", "/api/environments", nil)); len(es) != 2 {
		t.Fatalf("admin sees %+v", es)
	}

	store.CreatePool(ctx, e.pool, "p", "", false)
	rt := e.regToken(store.RegToken{Name: "t", AllowedPools: []string{"p"}, AllowedEnvironments: []string{"b/production"}})
	var reg protocol.RegisterResponse
	json.Unmarshal(e.register(rt, "web-01", "p", protocol.EnvironmentRequest{Name: "production"}).want(http.StatusOK).Body.Bytes(), &reg)
	agent := reg.AgentID
	resources := "/api/environments/" + itoa(prod.ID) + "/resources"
	as(devA, "GET", resources, nil).want(http.StatusNotFound)
	rs, _ := decodeList[resourceJSON](t, as(admin, "GET", resources, nil))
	if len(rs) != 1 || rs[0].AgentID != agent || rs[0].AgentStatus != "offline" || !rs[0].Enabled {
		t.Fatalf("resources %+v", rs)
	}
	one := resources + "/" + itoa(rs[0].ID)
	as(adminA, "PATCH", one, map[string]any{"tags": []string{"x"}}).want(http.StatusNotFound)
	as(admin, "PATCH", one, map[string]any{}).want(http.StatusBadRequest)
	for _, tag := range []string{"none", "!iis", "a,b"} { // no deployment could select them (ADR 0068)
		as(admin, "PATCH", one, map[string]any{"tags": []string{"eu", tag}}).want(http.StatusBadRequest)
	}
	var r resourceJSON
	json.Unmarshal(as(admin, "PATCH", one, map[string]any{"tags": []string{" eu ", "iis", "EU"}}).want(http.StatusOK).Body.Bytes(), &r)
	if !slices.Equal(r.Tags, []string{"eu", "iis"}) {
		t.Fatalf("retagged %+v", r)
	}
	as(adminA, "DELETE", one, nil).want(http.StatusNotFound)
	as(admin, "DELETE", one, nil).want(http.StatusNoContent)
	as(admin, "DELETE", one, nil).want(http.StatusNotFound)
	if a, err := store.AgentByID(ctx, e.pool, agent); err != nil || a.Pool != "p" {
		t.Fatalf("agent after removal: %+v, %v", a, err)
	}
	if len(e.audits("environment.create")) != 2 || len(e.audits("environment.resource.update")) != 1 {
		t.Fatal("missing environment audit rows")
	}
	if rm := e.audits("environment.resource.remove"); len(rm) != 1 || rm[0].Data["name"] != "web-01" || rm[0].Data["project"] != "b" {
		t.Fatalf("environment.resource.remove %+v", rm)
	}
}

// TestRegistrationOwnScope covers the Agents and Tokens rows of plan R18: at Own a caller sees and
// acts on only the tokens they created and the agents those registered.
func TestRegistrationOwnScope(t *testing.T) {
	e := newEnv(t)
	if _, err := e.pool.Exec(ctx, `INSERT INTO roles (id, name) VALUES ('fleet', 'Fleet');
		INSERT INTO role_grants VALUES ('fleet', 'regtokens.view', 'own'), ('fleet', 'regtokens.revoke', 'own'),
			('fleet', 'regtokens.rotate', 'own'), ('fleet', 'agents.view', 'own'), ('fleet', 'agents.edit', 'own');
		UPDATE rbac_state SET version = version + 1`); err != nil {
		t.Fatal(err)
	}
	ops := e.user("ops.wong", global("fleet"))
	other := e.user("rm.lee")
	tok := e.token(ops)
	as := func(method, path string, body any) resp {
		return e.do(req{method: method, path: path, bearer: tok, body: body})
	}
	store.CreatePool(ctx, e.pool, "p", "", false)
	made := map[string]int64{}
	value := map[string]string{}
	for _, c := range []struct {
		name string
		own  bool // own_agents_only
		by   int64
	}{{"mine", false, ops.ID}, {"theirs", false, other.ID}, {"my-scaler", true, ops.ID}, {"their-scaler", true, other.ID}} {
		rt := store.RegToken{Name: c.name, AllowedPools: []string{"p"}, AllowedEnvironments: []string{}, CreatedBy: &c.by,
			OwnAgentsOnly: c.own, ExpiresAt: time.Now().Add(time.Hour)}
		v, h := auth.NewRegToken()
		saved, err := store.CreateRegToken(ctx, e.pool, rt, h)
		if err != nil {
			t.Fatal(err)
		}
		made[c.name], value[c.name] = saved.ID, v
	}
	mineAgent, _ := e.agent(value["mine"], "a1", "p")
	scalerAgent, _ := e.agent(value["my-scaler"], "a2", "p")
	theirAgent, _ := e.agent(value["theirs"], "a3", "p")

	if ts, _ := decodeList[regTokenJSON](t, as("GET", "/api/regtokens", nil)); len(ts) != 2 ||
		ts[0].ID != made["mine"] || ts[1].ID != made["my-scaler"] {
		t.Fatalf("tokens at Own %+v", ts)
	}
	if got, _ := decodeList[agentJSON](t, as("GET", "/api/agents", nil)); len(got) != 2 || got[0].ID != mineAgent || got[1].ID != scalerAgent {
		t.Fatalf("agents at Own %+v", got)
	}
	as("POST", "/api/regtokens/"+itoa(made["theirs"])+"/revoke", nil).want(http.StatusNotFound)
	as("POST", "/api/regtokens/"+itoa(made["their-scaler"])+"/revoke", nil).want(http.StatusNotFound)
	as("PATCH", "/api/agents/"+itoa(theirAgent), map[string]any{"enabled": false}).want(http.StatusNotFound)
	as("POST", "/api/regtokens/"+itoa(made["mine"])+"/revoke", nil).want(http.StatusNoContent)
	as("POST", "/api/regtokens/"+itoa(made["my-scaler"])+"/revoke", nil).want(http.StatusNoContent)
	as("PATCH", "/api/agents/"+itoa(scalerAgent), map[string]any{"enabled": false}).want(http.StatusOK)

	// A token takes over any agent name in its pools, so Own could not confine one:
	// regtokens.create, which also guards the edit, cannot be granted at Own, and no token is ever
	// made under an Own grant.
	admin := e.token(e.user("admin", global("admin")))
	if entry, _ := rbac.Lookup(rbac.RegTokensCreate); entry.Ownable {
		t.Errorf("%s is ownable", rbac.RegTokensCreate)
	}
	e.do(req{method: "POST", path: "/api/roles", bearer: admin, body: map[string]any{"id": "maker", "name": "Maker",
		"grants": map[string]string{string(rbac.RegTokensCreate): "own"}}}).want(http.StatusBadRequest)
	e.do(req{method: "PATCH", path: "/api/roles/fleet", bearer: admin, body: map[string]any{
		"grants": map[string]string{string(rbac.RegTokensView): "own", string(rbac.RegTokensCreate): "own"}}}).want(http.StatusBadRequest)
}
