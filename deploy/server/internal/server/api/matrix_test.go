// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/gitprovider"
	"minzo.dev/minzo/internal/server/objects"
	"minzo.dev/minzo/internal/server/objects/objectstest"
	"minzo.dev/minzo/internal/server/plugins"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// matrixCallers are the callers every route is tried with, in the order of a row's want string.
var matrixCallers = []struct {
	name  string
	roles []store.Assignment
}{
	{"m.admin", []store.Assignment{{Role: "admin"}}},
	{"m.release", []store.Assignment{{Role: "release_manager"}}},
	{"m.developer", []store.Assignment{{Role: "developer"}}},
	{"m.viewer", []store.Assignment{{Role: "viewer"}}},
	{"m.none", nil},
	// Admin only in an unrelated project: refused on every global route, and on any route that
	// forgets to check the project of the object it acts on.
	{"m.otheradmin", []store.Assignment{{Role: "admin", Project: "other"}}},
	// The M14b built-in roles (plan KTD5). m.own owns no fixture, so its Own grants hide each item.
	{"m.user", []store.Assignment{{Role: "user"}}},
	{"m.own", []store.Assignment{{Role: "own"}}},
}

// matrixRow is one route. want has one letter per caller: y for a 2xx answer, n for 403, h for
// 404 (hidden: the object is in a project the caller cannot read), v for 400 (past the gates, the
// body refused: the restore, whose 2xx would replace the test database). An anonymous call gets 401,
// except on a public route, where it gets the 2xx.
type matrixRow struct {
	method, pattern string
	want            string
	// prep returns the path and body of one call by u, creating what the call needs.
	prep func(f *fixtures, u store.User) (path string, body any)
}

type fixtures struct {
	e        *env
	g        *gitEnv
	target   store.User
	n        int
	pwHash   string
	env      int64  // environment matrix/production
	regToken string // registers agents in pool matrix and matrix/production
	pipeline store.Pipeline
}

func (f *fixtures) next() string { f.n++; return fmt.Sprint(f.n) }

// pluginID is the id of the example plugin task (examples/plugins/webhook-notify).
const pluginID = "7f3c2a64-8c0e-4b8a-9d38-5b8f0d1c2e11"

// pluginTask imports a fresh version of the example plugin task and returns it.
func (f *fixtures) pluginTask() string {
	if _, ok := f.e.s.opts.Objects.(objects.Bytes); !ok {
		f.e.s.opts.Tasks, f.e.s.opts.Objects = catalog(f.e.t), objectstest.S3(f.e.t)
	}
	v := "7.0." + f.next()
	if _, err := plugins.Import(ctx, f.e.pool, f.e.s.opts.Objects, f.e.s.opts.Tasks, []byte(pluginBundle(f.e.t, v).data), 0); err != nil {
		f.e.t.Fatal(err)
	}
	return v
}

// emptyProject creates a project with nothing in it and returns its id.
func (f *fixtures) emptyProject() int64 {
	p, err := store.CreateProject(ctx, f.e.pool, "del"+f.next())
	if err != nil {
		f.e.t.Fatal(err)
	}
	return p.ID
}

// extraPipeline creates another pipeline of project matrix on app's repository, with no creator,
// and returns its id.
func (f *fixtures) extraPipeline() int64 {
	name := "x" + f.next()
	p, err := store.CreatePipeline(ctx, f.e.pool, store.NewPipeline{Project: "matrix", Name: name, RepositoryID: f.app().RepositoryID,
		DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: name})
	if err != nil {
		f.e.t.Fatal(err)
	}
	return p.ID
}

// agent registers a new agent in pool matrix with a resource in environment matrix/production,
// which no matrix caller holds a project role in, and returns the agent and environment ids.
func (f *fixtures) agent() (agent, environment int64) {
	e := f.e
	if f.env == 0 {
		store.CreatePool(ctx, e.pool, "matrix", "", false)
		store.CreateProject(ctx, e.pool, "matrix")
		env, err := store.CreateEnvironment(ctx, e.pool, "matrix", "production")
		if err != nil {
			e.t.Fatal(err)
		}
		f.env = env.ID
		f.regToken = e.regToken(store.RegToken{Name: "matrix", AllowedPools: []string{"matrix"}, AllowedEnvironments: []string{"matrix/production"}})
	}
	var out protocol.RegisterResponse
	r := e.register(f.regToken, "agent-"+f.next(), "matrix", protocol.EnvironmentRequest{Name: "matrix/production"})
	json.Unmarshal(r.want(http.StatusOK).Body.Bytes(), &out)
	return out.AgentID, f.env
}

// environmentIDs returns the ids of every environment of project matrix, which a reorder must
// name in full. It is read at call time because the POST /api/environments rows add to them as
// the matrix runs.
func (f *fixtures) environmentIDs() []int64 {
	f.agent() // creates project matrix and its environment
	ids, err := store.EnvironmentIDs(ctx, f.e.pool, "matrix")
	if err != nil {
		f.e.t.Fatal(err)
	}
	return ids
}

// resource returns a new resource of environment matrix/production and the environment's path.
func (f *fixtures) resource() string {
	agent, env := f.agent()
	var id int64
	f.e.pool.QueryRow(ctx, "SELECT id FROM environment_resources WHERE agent_id = $1", agent).Scan(&id)
	return "/api/environments/" + itoa(env) + "/resources/" + itoa(id)
}

