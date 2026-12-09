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

	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/store"
)

// ownToken stores a token for pool matrix that may re-register only its own agents, and returns
// its id.
func (f *fixtures) ownToken() int64 {
	f.agent() // creates pool matrix
	_, h := auth.NewRegToken()
	t, err := store.CreateRegToken(ctx, f.e.pool, store.RegToken{Name: "matrix", AllowedPools: []string{"matrix"},
		AllowedEnvironments: []string{}, OwnAgentsOnly: true, ExpiresAt: time.Now().Add(time.Hour)}, h)
	if err != nil {
		f.e.t.Fatal(err)
	}
	return t.ID
}

// regTokenMatrixRows are the matrix rows of regTokenRoutes; matrixRows appends them (plan KTD3).
func regTokenMatrixRows() []matrixRow {
	return []matrixRow{
		{"PUT", "/api/regtokens/{id}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/regtokens/" + itoa(f.ownToken()), map[string]any{"name": "matrix", "allowedPools": []string{"matrix"}}
		}},
		{"POST", "/api/regtokens/{id}/rotate", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/regtokens/" + itoa(f.ownToken()) + "/rotate", nil
		}},
	}
}

// TestRegTokenEditRotate covers plan AE8, AE9, AE10 and R33-R39 after the robot merge (ADR 0056):
// the own-agents-only flag, the edit, the rotate that mints a value and a fresh expiry, and the
// audit rows of all four actions.
func TestRegTokenEditRotate(t *testing.T) {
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
		"allowedEnvironments": []string{"web/production"}, "ownAgentsOnly": true, "maxUses": 3,
		"expiresAt": in(300 * 24 * time.Hour)}

	// Create takes an API token, so a fleet rollout can be scripted; edit and rotate do not.
	scaler := regTokenOf(t, e.do(req{method: "POST", path: "/api/regtokens", bearer: tok, body: create}).want(http.StatusCreated))
	if !strings.HasPrefix(scaler.Token, "mz_") || scaler.CreatedBy != "admin" || *scaler.MaxUses != 3 ||
		scaler.LastUsedAt != nil || !scaler.OwnAgentsOnly {
		t.Fatalf("created %+v", scaler)
	}

	// AE10: the token may not take over vm-7, which token fleet-2026-10 registered, and gets the
	// unknown-token answer; it re-registers vm-9, which it registered itself.
	fleet := e.regToken(store.RegToken{Name: "fleet-2026-10", AllowedPools: []string{"linux-scale"}})
	unknown := e.register("mz_unknown", "vm-7", "linux-scale").want(http.StatusUnauthorized).Body.String()
	e.agent(fleet, "vm-7", "linux-scale")
	if got := e.register(scaler.Token, "vm-7", "linux-scale"); got.Code != http.StatusUnauthorized || got.Body.String() != unknown {
		t.Fatalf("taking over vm-7: %d %s", got.Code, got.Body.String())
	}
	if l := logs.String(); !strings.Contains(l, "agent registration refused") || !strings.Contains(l, "name=vm-7") ||
		!strings.Contains(l, "pool=linux-scale") || !strings.Contains(l, "client=10.1.2.3") {
		t.Fatalf("warn log %q", l)
	}
	vm9, _ := e.agent(scaler.Token, "vm-9", "linux-scale")
	again, secret := e.agent(scaler.Token, "vm-9", "linux-scale")
	if again != vm9 {
		t.Fatalf("re-registered vm-9 as %d, want %d", again, vm9)
	}
	// Every registration names the token the same way now: there are no robotId rows to write.
	if rows := e.audits("agent.reregister"); len(rows) != 1 || rows[0].Data["registrationTokenId"] != float64(scaler.ID) ||
		rows[0].Data["registrationTokenName"] != "linux-scale" || rows[0].Data["robotId"] != nil {
		t.Fatalf("agent.reregister %+v", rows)
	}

	// R38: the token's uses, last use and agents are on the one Tokens list.
	ts, _ := decodeList[regTokenJSON](t, as("GET", "/api/regtokens", nil))
	if len(ts) != 2 || ts[0].Name != "linux-scale" || ts[0].Uses != 2 || ts[0].LastUsedAt == nil || ts[0].Token != "" ||
		ts[1].Name != "fleet-2026-10" || ts[1].OwnAgentsOnly {
		t.Fatalf("tokens %+v", ts)
	}
	if got, _ := decodeList[agentJSON](t, as("GET", "/api/agents?registeredBy="+itoa(scaler.ID), nil)); len(got) != 1 || got[0].ID != vm9 {
		t.Fatalf("agents of the token %+v", got)
	}

	// An edit changes the pools, environments and the flag of later registrations; the value and
	// the expiry stay, and the body may not carry an expiry at all.
	store.CreatePool(ctx, e.pool, "linux-big", "", false)
	path := "/api/regtokens/" + itoa(scaler.ID)
	edit := map[string]any{"name": "linux-scale", "allowedPools": []string{"linux-scale", "LINUX-BIG"},
		"allowedEnvironments": []string{}, "ownAgentsOnly": true}
	if got := e.do(req{method: "PUT", path: path, bearer: tok, body: edit}); got.Code != http.StatusForbidden {
		t.Fatalf("edit with an API token: %d", got.Code)
	}
	if got := as("PUT", path, map[string]any{"name": "linux-scale", "allowedPools": []string{"linux-scale"},
		"expiresAt": in(time.Hour)}); got.Code != http.StatusBadRequest {
		t.Fatalf("edit carrying an expiry: %d %s", got.Code, got.Body.String())
	}
	if got := as("PUT", path, map[string]any{"name": "linux-scale", "allowedPools": []string{"linux-gone"}}); got.Code != http.StatusBadRequest ||
		!strings.Contains(got.Body.String(), `pool \"linux-gone\" does not exist`) {
		t.Fatalf("edit naming a missing pool: %d %s", got.Code, got.Body.String())
	}
	as("PUT", "/api/regtokens/999", edit).want(http.StatusNotFound)
	edited := regTokenOf(t, as("PUT", path, edit).want(http.StatusOK))
	if strings.Join(edited.AllowedPools, ",") != "linux-scale,linux-big" || len(edited.AllowedEnvironments) != 0 ||
		edited.MaxUses != nil || edited.Uses != 2 || edited.Token != "" || edited.ExpiresAt != scaler.ExpiresAt {
		t.Fatalf("edited %+v", edited)
	}
	e.agent(scaler.Token, "vm-12", "linux-big")
	if rows := e.audits("regtoken.edit"); len(rows) != 1 || rows[0].TargetID != itoa(scaler.ID) ||
		rows[0].Data["before"].(map[string]any)["maxUses"] != float64(3) ||
		rows[0].Data["before"].(map[string]any)["ownAgentsOnly"] != true {
		t.Fatalf("regtoken.edit %+v", rows)
	}

	// AE9: after a rotate the old value is refused at once, the expiry is a fresh 365 days, and
	// vm-9 keeps getting jobs.
	if got := e.do(req{method: "POST", path: path + "/rotate", bearer: tok}); got.Code != http.StatusForbidden {
		t.Fatalf("rotate with an API token: %d", got.Code)
	}
	rotated := regTokenOf(t, as("POST", path+"/rotate", nil).want(http.StatusOK))
	if !strings.HasPrefix(rotated.Token, "mz_") || rotated.Token == scaler.Token || rotated.RotatedAt == nil {
		t.Fatalf("rotated %+v", rotated)
	}
	if got := time.Until(mustTime(t, rotated.ExpiresAt)); got < 364*24*time.Hour || got > 365*24*time.Hour {
		t.Fatalf("rotated expiry in %v, want about 365 days", got)
	}
	if got := e.register(scaler.Token, "vm-10", "linux-scale"); got.Code != http.StatusUnauthorized || got.Body.String() != unknown {
		t.Fatalf("old value after rotate: %d %s", got.Code, got.Body.String())
	}
	e.heartbeat(secret, protocol.HeartbeatRequest{Status: protocol.StatusIdle}).want(http.StatusOK)
	queued, _ := store.CreateDispatch(ctx, e.pool, store.NewDispatch{PoolID: e.poolID("linux-scale")})
	var job protocol.JobMessage
	json.Unmarshal(e.do(req{method: "GET", path: agentAPI + "/jobs/next?wait=1", bearer: secret}).want(http.StatusOK).Body.Bytes(), &job)
	if job.DispatchID != queued {
		t.Fatalf("vm-9 claimed %+v, want dispatch %d", job, queued)
	}

	// A revoked token is refused, and cannot be rotated or edited back to life.
	e.do(req{method: "POST", path: path + "/revoke", bearer: tok}).want(http.StatusNoContent)
	if got := e.register(rotated.Token, "vm-11", "linux-scale"); got.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token: %d %s", got.Code, got.Body.String())
	}
	as("POST", path+"/rotate", nil).want(http.StatusConflict)
	as("PUT", path, edit).want(http.StatusConflict)
	as("POST", "/api/regtokens/999/rotate", nil).want(http.StatusNotFound)

	// R39: each action carries the token's id and name, and no value reaches the log.
	for _, action := range []string{"regtoken.edit", "regtoken.rotate", "regtoken.revoke"} {
		if rows := e.audits(action); len(rows) != 1 || rows[0].TargetType != "regtoken" || rows[0].TargetID != itoa(scaler.ID) ||
			rows[0].Data["name"] != "linux-scale" {
			t.Errorf("%s %+v", action, rows)
		}
	}
	if b, _ := json.Marshal(e.audits("")); strings.Contains(string(b), scaler.Token) || strings.Contains(string(b), rotated.Token) {
		t.Fatal("a token value reached the audit log")
	}

	// An auto-create token names a pool that does not exist yet, and an edit must not refuse it
	// for that: the handler judges the stored row's auto-create, which the edit body cannot carry.
	auto := regTokenOf(t, e.do(req{method: "POST", path: "/api/regtokens", bearer: tok, body: map[string]any{
		"name": "auto", "allowedPools": []string{"not-a-pool-yet"}, "autoCreate": true,
		"expiresAt": in(time.Hour)}}).want(http.StatusCreated))
	as("PUT", "/api/regtokens/"+itoa(auto.ID), map[string]any{"name": "auto-2",
		"allowedPools": []string{"not-a-pool-yet"}}).want(http.StatusOK)
}

