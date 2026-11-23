// SPDX-License-Identifier: Apache-2.0

package demoseed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/checks"
	"minzo.dev/minzo/internal/server/compiler"
	"minzo.dev/minzo/internal/server/gitprovider"
	"minzo.dev/minzo/internal/server/secrets"
	"minzo.dev/minzo/internal/server/store"
)

// Options are the settings Seed needs.
type Options struct {
	// MasterKey seals the demo connection, variable group and secure file secrets (MZ_MASTER_KEY).
	MasterKey []byte
	// Password is every demo user's password; "": a generated one, returned once (MZ_DEMO_PASSWORD).
	Password string
}

// Result says what a Seed did. Created is the number of records it wrote, 0 for a database that
// already holds the demo data. Password is the generated password; "" when none was needed or
// Options gave one.
type Result struct {
	Created  int
	Password string
}

// failure carries an error through the seeding code, which stops at the first one.
type failure struct{ err error }

func must[T any](v T, err error) T {
	if err != nil {
		panic(failure{err})
	}
	return v
}

func must0(err error) { must(0, err) }

// seeder holds one Seed run: everything it writes goes through tx, so a failure leaves nothing.
type seeder struct {
	ctx      context.Context
	tx       pgx.Tx
	o        Options
	sealer   *secrets.Sealer
	compiler *compiler.Compiler
	now      time.Time
	hash     string // of the demo password, computed when the first user is made
	password string // the generated one
	admin    int64  // demo.admin
	created  int
	runIDs   map[int64][]int64 // the runs of each pipeline this seed made, oldest first
}