// poolResource adds a new pool with one agent to environment matrix/production as a pool resource
// and returns the resource's path. Each call has a pool of its own, so the shared
// pool matrix stays out of the fork rule.
func (f *fixtures) poolResource() string {
	_, env := f.agent()
	name := "pool" + f.next()
	p, err := store.CreatePool(ctx, f.e.pool, name, "", false)
	if err != nil {
		f.e.t.Fatal(err)
	}
	f.e.agent(f.e.regToken(store.RegToken{Name: name, AllowedPools: []string{name}}), "agent-"+f.next(), name)
	var r store.Resource
	if err := store.InTx(ctx, f.e.pool, func(tx pgx.Tx) (err error) {
		r, err = store.AddPoolResource(ctx, tx, env, p.ID)
		return err
	}); err != nil {
		f.e.t.Fatal(err)
	}
	return "/api/environments/" + itoa(env) + "/resources/" + itoa(r.ID)
}

// connection creates generic-git connection name to the test git host in project matrix.
func (f *fixtures) connection(name string) store.Connection {
	f.agent() // creates project matrix
	c, err := store.CreateConnection(ctx, f.e.pool, store.Connection{Project: "matrix", Name: name, Kind: gitprovider.GenericGit,
		URL: f.g.host.URL, Auth: gitprovider.SealAuth(f.g.sealer, gitprovider.Auth{}), TriggerMode: "webhook", PollIntervalSeconds: 60})
	if err != nil {
		f.e.t.Fatal(err)
	}
	return c
}

// group creates an empty variable group of project matrix and returns its id.
func (f *fixtures) group() int64 {
	f.agent() // creates project matrix
	g, err := store.CreateVariableGroup(ctx, f.e.pool, store.VariableGroup{Project: "matrix", Name: "g" + f.next(),
		Variables: map[string]store.GroupVariable{}})
	if err != nil {
		f.e.t.Fatal(err)
	}
	return g.ID
}

// file creates a secure file of project matrix, uploaded by m.target, and returns its path.
func (f *fixtures) file() string {
	f.agent() // creates project matrix
	sf, err := store.CreateSecureFile(ctx, f.e.pool, store.SecureFile{Project: "matrix", Name: "f" + f.next(), Content: []byte{1}}, f.target.ID)
	if err != nil {
		f.e.t.Fatal(err)
	}
	return "/api/secure-files/" + itoa(sf.ID)
}

// app returns pipeline app of project matrix, on team/app of connection repos, created once.
func (f *fixtures) app() store.Pipeline {
	if f.pipeline.ID == 0 {
		c := f.connection("repos")
		f.g.host.Repo(f.e.t, "team/app").Commit("main", "init", map[string]string{"pipeline.yml": minimalPipeline})
		r, err := store.UpsertRepository(ctx, f.e.pool, c.ID, "team/app")
		if err != nil {
			f.e.t.Fatal(err)
		}
		if f.pipeline, err = store.CreatePipeline(ctx, f.e.pool, store.NewPipeline{Project: "matrix", Name: "app", RepositoryID: r.ID,
			DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: "app"}); err != nil {
			f.e.t.Fatal(err)
		}
	}
	return f.pipeline
}

// run returns a new run of pipeline app with pull request pr (nil: none), started when start.
func (f *fixtures) run(pr any, start bool) int64 {
	return createRun(f.e.t, f.e.pool, f.app().ID, pr, start).ID
}

// approval returns a new pending approval of environment matrix/production that Admins and
// Release Managers may decide.
func (f *fixtures) approval() int64 {
	_, env := f.agent()
	id, _ := pendingApproval(f.e.t, f.e.pool, f.app().ID, env, "environment", `{"approverRoles": ["admin", "release_manager"]}`,
		time.Now().Add(time.Hour))
	return id
}

func static(path string, body any) func(*fixtures, store.User) (string, any) {
	return func(*fixtures, store.User) (string, any) { return path, body }
}