func regTokenOf(t *testing.T, r resp) regTokenJSON {
	t.Helper()
	var out regTokenJSON
	if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s: %v", r.Body.String(), err)
	}
	return out
}

func mustTime(t *testing.T, iso string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339Nano, iso)
	if err != nil {
		t.Fatalf("%q: %v", iso, err)
	}
	return v
}

// Delete takes only a revoked token, and keeps one that still names an agent's owner (R18).
func TestDeleteRegToken(t *testing.T) {
	e := newEnv(t)
	cookie := e.session(e.user("admin", global("admin")))
	store.CreatePool(ctx, e.pool, "linux", "", false)
	plain, h := auth.NewRegToken()
	tok, err := store.CreateRegToken(ctx, e.pool, store.RegToken{Name: "fleet", AllowedPools: []string{"linux"},
		AllowedEnvironments: []string{}, ExpiresAt: time.Now().Add(time.Hour)}, h)
	if err != nil {
		t.Fatal(err)
	}
	e.agent(plain, "vm-1", "linux")
	del := func() resp {
		return e.do(req{method: "DELETE", path: "/api/regtokens/" + itoa(tok.ID), cookie: cookie, csrf: true})
	}
	if got := del().want(http.StatusConflict).Body.String(); !strings.Contains(got, "revoke the token") {
		t.Fatalf("active token: %s", got)
	}
	store.RevokeRegToken(ctx, e.pool, tok.ID)
	if got := del().want(http.StatusConflict).Body.String(); !strings.Contains(got, "in_use") {
		t.Fatalf("token with an agent: %s", got)
	}
	if _, err := e.pool.Exec(ctx, "DELETE FROM agents"); err != nil {
		t.Fatal(err)
	}
	del().want(http.StatusNoContent)
	del().want(http.StatusNotFound)
}
