// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/store"
)

// robot stores a robot for pool matrix and returns its id.
func (f *fixtures) robot() int64 {
	f.agent() // creates pool matrix
	_, h := auth.NewRegToken()
	t, err := store.CreateRegToken(ctx, f.e.pool, store.RegToken{Kind: "robot", Name: "matrix", AllowedPools: []string{"matrix"},
		AllowedEnvironments: []string{}}, h)
	if err != nil {
		f.e.t.Fatal(err)
	}
	return t.ID
}

// robotMatrixRows are the matrix rows of robotRoutes; matrixRows appends them (plan KTD3).
func robotMatrixRows() []matrixRow {
	return []matrixRow{
		{"GET", "/api/robots", "ynnnnnnn", static("/api/robots", nil)},
		{"POST", "/api/robots", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			f.agent() // creates pool matrix
			return "/api/robots", map[string]any{"name": "matrix", "allowedPools": []string{"matrix"}}
		}},
		{"PUT", "/api/robots/{id}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/robots/" + itoa(f.robot()), map[string]any{"name": "matrix", "allowedPools": []string{"matrix"}}
		}},
		{"POST", "/api/robots/{id}/rotate", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/robots/" + itoa(f.robot()) + "/rotate", nil
		}},
		{"POST", "/api/robots/{id}/revoke", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/robots/" + itoa(f.robot()) + "/revoke", nil
		}},
	}
}

