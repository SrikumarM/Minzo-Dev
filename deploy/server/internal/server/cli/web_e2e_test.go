// SPDX-License-Identifier: Apache-2.0

//go:build integration

package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/agent"
	"minzo.dev/minzo/internal/agent/executor"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/safedial"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/auth/oidctest"
	"minzo.dev/minzo/internal/server/backup"
	"minzo.dev/minzo/internal/server/gitprovider/gittest"
	"minzo.dev/minzo/internal/server/objects"
	"minzo.dev/minzo/internal/server/objects/objectstest"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

// webPassword is every seeded user's password; /seed returns it with the user names.
const webPassword = "web-e2e-password-1"

// productionPipeline builds, deploys to staging, then to production, from a pool agent, so the
// run page draws a track of three stations.
const productionPipeline = `pool: linux
stages:
  - stage: Build
    jobs:
      - job: Compile
        steps:
          - bash: echo "built $(Build.BuildNumber)"
  - stage: Deploy_staging
    dependsOn: Build
    jobs:
      - deployment: Web
        environment: staging
        strategy:
          runOnce:
            deploy:
              steps:
                - bash: echo "deployed $(Build.BuildNumber)"
  - stage: Deploy_production
    dependsOn: Deploy_staging
    jobs:
      - deployment: Web
        environment: production
        strategy:
          runOnce:
            deploy:
              steps:
                - bash: echo "deployed $(Build.BuildNumber)"
`

// rollingPipeline builds, then deploys to production's targets one at a time and fails on the
// target failOn.
const rollingPipeline = `parameters:
  - name: failOn
    type: string
    default: none
pool: linux
stages:
  - stage: Build
    jobs:
      - job: Compile
        steps:
          - bash: echo "built $(Build.BuildNumber)"
  - stage: Deploy_production
    dependsOn: Build
    jobs:
      - deployment: Web
        environment:
          name: production
          resourceType: virtualMachine
        strategy:
          rolling:
            maxParallel: 1
            deploy:
              steps:
                - bash: |
                    echo "deploying $(Build.BuildNumber) to $(Agent.Name)"
                    test "$(Agent.Name)" != "${{ parameters.failOn }}"
                  displayName: Deploy
`

// rerunPipeline passes Build, fails Verify's Check job on its first attempt only (a marker file named
// after the build number, which the in-process agents share) and then deploys to production, a
// stage that waits for approval, so the rerun flow can fix the failed stage and see its dependent
// stage ask for approval again.
const rerunPipeline = `pool: linux
stages:
  - stage: Build
    jobs:
      - job: Compile
        steps:
          - bash: echo "built $(Build.BuildNumber)"
  - stage: Verify
    dependsOn: Build
    jobs:
      - job: Lint
        steps:
          - bash: echo "lint is clean"
      - job: Check
        steps:
          - bash: |
              marker="/tmp/web-e2e-rerun-$(Build.BuildNumber)"
              if [ -e "$marker" ]; then echo "the check passes on the second attempt"; else touch "$marker"; echo "the check fails on the first attempt"; exit 1; fi
  - stage: Deploy_production
    dependsOn: Verify
    jobs:
      - deployment: Web
        environment: production
        strategy:
          runOnce:
            deploy:
              steps:
                - bash: echo "deployed $(Build.BuildNumber)"
`

