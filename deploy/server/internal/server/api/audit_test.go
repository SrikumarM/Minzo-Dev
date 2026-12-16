// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"reflect"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/server/auditchain"
	"minzo.dev/minzo/internal/server/store"
)

// auditMatrixRows are the matrix rows of auditRoutes; matrixRows appends them (plan KTD3).
func auditMatrixRows() []matrixRow {
	return []matrixRow{
		{"POST", "/api/audit/verify", "yyyynnyn", static("/api/audit/verify", nil)},
		{"GET", "/api/audit/chain", "yyyynnyn", static("/api/audit/chain", nil)},
	}
}

// TestAuditChainAPI covers R45, R46 and the API side of R48: the chain state is not yet checked
// before the first verify; a verify stores its result, which GET /api/audit/chain then returns;
// an anchor no longer in the chain and an edited row each break it, though only an anchor-less
// verify is stored; a second verify while one runs is busy.
func TestAuditChainAPI(t *testing.T) {
	e := newEnv(t)
	viewer := e.session(e.user("viewer", global("viewer")))
	get := func() map[string]any {
		return e.do(req{method: "GET", path: "/api/audit/chain", cookie: viewer}).want(http.StatusOK).json()
	}
	verify := func(body any) resp {
		return e.do(req{method: "POST", path: "/api/audit/verify", body: body, cookie: viewer, csrf: true})
	}
	for range 3 {
		if err := store.Audit(ctx, e.pool, store.Event{Action: "user.create", TargetType: "user", TargetID: "1"}); err != nil {
			t.Fatal(err)
		}
	}
	if got := get(); got["state"] != "unchecked" || got["checkedAt"] != nil || got["unsealed"] != float64(3) || got["oldestUnsealedAt"] == nil {
		t.Fatalf("before any verify: %v", got)
	}
	if _, err := auditchain.NewSealer(e.pool, e.s.log, auditchain.Options{}).Pass(ctx); err != nil {
		t.Fatal(err)
	}

	v := verify(nil).want(http.StatusOK).json()
	head, _ := v["head"].(map[string]any)
	if v["state"] != "verified" || v["count"] != float64(3) || head["seq"] != float64(3) || len(head["hash"].(string)) != 64 ||
		v["break"] != nil || v["unsealed"] != float64(0) || v["oldestUnsealedAt"] != nil {
		t.Fatalf("verify: %v", v)
	}
	if got := get(); !reflect.DeepEqual(got, v) {
		t.Fatalf("chain %v, want the verify result %v", got, v)
	}
	anchor := "3:" + head["hash"].(string)
	verify(map[string]string{"anchor": anchor}).want(http.StatusOK)
	if got := verify(map[string]string{"anchor": "4:" + head["hash"].(string)}).want(http.StatusOK).json(); got["state"] != "broken" ||
		!reflect.DeepEqual(got["break"], map[string]any{"kind": "anchor missing", "seq": float64(4), "rowId": nil}) || got["head"] != nil {
		t.Fatalf("missing anchor: %v", got)
	}
	verify(map[string]string{"anchor": "3:abc"}).want(http.StatusBadRequest)
	// An anchored verify is the caller's own cross-check: a made-up anchor fails it, but the shared
	// chain state stays the last anchor-less result.
	if got := verify(map[string]string{"anchor": "3:" + strings.Repeat("0", 64)}).want(http.StatusOK).json(); got["state"] != "broken" {
		t.Fatalf("wrong anchor: %v", got)
	}
	if got := get(); !reflect.DeepEqual(got, v) {
		t.Fatalf("chain after anchored verifies %v, want %v", got, v)
	}

	var row int64
	e.pool.Exec(ctx, "ALTER TABLE audit_log DISABLE TRIGGER audit_log_append_only")
	if err := e.pool.QueryRow(ctx, `UPDATE audit_log SET data = '{"x": 1}' WHERE seq = 2 RETURNING id`).Scan(&row); err != nil {
		t.Fatal(err)
	}
	if got := verify(nil).want(http.StatusOK).json(); !reflect.DeepEqual(got["break"], map[string]any{"kind": "hash mismatch",
		"seq": float64(2), "rowId": float64(row)}) || get()["state"] != "broken" {
		t.Fatalf("edited row: %v", got)
	}

	// A table lock holds the first verify at its stored result while the second is refused.
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "LOCK TABLE audit_chain_state IN EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	first := make(chan resp)
	go func() { first <- verify(nil) }()
	for waiting := 0; waiting == 0; {
		if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
	}
	if r := verify(nil); r.Code != http.StatusConflict || r.code() != "busy" {
		t.Errorf("second verify: %d %s", r.Code, r.Body.String())
	}
	tx.Rollback(ctx)
	if r := <-first; r.Code != http.StatusOK {
		t.Errorf("first verify: %d %s", r.Code, r.Body.String())
	}
}