func matrixRows() []matrixRow {
	return slices.Concat([]matrixRow{
		{"POST", "/api/auth/login", "yyyyyyyy", static("/api/auth/login", map[string]string{"username": "m.login", "password": password("m.login")})},
		{"POST", "/api/auth/logout", "yyyyyyyy", static("/api/auth/logout", nil)},
		{"GET", "/api/me", "yyyyyyyy", static("/api/me", nil)},
		{"POST", "/api/me/password", "yyyyyyyy", func(f *fixtures, u store.User) (string, any) {
			store.InTx(ctx, f.e.pool, func(tx pgx.Tx) error { return store.SetPassword(ctx, tx, u.ID, f.pwHash, false) })
			return "/api/me/password", map[string]string{"currentPassword": "matrix-password-1", "newPassword": "matrix-password-2"}
		}},
		{"GET", "/api/me/preferences", "yyyyyyyy", static("/api/me/preferences", nil)},
		{"PUT", "/api/me/preferences", "yyyyyyyy", static("/api/me/preferences", map[string]string{"theme": "dark"})},
		{"GET", "/api/me/tokens", "yyyyyyyy", static("/api/me/tokens", nil)},
		{"POST", "/api/me/tokens", "yyyyyyyy", static("/api/me/tokens", map[string]string{"name": "matrix"})},
		{"DELETE", "/api/me/tokens/{id}", "yyyyyyyy", func(f *fixtures, u store.User) (string, any) {
			_, h := auth.NewToken()
			t, _ := store.CreateToken(ctx, f.e.pool, u.ID, "matrix", h, 1)
			return "/api/me/tokens/" + itoa(t.ID), nil
		}},
		// The first-run setup routes are 404 for everyone here: the fixtures include an enabled
		// global Admin, which is what shuts them (ADR 0062).
		{"GET", "/api/setup", "hhhhhhhh", static("/api/setup", nil)},
		{"POST", "/api/setup/verify", "hhhhhhhh", static("/api/setup/verify", map[string]string{"token": "mzt_no"})},
		{"POST", "/api/setup", "hhhhhhhh", static("/api/setup", map[string]string{"token": "mzt_no", "username": "m.setup", "password": "password-of-m.setup"})},
		{"GET", "/api/permissions", "yyyyyyyy", static("/api/permissions", nil)},
		{"GET", "/api/roles", "yyyyyyyy", static("/api/roles", nil)},
		{"GET", "/api/projects", "yyyyyyyy", static("/api/projects", nil)},
		{"POST", "/api/projects", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/projects", map[string]string{"name": "p" + f.next()}
		}},
		{"GET", "/api/projects/{id}/delete-preview", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/projects/" + itoa(f.emptyProject()) + "/delete-preview", nil
		}},
		// An empty project, so projects.delete alone is enough: the per-child permissions are only
		// asked for what the project holds (TestProjectDelete covers those).
		{"DELETE", "/api/projects/{id}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/projects/" + itoa(f.emptyProject()), nil
		}},
		{"GET", "/api/users", "yyyynnyn", static("/api/users", nil)},
		{"POST", "/api/users", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/users", map[string]string{"username": "made" + f.next()}
		}},
		{"GET", "/api/users/{id}", "yyyynnyn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/users/" + itoa(f.target.ID), nil
		}},
		{"PATCH", "/api/users/{id}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/users/" + itoa(f.target.ID), map[string]string{"displayName": "T" + f.next()}
		}},
		{"DELETE", "/api/users/{id}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			name := "gone" + f.next() // a delete consumes its user, so every call gets its own
			return "/api/users/" + itoa(f.e.user(name).ID), map[string]string{"confirm": name}
		}},
		{"POST", "/api/users/{id}/password-reset", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/users/" + itoa(f.target.ID) + "/password-reset", nil
		}},
		{"GET", "/api/users/{id}/tokens", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/users/" + itoa(f.target.ID) + "/tokens", nil
		}},
		{"DELETE", "/api/users/{id}/tokens/{tokenId}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			_, h := auth.NewToken()
			t, _ := store.CreateToken(ctx, f.e.pool, f.target.ID, "matrix", h, 1)
			return "/api/users/" + itoa(f.target.ID) + "/tokens/" + itoa(t.ID), nil
		}},
		{"GET", "/api/audit", "yyyynnyn", static("/api/audit", nil)},
		// Load needs audit.view at All and backups.view: admin alone. A bad key is 400 past the gates.
		{"GET", "/api/audit/exports", "ynnnnnnn", static("/api/audit/exports", nil)},
		{"POST", "/api/audit/exports/{id}/load", "vnnnnnnn", static("/api/audit/exports/1/load", map[string]string{"privateKey": "not a key"})},
		{"POST", "/api/audit/exports/upload", "vnnnnnnn", static("/api/audit/exports/upload", map[string]string{"not": "multipart"})},
		{"GET", "/api/regtokens", "ynnnnnnn", static("/api/regtokens", nil)},
		{"POST", "/api/regtokens", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			f.agent() // creates pool matrix
			return "/api/regtokens", map[string]any{"name": "matrix", "allowedPools": []string{"matrix"}, "expiresAt": time.Now().Add(time.Hour)}
		}},
		{"POST", "/api/regtokens/{id}/revoke", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			_, h := auth.NewRegToken()
			t, _ := store.CreateRegToken(ctx, f.e.pool, store.RegToken{Name: "matrix", AllowedPools: []string{"matrix"},
				AllowedEnvironments: []string{}, ExpiresAt: time.Now().Add(time.Hour)}, h)
			return "/api/regtokens/" + itoa(t.ID) + "/revoke", nil
		}},
		{"DELETE", "/api/regtokens/{id}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			_, h := auth.NewRegToken()
			t, _ := store.CreateRegToken(ctx, f.e.pool, store.RegToken{Name: "matrix", AllowedPools: []string{"matrix"},
				AllowedEnvironments: []string{}, ExpiresAt: time.Now().Add(time.Hour)}, h)
			_ = store.RevokeRegToken(ctx, f.e.pool, t.ID)
			return "/api/regtokens/" + itoa(t.ID), nil
		}},
		{"POST", "/api/regtokens/{id}/renew", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			_, h := auth.NewRegToken()
			t, _ := store.CreateRegToken(ctx, f.e.pool, store.RegToken{Name: "matrix", AllowedPools: []string{"matrix"},
				AllowedEnvironments: []string{}, ExpiresAt: time.Now().Add(time.Hour)}, h)
			return "/api/regtokens/" + itoa(t.ID) + "/renew", map[string]int{"days": 30}
		}},
		{"GET", "/api/pools", "yyyynnyn", static("/api/pools", nil)},
		{"POST", "/api/pools", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/pools", map[string]string{"name": "pool" + f.next()}
		}},
		{"PATCH", "/api/pools/{id}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			p, _ := store.CreatePool(ctx, f.e.pool, "pool"+f.next(), "", false)
			return "/api/pools/" + itoa(p.ID), map[string]bool{"allowPlainJobs": true}
		}},
		{"GET", "/api/pools/{id}/delete-preview", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			p, _ := store.CreatePool(ctx, f.e.pool, "pool"+f.next(), "", false)
			return "/api/pools/" + itoa(p.ID) + "/delete-preview", nil
		}},
		{"DELETE", "/api/pools/{id}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			p, _ := store.CreatePool(ctx, f.e.pool, "pool"+f.next(), "", false)
			return "/api/pools/" + itoa(p.ID), nil
		}},
		{"GET", "/api/agents", "yyyynnyn", static("/api/agents", nil)},
		{"GET", "/api/agent-packages", "yyyynnyn", static("/api/agent-packages", nil)},
		{"GET", "/api/agent-versions", "yyyynnyn", static("/api/agent-versions", nil)},
		{"POST", "/api/agent-versions/{name}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			if f.e.s.opts.Objects == nil {
				f.e.s.opts.Objects = objectstest.New(f.e.t)
			}
			// A fresh version per call, because a stored file is never replaced.
			return "/api/agent-versions/minzo-client-linux-amd64-1.0." + f.next(), elf
		}},
		{"DELETE", "/api/agent-versions/{version}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			// A version of its own per call: the admin's call deletes the one it is given.
			v := "9.9." + f.next()
			store.InTx(ctx, f.e.pool, func(tx pgx.Tx) error {
				return store.InsertAgentVersionFile(ctx, tx, store.AgentVersionFile{Version: v,
					Name: "minzo-client-linux-amd64", OS: "linux", Arch: "amd64", Kind: "binary",
					ObjectKey: "agent-versions/" + v + "/k/minzo-client-linux-amd64", Size: 1, SHA256: "aa"}, 0)
			})
			return "/api/agent-versions/" + v, nil
		}},
		{"PUT", "/api/agent-versions/default", "ynnnnnnn", static("/api/agent-versions/default", map[string]string{"version": ""})},
		{"DELETE", "/api/agent-versions/{version}/{name}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			// A version of its own per call, with one file: the admin's call deletes that file.
			v := "8.8." + f.next()
			name := "minzo-client-linux-amd64"
			store.InTx(ctx, f.e.pool, func(tx pgx.Tx) error {
				return store.InsertAgentVersionFile(ctx, tx, store.AgentVersionFile{Version: v,
					Name: name, OS: "linux", Arch: "amd64", Kind: "binary",
					ObjectKey: "agent-versions/" + v + "/k/" + name, Size: 1, SHA256: "aa"}, 0)
			})
			return "/api/agent-versions/" + v + "/" + name, nil
		}},
		{"GET", "/api/agents/{id}/jobs", "yyyynnyn", func(f *fixtures, _ store.User) (string, any) {
			id, _ := f.agent()
			return "/api/agents/" + itoa(id) + "/jobs", nil
		}},
		{"GET", "/api/pools/{id}/jobs", "yyyynnyn", func(f *fixtures, _ store.User) (string, any) {
			f.agent()
			return "/api/pools/" + itoa(f.e.poolID("matrix")) + "/jobs", nil
		}},
		{"GET", "/api/tasks", "yyyynnyy", func(f *fixtures, _ store.User) (string, any) {
			f.e.s.opts.Tasks = catalog(f.e.t)
			return "/api/tasks", nil
		}},
		{"POST", "/api/tasks/import", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			if _, ok := f.e.s.opts.Objects.(objects.Bytes); !ok {
				f.e.s.opts.Tasks, f.e.s.opts.Objects = catalog(f.e.t), objectstest.S3(f.e.t)
			}
			return "/api/tasks/import", pluginBundle(f.e.t, "1.0."+f.next())
		}},
		{"DELETE", "/api/tasks/{id}/versions/{version}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/tasks/" + pluginID + "/versions/" + f.pluginTask(), nil
		}},
		{"DELETE", "/api/tasks/{id}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			f.pluginTask()
			return "/api/tasks/" + pluginID, nil
		}},
		{"PATCH", "/api/agents/{id}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			id, _ := f.agent()
			return "/api/agents/" + itoa(id), map[string]any{"enabled": false}
		}},
		{"POST", "/api/agents/{id}/update", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			publishAgentRelease(f.e, "1.0.0")
			id, _ := f.agent()
			return "/api/agents/" + itoa(id) + "/update", nil
		}},
		{"POST", "/api/pools/{id}/agents/update", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			publishAgentRelease(f.e, "1.0.0")
			f.agent()
			return "/api/pools/" + itoa(f.e.poolID("matrix")) + "/agents/update", nil
		}},
		{"DELETE", "/api/agents/{id}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			id, _ := f.agent()
			return "/api/agents/" + itoa(id), nil
		}},
		{"GET", "/api/environments", "yyyynyyn", static("/api/environments", nil)},
		{"POST", "/api/environments", "ynnnnhnn", func(f *fixtures, _ store.User) (string, any) {
			f.agent() // creates project matrix
			return "/api/environments", map[string]string{"project": "matrix", "name": "e" + f.next()}
		}},
		{"PATCH", "/api/environments/{id}", "ynnnnhnn", func(f *fixtures, _ store.User) (string, any) {
			_, env := f.agent()
			return "/api/environments/" + itoa(env), map[string]any{"production": true}
		}},
		{"DELETE", "/api/environments/{id}", "ynnnnhnn", func(f *fixtures, _ store.User) (string, any) {
			f.agent() // creates project matrix
			env, _ := store.CreateEnvironment(ctx, f.e.pool, "matrix", "del"+f.next())
			return "/api/environments/" + itoa(env.ID), nil
		}},
		{"PUT", "/api/projects/{p}/environments/order", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/projects/matrix/environments/order", map[string]any{"ids": f.environmentIDs()}
		}},
		{"GET", "/api/environments/{id}/checks", "yyyynhyn", func(f *fixtures, _ store.User) (string, any) {
			_, env := f.agent()
			return "/api/environments/" + itoa(env) + "/checks", nil
		}},
		{"POST", "/api/environments/{id}/checks", "ynnnnhnn", func(f *fixtures, _ store.User) (string, any) {
			_, env := f.agent()
			return "/api/environments/" + itoa(env) + "/checks", []any{}
		}},
		{"GET", "/api/environments/{id}/resources", "yyyynhyn", func(f *fixtures, _ store.User) (string, any) {
			_, env := f.agent()
			return "/api/environments/" + itoa(env) + "/resources", nil
		}},
		{"PATCH", "/api/environments/{id}/resources/{resourceId}", "ynnnnhnn", func(f *fixtures, _ store.User) (string, any) {
			return f.resource(), map[string]any{"tags": []string{"matrix"}}
		}},
		{"DELETE", "/api/environments/{id}/resources/{resourceId}", "ynnnnhnn", func(f *fixtures, _ store.User) (string, any) {
			return f.resource(), nil
		}},
		{"POST", "/api/environments/{id}/resources", "ynnnnhnn", func(f *fixtures, _ store.User) (string, any) {
			_, env := f.agent()
			p, _ := store.CreatePool(ctx, f.e.pool, "pool"+f.next(), "", false)
			return "/api/environments/" + itoa(env) + "/resources", map[string]any{"poolId": p.ID}
		}},
		{"GET", "/api/environments/{id}/resources/{resourceId}/agents", "yyyynhyn", func(f *fixtures, _ store.User) (string, any) {
			return f.poolResource() + "/agents", nil
		}},
		{"GET", "/api/connections", "yyyynyyn", static("/api/connections", nil)},
		{"POST", "/api/connections", "ynnnnhnn", func(f *fixtures, _ store.User) (string, any) {
			f.agent() // creates project matrix
			return "/api/connections", map[string]string{"project": "matrix", "name": "c" + f.next(), "kind": "generic-git", "url": "https://git.example"}
		}},
		{"POST", "/api/connections/test", "ynnnnhnn", func(f *fixtures, _ store.User) (string, any) {
			f.agent() // creates project matrix
			return "/api/connections/test", map[string]any{"project": "matrix", "kind": "generic-git", "url": "https://git.example"}
		}},
		{"PATCH", "/api/connections/{id}", "ynnnnhnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/connections/" + itoa(f.connection("c"+f.next()).ID), map[string]any{"pollIntervalSeconds": 60}
		}},
		{"DELETE", "/api/connections/{id}", "ynnnnhnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/connections/" + itoa(f.connection("c"+f.next()).ID), nil
		}},
		{"GET", "/api/variable-groups", "yyyynyyn", static("/api/variable-groups", nil)},
		{"POST", "/api/variable-groups", "ynnnnhnn", func(f *fixtures, _ store.User) (string, any) {
			f.agent() // creates project matrix
			return "/api/variable-groups", map[string]any{"project": "matrix", "name": "g" + f.next(), "variables": map[string]any{}}
		}},
		{"PATCH", "/api/variable-groups/{id}", "ynnnnhnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/variable-groups/" + itoa(f.group()), map[string]any{"variables": map[string]any{}}
		}},
		{"DELETE", "/api/variable-groups/{id}", "ynnnnhnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/variable-groups/" + itoa(f.group()), nil
		}},
		{"GET", "/api/secure-files", "yyyynyyn", static("/api/secure-files", nil)},
		{"POST", "/api/secure-files", "ynnnnhnn", func(f *fixtures, _ store.User) (string, any) {
			f.agent() // creates project matrix
			return "/api/secure-files", newForm("matrix", "f"+f.next(), []byte("x"))
		}},
		{"DELETE", "/api/secure-files/{id}", "ynnnnhnn", func(f *fixtures, _ store.User) (string, any) {
			return f.file(), nil
		}},
		{"GET", "/api/secure-files/{id}", "yyyynhyn", func(f *fixtures, _ store.User) (string, any) {
			return f.file(), nil
		}},
		{"PATCH", "/api/secure-files/{id}", "ynnnnhnn", func(f *fixtures, _ store.User) (string, any) {
			return f.file(), map[string]any{"properties": map[string]string{"owner": "ops"}}
		}},
		{"POST", "/api/secure-files/{id}/content", "ynnnnhnn", func(f *fixtures, _ store.User) (string, any) {
			return f.file() + "/content", newForm("", "", []byte("y"))
		}},
		{"PUT", "/api/secure-files/{id}/pipelines", "ynnnnhnn", func(f *fixtures, _ store.User) (string, any) {
			return f.file() + "/pipelines", map[string]any{"allPipelines": true}
		}},
		{"GET", "/api/secure-files/{id}/checks", "yyyynhyn", func(f *fixtures, _ store.User) (string, any) {
			return f.file() + "/checks", nil
		}},
		{"POST", "/api/secure-files/{id}/checks", "ynnnnhnn", func(f *fixtures, _ store.User) (string, any) {
			return f.file() + "/checks", []any{}
		}},
		{"GET", "/api/projects/{p}/pipelines", "yyyynnyy", func(f *fixtures, _ store.User) (string, any) {
			f.app()
			return "/api/projects/matrix/pipelines", nil
		}},
		{"POST", "/api/projects/{p}/pipelines", "ynynnnyh", func(f *fixtures, _ store.User) (string, any) {
			f.app()
			return "/api/projects/matrix/pipelines", map[string]string{"name": "p" + f.next(), "connection": "repos", "repo": "team/app",
				"defaultBranch": "main", "yamlPath": "pipeline.yml"}
		}},
		{"GET", "/api/projects/{p}/folders", "yyyynnyy", func(f *fixtures, _ store.User) (string, any) {
			f.agent() // creates project matrix
			return "/api/projects/matrix/folders", nil
		}},
		{"POST", "/api/projects/{p}/folders", "ynynnnyy", func(f *fixtures, _ store.User) (string, any) {
			f.agent()
			return "/api/projects/matrix/folders", map[string]string{"path": "p" + f.next()}
		}},
		// Rename needs pipelines.move at All (it moves pipelines the caller may not own), so an Own-scoped
		// caller is refused past the gate, not hidden.
		{"PATCH", "/api/projects/{p}/folders", "ynynnnyn", func(f *fixtures, _ store.User) (string, any) {
			f.agent()
			path := "r" + f.next()
			err := store.InTx(ctx, f.e.pool, func(tx pgx.Tx) error {
				_, err := store.CreateFolder(ctx, tx, "matrix", path, 0)
				return err
			})
			if err != nil {
				f.e.t.Fatal(err)
			}
			return "/api/projects/matrix/folders?path=" + path, map[string]string{"name": "r" + f.next()}
		}},
		// The record has no creator, so a caller who sees only their own folders does not see it.
		{"DELETE", "/api/projects/{p}/folders", "ynynnnyh", func(f *fixtures, _ store.User) (string, any) {
			f.agent()
			path := "d" + f.next()
			err := store.InTx(ctx, f.e.pool, func(tx pgx.Tx) error {
				_, err := store.CreateFolder(ctx, tx, "matrix", path, 0)
				return err
			})
			if err != nil {
				f.e.t.Fatal(err)
			}
			return "/api/projects/matrix/folders?path=" + path, nil
		}},
		{"POST", "/api/projects/{p}/pipelines/{id}/runs", "yyynnnyh", func(f *fixtures, _ store.User) (string, any) {
			return "/api/projects/matrix/pipelines/" + itoa(f.app().ID) + "/runs", map[string]any{}
		}},
		{"GET", "/api/projects/{p}/pipelines/{id}/ref-branches", "yyynnnyh", func(f *fixtures, _ store.User) (string, any) {
			return "/api/projects/matrix/pipelines/" + itoa(f.app().ID) + "/ref-branches", nil
		}},
		{"GET", "/api/projects/{p}/pipelines/{id}/parameters", "yyynnnyh", func(f *fixtures, _ store.User) (string, any) {
			return "/api/projects/matrix/pipelines/" + itoa(f.app().ID) + "/parameters", nil
		}},
		{"GET", "/api/projects/{p}/deployments/current", "yyyynnyy", func(f *fixtures, _ store.User) (string, any) {
			f.agent() // creates project matrix
			return "/api/projects/matrix/deployments/current", nil
		}},
		{"GET", "/api/runs", "yyyynhyy", func(f *fixtures, _ store.User) (string, any) {
			f.run(nil, false)
			return "/api/runs?project=matrix", nil
		}},
		{"GET", "/api/runs/stats", "yyyynhyy", func(f *fixtures, _ store.User) (string, any) {
			f.run(nil, false)
			return "/api/runs/stats?project=matrix", nil
		}},
		{"GET", "/api/runs/{id}", "yyyynhyh", func(f *fixtures, _ store.User) (string, any) {
			return "/api/runs/" + itoa(f.run(nil, false)), nil
		}},
		{"DELETE", "/api/runs/{id}", "ynnnnhnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/runs/" + itoa(finishedRun(f.e.t, f.e.pool, f.app().ID, 0, "Succeeded", "Succeeded", "Succeeded", nil)), nil
		}},
		{"GET", "/api/runs/{id}/delete-preview", "ynnnnhnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/runs/" + itoa(f.run(nil, false)) + "/delete-preview", nil
		}},
		{"GET", "/api/runs/{id}/timeline", "yyyynhyh", func(f *fixtures, _ store.User) (string, any) {
			return "/api/runs/" + itoa(f.run(nil, false)) + "/timeline", nil
		}},
		{"GET", "/api/runs/{id}/events", "yyyynhyh", func(f *fixtures, _ store.User) (string, any) {
			return "/api/runs/" + itoa(f.run(nil, false)) + "/events", nil
		}},
		{"POST", "/api/runs/{id}/cancel", "yyynnhyh", func(f *fixtures, _ store.User) (string, any) {
			return "/api/runs/" + itoa(f.run(nil, true)) + "/cancel", nil
		}},
		{"POST", "/api/runs/{id}/authorize", "yyynnhyn", func(f *fixtures, _ store.User) (string, any) {
			id := f.run(forkPR, false)
			if err := store.SetRunWaiting(ctx, f.e.pool, id, "fork"); err != nil {
				f.e.t.Fatal(err)
			}
			return "/api/runs/" + itoa(id) + "/authorize", nil
		}},
		{"POST", "/api/runs/{id}/stages/{name}/start", "yyynnhyh", func(f *fixtures, _ store.User) (string, any) {
			id := f.run(nil, true)
			waitingStage(f.e.t, f.e.pool, id)
			return "/api/runs/" + itoa(id) + "/stages/Deploy/start", nil
		}},
		{"GET", "/api/dispatches/{id}/logs", "yyyynhyh", func(f *fixtures, _ store.User) (string, any) {
			run := f.run(nil, false)
			id, err := store.CreateDispatch(ctx, f.e.pool, store.NewDispatch{PoolID: f.e.poolID("matrix"), RunID: &run})
			if err != nil {
				f.e.t.Fatal(err)
			}
			return "/api/dispatches/" + itoa(id) + "/logs", nil
		}},
		{"GET", "/api/runs/{id}/artifacts/{name}/download", "yyyynhyh", func(f *fixtures, _ store.User) (string, any) {
			if f.e.s.opts.Objects == nil {
				f.e.s.opts.Objects = objectstest.New(f.e.t)
			}
			run := f.run(nil, false)
			d, err := store.CreateDispatch(ctx, f.e.pool, store.NewDispatch{PoolID: f.e.poolID("matrix"), RunID: &run})
			if err != nil {
				f.e.t.Fatal(err)
			}
			if _, err := f.e.pool.Exec(ctx, `INSERT INTO artifacts (run_id, dispatch_id, name, object_key, sha256, size) VALUES ($1, $2, 'drop', $3, $4, 3)`,
				run, d, fmt.Sprintf("m/a/%d/drop/%d.tar.gz", run, d), strings.Repeat("a", 64)); err != nil {
				f.e.t.Fatal(err)
			}
			return "/api/runs/" + itoa(run) + "/artifacts/drop/download", nil
		}},
		{"GET", "/api/runs/{id}/tests", "yyyynhyh", func(f *fixtures, _ store.User) (string, any) {
			return "/api/runs/" + itoa(f.run(nil, false)) + "/tests", nil
		}},
		{"GET", "/api/runs/{id}/tests/{testRunId}", "yyyynhyh", func(f *fixtures, _ store.User) (string, any) {
			run := f.run(nil, false)
			d, err := store.CreateDispatch(ctx, f.e.pool, store.NewDispatch{PoolID: f.e.poolID("matrix"), RunID: &run})
			if err != nil {
				f.e.t.Fatal(err)
			}
			var id int64
			if err := f.e.pool.QueryRow(ctx, `INSERT INTO test_runs (dispatch_id, key, step_seq, title, format, passed, failed, skipped,
				duration_ms) VALUES ($1, 'k', 1, 't', 'JUnit', 1, 0, 0, 0) RETURNING id`, d).Scan(&id); err != nil {
				f.e.t.Fatal(err)
			}
			return "/api/runs/" + itoa(run) + "/tests/" + itoa(id), nil
		}},
		{"GET", "/api/approvals", "yyyynyyy", static("/api/approvals", nil)},
		{"POST", "/api/approvals/{id}/approve", "yynnnhnh", func(f *fixtures, _ store.User) (string, any) {
			return "/api/approvals/" + itoa(f.approval()) + "/approve", map[string]string{}
		}},
		{"POST", "/api/approvals/{id}/reject", "yynnnhnh", func(f *fixtures, _ store.User) (string, any) {
			return "/api/approvals/" + itoa(f.approval()) + "/reject", map[string]string{"comment": "no"}
		}},
	}, roleMatrixRows(), regTokenMatrixRows(), auditMatrixRows(), guideMatrixRows(), historyMatrixRows(), environmentMatrixRows(),
		rerunMatrixRows(), leaseMatrixRows(), favouriteMatrixRows(), draftMatrixRows(), changeMatrixRows(), wizardMatrixRows(), templateMatrixRows(), notificationMatrixRows(), retentionMatrixRows(),
		backupMatrixRows(), ssoMatrixRows(), mcpMatrixRows(), orgMatrixRows(), approvalRequestMatrixRows())
}

