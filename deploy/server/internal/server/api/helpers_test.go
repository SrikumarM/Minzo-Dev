// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/rbac"
	"github.com/batikair/pipelines/internal/server/secrets"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ctx = context.Background()

type env struct {
	t    *testing.T
	pool *pgxpool.Pool
	s    *Server
}

func newEnv(t *testing.T, extra ...route) *env { return newEnvWith(t, Options{}, extra...) }

// newEnvWith is newEnv with the agent settings of o.
func newEnvWith(t *testing.T, o Options, extra ...route) *env {
	t.Helper()
	pool := storetest.New(t)
	roles, err := rbac.NewCache(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	o.SessionTTL, o.Log = time.Hour, slog.New(slog.NewTextHandler(io.Discard, nil))
	if o.Sealer == nil {
		o.Sealer, _ = secrets.New(make([]byte, 32))
	}
	return &env{t: t, pool: pool, s: newServer(pool, roles, o, extra...)}
}

// password is the test password of every user that user creates.
func password(name string) string { return "password-of-" + name }

// user creates a user with password(name) and the given roles.
func (e *env) user(name string, roles ...store.Assignment) store.User {
	e.t.Helper()
	h, err := auth.HashPassword(ctx, password(name))
	if err != nil {
		e.t.Fatal(err)
	}
	u, err := store.CreateUser(ctx, e.pool, name, "", "", h, false)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, a := range roles {
		if a.Project != "" {
			store.CreateProject(ctx, e.pool, a.Project) // may exist already
		}
		var pid *int64
		e.pool.QueryRow(ctx, "SELECT id FROM projects WHERE name = $1", a.Project).Scan(&pid)
		if _, err := e.pool.Exec(ctx, "INSERT INTO user_roles (user_id, role_id, project_id) VALUES ($1, $2, $3)", u.ID, a.Role, pid); err != nil {
			e.t.Fatal(err)
		}
	}
	return u
}

func global(role string) store.Assignment { return store.Assignment{Role: role} }

// session signs u in without the login route, so tests do not trip the login limit.
func (e *env) session(u store.User) string {
	e.t.Helper()
	v, h := auth.NewSessionID()
	if err := store.CreateSession(ctx, e.pool, u.ID, h); err != nil {
		e.t.Fatal(err)
	}
	return v
}

func (e *env) token(u store.User) string {
	e.t.Helper()
	v, h := auth.NewToken()
	if _, err := store.CreateToken(ctx, e.pool, u.ID, "test", h, 90); err != nil {
		e.t.Fatal(err)
	}
	return v
}

// req describes one request. cookie and bearer pick the credential; csrf sends
// X-Requested-With: ci.
type req struct {
	method, path string
	body         any
	cookie       string
	bearer       string
	csrf         bool
	addr         string
	headers      map[string]string
}

type resp struct {
	*httptest.ResponseRecorder
	t *testing.T
}

func (e *env) do(r req) resp {
	e.t.Helper()
	var body io.Reader
	switch b := r.body.(type) {
	case nil:
	case string:
		body = strings.NewReader(b)
	case form:
		body = strings.NewReader(b.data)
		r.headers = maps.Clone(r.headers)
		if r.headers == nil {
			r.headers = map[string]string{}
		}
		r.headers["Content-Type"] = b.contentType
	default:
		j, _ := json.Marshal(b)
		body = bytes.NewReader(j)
	}
	hr := httptest.NewRequest(r.method, r.path, body)
	if r.cookie != "" {
		hr.AddCookie(&http.Cookie{Name: auth.CookieName, Value: r.cookie})
	}
	if r.bearer != "" {
		hr.Header.Set("Authorization", "Bearer "+r.bearer)
	}
	if r.csrf {
		hr.Header.Set("X-Requested-With", "ci")
	}
	if r.addr != "" {
		hr.RemoteAddr = net.JoinHostPort(r.addr, "40000")
	}
	for k, v := range r.headers {
		hr.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.s.ServeHTTP(rec, hr)
	return resp{rec, e.t}
}

// json decodes the body into a map.
func (r resp) json() map[string]any {
	r.t.Helper()
	var m map[string]any
	if err := json.Unmarshal(r.Body.Bytes(), &m); err != nil {
		r.t.Fatalf("body %q: %v", r.Body.String(), err)
	}
	return m
}

// code returns the error code of an error body.
func (r resp) code() string {
	e, _ := r.json()["error"].(map[string]any)
	s, _ := e["code"].(string)
	return s
}

// want fails the test unless the status is status.
func (r resp) want(status int) resp {
	r.t.Helper()
	if r.Code != status {
		r.t.Fatalf("status %d, want %d: %s", r.Code, status, r.Body.String())
	}
	return r
}

// login posts a login and returns the session cookie value, or "".
func (e *env) login(name, pw, addr string) (resp, string) {
	e.t.Helper()
	r := e.do(req{method: "POST", path: "/api/auth/login", body: map[string]string{"username": name, "password": pw}, csrf: true, addr: addr})
	for _, c := range r.Result().Cookies() {
		if c.Name == auth.CookieName && c.Value != "" {
			return r, c.Value
		}
	}
	return r, ""
}

// audits returns the audit rows with action, oldest first.
func (e *env) audits(action string) []store.Event {
	e.t.Helper()
	es, err := store.ListAudit(ctx, e.pool, store.AuditFilter{Action: action, Limit: 200})
	if err != nil {
		e.t.Fatal(err)
	}
	for i, j := 0, len(es)-1; i < j; i, j = i+1, j-1 {
		es[i], es[j] = es[j], es[i]
	}
	return es
}
