// SPDX-License-Identifier: Apache-2.0

//go:build integration

package cli

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"log/slog"
	"net/http"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/auditchain"
	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/scheduler"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/batikair/pipelines/internal/server/watchdog"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const seedFlag = "--i-understand-this-is-demo-data"

// seedEnv is a migrated database with the admin that bootstrap-admin made, and the settings
// seed-demo reads; the demo server it stands for runs on this machine.
func seedEnv(t *testing.T) (map[string]string, *pgxpool.Pool) {
	t.Helper()
	env := map[string]string{"CI_DATABASE_URL": storetest.Database(t, true), "CI_MASTER_KEY": masterKey, "CI_PUBLIC_URL": "http://localhost:8080"}
	pool := connect(t, env["CI_DATABASE_URL"])
	if _, err := bootstrap(ctx, pool, "admin", false); err != nil {
		t.Fatal(err)
	}
	return env, pool
}

// seeded runs seed-demo once on a new database and returns it, with the password it printed.
func seeded(t *testing.T) (env map[string]string, pool *pgxpool.Pool, password string) {
	t.Helper()
	env, pool = seedEnv(t)
	code, out, errs := run(t, env, "seed-demo", seedFlag)
	if code != 0 || !strings.HasPrefix(out, "seeded the demo data: ") {
		t.Fatalf("seed-demo: code %d, stdout %q, stderr %q", code, out, errs)
	}
	_, password, ok := strings.Cut(strings.TrimSpace(out), "shown once: ")
	if !ok || password == "" {
		t.Fatalf("no generated password in %q", out)
	}
	return env, pool, password
}

// stateOf is every row of the tables a scheduler or watchdog pass may write, as JSON.
func stateOf(t *testing.T, db *pgxpool.Pool) string {
	t.Helper()
	var all []string
	for _, q := range []string{
		"SELECT id, status, result, waiting_reason, started_at, finished_at, cancel_requested_at, reconcile_failures, status_stale FROM runs",
		"SELECT id, status, result, waiting_reason, waiting_environment_id, started_at, finished_at FROM run_stages",
		"SELECT id, status, result, deadline_at, issues, started_at, finished_at FROM run_jobs",
		"SELECT id, status, result, agent_id, timeout_at, cancel_requested_at, requeues, finished_at, issues FROM dispatches",
		"SELECT id, enabled, online, offline_at, last_heartbeat_at FROM agents",
		"SELECT id, status FROM approvals",
		"SELECT environment_id, run_id FROM environment_locks",
		"SELECT id FROM git_status_outbox",
		"SELECT count(*) FROM audit_log",
	} {
		var js string
		if err := db.QueryRow(ctx, "SELECT coalesce(jsonb_agg(to_jsonb(x)), '[]')::text FROM ("+q+" ORDER BY 1) x").Scan(&js); err != nil {
			t.Fatal(err)
		}
		all = append(all, js)
	}
	return strings.Join(all, "\n")
}

// TestSeedDemoLeavesSeededStatesAlone covers R27: one scheduler pass and one watchdog pass over a
// seeded database change no run, stage, job, dispatch, approval or agent. It was written first,
// since it defines what a seeded run must look like to the live server.
func TestSeedDemoLeavesSeededStatesAlone(t *testing.T) {
	_, pool, _ := seeded(t)
	before := stateOf(t, pool)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := scheduler.New(pool, log, scheduler.Options{})
	ids, err := store.ActiveRunIDs(ctx, pool)
	if err != nil || len(ids) < 3 {
		t.Fatalf("active runs %v: %v", ids, err)
	}
	for _, id := range ids {
		if err := s.Reconcile(ctx, id); err != nil {
			t.Fatalf("reconcile run %d: %v", id, err)
		}
	}
	if err := watchdog.New(pool, log, watchdog.Options{Timeout: 720 * time.Hour}).Pass(ctx); err != nil {
		t.Fatal(err)
	}
	// A new watchdog is in grace; this is the step it runs once grace is over.
	if _, err := store.MarkStaleOffline(ctx, pool, 720*time.Hour); err != nil {
		t.Fatal(err)
	}
	if after := stateOf(t, pool); after != before {
		t.Fatalf("a pass changed the seeded states:\nbefore %s\nafter  %s", before, after)
	}
}

// foreignFixture adds a project, with a pipeline and a run when withRun is set, that is not demo data.
func foreignFixture(t *testing.T, db *pgxpool.Pool, withRun bool) {
	foreignProject(t, db, "platform", withRun)
}