// TestRoutePermissions covers plan R16: every route needs one catalogue permission, a signed-in
// caller or nothing, and a Global-judged permission sits only on a Global route.
func TestRoutePermissions(t *testing.T) {
	for _, rt := range (&Server{}).table() {
		e, ok := rbac.Lookup(rt.Perm)
		switch {
		case rt.Perm == rbac.Public || rt.Perm == rbac.Authenticated:
		case !ok:
			t.Errorf("%s %s needs %s, which is not in the catalogue", rt.Method, rt.Pattern, rt.Perm)
		case e.Judged == rbac.Global && rt.Judged != rbac.Global:
			t.Errorf("%s %s is judged in a project, but %s is Global-judged", rt.Method, rt.Pattern, rt.Perm)
		}
	}
}

// TestCatalogueRoutes covers plan R16 and U15: every catalogue permission guards at least one
// route, except the three that guard only a screen (ADR 0022, Permission catalogue) and the ones a
// handler judges behind a wider route gate: approvals.decide in eligibility() behind approvals.view,
// roles.view, which adds grants and holders to the signed-in GET /api/roles, and security.view and
// security.manage, which the Authenticated /api/auth/settings handlers judge per field (rebrand).
func TestCatalogueRoutes(t *testing.T) {
	exempt := []rbac.Permission{rbac.DashboardView, rbac.ProjectsView, rbac.TasksImport, rbac.ApprovalsDecide, rbac.RolesView,
		// security.view and security.manage judge the sign-in policy inside the Authenticated
		// /api/auth/settings handlers (shared with auth.* and mfa.*), so they guard no route of their
		// own, like roles.view (rebrand).
		rbac.SecurityView, rbac.SecurityManage,
		// the handler of POST /api/environments/{id}/resources asks for it beside its route's own (ADR 0069)
		rbac.EnvironmentsPoolsAdd,
		// the handlers judge whose approval requests the caller sees; their own need no permission (ADR 0071)
		rbac.RequestsView}
	guarded := map[rbac.Permission]bool{}
	for _, rt := range (&Server{}).table() {
		guarded[rt.Perm] = true
	}
	for _, e := range rbac.Catalogue {
		if !guarded[e.ID] && !slices.Contains(exempt, e.ID) {
			t.Errorf("%s guards no route", e.ID)
		}
	}
}

