// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

func TestAuditRedacts(t *testing.T) {
	pool := storetest.New(t)
	u := mustUser(t, pool, "admin")
	err := store.Audit(ctx, pool, store.Event{ActorID: u.ID, Action: "user.create", TargetType: "user", TargetID: "7",
		Data: map[string]any{
			"username": "dev.tan",
			"password": "hunter2hunter2",
			"nested":   map[string]any{"token": "mzt_x", "keep": 1},
			"list":     []any{map[string]any{"secret": "s", "name": "n"}},
			"agent":    map[string]any{"registrationToken": "mz_x", "agentSecret": "mzs_x", "jobToken": "mzj_x"},
			"connection": map[string]any{"name": "repos", "webhookSecret": "whs",
				"auth": map[string]any{"username": "ci", "password": "pw"}},
		}})
	if err != nil {
		t.Fatal(err)
	}
	es, err := store.ListAudit(ctx, pool, store.AuditFilter{Limit: 10})
	if err != nil || len(es) != 1 {
		t.Fatalf("ListAudit = %v, %v", es, err)
	}
	want := map[string]any{
		"username": "dev.tan",
		"password": "***",
		"nested":   map[string]any{"token": "***", "keep": float64(1)},
		"list":     []any{map[string]any{"secret": "***", "name": "n"}},
		"agent":    map[string]any{"registrationToken": "***", "agentSecret": "***", "jobToken": "***"},
		// The whole auth object goes, not only its secret fields: the user name is not shown either.
		"connection": map[string]any{"name": "repos", "webhookSecret": "***", "auth": "***"},
	}
	if e := es[0]; !reflect.DeepEqual(e.Data, want) || e.Actor != "admin" || e.ActorID != u.ID {
		t.Fatalf("stored %+v", e)
	}

	// A system action has no actor, and nil data is stored as an empty object.
	if err := store.Audit(ctx, pool, store.Event{Action: "auth.rate_limited"}); err != nil {
		t.Fatal(err)
	}
	es, _ = store.ListAudit(ctx, pool, store.AuditFilter{Action: "auth.rate_limited", Limit: 10})
	if len(es) != 1 || es[0].ActorID != 0 || es[0].Actor != "" || len(es[0].Data) != 0 || es[0].Data == nil {
		t.Fatalf("system row %+v", es)
	}
}

// TestAuditFilterContains: the filter matches a case-insensitive substring of actor, action, target
// type and target id (rebrand), and the LIKE metacharacters in a value match literally.
func TestAuditFilterContains(t *testing.T) {
	pool := storetest.New(t)
	alice := mustUser(t, pool, "alice.wong")
	bob := mustUser(t, pool, "bob.lee")
	for _, e := range []store.Event{
		{ActorID: alice.ID, Action: "role.update", TargetType: "role", TargetID: "admin"},
		{ActorID: bob.ID, Action: "user.create", TargetType: "user", TargetID: "42"},
		{ActorID: alice.ID, Action: "auth.login", TargetType: "user", TargetID: "7"},
	} {
		if err := store.Audit(ctx, pool, e); err != nil {
			t.Fatal(err)
		}
	}
	count := func(f store.AuditFilter) int {
		f.Limit = 50
		es, err := store.ListAudit(ctx, pool, f)
		if err != nil {
			t.Fatal(err)
		}
		return len(es)
	}
	for _, c := range []struct {
		what string
		f    store.AuditFilter
		want int
	}{
		{"action substring", store.AuditFilter{Action: "rol"}, 1},
		{"action case-insensitive", store.AuditFilter{Action: "USER"}, 1},
		{"actor substring", store.AuditFilter{Actor: "wong"}, 2},
		{"targetType substring", store.AuditFilter{TargetType: "ser"}, 2},
		{"targetId substring", store.AuditFilter{TargetID: "4"}, 1},
		{"no filter", store.AuditFilter{}, 3},
		{"percent is literal", store.AuditFilter{Action: "%"}, 0},
		{"underscore is literal", store.AuditFilter{TargetID: "_"}, 0},
	} {
		if n := count(c.f); n != c.want {
			t.Errorf("%s: %d rows, want %d", c.what, n, c.want)
		}
	}
}