// foreignProject is foreignFixture for a project of the given name.
func foreignProject(t *testing.T, db *pgxpool.Pool, name string, withRun bool) {
	t.Helper()
	p0, err := store.CreateProject(ctx, db, name)
	if err != nil {
		t.Fatal(err)
	}
	// What the API writes when a user creates a project: the row has no demo flag.
	if err := store.Audit(ctx, db, store.Event{Action: "project.create", TargetType: "project", TargetID: strconv.FormatInt(p0.ID, 10),
		Data: map[string]any{"name": name}}); err != nil {
		t.Fatal(err)
	}
	if !withRun {
		return
	}
	c, err := store.CreateConnection(ctx, db, store.Connection{Project: name, Name: "repos", Kind: "generic-git", URL: "https://git.example",
		Auth: []byte("sealed"), TriggerMode: "webhook", PollIntervalSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	r, err := store.UpsertRepository(ctx, db, c.ID, "platform/app")
	if err != nil {
		t.Fatal(err)
	}
	p, err := store.CreatePipeline(ctx, db, store.NewPipeline{Project: name, Name: "app", RepositoryID: r.ID, DefaultBranch: "main",
		YAMLPath: "pipeline.yml", StatusName: "app"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.InTx(ctx, db, func(tx pgx.Tx) error {
		_, err := store.CreateRun(ctx, tx, store.NewRun{PipelineID: p.ID, BuildNumber: "1", Name: "1", Reason: "Manual",
			SourceBranch: "refs/heads/main", SourceSHA: strings.Repeat("a", 40)})
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// counts is how many rows the tables seed-demo writes hold, so a refusal can be shown to write nothing.
func counts(t *testing.T, db *pgxpool.Pool) string {
	t.Helper()
	var out []string
	for _, tbl := range []string{"projects", "users", "roles", "pools", "agents", "registration_tokens", "connections", "pipelines", "pipeline_folders",
		"runs", "run_stages", "run_jobs", "dispatches", "approvals", "environments", "variable_groups", "secure_files", "audit_log"} {
		var n int
		if err := db.QueryRow(ctx, "SELECT count(*) FROM "+tbl).Scan(&n); err != nil {
			t.Fatal(err)
		}
		out = append(out, tbl+"="+strconv.Itoa(n))
	}
	return strings.Join(out, " ")
}

// TestSeedDemoGuards covers AE14: each guard alone stops the command with status 2 and no write.
func TestSeedDemoGuards(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(*testing.T, *pgxpool.Pool)
		env   map[string]string
		args  []string
		code  int
		want  string
	}{
		{"no flag", nil, nil, nil, 2, seedFlag},
		{"unknown flag", nil, nil, []string{"--yes"}, 2, "usage: agenthall-server"},
		{"no admin", func(t *testing.T, db *pgxpool.Pool) {
			if _, err := db.Exec(ctx, "DELETE FROM user_roles; DELETE FROM users"); err != nil {
				t.Fatal(err)
			}
		}, nil, []string{seedFlag}, 2, "no enabled global Admin"},
		{"a project that is not demo data", func(t *testing.T, db *pgxpool.Pool) { foreignFixture(t, db, false) }, nil, []string{seedFlag}, 2, "not demo data"},
		{"a run in a project that is not demo data", func(t *testing.T, db *pgxpool.Pool) { foreignFixture(t, db, true) }, nil, []string{seedFlag}, 2, "not demo data"},
		{"a Demo- project a user made, with a pipeline", func(t *testing.T, db *pgxpool.Pool) { foreignProject(t, db, "Demo-Mine", true) }, nil, []string{seedFlag}, 2, "not demo data"},
		{"a remote public URL", nil, map[string]string{"CI_PUBLIC_URL": "https://example.com"}, []string{seedFlag}, 2, "loopback"},
	} {
		t.Run(c.name, func(t *testing.T) {
			env, pool := seedEnv(t)
			for k, v := range c.env {
				env[k] = v
			}
			if c.setup != nil {
				c.setup(t, pool)
			}
			before := counts(t, pool)
			code, out, errs := run(t, env, append([]string{"seed-demo"}, c.args...)...)
			if code != c.code || out != "" || !strings.Contains(errs, c.want) {
				t.Fatalf("code %d, stdout %q, stderr %q, want status %d naming %q", code, out, errs, c.code, c.want)
			}
			if after := counts(t, pool); after != before {
				t.Fatalf("a refused run wrote:\nbefore %s\nafter  %s", before, after)
			}
		})
	}
	// A database whose guards hold runs, with the public URL unset or on this machine.
	for _, public := range []string{"", "http://localhost:8080"} {
		env, _ := seedEnv(t)
		env["CI_PUBLIC_URL"] = public
		if code, out, errs := run(t, env, "seed-demo", seedFlag); code != 0 || !strings.HasPrefix(out, "seeded the demo data") {
			t.Errorf("CI_PUBLIC_URL %q: code %d, stdout %q, stderr %q", public, code, out, errs)
		}
	}
}

// TestSeedDemoTwice covers R27 and AE15: the second run says "already seeded" and changes nothing,
// the demo password is the one given, and no existing user's password is touched.
func TestSeedDemoTwice(t *testing.T) {
	env, pool := seedEnv(t)
	env["CI_DEMO_PASSWORD"] = "demo-password-from-the-environment"
	code, out, errs := run(t, env, "seed-demo", seedFlag)
	if code != 0 || strings.Contains(out, env["CI_DEMO_PASSWORD"]) || !strings.HasPrefix(out, "seeded the demo data: ") {
		t.Fatalf("first run: code %d, stdout %q, stderr %q", code, out, errs)
	}
	u, err := store.UserByName(ctx, pool, "demo.admin")
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := auth.CheckPassword(ctx, u.PasswordHash, env["CI_DEMO_PASSWORD"]); !ok || u.MustChangePassword || u.Roles[0].Role != "admin" {
		t.Fatalf("demo.admin %+v, password ok %v", u, ok)
	}
	before := counts(t, pool)
	env["CI_DEMO_PASSWORD"] = "another-password-that-must-not-apply"
	if code, out, errs := run(t, env, "seed-demo", seedFlag); code != 0 || out != "already seeded\n" {
		t.Fatalf("second run: code %d, stdout %q, stderr %q", code, out, errs)
	}
	if after := counts(t, pool); after != before {
		t.Fatalf("the second run wrote:\nbefore %s\nafter  %s", before, after)
	}
	if u2, _ := store.UserByName(ctx, pool, "demo.admin"); u2.PasswordHash != u.PasswordHash {
		t.Fatal("the second run changed a demo password")
	}
}

// TestSeedDemoAuditVerifies covers R28: once the sealer has chained the seeded rows, audit verify passes.
func TestSeedDemoAuditVerifies(t *testing.T) {
	env, pool, _ := seeded(t)
	sealer := auditchain.NewSealer(pool, slog.New(slog.NewTextHandler(io.Discard, nil)), auditchain.Options{})
	for {
		n, err := sealer.Pass(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
	}
	code, out, errs := run(t, env, "audit", "verify")
	if code != 0 || !strings.HasPrefix(out, "verified: ") || !strings.Contains(out, "unsealed: 0 rows") {
		t.Fatalf("audit verify: code %d, stdout %q, stderr %q", code, out, errs)
	}
}

// TestSeedDemoListRoutes covers R26: signed in as demo.admin, every list behind a sidebar item has
// rows, runs and agents show every state, and the expiring token renews.
func TestSeedDemoListRoutes(t *testing.T) {
	env, pool, _ := seeded(t)
	env["CI_LISTEN"], env["CI_S3_BUCKET"] = "127.0.0.1:0", "ci-artifacts"
	s := startServe(t, env)
	demo, err := store.UserByName(ctx, pool, "demo.admin")
	if err != nil {
		t.Fatal(err)
	}
	value, hash := auth.NewToken()
	if _, err := store.CreateToken(ctx, pool, demo.ID, "seed test", hash, 1); err != nil {
		t.Fatal(err)
	}
	e := &gitE2E{t: t, s: s, db: pool, token: value}
	list := func(path string) []map[string]any {
		t.Helper()
		var page struct{ Items []map[string]any }
		if code := e.call("GET", path, nil, &page); code != http.StatusOK || len(page.Items) == 0 {
			t.Fatalf("GET %s: %d with %d items", path, code, len(page.Items))
		}
		return page.Items
	}
	for _, path := range []string{"/api/projects", "/api/pools", "/api/agents", "/api/regtokens", "/api/robots", "/api/users", "/api/roles",
		"/api/connections", "/api/projects/Demo-Shop/pipelines", "/api/projects/Demo-Platform/pipelines", "/api/projects/Demo-Shop/folders",
		"/api/approvals", "/api/environments", "/api/variable-groups", "/api/secure-files", "/api/audit"} {
		list(path)
	}
	seen := func(items []map[string]any, keys ...string) []string {
		var out []string
		for _, it := range items {
			var parts []string
			for _, k := range keys {
				if v, ok := it[k]; ok && v != nil && v != "" {
					parts = append(parts, fmt.Sprint(v))
				}
			}
			out = append(out, strings.Join(parts, "/"))
		}
		return out
	}
	runs := append(seen(list("/api/runs?project=Demo-Shop&limit=200"), "status", "result", "waitingReason"),
		seen(list("/api/runs?project=Demo-Platform&limit=200"), "status", "result", "waitingReason")...)
	for _, want := range []string{"queued/fork", "running", "running/approval", "completed/Succeeded", "completed/Failed", "completed/Canceled"} {
		if !slices.Contains(runs, want) {
			t.Errorf("no run in state %q among %v", want, runs)
		}
	}
	agents := seen(list("/api/agents"), "status")
	for _, want := range []string{"idle", "busy", "offline", "disabled"} {
		if !slices.Contains(agents, want) {
			t.Errorf("no agent in state %q among %v", want, agents)
		}
	}
	for _, status := range []string{"pending", "approved", "rejected"} {
		list("/api/approvals?status=" + status)
	}
	byName := map[string]map[string]any{}
	for _, tk := range list("/api/regtokens") {
		byName[tk["name"].(string)] = tk
	}
	if tk := byName["Demo single use"]; tk["uses"] != tk["maxUses"] {
		t.Errorf("the used-up token reads %v of %v uses", tk["uses"], tk["maxUses"])
	}
	if byName["Demo retired"]["revokedAt"] == nil {
		t.Error("the retired token is not revoked")
	}
	if exp, _ := time.Parse(time.RFC3339, byName["Demo old rollout"]["expiresAt"].(string)); !exp.Before(time.Now()) {
		t.Errorf("the old rollout token expires %v", exp)
	}
	if code := e.call("POST", fmt.Sprintf("/api/regtokens/%v/renew", byName["Demo staging rollout"]["id"]), map[string]int{"days": 30}, nil); code != http.StatusOK {
		t.Errorf("renewing the expiring token: %d", code)
	}
}

// TestServeDoesNotImportDemoSeed checks that serve.go, and so the server, cannot reach the seed.
func TestServeDoesNotImportDemoSeed(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "serve.go", nil, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"list", "-deps", "-f", "{{.ImportPath}}"}
	for _, im := range f.Imports {
		path, _ := strconv.Unquote(im.Path.Value)
		if strings.Contains(path, "demoseed") {
			t.Fatalf("serve.go imports %s", path)
		}
		if strings.HasPrefix(path, "github.com/batikair/pipelines/") {
			args = append(args, path)
		}
	}
	out, err := exec.Command("go", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	if strings.Contains(string(out), "demoseed") {
		t.Fatalf("serve.go reaches demoseed through its imports:\n%s", out)
	}
	if !strings.Contains(string(out), "github.com/batikair/pipelines/internal/server/store") {
		t.Fatalf("the import list looks empty:\n%s", out)
	}
}

// TestOnlySeedDemoFileReachesDemoSeed covers every file serve can call, not serve.go alone: in
// package cli only seeddemo.go imports demoseed, and the only other mention of seedDemo in
// non-test code is the one dispatch call in cli.go.
func TestOnlySeedDemoFileReachesDemoSeed(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) < 5 {
		t.Fatalf("files %v: %v", files, err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, im := range f.Imports {
			if strings.Contains(im.Path.Value, "demoseed") && name != "seeddemo.go" {
				t.Errorf("%s imports %s; only seeddemo.go may", name, im.Path.Value)
			}
		}
		uses := 0
		ast.Inspect(f, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && id.Name == "seedDemo" {
				uses++
			}
			return true
		})
		if want := map[string]int{"seeddemo.go": 1, "cli.go": 1}[name]; uses != want {
			t.Errorf("%s mentions seedDemo %d times, want %d", name, uses, want)
		}
	}
}

func TestUsageNamesSeedDemo(t *testing.T) {
	if _, _, errs := run(t, nil); !strings.Contains(errs, "seed-demo "+seedFlag) {
		t.Fatalf("usage does not document seed-demo:\n%s", errs)
	}
}