// testProjectRoutes prove the project branch of rbac.Require with project-scoped roles.
func testProjectRoutes() []route {
	ok := func(c *call) error { c.w.WriteHeader(http.StatusNoContent); return nil }
	return []route{
		{Route: rbac.Route{Method: "GET", Pattern: "/api/projects/{p}/test-approve", Perm: rbac.ApprovalsDecide, Judged: rbac.Project}, h: ok},
		{Route: rbac.Route{Method: "GET", Pattern: "/api/projects/{p}/test-pipelines", Perm: rbac.PipelinesCreate, Judged: rbac.Project}, h: ok},
	}
}

// TestMatrix covers AE1: every route, every caller.
func TestMatrix(t *testing.T) {
	oldLife := streamLife
	streamLife = time.Millisecond // a permitted GET /api/runs/{id}/events answers 200 and ends at once
	t.Cleanup(func() { streamLife = oldLife })
	g := newGitEnv(t, "", testProjectRoutes()...)
	e := g.env
	rows := matrixRows()
	declared := map[string]bool{}
	for _, r := range rows {
		declared[r.method+" "+r.pattern] = true
	}
	for _, rt := range e.s.Routes()[:len(e.s.table())] {
		if !declared[rt.Method+" "+rt.Pattern] {
			t.Errorf("route %s %s has no row in the matrix test", rt.Method, rt.Pattern)
		}
	}

	h, _ := auth.HashPassword(ctx, "matrix-password-1")
	f := &fixtures{e: e, g: g, target: e.user("m.target"), pwHash: h}
	e.user("m.login")
	var users []store.User
	for _, c := range matrixCallers {
		users = append(users, e.user(c.name, c.roles...))
	}

	addr := 0
	call := func(row matrixRow, u *store.User) resp {
		var path string
		var body any
		r := req{method: row.method, csrf: true}
		if u != nil {
			path, body = row.prep(f, *u)
			r.cookie = e.session(*u)
		} else {
			path, body = row.prep(f, store.User{})
		}
		addr++
		r.path, r.body, r.addr = path, body, fmt.Sprintf("10.9.%d.%d", addr/250, addr%250+1)
		return e.do(r)
	}
	class := func(code int) string {
		if code >= 200 && code < 400 { // the artifact download answers 302
			return "2xx"
		}
		return strconv.Itoa(code)
	}
	for _, row := range rows {
		for i, c := range matrixCallers {
			got := call(row, &users[i])
			if want := map[byte]string{'y': "2xx", 'n': "403", 'h': "404", 'v': "400"}[row.want[i]]; class(got.Code) != want {
				t.Errorf("%s %s as %s: status %d, want %s: %s", row.method, row.pattern, c.name, got.Code, want, got.Body.String())
			}
		}
		got := call(row, nil)
		want := http.StatusUnauthorized
		// Keyed by method and pattern: a branding's logo is a public GET but an admin-only POST and
		// DELETE, so the pattern alone cannot say what an anonymous caller should get.
		switch row.method + " " + row.pattern {
		case "POST /api/auth/login", "GET /api/auth/sso", "GET /api/org/identity", "GET /api/org/brandings/{id}/logo":
			want = http.StatusOK
		case "POST /api/auth/oidc/{id}/start":
			want = http.StatusNotFound
		case "GET /api/setup", "POST /api/setup/verify", "POST /api/setup":
			want = http.StatusNotFound // an administrator exists, so setup is over for anonymous callers too
		case "POST /api/auth/mfa":
			want = http.StatusBadRequest
		}
		if got.Code != want {
			t.Errorf("%s %s anonymous: status %d, want %d", row.method, row.pattern, got.Code, want)
		}
	}
}

