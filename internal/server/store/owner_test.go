// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5/pgxpool"
)

// owned reports whether row id of table passes pred, an Owned*SQL predicate, for user, the way a
// list's WHERE clause applies it.
func owned(t *testing.T, pool *pgxpool.Pool, table string, id int64, pred func(alias, user string) string, user int64) bool {
	t.Helper()
	var ok bool
	if err := pool.QueryRow(ctx, fmt.Sprintf("SELECT EXISTS (SELECT FROM %s x WHERE x.id = $1 AND %s)", table, pred("x", "$2::bigint")),
		id, user).Scan(&ok); err != nil {
		t.Fatal(err)
	}
	return ok
}

// TestOwnership covers plan R18 and KTD4: each area's Go function and SQL predicate agree with
// the rule on rows owned by a, by b and by no one.
func TestOwnership(t *testing.T) {
	pool := storetest.New(t)
	a, b := mustUser(t, pool, "a").ID, mustUser(t, pool, "b").ID
	pl := oldPipeline(t, pool)
	owners := []*int64{&a, &b, nil}

	for _, c := range []struct {
		table, col string
		pred       func(alias, user string) string
		insert     string // one row with owner $1
	}{
		{"pipelines", "created_by_user_id", store.OwnedPipelineSQL, `INSERT INTO pipelines (project_id, name, repository_id,
			default_branch, yaml_path, status_name, created_by_user_id) SELECT project_id, n, repository_id, 'main', 'ci.yml', n, $1
			FROM pipelines, gen_random_uuid() n WHERE id = (SELECT min(id) FROM pipelines) RETURNING id`},
		{"environments", "created_by_user_id", store.OwnedEnvironmentSQL, `INSERT INTO environments (project_id, name, created_by_user_id)
			SELECT id, gen_random_uuid(), $1 FROM projects RETURNING id`},
		{"connections", "created_by_user_id", store.OwnedConnectionSQL, `INSERT INTO connections (project_id, name, kind, url,
			auth_enc, trigger_mode, poll_interval_seconds, report_status, created_by_user_id)
			SELECT id, gen_random_uuid(), 'generic-git', 'https://git.example', '', 'webhook', 60, false, $1 FROM projects RETURNING id`},
		{"variable_groups", "created_by_user_id", store.OwnedVariableGroupSQL, `INSERT INTO variable_groups (project_id, name, variables,
			created_by_user_id) SELECT id, gen_random_uuid(), '{}', $1 FROM projects RETURNING id`},
		{"secure_files", "uploaded_by_user_id", store.OwnedSecureFileSQL, `INSERT INTO secure_files (project_id, name, size, content,
			uploaded_by_user_id) SELECT id, gen_random_uuid(), 1, '\x01', $1 FROM projects RETURNING id`},
		{"registration_tokens", "created_by", store.OwnedRegTokenSQL, `INSERT INTO registration_tokens (name, token_hash,
			allowed_pools, expires_at, created_by) VALUES ('t', sha256(gen_random_uuid()::text::bytea), '{linux}', now() + interval '1 day', $1)
			RETURNING id`},
		{"audit_log", "actor_user_id", store.OwnedAuditSQL, `INSERT INTO audit_log (actor_user_id, action, target_type, target_id)
			VALUES ($1, 'x.test', 'x', '1') RETURNING id`},
	} {
		for _, o := range owners {
			id := insertID(t, pool, c.insert, o)
			var col *int64
			if err := pool.QueryRow(ctx, fmt.Sprintf("SELECT %s FROM %s WHERE id = $1", c.col, c.table), id).Scan(&col); err != nil {
				t.Fatal(err)
			}
			want := o == &a
			if got := store.Owns(col, a); got != want {
				t.Errorf("%s owned by %v: Owns = %v", c.table, o, got)
			}
			if got := owned(t, pool, c.table, id, c.pred, a); got != want {
				t.Errorf("%s owned by %v: SQL = %v", c.table, o, got)
			}
		}
	}

	for _, id := range []int64{a, b} {
		if got, sql, want := store.Owns(&id, a), owned(t, pool, "users", id, store.OwnedUserSQL, a), id == a; got != want || sql != want {
			t.Errorf("user %d: Owns = %v, SQL = %v", id, got, sql)
		}
	}

	// Runs: requested by the user, or of a pipeline the user created (plan AE2).
	creator := map[*int64]int64{}
	for _, o := range owners {
		creator[o] = insertID(t, pool, `INSERT INTO pipelines (project_id, name, repository_id, default_branch, yaml_path, status_name,
			created_by_user_id) SELECT project_id, n, repository_id, 'main', 'ci.yml', n, $1 FROM pipelines, gen_random_uuid() n
			WHERE id = $2 RETURNING id`, o, pl)
	}
	for _, c := range []struct {
		requester, pipelineBy *int64
		want                  bool
	}{{&a, &b, true}, {&b, &a, true}, {nil, &a, true}, {nil, nil, false}, {&b, &b, false}, {&b, nil, false}} {
		run := oldRun(t, pool, creator[c.pipelineBy], "1", "1", nil, nil)
		if _, err := pool.Exec(ctx, "UPDATE runs SET requested_by_user_id = $2 WHERE id = $1", run, c.requester); err != nil {
			t.Fatal(err)
		}
		var requester, pipelineBy *int64
		if err := pool.QueryRow(ctx, `SELECT r.requested_by_user_id, p.created_by_user_id FROM runs r JOIN pipelines p ON p.id = r.pipeline_id
			WHERE r.id = $1`, run).Scan(&requester, &pipelineBy); err != nil {
			t.Fatal(err)
		}
		if got := store.OwnsRun(requester, pipelineBy, a); got != c.want {
			t.Errorf("run requested by %v of a pipeline by %v: OwnsRun = %v", c.requester, c.pipelineBy, got)
		}
		if got := owned(t, pool, "runs", run, store.OwnedRunSQL, a); got != c.want {
			t.Errorf("run requested by %v of a pipeline by %v: SQL = %v", c.requester, c.pipelineBy, got)
		}
	}

	// Agents: registered by a token or robot the user created; an agent with no token has no owner.
	linux := insertID(t, pool, "INSERT INTO pools (name) VALUES ('linux') RETURNING id")
	for i, o := range append(owners, nil) {
		var token *int64
		if i < len(owners) {
			id := insertID(t, pool, `INSERT INTO registration_tokens (name, token_hash, allowed_pools, expires_at, created_by)
				VALUES ('t', sha256(gen_random_uuid()::text::bytea), '{linux}', now() + interval '1 day', $1) RETURNING id`, o)
			token = &id
		}
		agent := insertID(t, pool, `INSERT INTO agents (pool_id, name, secret_hash, enabled, registration_token_id)
			VALUES ($1, gen_random_uuid(), sha256(gen_random_uuid()::text::bytea), true, $2) RETURNING id`, linux, token)
		var by *int64
		if err := pool.QueryRow(ctx, `SELECT t.created_by FROM agents g LEFT JOIN registration_tokens t ON t.id = g.registration_token_id
			WHERE g.id = $1`, agent).Scan(&by); err != nil {
			t.Fatal(err)
		}
		want := o == &a
		if got := store.Owns(by, a); got != want {
			t.Errorf("agent of a token by %v: Owns = %v", o, got)
		}
		if got := owned(t, pool, "agents", agent, store.OwnedAgentSQL, a); got != want {
			t.Errorf("agent of a token by %v: SQL = %v", o, got)
		}
	}
}