// TestRobots covers plan AE8, AE9, AE10 and R33-R39 through the API.
func TestRobots(t *testing.T) {
	e := newEnv(t)
	var logs bytes.Buffer
	e.s.log = slog.New(slog.NewTextHandler(&logs, nil))
	admin := e.user("admin", global("admin"))
	cookie, tok := e.session(admin), e.token(admin)
	store.CreatePool(ctx, e.pool, "linux-scale", "", false)
	store.CreateProject(ctx, e.pool, "web")
	store.CreateEnvironment(ctx, e.pool, "web", "production")
	as := func(method, path string, body any) resp {
		return e.do(req{method: method, path: path, cookie: cookie, csrf: true, body: body})
	}
	create := map[string]any{"name": "linux-scale", "allowedPools": []string{"linux-scale"},
		"allowedEnvironments": []string{"web/production"}, "maxUses": 3}

	// Create and rotate need a signed-in session; revoke does not.
	if got := e.do(req{method: "POST", path: "/api/robots", bearer: tok, body: create}); got.Code != http.StatusForbidden || got.code() != "forbidden" {
		t.Fatalf("robot create with an API token: %d %s", got.Code, got.Body.String())
	}
	for name, c := range map[string]struct {
		body map[string]any
		msg  string
	}{
		"auto-create":         {map[string]any{"name": "r", "allowedPools": []string{"linux-scale"}, "autoCreate": true}, "a robot cannot auto-create pools"},
		"expiry":              {map[string]any{"name": "r", "allowedPools": []string{"linux-scale"}, "expiresAt": in(time.Hour)}, "a robot never expires; leave expiresAt out"},
		"missing pool":        {map[string]any{"name": "r", "allowedPools": []string{"linux-scale", "linux-gone"}}, `pool \"linux-gone\" does not exist`},
		"missing environment": {map[string]any{"name": "r", "allowedPools": []string{"linux-scale"}, "allowedEnvironments": []string{"web/qa"}}, `environment \"web/qa\" does not exist`},
	} {
		if got := as("POST", "/api/robots", c.body); got.Code != http.StatusBadRequest || !strings.Contains(got.Body.String(), c.msg) {
			t.Errorf("%s: %d %s", name, got.Code, got.Body.String())
		}
	}

	// AE8: a robot has no expiry.
	r := as("POST", "/api/robots", create).want(http.StatusCreated)
	if _, ok := r.json()["expiresAt"]; ok {
		t.Fatalf("a robot shows expiresAt: %s", r.Body.String())
	}
	var robot robotJSON
	json.Unmarshal(r.Body.Bytes(), &robot)
	if !strings.HasPrefix(robot.Token, "rt_") || robot.CreatedBy != "admin" || *robot.MaxUses != 3 || robot.LastUsedAt != nil {
		t.Fatalf("created %+v", robot)
	}

	// AE10: the robot may not take over vm-7, which token fleet-2026-10 registered, and gets the
	// unknown-token answer; it re-registers vm-9, which it registered itself.
	fleet := e.regToken(store.RegToken{Name: "fleet-2026-10", AllowedPools: []string{"linux-scale"}})
	unknown := e.register("rt_unknown", "vm-7", "linux-scale").want(http.StatusUnauthorized).Body.String()
	e.agent(fleet, "vm-7", "linux-scale")
	if got := e.register(robot.Token, "vm-7", "linux-scale"); got.Code != http.StatusUnauthorized || got.Body.String() != unknown {
		t.Fatalf("robot taking over vm-7: %d %s", got.Code, got.Body.String())
	}
	if l := logs.String(); !strings.Contains(l, "agent registration refused") || !strings.Contains(l, "name=vm-7") ||
		!strings.Contains(l, "pool=linux-scale") || !strings.Contains(l, "client=10.1.2.3") {
		t.Fatalf("warn log %q", l)
	}
	vm9, _ := e.agent(robot.Token, "vm-9", "linux-scale")
	again, secret := e.agent(robot.Token, "vm-9", "linux-scale")
	if again != vm9 {
		t.Fatalf("re-registered vm-9 as %d, want %d", again, vm9)
	}
	if rows := e.audits("agent.reregister"); len(rows) != 1 || rows[0].Data["robotId"] != float64(robot.ID) ||
		rows[0].Data["robotName"] != "linux-scale" || rows[0].Data["registrationTokenId"] != nil {
		t.Fatalf("agent.reregister %+v", rows)
	}

	// R38: the robot's uses, last use and agents.
	robots, _ := decodeList[robotJSON](t, as("GET", "/api/robots", nil))
	if len(robots) != 1 || robots[0].Uses != 2 || robots[0].LastUsedAt == nil || robots[0].Token != "" {
		t.Fatalf("robots %+v", robots)
	}
	if got, _ := decodeList[agentJSON](t, as("GET", "/api/agents?registeredBy="+itoa(robot.ID), nil)); len(got) != 1 || got[0].ID != vm9 {
		t.Fatalf("agents of the robot %+v", got)
	}
	// Tokens and robots are separate lists.
	if ts, _ := decodeList[regTokenJSON](t, as("GET", "/api/regtokens", nil)); len(ts) != 1 || ts[0].Name != "fleet-2026-10" {
		t.Fatalf("tokens %+v", ts)
	}
	as("POST", "/api/regtokens/"+itoa(robot.ID)+"/revoke", nil).want(http.StatusNotFound)

	// An edit changes the pools and environments of later registrations; the value stays.
	store.CreatePool(ctx, e.pool, "linux-big", "", false)
	path := "/api/robots/" + itoa(robot.ID)
	edit := map[string]any{"name": "linux-scale", "allowedPools": []string{"linux-scale", "LINUX-BIG"}, "allowedEnvironments": []string{}}
	if got := e.do(req{method: "PUT", path: path, bearer: tok, body: edit}); got.Code != http.StatusForbidden {
		t.Fatalf("edit with an API token: %d", got.Code)
	}
	if got := as("PUT", path, map[string]any{"name": "linux-scale", "allowedPools": []string{"linux-gone"}}); got.Code != http.StatusBadRequest ||
		!strings.Contains(got.Body.String(), `pool \"linux-gone\" does not exist`) {
		t.Fatalf("edit naming a missing pool: %d %s", got.Code, got.Body.String())
	}
	as("PUT", "/api/robots/999", edit).want(http.StatusNotFound)
	var edited robotJSON
	json.Unmarshal(as("PUT", path, edit).want(http.StatusOK).Body.Bytes(), &edited)
	if strings.Join(edited.AllowedPools, ",") != "linux-scale,linux-big" || len(edited.AllowedEnvironments) != 0 ||
		edited.MaxUses != nil || edited.Uses != 2 || edited.Token != "" {
		t.Fatalf("edited %+v", edited)
	}
	e.agent(robot.Token, "vm-12", "linux-big")
	if rows := e.audits("robot.edit"); len(rows) != 1 || rows[0].TargetID != itoa(robot.ID) ||
		rows[0].Data["before"].(map[string]any)["maxUses"] != float64(3) {
		t.Fatalf("robot.edit %+v", rows)
	}

	// AE9: after a rotate the old value is refused at once, and vm-9 keeps getting jobs.
	if got := e.do(req{method: "POST", path: "/api/robots/" + itoa(robot.ID) + "/rotate", bearer: tok}); got.Code != http.StatusForbidden {
		t.Fatalf("rotate with an API token: %d", got.Code)
	}
	var rotated robotJSON
	json.Unmarshal(as("POST", "/api/robots/"+itoa(robot.ID)+"/rotate", nil).want(http.StatusOK).Body.Bytes(), &rotated)
	if !strings.HasPrefix(rotated.Token, "rt_") || rotated.Token == robot.Token || rotated.RotatedAt == nil {
		t.Fatalf("rotated %+v", rotated)
	}
	if got := e.register(robot.Token, "vm-10", "linux-scale"); got.Code != http.StatusUnauthorized || got.Body.String() != unknown {
		t.Fatalf("old value after rotate: %d %s", got.Code, got.Body.String())
	}
	e.heartbeat(secret, protocol.HeartbeatRequest{Status: protocol.StatusIdle}).want(http.StatusOK)
	queued, _ := store.CreateDispatch(ctx, e.pool, store.NewDispatch{PoolID: e.poolID("linux-scale")})
	var job protocol.JobMessage
	json.Unmarshal(e.do(req{method: "GET", path: agentAPI + "/jobs/next?wait=1", bearer: secret}).want(http.StatusOK).Body.Bytes(), &job)
	if job.DispatchID != queued {
		t.Fatalf("vm-9 claimed %+v, want dispatch %d", job, queued)
	}

	// A revoked robot is refused, and cannot be rotated back to life.
	e.do(req{method: "POST", path: "/api/robots/" + itoa(robot.ID) + "/revoke", bearer: tok}).want(http.StatusNoContent)
	if got := e.register(rotated.Token, "vm-11", "linux-scale"); got.Code != http.StatusUnauthorized {
		t.Fatalf("revoked robot: %d %s", got.Code, got.Body.String())
	}
	as("POST", "/api/robots/"+itoa(robot.ID)+"/rotate", nil).want(http.StatusConflict)
	as("PUT", path, edit).want(http.StatusConflict)
	as("POST", "/api/robots/999/rotate", nil).want(http.StatusNotFound)

	// R39: robot.create, robot.edit, robot.rotate and robot.revoke carry the robot's id and name.
	for _, action := range []string{"robot.create", "robot.edit", "robot.rotate", "robot.revoke"} {
		if rows := e.audits(action); len(rows) != 1 || rows[0].TargetType != "robot" || rows[0].TargetID != itoa(robot.ID) ||
			rows[0].Data["name"] != "linux-scale" {
			t.Errorf("%s %+v", action, rows)
		}
	}
	if b, _ := json.Marshal(e.audits("")); strings.Contains(string(b), robot.Token) || strings.Contains(string(b), rotated.Token) {
		t.Fatal("a robot value reached the audit log")
	}
}