// TestAuditOwn covers R18 (Audit log row): a caller with audit.view at Own lists only the rows
// whose actor they are, whatever the filters ask for.
func TestAuditOwn(t *testing.T) {
	e := newEnv(t)
	if _, err := e.pool.Exec(ctx, `INSERT INTO roles (id, name) VALUES ('auditor', 'Auditor');
		INSERT INTO role_grants VALUES ('auditor', 'audit.view', 'own'); UPDATE rbac_state SET version = version + 1`); err != nil {
		t.Fatal(err)
	}
	own, other := e.user("dev.tan", global("auditor")), e.user("rm.lee", global("admin"))
	for _, ev := range []store.Event{
		{ActorID: own.ID, Action: "pipeline.create", TargetType: "pipeline", TargetID: "1"},
		{ActorID: other.ID, Action: "pipeline.create", TargetType: "pipeline", TargetID: "2"},
		{Action: "auth.rate_limited"},
		{ActorID: own.ID, Action: "run.queue", TargetType: "run", TargetID: "3"},
	} {
		if err := store.Audit(ctx, e.pool, ev); err != nil {
			t.Fatal(err)
		}
	}
	targets := func(u store.User, q string) []string {
		var out []string
		for _, it := range e.do(req{method: "GET", path: "/api/audit" + q, cookie: e.session(u)}).want(http.StatusOK).json()["items"].([]any) {
			out = append(out, it.(map[string]any)["targetId"].(string))
		}
		return out
	}
	for _, c := range []struct {
		u    store.User
		q    string
		want []string
	}{
		{own, "", []string{"3", "1"}},
		{own, "?actor=rm.lee", nil},
		{own, "?action=pipeline.create", []string{"1"}},
		{other, "?action=pipeline.create", []string{"2", "1"}},
	} {
		if got := targets(c.u, c.q); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s %q: got %v, want %v", c.u.Username, c.q, got, c.want)
		}
	}
}