// Seed writes the demo data that is missing, by natural key, and leaves what exists alone: run
// twice it changes nothing the second time. It does not look at the guards; call Check first.
// There is no reset, because audit rows cannot be deleted; drop the database instead.
func Seed(ctx context.Context, pool *pgxpool.Pool, o Options) (res Result, err error) {
	sealer, err := secrets.New(o.MasterKey)
	if err != nil {
		return res, err
	}
	comp, err := compiler.New()
	if err != nil {
		return res, err
	}
	s := &seeder{ctx: ctx, o: o, sealer: sealer, compiler: comp, now: time.Now(), runIDs: map[int64][]int64{}}
	err = store.InTx(ctx, pool, func(tx pgx.Tx) (err error) {
		defer func() {
			if r := recover(); r != nil {
				f, ok := r.(failure)
				if !ok {
					panic(r)
				}
				err = f.err
			}
		}()
		s.tx = tx
		must0(store.XactLock(ctx, tx, store.LockBootstrap)) // one seeder at a time, and not beside bootstrap-admin
		s.seed()
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	return Result{Created: s.created, Password: s.password}, nil
}

func (s *seeder) seed() {
	s.roles()
	s.adminUser()
	s.projects()
	s.users()
	s.pools()
	s.environments()
	s.access()
	s.connections()
	s.library()
	s.pipelines()
	s.history()
	s.retention()
}

func (s *seeder) missing(q string, args ...any) bool {
	var none bool
	must0(s.tx.QueryRow(s.ctx, "SELECT NOT EXISTS ("+q+")", args...).Scan(&none))
	return none
}

// id returns the id the query q selects; the seed has written it earlier or an earlier run did.
func (s *seeder) id(q string, args ...any) int64 {
	var id int64
	must0(s.tx.QueryRow(s.ctx, q, args...).Scan(&id))
	return id
}

// audit writes the audit row of one created record, as demo.admin once that user exists, and
// counts the record.
func (s *seeder) audit(action, target, id string, data map[string]any) {
	if data == nil {
		data = map[string]any{}
	}
	data["demo"] = true
	must0(store.Audit(s.ctx, s.tx, store.Event{ActorID: s.admin, Action: action, TargetType: target, TargetID: id, Data: data}))
	s.created++
}

func itoa(n int64) string { return fmt.Sprint(n) }

func (s *seeder) projects() {
	for _, n := range []string{"Demo-Shop", "Demo-Platform"} {
		if s.missing("SELECT FROM projects WHERE lower(name) = lower($1)", n) {
			p := must(store.CreateProject(s.ctx, s.tx, n))
			s.audit("project.create", "project", itoa(p.ID), map[string]any{"name": n})
		}
	}
}

func (s *seeder) environments() {
	approval := `{"approverRoles":["release_manager"],"minApprovals":1,"timeoutMinutes":1440,"instructions":"Check the change ticket before releasing."}`
	// The order of this list is the delivery path each project's environment page draws, because
	// CreateEnvironmentBy appends: Demo-Shop reads staging, vm-farm, Production.
	for _, e := range []struct {
		project, name string
		production    bool
		checks        []checks.Check
	}{
		{"Demo-Shop", "staging", false, []checks.Check{{Kind: checks.BranchControlKind, Config: json.RawMessage(`{"allowedBranches":["main","develop"]}`)}}},
		{"Demo-Shop", "vm-farm", false, nil},
		{"Demo-Shop", "Production", true, []checks.Check{
			{Kind: checks.BranchControlKind, Config: json.RawMessage(`{"allowedBranches":["main"]}`)},
			{Kind: checks.ApprovalKind, Config: json.RawMessage(approval)}}},
		{"Demo-Platform", "staging", false, nil},
	} {
		if !s.missing(`SELECT FROM environments e JOIN projects p ON p.id = e.project_id
			WHERE p.name = $1 AND lower(e.name) = lower($2)`, e.project, e.name) {
			continue
		}
		env := must(store.CreateEnvironmentBy(s.ctx, s.tx, e.project, e.name, &s.admin, e.production))
		s.audit("environment.create", "environment", itoa(env.ID), map[string]any{"project": e.project, "name": e.name,
			"position": env.Position, "production": e.production})
		if len(e.checks) == 0 {
			continue
		}
		list := must(checks.Validate(e.checks, func(string) bool { return true }))
		var kinds, configs []string
		for _, c := range list {
			kinds, configs = append(kinds, c.Kind), append(configs, string(c.Config))
		}
		_, _, err := store.ReplaceChecks(s.ctx, s.tx, env.ID, kinds, configs)
		must0(err)
		s.audit("environment.checks.update", "environment", itoa(env.ID), map[string]any{"project": e.project, "kinds": kinds})
	}
}

// connections writes one connection for each git host kind, under the reserved .invalid domain,
// with sealed demo credentials. None reports status or polls, so nothing ever calls a host.
func (s *seeder) connections() {
	hook := s.sealer.Seal(gitprovider.WebhookSecretPurpose, []byte("demo-webhook-secret"))
	for _, c := range []struct{ project, name, kind, url string }{
		{"Demo-Shop", "shop-github", gitprovider.GitHub, "https://github.invalid"},
		{"Demo-Shop", "shop-devops", gitprovider.MSGit, "https://devops.invalid"},
		{"Demo-Platform", "platform-gitlab", gitprovider.GitLab, "https://gitlab.invalid"},
		{"Demo-Platform", "platform-git", gitprovider.GenericGit, "https://git.invalid"},
	} {
		if _, err := store.ConnectionByName(s.ctx, s.tx, c.project, c.name); !errors.Is(err, store.ErrNotFound) {
			must0(err)
			continue
		}
		creds := gitprovider.Auth{Token: "demo-not-a-token"}
		conn := store.Connection{Project: c.project, Name: c.name, Kind: c.kind, URL: c.url, TriggerMode: "webhook",
			PollIntervalSeconds: 60, CreatedBy: &s.admin}
		if c.kind == gitprovider.GenericGit {
			creds = gitprovider.Auth{}
		}
		conn.Auth = gitprovider.SealAuth(s.sealer, creds)
		if c.kind == gitprovider.GitHub {
			conn.WebhookSecret = hook
		}
		conn = must(store.CreateConnection(s.ctx, s.tx, conn))
		s.audit("connection.create", "connection", itoa(conn.ID), map[string]any{"project": c.project, "name": c.name, "kind": c.kind,
			"url": c.url, "auth": true})
	}
}

func (s *seeder) library() {
	plain, secret := func(v string) store.GroupVariable { return store.GroupVariable{Value: &v} }, store.GroupVariable{IsSecret: true}
	for _, g := range []struct {
		name string
		vars map[string]store.GroupVariable
		seal map[string]string
	}{
		{"shop-settings", map[string]store.GroupVariable{"API_URL": plain("https://api.shop.invalid"), "REGION": plain("eu-west")}, nil},
		{"shop-secrets", map[string]store.GroupVariable{"DB_PASSWORD": secret, "SMTP_USER": plain("mailer")}, map[string]string{"DB_PASSWORD": "demo-db-password"}},
	} {
		if !s.missing("SELECT FROM variable_groups g JOIN projects p ON p.id = g.project_id WHERE p.name = 'Demo-Shop' AND lower(g.name) = lower($1)", g.name) {
			continue
		}
		vg := store.VariableGroup{Project: "Demo-Shop", Name: g.name, Variables: g.vars, CreatedBy: &s.admin}
		if g.seal != nil {
			sealed := must(json.Marshal(g.seal))
			vg.Secrets = s.sealer.Seal(secrets.VariableGroupPurpose, sealed)
		}
		vg = must(store.CreateVariableGroup(s.ctx, s.tx, vg))
		s.audit("variablegroup.create", "variablegroup", itoa(vg.ID), map[string]any{"project": "Demo-Shop", "name": g.name})
	}
	for _, f := range []string{"signing.keystore", "release-notes.tpl"} {
		if !s.missing("SELECT FROM secure_files f JOIN projects p ON p.id = f.project_id WHERE p.name = 'Demo-Shop' AND lower(f.name) = lower($1)", f) {
			continue
		}
		body := []byte("demo placeholder for " + f)
		sf := must(store.CreateSecureFile(s.ctx, s.tx, store.SecureFile{Project: "Demo-Shop", Name: f, Size: int64(len(body)),
			Content: s.sealer.Seal(secrets.SecureFilePurpose, body)}, s.admin))
		s.audit("securefile.upload", "securefile", itoa(sf.ID), map[string]any{"project": "Demo-Shop", "name": f, "size": len(body)})
	}
}

func (s *seeder) passwordHash() string {
	if s.hash == "" {
		pw := s.o.Password
		if pw == "" {
			pw = auth.OneTimePassword()
			s.password = pw
		}
		s.hash = must(auth.HashPassword(s.ctx, pw))
	}
	return s.hash
}