// webPipelines are project web's pipelines by name, each in its own file <name>.yml of team/web.
var webPipelines = map[string]string{
	// It fails with no exit-code issue, so its first error is the one its ##[error] line shows.
	"broken": `pool: linux
steps:
  - bash: |
      echo "Running unit tests"
      echo "##[error]Unit tests failed: 3 of 120"
      echo "##mz[task.logissue type=error]Unit tests failed: 3 of 120"
      echo "##mz[task.complete result=Failed]"
    displayName: Run unit tests
`,
	// The live-log flow follows it for 30 s, longer than the log frame; its first line is markup
	// that must show as text (AE8).
	"slow-log": `pool: linux
steps:
  - bash: |
      echo '<img src=x onerror=alert(1)>'
      for i in $(seq 1 60); do echo "slow line $i"; sleep 0.5; done
    displayName: Print slowly
`,
	"params": `parameters:
  - name: target
    displayName: Target host
    type: string
  - name: dryRun
    type: boolean
    default: true
pool: linux
steps:
  - bash: echo "target ${{ parameters.target }}, dry run ${{ parameters.dryRun }}"
    displayName: Show parameters
`,
	"inbox":        productionPipeline,
	"dash-approve": productionPipeline,
	"redeploy": `pool: linux
stages:
  - stage: Build
    jobs:
      - job: Compile
        steps:
          - bash: mkdir -p out && echo "built $(Build.SourceVersion)" > out/sha.txt
          - publish: out
            artifact: drop
  - stage: Deploy_production
    dependsOn: Build
    jobs:
      - deployment: Web
        environment: production
        strategy:
          runOnce:
            deploy:
              steps:
                - bash: cat "$(Pipeline.Workspace)/drop/sha.txt"
`,
	"deploy-ok":   rollingPipeline,
	"deploy-halt": rollingPipeline,
	"rerun":       rerunPipeline,
}

// webSeed is the answer of /seed: what the browser flows sign in with, open and assert on.
type webSeed struct {
	Users        map[string]string `json:"users"` // user name to password
	Projects     []string          `json:"projects"`
	Pipelines    map[string]int64  `json:"pipelines"`
	Runs         map[string]webRun `json:"runs"`
	Approvals    map[string]int64  `json:"approvals"`
	Environments map[string]int64  `json:"environments"`
	// Tokens are the registration tokens of the Tokens flow by key; each is named e2e-<key>.
	Tokens map[string]int64 `json:"tokens"`
	Agents []webAgentRef    `json:"agents"`
	// Sessions holds a signed-in session cookie value per user but newcomer, so the flows need no
	// sign-in of their own: one address may sign in only 5 times a minute.
	Sessions      map[string]string `json:"sessions"`
	SessionCookie string            `json:"sessionCookie"`
	// WebhookSecret is web-git's; no page may hold it.
	WebhookSecret string `json:"webhookSecret"`
	// EmptyURL is a second server on a fresh database with no project: users void.admin (global
	// Admin) and void.user (no role) have sessions on it (their names are in Users and Sessions).
	EmptyURL string `json:"emptyURL"`
	// OIDCIssuer is the fake sign-in provider (oidctest) with client id minzo-e2e and secret
	// e2e-secret; it signs in sso.user at once. Nothing configures it: the Sign-in flow adds it.
	OIDCIssuer string `json:"oidcIssuer"`
}

type webRun struct {
	ID            int64   `json:"id"`
	BuildNumber   string  `json:"buildNumber"`
	Status        string  `json:"status"`
	Result        *string `json:"result"`
	WaitingReason string  `json:"waitingReason,omitempty"`
}

// webAgentRef names an agent; Index is its n in /agents/{n}/stop.
type webAgentRef struct {
	Index int    `json:"index"`
	Name  string `json:"name"`
	Pool  string `json:"pool"`
}