// TestAuditOrigin: a row says where its request came from, whatever the action. Behind a trusted
// proxy that is the user's address; a peer that is not one cannot choose its own.
func TestAuditOrigin(t *testing.T) {
	e := newEnvWith(t, Options{TrustedProxies: []netip.Prefix{netip.MustParsePrefix("172.19.0.1/32")}})
	admin := e.user("ana", global("admin"))
	cookie := e.session(admin)
	last := func(action string) store.Event {
		t.Helper()
		es, err := store.ListAudit(ctx, e.pool, store.AuditFilter{Action: action, Limit: 1})
		if err != nil || len(es) != 1 {
			t.Fatalf("%s: %v %v", action, es, err)
		}
		return es[0]
	}
	long := strings.Repeat("x", 300)
	for i, c := range []struct{ peer, fwd, ua, address, forwarded, agent string }{
		{"172.19.0.1", "10.20.30.7, 203.0.113.9", "Browser/1", "203.0.113.9", "10.20.30.7, 203.0.113.9", "Browser/1"},
		{"172.19.0.1", "203.0.113.9", long, "203.0.113.9", "", long[:256]},
		{"198.51.100.4", "203.0.113.9", "", "198.51.100.4", "203.0.113.9", ""},
	} {
		h := map[string]string{"X-Forwarded-For": c.fwd, "User-Agent": c.ua}
		e.do(req{method: "POST", path: "/api/projects", body: map[string]string{"name": "p" + string(rune('a'+i))}, cookie: cookie, csrf: true, addr: c.peer, headers: h}).want(http.StatusCreated)
		e.do(req{method: "POST", path: "/api/auth/login", body: map[string]string{"username": "ana", "password": "wrong"}, csrf: true, addr: c.peer, headers: h}).want(http.StatusUnauthorized)
		for _, action := range []string{"project.create", "auth.login_failed"} {
			d := last(action).Data
			text := func(k string) string { s, _ := d[k].(string); return s }
			if text("address") != c.address || text("forwardedFor") != c.forwarded || text("userAgent") != c.agent {
				t.Errorf("%s from %s: %v", action, c.peer, d)
			}
		}
	}

	// The list filters by address and by what failed, and says how many of the rows did.
	for query, want := range map[string][2]float64{"address=203.0.113.9": {4, 2}, "address=203.0.113": {0, 0}, "q=198.51.100": {2, 1},
		"address=198.51.100.4&only=failed": {1, 1}, "address=203.0.113.9&only=changes": {0, 0}} {
		got := e.do(req{method: "GET", path: "/api/audit?page=1&" + query, cookie: cookie}).want(http.StatusOK).json()
		if got["total"] != want[0] || got["failed"] != want[1] {
			t.Errorf("%s: total %v failed %v, want %v", query, got["total"], got["failed"], want)
		}
		for _, it := range got["items"].([]any) {
			if r := it.(map[string]any); r["failed"] != (r["action"] == "auth.login_failed") {
				t.Errorf("%s: %v failed = %v", query, r["action"], r["failed"])
			}
		}
	}
	e.do(req{method: "GET", path: "/api/audit?only=all", cookie: cookie}).want(http.StatusBadRequest)
}