// TestMatrixProjects covers AE2 through routes under /api/projects/{p}/.
func TestMatrixProjects(t *testing.T) {
	e := newEnv(t, testProjectRoutes()...)
	rmLee := e.user("rm.lee", global("developer"), store.Assignment{Role: "release_manager", Project: "platform"})
	opsWong := e.user("ops.wong", global("viewer"), store.Assignment{Role: "developer", Project: "payments"})
	root := e.user("root", global("admin"), store.Assignment{Role: "viewer", Project: "platform"})
	other := e.user("other.admin", store.Assignment{Role: "admin", Project: "other"})
	for _, c := range []struct {
		u      store.User
		path   string
		status int
	}{
		{rmLee, "/api/projects/platform/test-approve", http.StatusNoContent},
		{rmLee, "/api/projects/payments/test-approve", http.StatusForbidden},
		{opsWong, "/api/projects/payments/test-pipelines", http.StatusNoContent},
		{opsWong, "/api/projects/platform/test-pipelines", http.StatusForbidden},
		{root, "/api/projects/platform/test-approve", http.StatusNoContent},
		{root, "/api/projects/payments/test-approve", http.StatusNoContent},
		{other, "/api/projects/other/test-approve", http.StatusNoContent},
		{other, "/api/projects/platform/test-approve", http.StatusForbidden},
	} {
		if got := e.do(req{method: "GET", path: c.path, bearer: e.token(c.u)}); got.Code != c.status {
			t.Errorf("%s %s: status %d, want %d", c.u.Username, c.path, got.Code, c.status)
		}
	}
}