// TestWebHarness is the server the browser tests run against (KTD17, ADR 0021 "Browser tests"):
// serve on 127.0.0.1:8080 with the embedded bundle, the test database and S3 store, in-process
// agents and a git host. Its control API on 127.0.0.1:9000 answers GET /seed once the seeded runs
// are where the flows need them, stops an agent on POST /agents/{n}/stop and ends the test on
// POST /done. It has no authentication and the passwords are known, so it exists only in test
// code and listens only on 127.0.0.1. scripts/web.sh e2e runs it with MZ_WEB_E2E=1.
func TestWebHarness(t *testing.T) {
	if os.Getenv("MZ_WEB_E2E") != "1" {
		t.Skip("the browser tests' server; scripts/web.sh e2e runs it with MZ_WEB_E2E=1")
	}
	objs := objectstest.S3(t)
	host := gittest.New(t, "")
	dbURL := storetest.Database(t, true)
	db := connect(t, dbURL)
	t.Cleanup(func() { gitCA, hostClient, objectStore = "", http.DefaultClient, nil })
	gitCA, hostClient, objectStore = host.CAFile, host.Client(), objs
	safedial.SetForTest(true) // the git host listens on loopback, which the server refuses to call
	t.Cleanup(func() { safedial.SetForTest(false) })
	idp := oidctest.New("minzo-e2e", "e2e-secret")
	t.Cleanup(func() { idp.Close(); oidcClient = nil })
	idp.SetUser(map[string]any{"sub": "sso-1", "email": "sso.user@corp.example", "email_verified": true,
		"preferred_username": "sso.user", "name": "Sso User"})
	oidcClient = idp.Client()
	// localhost, not 127.0.0.1: Chromium keeps the Secure __Host- cookie on http://localhost only.
	s := startServe(t, map[string]string{"MZ_DATABASE_URL": dbURL, "MZ_LISTEN": "127.0.0.1:8080", "MZ_GIT_CACHE_DIR": t.TempDir(), "MZ_BACKUP_DIR": t.TempDir(),
		"MZ_PUBLIC_URL": "http://localhost:8080", "MZ_MASTER_KEY": masterKey, "MZ_S3_BUCKET": "minzo-artifacts",
		"MZ_HEARTBEAT_TIMEOUT": "15s", "MZ_S3_ENDPOINT": os.Getenv("MZ_TEST_S3_ENDPOINT")})
	seedBackups(t, db)

	// A second server, on its own fresh database, has no project, for the first-run flows. Its users
	// are void.admin, the bootstrap-style global Admin, and void.user, who holds no role.
	voidURL := dbVoid(t)

	// The handlers read seed and stops only after seeded is closed.
	var seed []byte
	var stops []func()
	seeded, done := make(chan struct{}), make(chan struct{})
	var doneOnce sync.Once
	mux := http.NewServeMux()
	mux.HandleFunc("GET /seed", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-seeded:
		case <-r.Context().Done():
			return
		}
		if seed == nil {
			http.Error(w, "seeding failed; bin/web-e2e/harness.log says why", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(seed)
	})
	mux.HandleFunc("POST /agents/{n}/stop", func(w http.ResponseWriter, r *http.Request) {
		<-seeded
		n, err := strconv.Atoi(r.PathValue("n"))
		if err != nil || n < 0 || n >= len(stops) {
			http.NotFound(w, r)
			return
		}
		stops[n]()
		w.WriteHeader(http.StatusNoContent)
	})
	// The browser flows all sign in from one address, which may sign in 5 times a minute; a flow
	// that signs in several times clears the counts first.
	mux.HandleFunc("POST /login-attempts/clear", func(w http.ResponseWriter, r *http.Request) {
		if _, err := db.Exec(r.Context(), "DELETE FROM login_attempts"); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /done", func(w http.ResponseWriter, r *http.Request) {
		doneOnce.Do(func() { close(done) })
		w.WriteHeader(http.StatusNoContent)
	})
	ln, err := net.Listen("tcp", "127.0.0.1:9000")
	if err != nil {
		t.Fatal(err)
	}
	control := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go control.Serve(ln)
	t.Cleanup(func() { control.Shutdown(context.WithoutCancel(ctx)) })

	// A failed seed ends the test here, after closing seeded so /seed answers at once.
	func() {
		defer close(seeded)
		out := webSeed{Users: map[string]string{}, Projects: []string{"web", "platform", "Mixed-Case"}, Pipelines: map[string]int64{},
			Sessions: map[string]string{}, SessionCookie: auth.CookieName,
			Runs: map[string]webRun{}, Approvals: map[string]int64{}, Environments: map[string]int64{}, Tokens: map[string]int64{},
			WebhookSecret: "web-e2e-webhook-secret", EmptyURL: voidURL, OIDCIssuer: idp.URL}
		hash, err := auth.HashPassword(ctx, webPassword)
		if err != nil {
			t.Fatal(err)
		}
		voidUsers(t, out, hash)
		// Users are created in the store, so their passwords are known; newcomer has a one-time
		// password, as after bootstrap-admin or a reset (AE7). dev.a holds releases.approve in web
		// and requests the inbox run, so the inbox tells it "You requested this run". dev.tan holds
		// only the Own role in web and dev.user only the User role there (KTD11).
		for _, p := range out.Projects {
			if _, err := store.CreateProject(ctx, db, p); err != nil {
				t.Fatal(err)
			}
		}
		users := []struct {
			name, display string
			roles         []store.Assignment
		}{
			{"admin", "Admin", []store.Assignment{{Role: "admin"}}},
			{"relmgr", "Rita Release", []store.Assignment{{Role: "release_manager", Project: "web"}}},
			{"dev.a", "Dev A", []store.Assignment{{Role: "release_manager", Project: "web"}}},
			{"viewer", "Vic Viewer", []store.Assignment{{Role: "viewer", Project: "web"}}},
			{"newcomer", "", []store.Assignment{{Role: "viewer", Project: "web"}}},
			{"dev.tan", "Dev Tan", []store.Assignment{{Role: "own", Project: "web"}}},
			{"dev.user", "Dev User", []store.Assignment{{Role: "user", Project: "web"}}},
			{"dev.tokens", "Dev Tokens", []store.Assignment{{Role: "token_owner"}}},
			// mfa.user sets up two-step sign-in in the MFA flow.
			{"mfa.user", "Mfa User", []store.Assignment{{Role: "viewer", Project: "web"}}},
		}
		// token_owner sees, renews and revokes only the registration tokens it created.
		if err := store.InTx(ctx, db, func(tx pgx.Tx) error {
			return store.CreateRole(ctx, tx, store.Role{ID: "token_owner", Name: "Token owner",
				Grants: map[string]string{"regtokens.view": "own", "regtokens.renew": "own", "regtokens.revoke": "own"}})
		}); err != nil {
			t.Fatal(err)
		}
		as := map[string]*gitE2E{}
		for _, u := range users {
			var id int64
			if err := store.InTx(ctx, db, func(tx pgx.Tx) error {
				created, err := store.CreateUser(ctx, tx, u.name, "", u.display, hash, u.name == "newcomer")
				if err != nil {
					return err
				}
				id = created.ID
				_, _, err = store.ReplaceRoles(ctx, tx, id, u.roles)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			out.Users[u.name] = webPassword
			if u.name == "newcomer" {
				continue // an API token or a session would not need the password change
			}
			session, sh := auth.NewSessionID()
			if err := store.CreateSession(ctx, db, id, sh); err != nil {
				t.Fatal(err)
			}
			out.Sessions[u.name] = session
			token, th := auth.NewToken()
			if _, err := store.CreateToken(ctx, db, id, "e2e", th, 1); err != nil {
				t.Fatal(err)
			}
			as[u.name] = &gitE2E{t: t, s: s, db: db, host: host, token: token}
		}
		e := as["admin"]
		post := func(by *gitE2E, path string, body, out any) {
			t.Helper()
			if code := by.call("POST", path, body, out); code != http.StatusCreated && code != http.StatusOK {
				t.Fatalf("POST %s: %d", path, code)
			}
		}
		for _, p := range []string{"linux", "web-targets", "spare"} {
			post(e, "/api/pools", map[string]string{"name": p}, nil)
		}
		// Created in promotion order, which is the deployed-where grid's column order.
		for _, env := range []string{"staging", "production"} {
			var got struct{ ID int64 }
			post(e, "/api/environments", map[string]string{"project": "web", "name": env}, &got)
			out.Environments[env] = got.ID
		}
		post(e, fmt.Sprintf("/api/environments/%d/checks", out.Environments["production"]), []map[string]any{
			{"kind": "approval", "config": map[string]any{"approverRoles": []string{"release_manager"},
				"instructions": "Check the change ticket before releasing to production."}}}, nil)

		files := map[string]string{}
		for name, yaml := range webPipelines {
			files[name+".yml"] = yaml
		}
		host.Repo(t, "team/web").Commit("main", "Seed the web pipelines", files)
		host.Repo(t, "team/platform").Commit("main", "Seed the platform pipeline",
			map[string]string{"pipeline.yml": "pool: linux\nsteps:\n  - bash: echo platform\n"})
		for _, p := range out.Projects {
			body := map[string]any{"project": p, "name": p + "-git", "kind": "generic-git", "url": host.URL}
			if p == "web" {
				body["webhookSecret"] = out.WebhookSecret
			}
			post(e, "/api/connections", body, nil)
		}
		pipeline := func(project, name, repo, path string) {
			var got struct{ ID int64 }
			post(e, "/api/projects/"+project+"/pipelines", map[string]any{"name": name, "connection": project + "-git", "repo": repo,
				"defaultBranch": "main", "yamlPath": path}, &got)
			out.Pipelines[name] = got.ID
		}
		for name := range webPipelines {
			pipeline("web", name, "team/web", name+".yml")
		}
		pipeline("platform", "platform-app", "team/platform", "pipeline.yml")
		// Mixed-Case keeps its typed case; the case flow opens it as /p/MIXED-CASE (AE1, AE2).
		pipeline("Mixed-Case", "mixed-app", "team/platform", "pipeline.yml")

		var rt struct{ Token string }
		post(e, "/api/regtokens", map[string]any{"name": "web-e2e", "allowedPools": []string{"linux", "web-targets", "spare"},
			"allowedEnvironments": []string{"web/production"}, "expiresAt": time.Now().Add(24 * time.Hour)}, &rt)
		for i, a := range []webAgentRef{{Name: "build-01", Pool: "linux"}, {Name: "web-01", Pool: "web-targets"},
			{Name: "web-02", Pool: "web-targets"}, {Name: "web-03", Pool: "web-targets"}, {Name: "spare-01", Pool: "spare"}} {
			var envs []string
			if a.Pool == "web-targets" {
				envs = []string{"web/production"}
			}
			a.Index = i
			out.Agents = append(out.Agents, a)
			stops = append(stops, webAgent(t, s.base, rt.Token, a.Name, a.Pool, envs...))
		}
		waitFor(t, 30*time.Second, "every agent to be online", func() bool {
			var page struct{ Items []struct{ Status string } }
			e.call("GET", "/api/agents", nil, &page)
			for _, a := range page.Items {
				if a.Status == "offline" {
					return false
				}
			}
			return len(page.Items) == len(out.Agents)
		})

		// Tokens in every state for the Tokens flow; the store takes the past expiry the API refuses.
		creator, err := store.UserByName(ctx, db, "admin")
		if err != nil {
			t.Fatal(err)
		}
		holder, err := store.UserByName(ctx, db, "dev.tokens")
		if err != nil {
			t.Fatal(err)
		}
		for _, tk := range []struct {
			key     string
			expires time.Duration
			by      int64
		}{{"expired", -time.Hour, creator.ID}, {"tomorrow", 24 * time.Hour, creator.ID}, {"far", 200 * 24 * time.Hour, creator.ID},
			{"spent", 30 * 24 * time.Hour, creator.ID}, {"revoked", 30 * 24 * time.Hour, creator.ID}, {"own", 30 * 24 * time.Hour, holder.ID}} {
			var maxUses *int
			if tk.key == "spent" {
				one := 1
				maxUses = &one
			}
			_, hash := auth.NewRegToken()
			tok, err := store.CreateRegToken(ctx, db, store.RegToken{Name: "e2e-" + tk.key, AllowedPools: []string{"spare"}, AllowedEnvironments: []string{},
				ExpiresAt: time.Now().Add(tk.expires), MaxUses: maxUses, CreatedBy: &tk.by}, hash)
			if err != nil {
				t.Fatal(err)
			}
			switch tk.key {
			case "spent":
				if _, err := db.Exec(ctx, "UPDATE registration_tokens SET uses = max_uses WHERE id = $1", tok.ID); err != nil {
					t.Fatal(err)
				}
			case "revoked":
				if err := store.RevokeRegToken(ctx, db, tok.ID); err != nil {
					t.Fatal(err)
				}
			}
			out.Tokens[tk.key] = tok.ID
		}

		queue := func(by *gitE2E, key, pipeline string, params map[string]string) {
			t.Helper()
			project := "web"
			if pipeline == "platform-app" {
				project = "platform"
			}
			var r webRun
			post(by, fmt.Sprintf("/api/projects/%s/pipelines/%d/runs", project, out.Pipelines[pipeline]),
				map[string]any{"branch": "main", "parameters": params}, &r)
			out.Runs[key] = r
		}
		pending := func(key string) int64 {
			var page struct{ Items []struct{ ID, RunID int64 } }
			e.call("GET", "/api/approvals?status=pending&limit=200", nil, &page)
			for _, a := range page.Items {
				if a.RunID == out.Runs[key].ID {
					return a.ID
				}
			}
			return 0
		}
		// wait waits for the run of key to be completed with result want, or waiting for approval
		// when want is "", and stores its state.
		wait := func(key, want string) {
			t.Helper()
			id := out.Runs[key].ID
			var r webRun
			waitFor(t, 3*time.Minute, fmt.Sprintf("run %s (%d) to reach %q", key, id, want), func() bool {
				r = webRun{}
				e.call("GET", fmt.Sprintf("/api/runs/%d", id), nil, &r)
				return r.Status == "completed" || want == "" && r.WaitingReason == "approval" && pending(key) != 0
			})
			if r.Status == "completed" && (r.Result == nil || *r.Result != want) {
				t.Fatalf("run %s (%d) completed %v, want %q; timeline:\n%s", key, id, r.Result, want, e.timelineText(id))
			}
			out.Runs[key] = r
		}
		// release approves the production stage of the run of key as relmgr once it waits.
		release := func(key string) {
			t.Helper()
			wait(key, "")
			post(as["relmgr"], fmt.Sprintf("/api/approvals/%d/approve", pending(key)), map[string]string{"comment": "Seeded release"}, nil)
		}

		queue(e, "broken", "broken", nil)
		queue(e, "params", "params", map[string]string{"target": "web-01"})
		queue(e, "platform-app", "platform-app", nil)
		queue(as["dev.a"], "inbox", "inbox", nil)
		queue(e, "dash-approve", "dash-approve", nil)
		queue(e, "redeploy", "redeploy", nil)
		queue(e, "deploy-ok", "deploy-ok", nil)
		queue(e, "deploy-halt-first", "deploy-halt", nil)
		queue(e, "rerun", "rerun", nil)
		for _, key := range []string{"redeploy", "deploy-ok", "deploy-halt-first"} {
			release(key)
		}
		for key, want := range map[string]string{"broken": protocol.Failed, "params": protocol.Succeeded,
			"platform-app": protocol.Succeeded, "inbox": "", "dash-approve": "", "redeploy": protocol.Succeeded,
			"deploy-ok": protocol.Succeeded, "deploy-halt-first": protocol.Succeeded, "rerun": protocol.Failed} {
			wait(key, want)
		}
		// The halted deploy: web-01 takes the new build, web-02 fails, web-03 keeps the first (AE2).
		queue(e, "deploy-halt", "deploy-halt", map[string]string{"failOn": "web-02"})
		release("deploy-halt")
		wait("deploy-halt", protocol.Failed)
		for _, key := range []string{"inbox", "dash-approve"} {
			out.Approvals[key] = pending(key)
		}
		// Last, since a Viewer cannot seed platform: the global Admin is a Viewer there (AE6).
		admin, err := store.UserByName(ctx, db, "admin")
		if err != nil {
			t.Fatal(err)
		}
		if err := store.InTx(ctx, db, func(tx pgx.Tx) error {
			_, _, err := store.ReplaceRoles(ctx, tx, admin.ID, []store.Assignment{{Role: "admin"}, {Role: "viewer", Project: "platform"}})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if seed, err = json.Marshal(out); err != nil {
			t.Fatal(err)
		}
	}()
	t.Logf("seeded: %s", seed)
	<-done
}

// webAgent registers name in pool with the registration token, joined to envs (project/name),
// and runs its loop as startAgentWith does until stop is called or the test ends.
func webAgent(t *testing.T, base, token, name, pool string, envs ...string) (stop func()) {
	t.Helper()
	var joins []protocol.EnvironmentRequest
	for _, e := range envs {
		joins = append(joins, protocol.EnvironmentRequest{Name: e})
	}
	reg, err := agent.NewClient(base, "").Register(ctx, protocol.RegisterRequest{Token: token, Name: name, Pool: pool,
		Environments: joins, OS: agent.OSName(), Arch: agent.Arch(), Capabilities: agent.Capabilities(name, nil, nil)})
	if err != nil {
		t.Fatal(err)
	}
	client := agent.NewClient(base, reg.Secret)
	cfg := executor.Config{Client: client, Work: t.TempDir(), Secret: reg.Secret, Agent: map[string]string{
		"Agent.Id": strconv.FormatInt(reg.AgentID, 10), "Agent.Name": name, "Agent.OS": agent.OSName(),
		"Agent.OSArchitecture": agent.Arch(), "Agent.Version": "e2e", "Agent.HomeDirectory": t.TempDir()}}
	logs := &lockedWriter{}
	l := &agent.Loop{Client: client, Log: slog.New(slog.NewTextHandler(logs, nil)),
		Caps: agent.Capabilities(name, nil, nil), Heartbeat: time.Duration(reg.HeartbeatSeconds) * time.Second,
		PollWait: time.Duration(reg.PollWaitSeconds) * time.Second,
		Runner: func(ctx context.Context, ctl *executor.Control, raw json.RawMessage) (protocol.CompleteRequest, bool) {
			return executor.Run(ctx, cfg, ctl, raw)
		}}
	actx, cancel := context.WithCancel(ctx)
	ended := make(chan error, 1)
	go func() { ended <- l.Run(actx) }()
	stop = sync.OnceFunc(func() {
		cancel()
		<-ended
	})
	t.Cleanup(func() {
		stop()
		if t.Failed() {
			t.Logf("agent %s log:\n%s", name, logs.String())
		}
	})
	return stop
}

// dbVoid serves a fresh migrated database with no project on 127.0.0.1:8081 and returns its public
// URL. voidUsers fills it.
func dbVoid(t *testing.T) string {
	t.Helper()
	dbURL := storetest.Database(t, true)
	voidDB = connect(t, dbURL)
	url := "http://localhost:8081"
	startServe(t, map[string]string{"MZ_DATABASE_URL": dbURL, "MZ_LISTEN": "127.0.0.1:8081", "MZ_GIT_CACHE_DIR": t.TempDir(),
		"MZ_PUBLIC_URL": url, "MZ_MASTER_KEY": masterKey, "MZ_S3_BUCKET": "minzo-artifacts", "MZ_HEARTBEAT_TIMEOUT": "15s"})
	return url
}

// voidDB is the pool of the no-project server's database.
var voidDB *pgxpool.Pool

// voidUsers creates void.admin (global Admin) and void.user (no role) with a session each.
func voidUsers(t *testing.T, out webSeed, hash string) {
	t.Helper()
	for _, u := range []struct {
		name  string
		roles []store.Assignment
	}{{"void.admin", []store.Assignment{{Role: "admin"}}}, {"void.user", nil}} {
		var id int64
		if err := store.InTx(ctx, voidDB, func(tx pgx.Tx) error {
			created, err := store.CreateUser(ctx, tx, u.name, "", u.name, hash, false)
			if err != nil {
				return err
			}
			id = created.ID
			_, _, err = store.ReplaceRoles(ctx, tx, id, u.roles)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		session, sh := auth.NewSessionID()
		if err := store.CreateSession(ctx, voidDB, id, sh); err != nil {
			t.Fatal(err)
		}
		out.Users[u.name] = webPassword
		out.Sessions[u.name] = session
	}
}

// seedBackups makes the backup flows' bucket ci-backups, and the job seeded-nightly on destination
// seeded with one succeeded backup whose object is missing: the restore dialog can then be driven
// to the server's refusal, which never touches the database.
func seedBackups(t *testing.T, db *pgxpool.Pool) {
	b, err := objects.NewS3(ctx, objects.S3Options{Endpoint: os.Getenv("MZ_TEST_S3_ENDPOINT"), Bucket: "ci-backups", Region: "us-east-1"})
	if err == nil {
		err = b.EnsureBucket(ctx)
	}
	if err != nil {
		t.Fatal(err)
	}
	_, pub, err := backup.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	dest, err := store.SaveBackupDestination(ctx, db, store.BackupDestination{Name: "seeded", Bucket: "ci-backups", Prefix: "seeded"})
	if err != nil {
		t.Fatal(err)
	}
	job, err := store.SaveBackupJob(ctx, db, store.BackupJob{Name: "seeded-nightly", DestinationID: dest, Cron: "0 2 * * *", KeepLast: 7,
		Enabled: false, PublicKey: pub})
	if err != nil {
		t.Fatal(err)
	}
	run, err := store.StartBackup(ctx, db, job, "manual")
	if err == nil {
		err = store.FinishBackup(ctx, db, run.ID, "seeded/missing.minzo-backup", 4096, "")
	}
	if err != nil {
		t.Fatal(err)
	}
}