// TestAuditActorName: the list carries the display name, and the actor filter and the search find it.
func TestAuditActorName(t *testing.T) {
	e := newEnv(t)
	u := e.user("srk", global("admin"))
	if _, err := e.pool.Exec(ctx, "UPDATE users SET display_name = 'Ana Admin' WHERE id = $1", u.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.Audit(ctx, e.pool, store.Event{ActorID: u.ID, Action: "user.create", TargetType: "user", TargetID: "1"}); err != nil {
		t.Fatal(err)
	}
	cookie := e.session(u)
	for q, n := range map[string]int{"actor=ana+adm": 1, "actor=srk": 1, "q=admin+create": 1, "actor=nobody": 0} {
		items := e.do(req{method: "GET", path: "/api/audit?" + q, cookie: cookie}).want(http.StatusOK).json()["items"].([]any)
		if len(items) != n {
			t.Fatalf("%s: %v", q, items)
		}
		if n == 1 && (items[0].(map[string]any)["actorName"] != "Ana Admin" || items[0].(map[string]any)["actor"] != "srk") {
			t.Errorf("%s: %v", q, items[0])
		}
	}
}

// TestAuditChanges: an update keeps the old and the new value of each field that differs and of no
// other, never a secret's, and says how its caller signed in.
func TestAuditChanges(t *testing.T) {
	e := newEnv(t)
	admin := e.user("ana", global("admin"))
	cookie := e.session(admin)
	bob := e.user("bob")
	send := func(method, path string, body any) map[string]any {
		t.Helper()
		r := e.do(req{method: method, path: path, body: body, cookie: cookie, csrf: true})
		if r.Code >= 300 {
			t.Fatalf("%s %s: %d %s", method, path, r.Code, r.Body)
		}
		if r.Body.Len() == 0 {
			return nil
		}
		return r.json()
	}
	check := func(action, old, now string) {
		t.Helper()
		es := e.audits(action)
		if len(es) == 0 {
			t.Fatalf("%s: no row", action)
		}
		d := es[len(es)-1].Data
		a, _ := json.Marshal(d["old"])
		b, _ := json.Marshal(d["new"])
		if string(a) != old || string(b) != now {
			t.Errorf("%s: old %s new %s; want %s and %s", action, a, b, old, now)
		}
		if d["signedInWith"] != "password" {
			t.Errorf("%s: signedInWith %v", action, d["signedInWith"])
		}
	}

	send("PATCH", "/api/users/"+itoa(bob.ID), map[string]any{"displayName": "Bob B"})
	check("user.update", `{"displayName":"`+bob.DisplayName+`"}`, `{"displayName":"Bob B"}`)

	send("PUT", "/api/org/mcp", map[string]any{"enabled": true})
	send("PUT", "/api/org/mcp", map[string]any{"enabled": false})
	check("org.mcp_update", `{"enabled":true}`, `{"enabled":false}`)
	send("PUT", "/api/org/mcp", map[string]any{"enabled": false})
	check("org.mcp_update", `null`, `null`)

	send("POST", "/api/projects", map[string]any{"name": "shop"})
	type v = map[string]any
	g := send("POST", "/api/variable-groups", v{"project": "shop", "name": "g", "variables": v{
		"plain": v{"value": "one"}, "same": v{"value": "s"}, "key": v{"value": "hush-1", "isSecret": true},
		"kept": v{"value": "hush-2", "isSecret": true}, "hidden": v{"value": "was plain"}}})
	send("PATCH", fmt.Sprintf("/api/variable-groups/%v", g["id"]), v{"variables": v{
		"plain": v{"value": "two"}, "same": v{"value": "s"}, "key": v{"value": "hush-4", "isSecret": true},
		"kept": v{"isSecret": true}, "hidden": v{"value": "hush-3", "isSecret": true}}})
	check("variablegroup.update", `{"hidden":"***","key":"***","plain":"one"}`,
		`{"hidden":"*** (new value)","key":"*** (new value)","plain":"two"}`)

	smtp := v{"host": "mail.test", "port": 587, "tls": "starttls", "from": "ci@example.com", "username": "ci"}
	send("PUT", "/api/org/smtp", smtp)
	smtp["port"], smtp["password"] = 2525, "hush-5"
	send("PUT", "/api/org/smtp", smtp)
	check("org.smtp_update", `{"port":587}`, `{"port":2525}`)
	for _, days := range []int{30, 60} {
		send("PUT", "/api/retention/logs", v{"logRetentionDays": days})
	}
	check("retention.update", `{"logRetentionDays":30}`, `{"logRetentionDays":60}`)
	for _, theme := range []string{"dark", "light"} {
		send("PUT", "/api/me/preferences", v{"theme": theme})
	}
	check("user.preferences_update", `{"theme":"dark"}`, `{"theme":"light"}`)

	got := e.do(req{method: "GET", path: "/api/audit?page=1&only=changes&action=org.mcp", cookie: cookie}).want(http.StatusOK).json()
	if got["total"] != 1.0 { // MCP starts on, so only the second save is a change
		t.Errorf("only=changes: %v", got)
	}

	var leaked int
	if err := e.pool.QueryRow(ctx, "SELECT count(*) FROM audit_log WHERE data::text LIKE '%hush-%'").Scan(&leaked); err != nil || leaked != 0 {
		t.Errorf("%d rows hold a secret: %v", leaked, err)
	}

	e.do(req{method: "PUT", path: "/api/org/mcp", body: v{"enabled": true}, bearer: e.token(admin)}).want(http.StatusOK)
	es := e.audits("org.mcp_update")
	if d := es[len(es)-1].Data; d["signedInWith"] != "token" || d["apiTokenId"] == nil {
		t.Errorf("by token: %v", d)
	}
}
