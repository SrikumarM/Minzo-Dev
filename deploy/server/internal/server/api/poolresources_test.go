// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/store"
)

// TestPoolResourceRoutes covers ADR 0067's API: adding a pool to an environment needs
// environments.resources.edit and environments.pools.add, the list says each resource's kind, a pool
// resource lists its agents with the tags they registered with and takes none itself, and the pool cannot be deleted, forced or
// not, while it is a resource.
func TestPoolResourceRoutes(t *testing.T) {
	e := newEnv(t)
	admin := e.token(e.user("admin", global("admin")))
	// Admin of the project only: environments.resources.edit there, but no environments.pools.add.
	projectAdmin := e.token(e.user("admin.p", store.Assignment{Role: "admin", Project: "platform"}))
	as := func(tok, method, path string, body any) resp {
		return e.do(req{method: method, path: path, bearer: tok, body: body})
	}
	message := func(r resp) string {
		m, _ := r.json()["error"].(map[string]any)
		return fmt.Sprint(m["message"])
	}
	store.CreateProject(ctx, e.pool, "platform")
	prod, err := store.CreateEnvironment(ctx, e.pool, "platform", "production")
	if err != nil {
		t.Fatal(err)
	}
	web, _ := store.CreatePool(ctx, e.pool, "web", "", false)
	store.CreatePool(ctx, e.pool, "other", "", false)
	tok := e.regToken(store.RegToken{Name: "t", AllowedPools: []string{"web", "other"}, AllowedEnvironments: []string{"platform/production"}})
	w1, secret := e.agent(tok, "w-1", "web")
	e.heartbeat(secret, protocol.HeartbeatRequest{Status: protocol.StatusIdle}).want(http.StatusOK)
	var w2 protocol.RegisterResponse // an agent's own tags, trimmed and without repeats
	json.Unmarshal(e.do(req{method: "POST", path: agentAPI + "/register", addr: "10.1.2.3", body: protocol.RegisterRequest{Token: tok,
		Name: "w-2", Pool: "web", Tags: []string{" blue ", "Blue", "eu"}}}).want(http.StatusOK).Body.Bytes(), &w2)
	var o1 protocol.RegisterResponse
	json.Unmarshal(e.register(tok, "o-1", "other", protocol.EnvironmentRequest{Name: "production"}).want(http.StatusOK).Body.Bytes(), &o1)

	resources := "/api/environments/" + itoa(prod.ID) + "/resources"
	add := map[string]any{"poolId": web.ID}
	if r := as(projectAdmin, "POST", resources, add).want(http.StatusForbidden); !strings.Contains(message(r), "environments.pools.add") {
		t.Fatalf("without environments.pools.add: %s", r.Body)
	}
	as(admin, "POST", resources, map[string]any{}).want(http.StatusBadRequest)
	as(admin, "POST", resources, map[string]any{"poolId": web.ID, "tags": []string{"iis"}}).want(http.StatusBadRequest)
	as(admin, "POST", "/api/environments/999999/resources", add).want(http.StatusNotFound)
	as(admin, "POST", resources, map[string]any{"poolId": 999999}).want(http.StatusNotFound)
	got := as(admin, "POST", resources, add).want(http.StatusCreated).json()
	if got["kind"] != "pool" || got["poolId"] != float64(web.ID) || got["pool"] != "web" || got["name"] != "web" ||
		got["agents"] != float64(2) || got["onlineAgents"] != float64(1) || got["agentId"] != float64(0) || fmt.Sprint(got["tags"]) != "[]" {
		t.Fatalf("added %v", got)
	}
	pool := resources + "/" + fmt.Sprint(got["id"])
	if r := as(admin, "POST", resources, add).want(http.StatusConflict); !strings.Contains(message(r), "already a resource") {
		t.Fatalf("added twice: %s", r.Body)
	}
	clash, _ := store.CreatePool(ctx, e.pool, "O-1", "", false) // the agent resource o-1's name, in another case
	if r := as(admin, "POST", resources, map[string]any{"poolId": clash.ID}).want(http.StatusConflict); !strings.Contains(message(r), `named "O-1"`) {
		t.Fatalf("name clash: %s", r.Body)
	}
	if a := e.audits("environment.resource.add"); len(a) != 1 || a[0].Data["pool"] != "web" ||
		a[0].Data["project"] != "platform" || a[0].Data["agentId"] != nil {
		t.Fatalf("environment.resource.add %+v", a)
	}

	items, _ := decodeList[map[string]any](t, as(admin, "GET", resources, nil))
	if len(items) != 2 || items[0]["kind"] != "agent" || items[0]["agentId"] != float64(o1.AgentID) || items[1]["kind"] != "pool" ||
		items[1]["agents"] != float64(2) {
		t.Fatalf("resources %v", items)
	}
	for _, k := range []string{"poolId", "pool", "agents", "onlineAgents"} {
		if _, ok := items[0][k]; ok {
			t.Errorf("agent item has %q: %v", k, items[0])
		}
	}

	agents, _ := decodeList[map[string]any](t, as(admin, "GET", pool+"/agents", nil))
	if len(agents) != 2 || agents[0]["agentId"] != float64(w1) || agents[0]["name"] != "w-1" || agents[0]["state"] != "idle" ||
		agents[0]["enabled"] != true || fmt.Sprint(agents[0]["tags"]) != "[]" || agents[1]["agentId"] != float64(w2.AgentID) || fmt.Sprint(agents[1]["tags"]) != "[blue eu]" {
		t.Fatalf("pool agents %v", agents)
	}
	agentRow := resources + "/" + fmt.Sprint(items[0]["id"])
	as(admin, "GET", agentRow+"/agents", nil).want(http.StatusNotFound)

	// No browser edit tags a pool or an agent in it.
	if r := as(admin, "PATCH", pool, map[string]any{"tags": []string{"eu"}}).want(http.StatusConflict); !strings.Contains(message(r), "has no tags") {
		t.Fatalf("tagged a pool resource: %s", r.Body)
	}
	if u := e.audits("environment.resource.update"); len(u) != 0 {
		t.Fatalf("environment.resource.update %+v", u)
	}

	// An agent that sends only its environment's tags, as one older than Tags does, joins an
	// environment its pool is a resource of through the pool, and carries those tags.
	json.Unmarshal(e.register(tok, "w-2", "web", protocol.EnvironmentRequest{Name: "production", Tags: []string{"old"}}).want(http.StatusOK).Body.Bytes(), &w2)
	agents, _ = decodeList[map[string]any](t, as(admin, "GET", pool+"/agents", nil))
	if len(agents) != 2 || fmt.Sprint(agents[1]["tags"]) != "[old]" {
		t.Fatalf("pool agents after the second registration %v", agents)
	}
	if a := e.audits("agent.reregister"); len(a) != 1 || fmt.Sprint(a[0].Data["tags"]) != "[old]" {
		t.Fatalf("agent.reregister %+v", a)
	}

	// The pool cannot be deleted while it is a resource, and force does not get past it.
	poolPath := "/api/pools/" + itoa(web.ID)
	if p := as(admin, "GET", poolPath+"/delete-preview", nil).want(http.StatusOK).json(); fmt.Sprint(p["environments"]) !=
		"[map[environment:production name:web project:platform]]" {
		t.Fatalf("preview %v", p)
	}
	for _, path := range []string{poolPath, poolPath + "?force=true"} {
		r := as(admin, "DELETE", path, map[string]string{"confirm": "web"}).want(http.StatusConflict)
		if m := message(r); r.code() != "pool_in_use" || !strings.Contains(m, "platform/production") ||
			!strings.Contains(m, "remove it from them first") || strings.Contains(m, "force") {
			t.Fatalf("delete %s: %s", path, r.Body)
		}
	}

	as(admin, "DELETE", pool, nil).want(http.StatusNoContent)
	if rm := e.audits("environment.resource.remove"); len(rm) != 1 || rm[0].Data["poolId"] != float64(web.ID) || rm[0].Data["name"] != "web" {
		t.Fatalf("environment.resource.remove %+v", rm)
	}
	as(admin, "DELETE", poolPath+"?force=true", map[string]string{"confirm": "web"}).want(http.StatusNoContent)
}
