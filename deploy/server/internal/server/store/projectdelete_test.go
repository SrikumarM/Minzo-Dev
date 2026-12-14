// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

// seedProject fills project with one of every child a project can hold and returns the ids the
// caller checks: its pipeline and its environment. The pipeline gets no run, so the counts stay
// readable; the API test covers runs and their rows.
func seedProject(t *testing.T, pool *pgxpool.Pool, project string, user int64) (pipeline, env int64) {
	t.Helper()
	if _, err := store.CreateProject(ctx, pool, project); err != nil {
		t.Fatal(err)
	}
	conn, err := store.CreateConnection(ctx, pool, store.Connection{Project: project, Name: "repos", Kind: "github", URL: "https://github.com", Auth: []byte{0},
		TriggerMode: "poll", PollIntervalSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	repo, err := store.UpsertRepository(ctx, pool, conn.ID, "team/app")
	if err != nil {
		t.Fatal(err)
	}
	err = store.InTx(ctx, pool, func(tx pgx.Tx) error {
		for _, path := range []string{"Web", "Web/Frontend"} { // nested: the delete takes the child too
			if _, err := store.CreateFolder(ctx, tx, project, path, 0); err != nil {
				return err
			}
		}
		p, err := store.CreatePipeline(ctx, tx, store.NewPipeline{Project: project, Name: "app", RepositoryID: repo.ID,
			DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: project + "-app", Folder: "Web/Frontend"})
		pipeline = p.ID
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	e, err := store.CreateEnvironment(ctx, pool, project, "production")
	if err != nil {
		t.Fatal(err)
	}
	env = e.ID
	if _, err := store.CreateVariableGroup(ctx, pool, store.VariableGroup{Project: project, Name: "shared",
		Variables: map[string]store.GroupVariable{"k": {}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateSecureFile(ctx, pool, store.SecureFile{Project: project, Name: "cert.pem", Size: 3,
		Content: []byte("abc")}, user); err != nil {
		t.Fatal(err)
	}
	ch, err := store.CreateChannel(ctx, pool, store.NotificationChannel{Project: project, Name: "team", Kind: "webhook",
		URLEnc: []byte{1}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	exec(`INSERT INTO notification_subscriptions (channel_id, pipeline_id, events) VALUES ($1, $2, '{run.failed}')`, ch.ID, pipeline)
	exec(`INSERT INTO environment_checks (environment_id, ordinal, kind, config) VALUES ($1, 1, 'approval', '{}')`, env)
	exec(`INSERT INTO retention_policies (project_id, keep_days, updated_by_user_id)
		SELECT id, 30, $2 FROM projects WHERE name = $1`, project, user)
	return pipeline, env
}

// TestProjectUseOf: the preview counts every kind of child, names the agents that lose a
// deployment target, the users left with no role at all and the libraries that lose their git
// sync, and counts the SSO group mappings naming the project — all of it for this project only.
func TestProjectUseOf(t *testing.T) {
	pool := storetest.New(t)
	admin, err := store.CreateUser(ctx, pool, "admin", "", "", "x", false)
	if err != nil {
		t.Fatal(err)
	}
	seedProject(t, pool, "shop", admin.ID)
	seedProject(t, pool, "payments", admin.ID) // the sibling: nothing below may count it
	id, err := store.ProjectID(ctx, pool, "shop")
	if err != nil {
		t.Fatal(err)
	}

	// An agent of a global pool with a resource in the project's environment: the delete detaches it.
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	p, err := store.CreatePool(ctx, pool, "linux", "", false)
	if err != nil {
		t.Fatal(err)
	}
	var agent int64
	if err := pool.QueryRow(ctx, `INSERT INTO agents (pool_id, name, enabled, secret_hash) VALUES ($1, 'web-01', true, '\x00'::bytea) RETURNING id`,
		p.ID).Scan(&agent); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO environment_resources (environment_id, agent_id, name)
		SELECT e.id, $2, 'web-01' FROM environments e WHERE e.project_id = $1`, id, agent)
	// And a pool resource (ADR 0067), which the preview names by its pool.
	db, err := store.CreatePool(ctx, pool, "db", "", false)
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO environment_resources (environment_id, pool_id, name)
		SELECT e.id, $2, 'db' FROM environments e WHERE e.project_id = $1`, id, db.ID)

	// Two users with a role here: only the one with no other role loses all access.
	only, err := store.CreateUser(ctx, pool, "c.tan", "", "", "x", false)
	if err != nil {
		t.Fatal(err)
	}
	also, err := store.CreateUser(ctx, pool, "d.lee", "", "", "x", false)
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO user_roles (user_id, role_id, project_id) VALUES ($1, 'user', $3), ($2, 'user', $3)`, only.ID, also.ID, id)
	exec(`INSERT INTO user_roles (user_id, role_id, project_id) SELECT $1, 'user', id FROM projects WHERE name = 'payments'`, also.ID)
	// A global role is a user_roles row with no project, so it must count as another role too.
	exec(`INSERT INTO user_roles (user_id, role_id, project_id) VALUES ($1, 'viewer', NULL)`, admin.ID)
	exec(`INSERT INTO user_roles (user_id, role_id, project_id) VALUES ($1, 'user', $2)`, admin.ID, id)

	// A global library applied to the project, and one syncing from a connection of it.
	err = store.InTx(ctx, pool, func(tx pgx.Tx) error {
		if _, err := store.CreateTemplateLibrary(ctx, tx, store.TemplateLibrary{Name: "applied", Projects: []string{"shop"}}); err != nil {
			return err
		}
		l, err := store.CreateTemplateLibrary(ctx, tx, store.TemplateLibrary{Name: "synced", AllProjects: true})
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE template_libraries SET sync_connection_id =
			(SELECT id FROM connections WHERE project_id = $2) WHERE id = $1`, l.ID, id)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO oidc_providers (name, issuer, client_id, client_secret, group_claim, group_roles)
		VALUES ('idp', 'https://idp', 'c', '\x00', 'groups', $1::jsonb)`, `[{"group":"g1","role":"user","project":"SHOP"},
			{"group":"g2","role":"user","project":"payments"},{"group":"g3","role":"admin","project":""}]`)

	u, err := store.ProjectUseOf(ctx, pool, id, "shop")
	if err != nil {
		t.Fatal(err)
	}
	if u.Pipelines != 1 || u.Environments != 1 || u.Connections != 1 || u.VariableGroups != 1 || u.SecureFiles != 1 ||
		u.Folders != 2 || u.Channels != 1 || u.Libraries != 1 || u.RoleUsers != 3 {
		t.Errorf("counts %+v", u)
	}
	if u.Runs != 0 || u.ActiveRuns != 0 || u.DownstreamActive != 0 || u.Finishing != 0 || u.Blocked() {
		t.Errorf("runs %+v", u)
	}
	// SHOP in another case is this project: names are unique ignoring case.
	if u.SSOMappings != 1 {
		t.Errorf("ssoMappings %d, want 1", u.SSOMappings)
	}
	if fmt.Sprint(u.OnlyHereUsers) != "[c.tan]" {
		t.Errorf("onlyHereUsers %v, want [c.tan]", u.OnlyHereUsers)
	}
	if fmt.Sprint(u.SyncConnections) != "[synced]" {
		t.Errorf("syncConnections %v, want [synced]", u.SyncConnections)
	}
	if fmt.Sprint(u.Resources) != "[{production web-01  web-01} {production  db db}]" {
		t.Errorf("resources %v", u.Resources)
	}
	if !u.InUse() {
		t.Error("a project holding all that is not in use")
	}
	empty, err := store.CreateProject(ctx, pool, "fresh")
	if err != nil {
		t.Fatal(err)
	}
	if u, err := store.ProjectUseOf(ctx, pool, empty.ID, "fresh"); err != nil || u.InUse() || u.Blocked() {
		t.Errorf("a fresh project: %+v, %v", u, err)
	}
}

// TestDeleteProject: the delete empties a project of one of everything, strips the SSO mappings
// naming it without case, and leaves the sibling project, the detached agent and a personal
// notification channel in place.
func TestDeleteProject(t *testing.T) {
	pool := storetest.New(t)
	admin, err := store.CreateUser(ctx, pool, "admin", "", "", "x", false)
	if err != nil {
		t.Fatal(err)
	}
	seedProject(t, pool, "shop", admin.ID)
	seedProject(t, pool, "payments", admin.ID)
	id, err := store.ProjectID(ctx, pool, "shop")
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	p, err := store.CreatePool(ctx, pool, "linux", "", false)
	if err != nil {
		t.Fatal(err)
	}
	var agent int64
	if err := pool.QueryRow(ctx, `INSERT INTO agents (pool_id, name, enabled, secret_hash) VALUES ($1, 'web-01', true, '\x00'::bytea) RETURNING id`,
		p.ID).Scan(&agent); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO environment_resources (environment_id, agent_id, name)
		SELECT e.id, $2, 'web-01' FROM environments e WHERE e.project_id = $1`, id, agent)
	exec(`INSERT INTO user_roles (user_id, role_id, project_id) VALUES ($1, 'user', $2)`, admin.ID, id)
	// A personal channel has no project and must survive.
	if _, err := store.CreateChannel(ctx, pool, store.NotificationChannel{Name: "mine", Kind: "webhook", URLEnc: []byte{1},
		Enabled: true, UserID: &admin.ID}); err != nil {
		t.Fatal(err)
	}
	// Two registration tokens with environment targets: one naming both projects, in either case,
	// and one naming only the deleted project. Only the deleted project's targets leave, so a
	// project later created with the same name does not inherit them. A token emptied of targets
	// stays live: an empty list joins no environment (resolveEnvironment's case 0), so it grants
	// nothing, unlike a token emptied of pools, which DeletePool revokes.
	exec(`INSERT INTO registration_tokens (name, token_hash, allowed_pools, allowed_environments, expires_at, created_by)
		VALUES ('rollout', '\x01'::bytea, '{linux}', '{SHOP/production,payments/production}', now() + interval '1 day', $1),
			('shop-only', '\x02'::bytea, '{linux}', '{shop/production}', now() + interval '1 day', $1)`, admin.ID)
	err = store.InTx(ctx, pool, func(tx pgx.Tx) error {
		l, err := store.CreateTemplateLibrary(ctx, tx, store.TemplateLibrary{Name: "synced", Projects: []string{"shop", "payments"}})
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE template_libraries SET sync_connection_id =
			(SELECT id FROM connections WHERE project_id = $2) WHERE id = $1`, l.ID, id)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO oidc_providers (name, issuer, client_id, client_secret, group_claim, group_roles)
		VALUES ('idp', 'https://idp', 'c', '\x00', 'groups', $1::jsonb)`, `[{"group":"g1","role":"user","project":"SHOP"},
			{"group":"g2","role":"user","project":"payments"}]`)

	err = store.InTx(ctx, pool, func(tx pgx.Tx) error {
		name, err := store.LockProject(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := store.LockProjectRuns(ctx, tx, id); err != nil {
			return err
		}
		return store.DeleteProject(ctx, tx, id, name)
	})
	if err != nil {
		t.Fatalf("delete: %v", err)
	}

	count := func(sql string, args ...any) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return n
	}
	// Nothing of the project is left, per table, and every count of the sibling is still 1.
	for _, table := range []string{"projects", "pipelines", "pipeline_folders", "connections", "repositories", "environments",
		"environment_checks", "environment_resources", "variable_groups", "secure_files", "notification_channels", "user_roles",
		"retention_policies", "template_library_projects"} {
		var sql string
		switch table {
		case "projects":
			sql = "SELECT count(*) FROM projects WHERE id = $1"
		case "repositories":
			sql = "SELECT count(*) FROM repositories r JOIN connections c ON c.id = r.connection_id WHERE c.project_id = $1"
		case "environment_checks", "environment_resources":
			sql = "SELECT count(*) FROM " + table + " WHERE environment_id IN (SELECT id FROM environments WHERE project_id = $1)"
		default:
			sql = "SELECT count(*) FROM " + table + " WHERE project_id = $1"
		}
		if n := count(sql, id); n != 0 {
			t.Errorf("%d rows of %s remain", n, table)
		}
	}
	sibling, err := store.ProjectID(ctx, pool, "payments")
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"pipelines", "connections", "environments", "variable_groups", "secure_files",
		"notification_channels", "retention_policies", "template_library_projects"} {
		if n := count("SELECT count(*) FROM "+table+" WHERE project_id = $1", sibling); n != 1 {
			t.Errorf("%s of the sibling project: %d rows, want 1", table, n)
		}
	}
	if n := count("SELECT count(*) FROM agents WHERE id = $1", agent); n != 1 {
		t.Error("the agent went with the project's environment resource")
	}
	if n := count("SELECT count(*) FROM notification_channels WHERE user_id = $1", admin.ID); n != 1 {
		t.Error("the personal notification channel was deleted")
	}
	if n := count("SELECT count(*) FROM template_libraries WHERE sync_connection_id IS NULL AND name = 'synced'"); n != 1 {
		t.Error("the library did not lose its sync connection")
	}
	for name, want := range map[string]string{"rollout": "[payments/production]", "shop-only": "[]"} {
		var targets []string
		if err := pool.QueryRow(ctx, `SELECT allowed_environments FROM registration_tokens
			WHERE name = $1 AND revoked_at IS NULL`, name).Scan(&targets); err != nil {
			t.Fatalf("token %s: %v", name, err)
		}
		if fmt.Sprint(targets) != want {
			t.Errorf("token %s has environment targets %v, want %s", name, targets, want)
		}
	}
	var mappings []store.GroupRole
	var raw []byte
	if err := pool.QueryRow(ctx, "SELECT group_roles FROM oidc_providers WHERE name = 'idp'").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &mappings); err != nil {
		t.Fatal(err)
	}
	if len(mappings) != 1 || mappings[0].Project != "payments" {
		t.Errorf("group_roles %v: the SHOP mapping was not stripped, or payments was", mappings)
	}
}