// TestVisibilityWhere: Own in web and All in platform keep web rows the user owns and every
// platform row; other projects follow the global scope.
func TestVisibilityWhere(t *testing.T) {
	pool := storetest.New(t)
	a, b := mustUser(t, pool, "a").ID, mustUser(t, pool, "b").ID
	ids := map[string]int64{}
	for _, project := range []string{"web", "platform", "other"} {
		for name, owner := range map[string]int64{"a": a, "b": b} {
			e := mustEnvironment(t, pool, project, name)
			if _, err := pool.Exec(ctx, "UPDATE environments SET created_by_user_id = $2 WHERE id = $1", e.ID, owner); err != nil {
				t.Fatal(err)
			}
			ids[project+"/"+name] = e.ID
		}
	}
	for global, want := range map[string][]string{
		"none": {"platform/a", "platform/b", "web/a"},
		"own":  {"other/a", "platform/a", "platform/b", "web/a"},
		"all":  {"other/a", "other/b", "platform/a", "platform/b", "web/a"},
	} {
		v := store.Visibility{Global: global, Projects: map[string]string{"web": "own", "platform": "all"}, User: a}
		where, args := v.Where("p.name", "e", store.OwnedEnvironmentSQL, 1)
		rows, err := pool.Query(ctx, "SELECT p.name || '/' || e.name FROM environments e JOIN projects p ON p.id = e.project_id WHERE "+where, args...)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			got = append(got, s)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("global %s: %v, want %v", global, got, want)
		}
	}
}