// TestAuditLogGuard covers U1 (R40, R44): the database refuses every change to an audit row except
// the sealer's one write of all three chain fields on an unsealed row.
func TestAuditLogGuard(t *testing.T) {
	pool := storetest.New(t)
	for range 2 {
		if err := store.Audit(ctx, pool, store.Event{Action: "user.create", TargetType: "user", TargetID: "1"}); err != nil {
			t.Fatal(err)
		}
	}
	var first, second int64
	if err := pool.QueryRow(ctx, "SELECT min(id), max(id) FROM audit_log").Scan(&first, &second); err != nil {
		t.Fatal(err)
	}
	const refused, unchained = "audit log rows cannot be changed", "audit_log_chain_check"
	seal := "UPDATE audit_log SET seq = 1, prev_hash = sha256(''::bytea), hash = sha256('a'::bytea) WHERE id = $1"
	for _, c := range []struct {
		sql, want string
		id        int64
	}{
		{"UPDATE audit_log SET data = '{\"x\": 1}' WHERE id = $1", refused, first},
		{"UPDATE audit_log SET seq = 1, prev_hash = sha256(''::bytea), hash = sha256('a'::bytea), action = 'x' WHERE id = $1", refused, first},
		{"UPDATE audit_log SET seq = 1 WHERE id = $1", unchained, first},
		{seal, "", first},
		{"UPDATE audit_log SET seq = 2, hash = sha256('b'::bytea) WHERE id = $1", refused, first},
		{"UPDATE audit_log SET data = '{\"x\": 1}' WHERE id = $1", refused, first},
		{"DELETE FROM audit_log WHERE id = $1", refused, first},
		{"DELETE FROM audit_log WHERE id = $1", refused, second},
		{"TRUNCATE audit_log", refused, 0},
	} {
		args := []any{c.id}
		if c.id == 0 {
			args = nil
		}
		_, err := pool.Exec(ctx, c.sql, args...)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s on %d: %v, want %q", c.sql, c.id, err, c.want)
		}
	}
	var rows, sealed int
	if err := pool.QueryRow(ctx, "SELECT count(*), count(seq) FROM audit_log").Scan(&rows, &sealed); err != nil || rows != 2 || sealed != 1 {
		t.Fatalf("%d rows, %d sealed, %v; want 2, 1", rows, sealed, err)
	}
}

func TestListAuditFilters(t *testing.T) {
	pool := storetest.New(t)
	a, b := mustUser(t, pool, "a"), mustUser(t, pool, "b")
	// Audit rows cannot be updated (R44), so the old row is written two days back.
	if _, err := pool.Exec(ctx, `INSERT INTO audit_log (at, actor_user_id, action, target_type, target_id)
		VALUES (now() - interval '2 days', $1, 'user.create', 'user', '1')`, a.ID); err != nil {
		t.Fatal(err)
	}
	for _, e := range []store.Event{
		{ActorID: a.ID, Action: "user.update", TargetType: "user", TargetID: "2"},
		{ActorID: b.ID, Action: "user.create", TargetType: "user", TargetID: "2"},
		{ActorID: b.ID, Action: "project.create", TargetType: "project", TargetID: "2"},
	} {
		if err := store.Audit(ctx, pool, e); err != nil {
			t.Fatal(err)
		}
	}

	ids := func(f store.AuditFilter) []string {
		f.Limit = 10
		es, err := store.ListAudit(ctx, pool, f)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range es {
			out = append(out, e.Action+"/"+e.TargetID)
		}
		return out
	}
	for name, c := range map[string]struct {
		f    store.AuditFilter
		want []string
	}{
		"all newest first": {store.AuditFilter{}, []string{"project.create/2", "user.create/2", "user.update/2", "user.create/1"}},
		"actor any case":   {store.AuditFilter{Actor: "B"}, []string{"project.create/2", "user.create/2"}},
		"action and actor": {store.AuditFilter{Actor: "a", Action: "user.create"}, []string{"user.create/1"}},
		"target":           {store.AuditFilter{TargetType: "user", TargetID: "2"}, []string{"user.create/2", "user.update/2"}},
		"since":            {store.AuditFilter{Since: time.Now().Add(-time.Hour)}, []string{"project.create/2", "user.create/2", "user.update/2"}},
		"until":            {store.AuditFilter{Until: time.Now().Add(-time.Hour)}, []string{"user.create/1"}},
		"unknown actor":    {store.AuditFilter{Actor: "nobody"}, nil},
		"owner":            {store.AuditFilter{Owner: a.ID}, []string{"user.update/2", "user.create/1"}},
		"owner and actor":  {store.AuditFilter{Owner: a.ID, Actor: "b"}, nil},
		"search one word":  {store.AuditFilter{Query: "project"}, []string{"project.create/2"}},
		"search two words": {store.AuditFilter{Query: "user create"}, []string{"user.create/2", "user.create/1"}},
	} {
		if got := ids(c.f); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", name, got, c.want)
		}
	}

	page, _ := store.ListAudit(ctx, pool, store.AuditFilter{Limit: 2})
	next, _ := store.ListAudit(ctx, pool, store.AuditFilter{Limit: 2, Before: page[1].ID})
	if len(next) != 2 || next[0].Action != "user.update" {
		t.Fatalf("second page = %+v", next)
	}

	// Numbered paging: Offset, the capped count and the stability anchor.
	total, capped, err := store.CountAudit(ctx, pool, store.AuditFilter{})
	if err != nil || total != 4 || capped {
		t.Fatalf("CountAudit = %d, %v, %v", total, capped, err)
	}
	p2, _ := store.ListAudit(ctx, pool, store.AuditFilter{Limit: 2, Offset: 2})
	if len(p2) != 2 || p2[0].Action != "user.update" {
		t.Fatalf("offset page = %+v", p2)
	}
	if n, _, _ := store.CountAudit(ctx, pool, store.AuditFilter{Query: "user create"}); n != 2 {
		t.Fatalf("CountAudit search = %d, want 2", n)
	}
	if max, err := store.AuditMaxID(ctx, pool, store.AuditFilter{}); err != nil || max != page[0].ID {
		t.Fatalf("AuditMaxID = %d, %v, want %d", max, err, page[0].ID)
	}
}
