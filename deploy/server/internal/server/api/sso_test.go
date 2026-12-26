// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/base32"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/auth/oidctest"
	"minzo.dev/minzo/internal/server/store"
)

// requireMFA is the default sign-in policy with the two-step switch set: every policy number is
// outside its range in the zero value, which the table's CHECK constraints refuse (ADR 0057).
func requireMFA(on bool) store.AuthSettings {
	st := store.AuthDefaults
	st.RequireMFA = on
	return st
}

// ssoMatrixRows are the matrix rows of the sign-in routes; matrixRows appends them. The provider
// routes use an issuer on loopback without "allow private", so Test never leaves the host.
func ssoMatrixRows() []matrixRow {
	body := func(f *fixtures) map[string]any {
		return map[string]any{"name": "m" + f.next(), "issuer": "https://127.0.0.1:1", "clientId": "c", "clientSecret": "s", "enabled": true}
	}
	provider := func(f *fixtures) int64 {
		id, err := store.SaveOIDCProvider(ctx, f.e.pool, store.OIDCProvider{Name: "x" + f.next(), Issuer: "https://127.0.0.1:1", ClientID: "c",
			Secret: f.e.s.opts.Sealer.Seal(oidcSecretPurpose, []byte("s")), Scopes: "openid"})
		if err != nil {
			f.e.t.Fatal(err)
		}
		return id
	}
	secret := []byte("12345678901234567890")
	mfa := func(f *fixtures, u store.User, confirmed bool) {
		f.e.pool.Exec(ctx, "DELETE FROM user_mfa WHERE user_id = $1", u.ID)
		f.e.pool.Exec(ctx, "INSERT INTO user_mfa (user_id, secret, confirmed_at) VALUES ($1, $2, CASE WHEN $3 THEN now() END)",
			u.ID, f.e.s.opts.Sealer.Seal(mfaSecretPurpose, secret), confirmed)
	}
	code := func() string { return auth.TOTPCode(secret, time.Now()) }
	// two consecutive codes of a device 3 minutes fast
	pair := func() map[string]string {
		at := time.Now().Add(3 * time.Minute)
		return map[string]string{"code1": auth.TOTPCode(secret, at), "code2": auth.TOTPCode(secret, at.Add(30*time.Second))}
	}
	return []matrixRow{
		{"GET", "/api/auth/sso", "yyyyyyyy", static("/api/auth/sso", nil)},
		{"POST", "/api/auth/oidc/{id}/start", "hhhhhhhh", static("/api/auth/oidc/999999/start", map[string]string{})},
		{"POST", "/api/auth/mfa", "vvvvvvvv", static("/api/auth/mfa", map[string]string{})},
		{"GET", "/api/auth/providers", "ynnnnnnn", static("/api/auth/providers", nil)},
		{"POST", "/api/auth/providers", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) { return "/api/auth/providers", body(f) }},
		{"PUT", "/api/auth/providers/{id}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/auth/providers/" + itoa(provider(f)), body(f)
		}},
		{"DELETE", "/api/auth/providers/{id}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/auth/providers/" + itoa(provider(f)), nil
		}},
		{"POST", "/api/auth/providers/{id}/test", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/auth/providers/" + itoa(provider(f)) + "/test", nil
		}},
		{"GET", "/api/auth/settings", "ynnnnnnn", static("/api/auth/settings", nil)},
		{"PUT", "/api/auth/settings", "ynnnnnnn", static("/api/auth/settings", map[string]bool{"requireMfa": false})},
		{"GET", "/api/mfa/users", "ynnnnnnn", static("/api/mfa/users", nil)},
		{"GET", "/api/me/mfa", "yyyyyyyy", static("/api/me/mfa", nil)},
		{"POST", "/api/me/mfa", "yyyyyyyy", func(f *fixtures, u store.User) (string, any) {
			f.e.pool.Exec(ctx, "DELETE FROM user_mfa WHERE user_id = $1", u.ID)
			return "/api/me/mfa", nil
		}},
		{"POST", "/api/me/mfa/confirm", "yyyyyyyy", func(f *fixtures, u store.User) (string, any) {
			mfa(f, u, false)
			return "/api/me/mfa/confirm", map[string]string{"code": code()}
		}},
		{"DELETE", "/api/me/mfa", "yyyyyyyy", func(f *fixtures, u store.User) (string, any) {
			mfa(f, u, true)
			return "/api/me/mfa", map[string]string{"code": code()}
		}},
		{"POST", "/api/users/{id}/mfa-reset", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			mfa(f, f.target, true)
			return "/api/users/" + itoa(f.target.ID) + "/mfa-reset", nil
		}},
		{"POST", "/api/me/mfa/resync", "yyyyyyyy", func(f *fixtures, u store.User) (string, any) {
			mfa(f, u, true)
			return "/api/me/mfa/resync", pair()
		}},
		{"POST", "/api/me/mfa/reset", "yyyyyyyy", func(f *fixtures, u store.User) (string, any) {
			mfa(f, u, true)
			store.InTx(ctx, f.e.pool, func(tx pgx.Tx) error { return store.SetPassword(ctx, tx, u.ID, f.pwHash, false) })
			return "/api/me/mfa/reset", map[string]string{"password": "matrix-password-1", "code": code()}
		}},
		{"POST", "/api/users/{id}/mfa-resync", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			mfa(f, f.target, true)
			return "/api/users/" + itoa(f.target.ID) + "/mfa-resync", pair()
		}},
	}
}

// ssoEnv is an api env with a fake provider configured as provider id.
type ssoEnv struct {
	*env
	idp   *oidctest.Provider
	id    int64
	admin store.User
}

func newSSOEnv(t *testing.T) *ssoEnv {
	idp := oidctest.New("minzo", "s3cret:&")
	t.Cleanup(idp.Close)
	e := newEnvWith(t, Options{PublicURL: "https://ci.example", OIDC: &auth.OIDC{Client: idp.Client()}})
	admin := e.user("root", global("admin"))
	store.CreateProject(ctx, e.pool, "web")
	r := e.do(req{method: "POST", path: "/api/auth/providers", cookie: e.session(admin), csrf: true, body: map[string]any{
		"name": "Corp", "issuer": idp.URL, "clientId": "minzo", "clientSecret": "s3cret:&", "enabled": true, "allowPrivate": true,
		"groupClaim": "groups", "autoCreate": true,
		"groupRoles": []map[string]string{{"group": "ci-admins", "role": "admin"}, {"group": "web-devs", "role": "developer", "project": "WEB"}},
	}}).want(http.StatusCreated)
	m := r.json()
	if _, leaked := m["clientSecret"]; leaked || strings.Contains(r.Body.String(), "s3cret") {
		t.Fatal("the client secret came back:", r.Body.String())
	}
	return &ssoEnv{env: e, idp: idp, id: int64(m["id"].(float64)), admin: admin}
}

// signIn runs the browser's part of a sign-in as the provider's current user and returns the
// callback's answer and the session cookie it set.
func (e *ssoEnv) signIn(next string, tamper func(q url.Values)) (*http.Response, string) {
	e.t.Helper()
	r := e.do(req{method: "POST", path: "/api/auth/oidc/" + itoa(e.id) + "/start", csrf: true, body: map[string]string{"next": next}}).want(http.StatusOK)
	var state *http.Cookie
	for _, c := range r.Result().Cookies() {
		if c.Name == oidcCookie {
			state = c
		}
	}
	if state == nil || state.SameSite != http.SameSiteLaxMode || !state.Secure || !state.HttpOnly || state.Path != "/" {
		e.t.Fatalf("state cookie %+v", state)
	}
	authURL := r.json()["url"].(string)
	hc := e.idp.Client()
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	ar, err := hc.Get(authURL)
	if err != nil {
		e.t.Fatal(err)
	}
	back, _ := url.Parse(ar.Header.Get("Location"))
	if back.Host != "ci.example" || back.Path != callbackPath {
		e.t.Fatalf("redirected to %s", back)
	}
	q := back.Query()
	if tamper != nil {
		tamper(q)
	}
	hr, _ := http.NewRequest("GET", callbackPath+"?"+q.Encode(), nil)
	hr.AddCookie(state)
	hr.RemoteAddr = "192.0.2.50:4000"
	rec := newRecorder()
	e.s.ServeHTTP(rec, hr)
	res := rec.Result()
	for _, c := range res.Cookies() {
		if c.Name == auth.CookieName && c.Value != "" {
			return res, c.Value
		}
	}
	return res, ""
}

func TestOIDCSignIn(t *testing.T) {
	e := newSSOEnv(t)

	// The sign-in page lists the provider.
	b := e.do(req{method: "GET", path: "/api/auth/sso", csrf: true}).want(http.StatusOK).Body.String()
	if !strings.Contains(b, "Sign in with Corp") {
		t.Fatal(b)
	}

	// A first sign-in creates the user, maps the groups and lands on next.
	e.idp.SetUser(map[string]any{"sub": "u-1", "email": "Ana@corp.example", "email_verified": true, "name": "Ana Lim",
		"preferred_username": "ana@corp.example", "groups": []string{"web-devs", "ci-admins"}})
	res, cookie := e.signIn("/runs?x=1", nil)
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/runs?x=1" || cookie == "" {
		t.Fatalf("callback %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	me := e.do(req{method: "GET", path: "/api/me", cookie: cookie}).want(http.StatusOK).Body.String()
	if !strings.Contains(me, `"username":"ana"`) || !strings.Contains(me, `"role":"admin"`) || !strings.Contains(me, `"project":"web"`) {
		t.Fatal(me)
	}
	if es := e.audits("auth.login"); len(es) != 1 || es[0].Data["via"] != "oidc" {
		t.Fatalf("auth.login rows %+v", es)
	}
	u, _ := store.UserByName(ctx, e.pool, "ana")

	// An admin's hand-made assignment survives; a group the token no longer names is removed.
	store.CreateProject(ctx, e.pool, "other")
	if _, err := e.pool.Exec(ctx, "INSERT INTO user_roles (user_id, role_id, project_id) SELECT $1, 'viewer', id FROM projects WHERE name = 'other'", u.ID); err != nil {
		t.Fatal(err)
	}
	e.idp.SetUser(map[string]any{"sub": "u-1", "email": "ana@corp.example", "email_verified": true, "groups": []string{"ci-admins"}})
	if _, c := e.signIn("/", nil); c == "" {
		t.Fatal("second sign-in failed")
	}
	u, _ = store.UserByID(ctx, e.pool, u.ID)
	if len(u.Roles) != 2 || u.Roles[0] != globalAdmin || u.Roles[1] != (store.Assignment{Role: "viewer", Project: "other"}) {
		t.Fatalf("roles %+v", u.Roles)
	}
	// A token without the group claim changes nothing.
	e.idp.SetUser(map[string]any{"sub": "u-1"})
	e.signIn("/", nil)
	if u2, _ := store.UserByID(ctx, e.pool, u.ID); len(u2.Roles) != 2 {
		t.Fatalf("roles changed without a group claim: %+v", u2.Roles)
	}

	// Every matching group gives its role, also two in one place (ADR 0072). One the user holds by hand
	// already stays theirs: it does not fail the sign-in and does not go with the group.
	mapped := func(groups ...string) []store.Assignment {
		t.Helper()
		e.idp.SetUser(map[string]any{"sub": "u-1", "groups": groups})
		if _, c := e.signIn("/", nil); c == "" {
			t.Fatalf("no sign-in with the groups %v", groups)
		}
		u, _ := store.UserByID(ctx, e.pool, u.ID)
		return u.Roles
	}
	e.do(req{method: "PUT", path: "/api/auth/providers/" + itoa(e.id), cookie: e.session(e.admin), csrf: true, body: map[string]any{
		"name": "Corp", "issuer": e.idp.URL, "clientId": "minzo", "enabled": true, "allowPrivate": true, "autoCreate": true, "groupClaim": "groups",
		"groupRoles": []map[string]string{{"group": "ci-admins", "role": "admin"}, {"group": "web-devs", "role": "developer", "project": "web"},
			{"group": "web-leads", "role": "release_manager", "project": "web"}, {"group": "web-all", "role": "developer", "project": "web"},
			{"group": "other-all", "role": "viewer", "project": "other"}}}}).want(http.StatusOK)
	viewer, dev, lead := store.Assignment{Role: "viewer", Project: "other"}, store.Assignment{Role: "developer", Project: "web"}, store.Assignment{Role: "release_manager", Project: "web"}
	if got := mapped("web-devs", "web-all", "web-leads", "other-all"); !slices.Equal(got, []store.Assignment{viewer, dev, lead}) {
		t.Fatalf("roles of four groups %+v", got)
	}
	if got := mapped("web-leads"); !slices.Equal(got, []store.Assignment{viewer, lead}) {
		t.Fatalf("roles of one group %+v", got)
	}

	// Deleting the last mapping takes back what the mappings gave, also from a token without the claim;
	// the hand-made role stays.
	e.do(req{method: "PUT", path: "/api/auth/providers/" + itoa(e.id), cookie: e.session(e.admin), csrf: true, body: map[string]any{
		"name": "Corp", "issuer": e.idp.URL, "clientId": "minzo", "enabled": true, "allowPrivate": true, "autoCreate": true}}).want(http.StatusOK)
	e.signIn("/", nil)
	if u2, _ := store.UserByID(ctx, e.pool, u.ID); len(u2.Roles) != 1 || u2.Roles[0] != (store.Assignment{Role: "viewer", Project: "other"}) {
		t.Fatalf("roles after the last mapping went: %+v", u2.Roles)
	}

	// An SSO session is not asked for the local second factor, even when it is required.
	store.SetAuthSettings(ctx, e.pool, requireMFA(true))
	_, c := e.signIn("/", nil)
	e.do(req{method: "GET", path: "/api/projects", cookie: c}).want(http.StatusOK)
	store.SetAuthSettings(ctx, e.pool, requireMFA(false))

	// An open redirect in next is dropped.
	if res, _ := e.signIn("//evil.example/x", nil); res.Header.Get("Location") != "/" {
		t.Fatal(res.Header.Get("Location"))
	}
}

func TestSafeNext(t *testing.T) {
	for in, want := range map[string]string{"/runs?x=1": "/runs?x=1", "/p/web": "/p/web", "/\t/evil.example": "/", "/\t\\evil": "/",
		`/\evil`: "/", "//evil": "/", "https://x": "/", "": "/", "/a\x7f": "/", "/a\nb": "/"} {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOIDCSignInRefusals(t *testing.T) {
	e := newSSOEnv(t)
	e.idp.SetUser(map[string]any{"sub": "u-9", "email": "x@corp.example", "email_verified": true})
	fail := func(want string, tamper func(url.Values)) {
		t.Helper()
		res, c := e.signIn("/", tamper)
		if c != "" || res.Header.Get("Location") != "/login?sso_error="+want {
			t.Fatalf("got %s, cookie %q; want %s", res.Header.Get("Location"), c, want)
		}
	}
	fail("expired", func(q url.Values) { q.Set("state", "forged") })
	fail("provider", func(q url.Values) { q.Set("code", "replayed") })
	fail("denied", func(q url.Values) { q.Set("error", "access_denied") })

	// Allowed domains need a verified email in one of them.
	e.pool.Exec(ctx, "UPDATE oidc_providers SET allowed_domains = '{corp.example}'")
	e.idp.SetUser(map[string]any{"sub": "u-9", "email": "x@corp.example", "email_verified": false})
	fail("domain", nil)

	// Without auto-create, an unknown account is refused, and linking needs a verified email.
	e.pool.Exec(ctx, "UPDATE oidc_providers SET auto_create = false, allowed_domains = '{}'")
	e.idp.SetUser(map[string]any{"sub": "u-9", "email": "dev@corp.example", "email_verified": true})
	fail("no_account", nil)
	dev := e.user("dev")
	e.pool.Exec(ctx, "UPDATE users SET email = 'Dev@corp.example', sso_login = true WHERE id = $1", dev.ID)
	e.pool.Exec(ctx, "UPDATE oidc_providers SET link_by_email = true")
	e.idp.SetUser(map[string]any{"sub": "u-9", "email": "dev@corp.example", "email_verified": false})
	fail("no_account", nil)
	e.idp.SetUser(map[string]any{"sub": "u-9", "email": "dev@corp.example", "email_verified": true})
	if _, c := e.signIn("/", nil); c == "" {
		t.Fatal("link by verified email failed")
	}
	if es := e.audits("user.identity_link"); len(es) != 1 || es[0].TargetID != itoa(dev.ID) {
		t.Fatalf("link rows %+v", es)
	}

	// A disabled user is refused; a disabled provider is refused and not listed.
	e.pool.Exec(ctx, "UPDATE users SET disabled = true WHERE id = $1", dev.ID)
	fail("disabled", nil)
	e.pool.Exec(ctx, "UPDATE oidc_providers SET enabled = false")
	if b := e.do(req{method: "GET", path: "/api/auth/sso", csrf: true}).Body.String(); strings.Contains(b, "Corp") {
		t.Fatal(b)
	}
	e.do(req{method: "POST", path: "/api/auth/oidc/" + itoa(e.id) + "/start", csrf: true, body: map[string]string{}}).want(http.StatusNotFound)
	for _, ev := range e.audits("auth.login_failed") {
		if s := ev.Data["reason"].(string); strings.Contains(s, "secret") || strings.Contains(s, ".") {
			t.Fatalf("reason %q", s)
		}
	}
}

func TestOIDCProviderAdmin(t *testing.T) {
	e := newSSOEnv(t)
	c := e.session(e.admin)
	path := "/api/auth/providers/" + itoa(e.id)
	// Test fetches discovery.
	if m := e.do(req{method: "POST", path: path + "/test", cookie: c, csrf: true}).want(http.StatusOK).json(); m["ok"] != true {
		t.Fatal(m)
	}
	// An empty secret on update keeps the stored one.
	p0, _ := store.GetOIDCProvider(ctx, e.pool, e.id)
	e.do(req{method: "PUT", path: path, cookie: c, csrf: true, body: map[string]any{"name": "Corp", "issuer": e.idp.URL, "clientId": "minzo",
		"enabled": true, "allowPrivate": true}}).want(http.StatusOK)
	p1, _ := store.GetOIDCProvider(ctx, e.pool, e.id)
	if string(p0.Secret) != string(p1.Secret) {
		t.Fatal("secret changed")
	}
	// A new issuer needs the secret again: the stored one is never sent somewhere else.
	moved := map[string]any{"name": "Corp", "issuer": "https://other.example", "clientId": "minzo", "enabled": false}
	e.do(req{method: "PUT", path: path, cookie: c, csrf: true, body: moved}).want(http.StatusBadRequest)
	if p, _ := store.GetOIDCProvider(ctx, e.pool, e.id); p.Issuer != e.idp.URL {
		t.Fatalf("issuer changed to %q", p.Issuer)
	}
	moved["clientSecret"] = "new-secret"
	e.do(req{method: "PUT", path: path, cookie: c, csrf: true, body: moved}).want(http.StatusOK)
	e.do(req{method: "PUT", path: path, cookie: c, csrf: true, body: map[string]any{"name": "Corp", "issuer": e.idp.URL, "clientId": "minzo",
		"clientSecret": "s3cret:&", "enabled": true, "allowPrivate": true}}).want(http.StatusOK)
	for _, bad := range []map[string]any{
		{"name": "x", "issuer": "http://idp.example", "clientId": "c", "clientSecret": "s"},
		{"name": "x", "issuer": "https://idp.example", "clientId": "c", "clientSecret": "s", "scopes": "profile"},
		{"name": "x", "issuer": "https://idp.example", "clientId": "c", "clientSecret": "s", "groupClaim": "g", "groupRoles": []map[string]string{{"group": "a", "role": "nope"}}},
		{"name": "x", "issuer": "https://idp.example", "clientId": "c", "clientSecret": "s", "allowedDomains": []string{"not a domain"}},
		{"name": "x", "issuer": "https://idp.example", "clientId": "c"},
	} {
		e.do(req{method: "POST", path: "/api/auth/providers", cookie: c, csrf: true, body: bad}).want(http.StatusBadRequest)
	}
	// Without "allow private", a loopback issuer is refused by the guard.
	e2 := newEnvWith(t, Options{PublicURL: "https://ci.example"})
	a2 := e2.user("root", global("admin"))
	r := e2.do(req{method: "POST", path: "/api/auth/providers", cookie: e2.session(a2), csrf: true, body: map[string]any{"name": "Corp",
		"issuer": e.idp.URL, "clientId": "c", "clientSecret": "s", "enabled": true}}).want(http.StatusCreated)
	m := e2.do(req{method: "POST", path: "/api/auth/providers/" + itoa(int64(r.json()["id"].(float64))) + "/test", cookie: e2.session(a2), csrf: true}).json()
	if m["ok"] != false || !strings.Contains(m["error"].(string), "not allowed") {
		t.Fatal(m)
	}
	// Delete keeps the users; the mapping's assignments become hand-made.
	e.idp.SetUser(map[string]any{"sub": "u-1", "email": "a@corp.example", "email_verified": true, "groups": []string{"web-devs"}})
	e.signIn("/", nil)
	e.do(req{method: "DELETE", path: path, cookie: c, csrf: true}).want(http.StatusNoContent)
	var src string
	e.pool.QueryRow(ctx, "SELECT source FROM user_roles ur JOIN users u ON u.id = ur.user_id WHERE u.username = 'a'").Scan(&src)
	if src != "" {
		t.Fatalf("source %q", src)
	}
	for _, a := range []string{"auth.oidc_provider_create", "auth.oidc_provider_update", "auth.oidc_provider_delete"} {
		if len(e.audits(a)) == 0 {
			t.Errorf("no %s row", a)
		}
	}
}

// TestOIDCProviderMappingNoEscalation checks that a group-to-role mapping is held to the same
// escalation guard as assigning the role to a user: an auth.manage holder cannot map a group to a
// role whose grants they do not themselves hold (F2).
func TestOIDCProviderMappingNoEscalation(t *testing.T) {
	e := newSSOEnv(t)
	e.role("authmgr", map[string]string{"auth.manage": "all", "auth.view": "all"})
	e.role("authviewer", map[string]string{"auth.view": "all"})
	c := e.session(e.user("mgr", global("authmgr")))
	// Only an Admin adds a provider; the manager then edits its mappings.
	path := "/api/auth/providers/" + itoa(int64(e.do(req{method: "POST", path: "/api/auth/providers", cookie: e.session(e.admin), csrf: true,
		body: map[string]any{"name": "Corp2", "issuer": "https://idp2.example", "clientId": "c", "clientSecret": "s"}}).
		want(http.StatusCreated).json()["id"].(float64)))
	mapTo := func(role string) resp {
		return e.do(req{method: "PUT", path: path, cookie: c, csrf: true, body: map[string]any{
			"name": "Corp2", "issuer": "https://idp2.example", "clientId": "c",
			"groupClaim": "g", "groupRoles": []map[string]string{{"group": "x", "role": role}}}})
	}
	// Mapping a group to admin grants Admin on sign-in; the caller cannot cover it.
	if r := mapTo("admin").want(http.StatusForbidden); !strings.Contains(r.Body.String(), "you do not hold") {
		t.Fatal(r.Body.String())
	}
	// A role whose only grant the caller holds (auth.view) is allowed.
	mapTo("authviewer").want(http.StatusOK)
}

// enrol sets up a second factor for u through the API and returns the secret and recovery codes.
func enrol(e *env, cookie string) ([]byte, []string) {
	e.t.Helper()
	m := e.do(req{method: "POST", path: "/api/me/mfa", cookie: cookie, csrf: true}).want(http.StatusOK).json()
	secret, err := base32Decode(m["secret"].(string))
	if err != nil || !strings.HasPrefix(m["uri"].(string), "otpauth://totp/Minzo%20Dev:") {
		e.t.Fatal(m, err)
	}
	e.do(req{method: "POST", path: "/api/me/mfa/confirm", cookie: cookie, csrf: true, body: map[string]string{"code": "000000"}}).want(http.StatusBadRequest)
	r := e.do(req{method: "POST", path: "/api/me/mfa/confirm", cookie: cookie, csrf: true,
		body: map[string]string{"code": auth.TOTPCode(secret, time.Now())}}).want(http.StatusOK).json()
	var codes []string
	for _, c := range r["recoveryCodes"].([]any) {
		codes = append(codes, c.(string))
	}
	return secret, codes
}

func TestMFALogin(t *testing.T) {
	e := newEnv(t)
	u := e.user("dev.tan")
	secret, codes := enrol(e, e.session(u))
	if len(codes) != 10 {
		t.Fatal(codes)
	}
	// A second enrolment is refused while one is on.
	e.do(req{method: "POST", path: "/api/me/mfa", cookie: e.session(u), csrf: true}).want(http.StatusConflict)

	// The password step answers a token, no session.
	r, c := e.login("dev.tan", password("dev.tan"), "192.0.2.1")
	m := r.want(http.StatusOK).json()
	if c != "" || m["mfaRequired"] != true {
		t.Fatalf("%s", r.Body.String())
	}
	tok := m["mfaToken"].(string)
	n := 10
	mfa := func(token, code string) resp {
		n++ // a fresh address each time: the limits have their own test
		return e.do(req{method: "POST", path: "/api/auth/mfa", csrf: true, addr: "192.0.2." + itoa(int64(n)), body: map[string]string{"token": token, "code": code}})
	}
	session := func(r resp) string {
		for _, ck := range r.Result().Cookies() {
			if ck.Name == auth.CookieName && ck.Value != "" {
				return ck.Value
			}
		}
		return ""
	}
	// The code used at enrolment is a replay; the next step's code works once.
	var used int64 // the enrolment's step, whatever the clock says now
	e.pool.QueryRow(ctx, "SELECT last_step FROM user_mfa WHERE user_id = $1", u.ID).Scan(&used)
	mfa(tok, auth.TOTPCode(secret, time.Unix(used*30, 0))).want(http.StatusUnauthorized)
	next := auth.TOTPCode(secret, time.Now().Add(30*time.Second))
	if session(mfa(tok, next)) == "" {
		t.Fatal("next step refused")
	}
	mfa(tok, next).want(http.StatusUnauthorized)
	// A recovery code works once, typed in any case.
	if session(mfa(tok, strings.ToUpper(codes[0]))) == "" {
		t.Fatal("recovery code refused")
	}
	mfa(tok, codes[0]).want(http.StatusUnauthorized)
	if m := e.do(req{method: "GET", path: "/api/me/mfa", cookie: e.session(u)}).json(); m["recoveryCodesLeft"] != float64(9) {
		t.Fatal(m)
	}
	// A forged or tampered token is refused.
	if r := mfa(tok[:len(tok)-2]+"AA", codes[1]); r.code() != "mfa_expired" {
		t.Fatal(r.Body.String())
	}
	// A password reset voids an outstanding token.
	store.InTx(ctx, e.pool, func(tx pgx.Tx) error {
		h, _ := auth.HashPassword(ctx, "another-password-1")
		return store.SetPassword(ctx, tx, u.ID, h, false)
	})
	if r := mfa(tok, codes[1]); r.code() != "mfa_expired" {
		t.Fatal(r.Body.String())
	}
	if len(e.audits("auth.mfa_failed")) < 3 || len(e.audits("user.mfa_enrol")) != 1 {
		t.Fatal("audit rows missing")
	}
}

func TestMFAFailuresCountTowardLockout(t *testing.T) {
	e := newEnv(t)
	u := e.user("dev.tan")
	enrol(e, e.session(u))
	r, _ := e.login("dev.tan", password("dev.tan"), "192.0.2.1")
	tok := r.json()["mfaToken"].(string)
	var last resp
	for range 6 {
		last = e.do(req{method: "POST", path: "/api/auth/mfa", csrf: true, addr: "192.0.2.1", body: map[string]string{"token": tok, "code": "aaaa-bbbb"}})
	}
	if last.Code != http.StatusTooManyRequests {
		t.Fatalf("status %d", last.Code)
	}
}

// TestMFATOTPLockout checks the per-user lockout (F7): wrong 6-digit codes, each from a fresh
// address so the per-address limit never fires, lock the factor after mfaFailLimit tries, yet a
// recovery code still signs in while the lock holds.
func TestMFATOTPLockout(t *testing.T) {
	e := newEnv(t)
	u := e.user("dev.tan")
	_, codes := enrol(e, e.session(u))
	r, _ := e.login("dev.tan", password("dev.tan"), "198.51.100.1")
	tok := r.json()["mfaToken"].(string)
	wrong := func(n int) resp {
		return e.do(req{method: "POST", path: "/api/auth/mfa", csrf: true, addr: "198.51.100." + itoa(int64(n)),
			body: map[string]string{"token": tok, "code": "000000"}})
	}
	for i := 1; i <= 5; i++ { // mfaFailLimit
		if got := wrong(i); got.Code != http.StatusUnauthorized {
			t.Fatalf("wrong code %d: status %d, want 401", i, got.Code)
		}
	}
	if got := wrong(6); got.Code != http.StatusTooManyRequests {
		t.Fatalf("after the limit: status %d, want 429", got.Code)
	}
	if locked := e.audits("auth.mfa_failed"); len(locked) == 0 || locked[len(locked)-1].Data["locked"] != true {
		t.Fatal("want an auth.mfa_failed row marked locked")
	}
	// A recovery code is 80-bit, so it is not locked and still signs the owner in.
	rr := e.do(req{method: "POST", path: "/api/auth/mfa", csrf: true, addr: "198.51.100.200",
		body: map[string]string{"token": tok, "code": codes[0]}})
	if rr.Code != http.StatusOK {
		t.Fatalf("recovery code during lock: status %d, want 200", rr.Code)
	}
}

func TestRequireMFAAndReset(t *testing.T) {
	e := newEnv(t)
	admin := e.user("root", global("admin"))
	u := e.user("dev.tan", global("developer"))
	ac := e.session(admin)
	e.do(req{method: "PUT", path: "/api/auth/settings", cookie: ac, csrf: true, body: map[string]bool{"requireMfa": true}}).want(http.StatusOK)
	enrol(e, ac) // the setting binds the admin too
	c := e.session(u)
	// Until enrolment, only the enrolment and pending routes answer.
	r := e.do(req{method: "GET", path: "/api/projects", cookie: c}).want(http.StatusForbidden)
	if r.code() != "mfa_enrolment_required" {
		t.Fatal(r.Body.String())
	}
	e.do(req{method: "GET", path: "/api/me", cookie: c}).want(http.StatusOK)
	// An API token of an account that has not enrolled is refused too: enrolment is a browser action
	// a token cannot perform, so a working token would be the gate the setting did not actually close
	// (F2).
	rt := e.do(req{method: "GET", path: "/api/projects", bearer: e.token(u)}).want(http.StatusForbidden)
	if rt.code() != "mfa_enrolment_required" {
		t.Fatal(rt.Body.String())
	}
	secret, _ := enrol(e, c)
	e.do(req{method: "GET", path: "/api/projects", cookie: c}).want(http.StatusOK)
	// Turning it off is refused while required.
	e.do(req{method: "DELETE", path: "/api/me/mfa", cookie: c, csrf: true, body: map[string]string{"code": auth.TOTPCode(secret, time.Now().Add(30*time.Second))}}).want(http.StatusConflict)

	// An admin resets it and ends the user's sessions; the user must enrol again.
	e.do(req{method: "POST", path: "/api/users/" + itoa(u.ID) + "/mfa-reset", cookie: ac, csrf: true}).want(http.StatusNoContent)
	e.do(req{method: "POST", path: "/api/users/" + itoa(u.ID) + "/mfa-reset", cookie: ac, csrf: true}).want(http.StatusNotFound)
	e.do(req{method: "GET", path: "/api/me", cookie: c}).want(http.StatusUnauthorized)
	c = e.session(u)
	e.do(req{method: "GET", path: "/api/projects", cookie: c}).want(http.StatusForbidden)
	// The admin path refuses the admin's own factor.
	if r := e.do(req{method: "POST", path: "/api/users/" + itoa(admin.ID) + "/mfa-reset", cookie: ac, csrf: true}); r.code() != "own_account" {
		t.Fatal(r.Body.String())
	}
	if es := e.audits("user.mfa_reset"); len(es) != 1 || es[0].ActorID != admin.ID {
		t.Fatalf("reset rows %+v", es)
	}
	// Not required: turning off needs a valid code.
	store.SetAuthSettings(ctx, e.pool, requireMFA(false))
	secret, _ = enrol(e, c)
	e.do(req{method: "DELETE", path: "/api/me/mfa", cookie: c, csrf: true, body: map[string]string{"code": "000000"}}).want(http.StatusBadRequest)
	e.do(req{method: "DELETE", path: "/api/me/mfa", cookie: c, csrf: true, body: map[string]string{"code": auth.TOTPCode(secret, time.Now().Add(30*time.Second))}}).want(http.StatusNoContent)
}

func newRecorder() *httptest.ResponseRecorder { return httptest.NewRecorder() }

func base32Decode(s string) ([]byte, error) {
	return base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(s)
}

// codePair is two consecutive codes of a device whose clock is off by drift.
func codePair(secret []byte, drift time.Duration) map[string]string {
	at := time.Now().Add(drift)
	return map[string]string{"code1": auth.TOTPCode(secret, at), "code2": auth.TOTPCode(secret, at.Add(30*time.Second))}
}

func TestMFAResync(t *testing.T) {
	e := newEnv(t)
	admin := e.user("root", global("admin"))
	dev := e.user("dev.lee", global("developer"))
	u := e.user("dev.tan", global("developer"))
	c := e.session(u)
	secret, _ := enrol(e, c)
	offset := func() (n int64) {
		e.pool.QueryRow(ctx, "SELECT offset_steps FROM user_mfa WHERE user_id = $1", u.ID).Scan(&n)
		return n
	}
	n := 10
	resync := func(cookie, path string, body map[string]string) resp {
		n++ // a fresh address each time: the limits have their own test
		return e.do(req{method: "POST", path: path, cookie: cookie, csrf: true, addr: "198.51.100." + itoa(int64(n)), body: body})
	}

	// Self: a device 5 minutes fast. Wrong, out-of-window and non-consecutive pairs are refused.
	resync(c, "/api/me/mfa/resync", map[string]string{"code1": "000000", "code2": "111111"}).want(http.StatusBadRequest)
	e.do(req{method: "GET", path: "/api/me", cookie: c}).want(http.StatusOK) // a wrong code does not sign out
	resync(c, "/api/me/mfa/resync", codePair(secret, 15*time.Minute)).want(http.StatusBadRequest)
	gap := codePair(secret, 5*time.Minute)
	gap["code2"] = auth.TOTPCode(secret, time.Now().Add(5*time.Minute+time.Minute))
	resync(c, "/api/me/mfa/resync", gap).want(http.StatusBadRequest)
	p := codePair(secret, 5*time.Minute)
	resync(c, "/api/me/mfa/resync", p).want(http.StatusNoContent)
	if o := offset(); o < 10 || o > 12 {
		t.Fatalf("offset %d", o)
	}
	// The same pair again is a replay.
	resync(c, "/api/me/mfa/resync", p).want(http.StatusBadRequest)
	// Sign-in now takes the device's later code, not the server's.
	r, _ := e.login("dev.tan", password("dev.tan"), "192.0.2.1")
	tok := r.json()["mfaToken"].(string)
	e.do(req{method: "POST", path: "/api/auth/mfa", csrf: true, addr: "192.0.2.2", body: map[string]string{"token": tok,
		"code": auth.TOTPCode(secret, time.Now().Add(5*time.Minute+time.Minute))}}).want(http.StatusOK)
	// The server's own current code no longer works.
	r, _ = e.login("dev.tan", password("dev.tan"), "192.0.2.6")
	e.do(req{method: "POST", path: "/api/auth/mfa", csrf: true, addr: "192.0.2.7", body: map[string]string{"token": r.json()["mfaToken"].(string),
		"code": auth.TOTPCode(secret, time.Now())}}).want(http.StatusUnauthorized)

	// At sign-in: codes from before the last accepted one never resync, so a device set back
	// waits for its clock to pass them (ADR 0051).
	r, _ = e.login("dev.tan", password("dev.tan"), "192.0.2.3")
	tok = r.json()["mfaToken"].(string)
	p = codePair(secret, -4*time.Minute)
	e.do(req{method: "POST", path: "/api/auth/mfa", csrf: true, addr: "192.0.2.4", body: map[string]string{"token": tok, "code": p["code1"], "code2": p["code2"]}}).want(http.StatusUnauthorized)
	// The device runs 8 minutes fast: two codes on the code step resync and sign in.
	p = codePair(secret, 8*time.Minute)
	e.do(req{method: "POST", path: "/api/auth/mfa", csrf: true, addr: "192.0.2.5", body: map[string]string{"token": tok, "code": p["code1"], "code2": p["code2"]}}).want(http.StatusOK)
	if o := offset(); o < 16 || o > 18 {
		t.Fatalf("offset %d", o)
	}
	// Used codes cannot resync again.
	e.do(req{method: "POST", path: "/api/auth/mfa", csrf: true, addr: "192.0.2.8", body: map[string]string{"token": tok, "code": p["code1"], "code2": p["code2"]}}).want(http.StatusUnauthorized)
	if es := e.audits("auth.login"); es[len(es)-1].Data["mfa"] != "resync" {
		t.Fatalf("login rows %+v", es)
	}

	// Admin: needs the reset permission, and not on the admin's own factor.
	path := "/api/users/" + itoa(u.ID) + "/mfa-resync"
	resync(e.session(dev), path, codePair(secret, 9*time.Minute)).want(http.StatusForbidden)
	if r := resync(e.session(admin), "/api/users/"+itoa(admin.ID)+"/mfa-resync", codePair(secret, 9*time.Minute)); r.code() != "own_account" {
		t.Fatal(r.Body.String())
	}
	resync(e.session(admin), path, codePair(secret, 9*time.Minute)).want(http.StatusNoContent)
	if o := offset(); o < 18 || o > 20 {
		t.Fatalf("offset %d", o)
	}
	es := e.audits("user.mfa_resync")
	if len(es) != 2 || es[0].ActorID != u.ID || es[1].ActorID != admin.ID || es[1].TargetID != itoa(u.ID) {
		t.Fatalf("resync rows %+v", es)
	}
	// A new enrolment starts without the old drift.
	e.do(req{method: "POST", path: "/api/users/" + itoa(u.ID) + "/mfa-reset", cookie: e.session(admin), csrf: true}).want(http.StatusNoContent)
	enrol(e, e.session(u))
	if o := offset(); o != 0 {
		t.Fatalf("offset %d after a new enrolment", o)
	}
}

func TestMFASelfReset(t *testing.T) {
	e := newEnv(t)
	u := e.user("dev.tan", global("developer"))
	c := e.session(u)
	other := e.session(u)
	_, codes := enrol(e, c)
	store.SetAuthSettings(ctx, e.pool, requireMFA(true))
	reset := func(pw, code string) resp {
		return e.do(req{method: "POST", path: "/api/me/mfa/reset", cookie: c, csrf: true, body: map[string]string{"password": pw, "code": code}})
	}
	reset("", codes[0]).want(http.StatusBadRequest)
	// A wrong password is refused before the code is spent.
	if r := reset("wrong-password", codes[0]); r.code() != "forbidden" || r.Code != http.StatusForbidden {
		t.Fatal(r.Body.String())
	}
	reset(password("dev.tan"), "000000").want(http.StatusBadRequest)
	// An unused recovery code does, even while the setting requires a factor.
	reset(password("dev.tan"), codes[0]).want(http.StatusNoContent)
	e.do(req{method: "GET", path: "/api/me", cookie: other}).want(http.StatusUnauthorized)
	if m := e.do(req{method: "GET", path: "/api/me/mfa", cookie: c}).want(http.StatusOK).json(); m["enabled"] != false {
		t.Fatal(m)
	}
	// Required: straight back to set-up.
	if r := e.do(req{method: "GET", path: "/api/projects", cookie: c}); r.code() != "mfa_enrolment_required" {
		t.Fatal(r.Body.String())
	}
	if es := e.audits("user.mfa_self_reset"); len(es) != 1 || es[0].ActorID != u.ID {
		t.Fatalf("reset rows %+v", es)
	}
	// Until a new enrolment, the reset route is closed like every other.
	reset(password("dev.tan"), codes[1]).want(http.StatusForbidden)
	// With a current code it works too.
	secret, _ := enrol(e, c)
	reset(password("dev.tan"), auth.TOTPCode(secret, time.Now().Add(30*time.Second))).want(http.StatusNoContent)
}

// newOAuth2Env configures the same fake provider as a plain OAuth 2.0 one (ADR 0062): its three
// endpoints by hand, no issuer, and the account read from the userinfo response under names that
// are not the OpenID Connect ones, which is what a provider without OIDC support looks like.
func newOAuth2Env(t *testing.T) *ssoEnv {
	idp := oidctest.New("minzo", "s3cret:&")
	t.Cleanup(idp.Close)
	e := newEnvWith(t, Options{PublicURL: "https://ci.example", OIDC: &auth.OIDC{Client: idp.Client()}})
	admin := e.user("root", global("admin"))
	store.CreateProject(ctx, e.pool, "web")
	r := e.do(req{method: "POST", path: "/api/auth/providers", cookie: e.session(admin), csrf: true, body: map[string]any{
		"kind": "oauth2", "name": "Portal", "clientId": "minzo", "clientSecret": "s3cret:&", "enabled": true, "allowPrivate": true,
		"scopes": "profile email", "authUrl": idp.AuthEndpoint(), "tokenUrl": idp.TokenEndpoint(), "userinfoUrl": idp.UserinfoEndpoint(),
		"subClaim": "id", "emailClaim": "mail", "nameClaim": "full_name", "usernameClaim": "login", "trustEmail": true,
		"groupClaim": "roles", "autoCreate": true,
		"groupRoles": []map[string]string{{"group": "ci-admins", "role": "admin"}, {"group": "web-devs", "role": "developer", "project": "WEB"}},
	}}).want(http.StatusCreated)
	m := r.json()
	if strings.Contains(r.Body.String(), "s3cret") {
		t.Fatal("the client secret came back:", r.Body.String())
	}
	// The identity namespace is the server's own, never an https issuer: an OAuth 2.0 subject must
	// not be able to reach an account an OpenID Connect token linked.
	if m["issuer"] != store.OAuth2Issuer(idp.UserinfoEndpoint(), "id") || m["kind"] != "oauth2" {
		t.Fatalf("stored as %v / %v", m["kind"], m["issuer"])
	}
	return &ssoEnv{env: e, idp: idp, id: int64(m["id"].(float64)), admin: admin}
}

func TestOAuth2SignIn(t *testing.T) {
	e := newOAuth2Env(t)

	// The authorization request goes to the stored endpoint and carries no nonce: there is no ID
	// token to bind one to. The state cookie and the PKCE verifier bind the attempt.
	start := e.do(req{method: "POST", path: "/api/auth/oidc/" + itoa(e.id) + "/start", csrf: true,
		body: map[string]string{"next": "/runs"}}).want(http.StatusOK).json()
	u, err := url.Parse(start["url"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if u.String()[:len(e.idp.AuthEndpoint())] != e.idp.AuthEndpoint() {
		t.Fatalf("authorization URL %s", u)
	}
	if _, sent := u.Query()["nonce"]; sent || u.Query().Get("code_challenge_method") != "S256" ||
		u.Query().Get("scope") != "profile email" {
		t.Fatalf("authorization query %v", u.Query())
	}

	// A sign-in reads the account from userinfo under the mapped names. The subject is a number
	// there, as a provider that keys accounts by a numeric id sends it.
	e.idp.SetUser(map[string]any{"id": 7001, "mail": "Ana@corp.example", "full_name": "Ana Lim", "login": "ana@corp.example",
		"roles": []string{"web-devs", "ci-admins"}})
	res, cookie := e.signIn("/runs?x=1", nil)
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/runs?x=1" || cookie == "" {
		t.Fatalf("callback %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	me := e.do(req{method: "GET", path: "/api/me", cookie: cookie}).want(http.StatusOK).Body.String()
	if !strings.Contains(me, `"username":"ana"`) || !strings.Contains(me, `"role":"admin"`) || !strings.Contains(me, `"project":"web"`) {
		t.Fatal(me)
	}
	user, err := store.UserByName(ctx, e.pool, "ana")
	if err != nil {
		t.Fatal(err)
	}
	// The address is kept as the provider wrote it, as an OpenID Connect sign-in keeps it.
	if user.Email != "Ana@corp.example" || user.DisplayName != "Ana Lim" {
		t.Fatalf("user %+v", user)
	}
	// The account is linked under the server's namespace and the numeric subject as digits.
	if linked, err := store.IdentityUser(ctx, e.pool, store.OAuth2Issuer(e.idp.UserinfoEndpoint(), "id"), "7001"); err != nil || linked.ID != user.ID {
		t.Fatalf("identity %+v %v", linked, err)
	}

	// The second sign-in is the same person, not a new account.
	if _, c := e.signIn("/", nil); c == "" {
		t.Fatal("the second sign-in failed")
	}
	if n := e.audits("user.create"); len(n) != 1 {
		t.Fatalf("user.create rows %d", len(n))
	}

	// Test reports the stored endpoints and says it fetched nothing: there is no discovery
	// document to fetch.
	m := e.do(req{method: "POST", path: "/api/auth/providers/" + itoa(e.id) + "/test", cookie: e.session(e.admin), csrf: true}).
		want(http.StatusOK).json()
	if m["ok"] != true || m["fetched"] != false || m["userinfoUrl"] != e.idp.UserinfoEndpoint() {
		t.Fatalf("test %v", m)
	}
}

func TestOAuth2Refusals(t *testing.T) {
	e := newOAuth2Env(t)
	c := e.session(e.admin)
	path := "/api/auth/providers/" + itoa(e.id)

	// A userinfo response without the subject field signs nobody in.
	e.idp.SetUser(map[string]any{"mail": "ghost@corp.example"})
	if res, cookie := e.signIn("/", nil); cookie != "" || res.Header.Get("Location") != "/login?sso_error=token" {
		t.Fatalf("got %s, cookie %q", res.Header.Get("Location"), cookie)
	}

	// The kind of a provider cannot be changed: the accounts linked to it are namespaced by it.
	e.do(req{method: "PUT", path: path, cookie: c, csrf: true, body: map[string]any{"kind": "oidc", "name": "Portal",
		"issuer": e.idp.URL, "clientId": "minzo", "scopes": "openid"}}).want(http.StatusBadRequest)

	// An OAuth 2.0 provider needs all three endpoints, and they must be https.
	for _, body := range []map[string]any{
		{"kind": "oauth2", "name": "p1", "clientId": "c", "clientSecret": "s", "scopes": "profile",
			"authUrl": e.idp.AuthEndpoint(), "tokenUrl": e.idp.TokenEndpoint()},
		{"kind": "oauth2", "name": "p2", "clientId": "c", "clientSecret": "s", "scopes": "profile",
			"authUrl": "http://idp.example/a", "tokenUrl": e.idp.TokenEndpoint(), "userinfoUrl": e.idp.UserinfoEndpoint()},
		{"kind": "oauth2", "name": "p3", "clientId": "c", "clientSecret": "s", "scopes": "profile", "authUrl": e.idp.AuthEndpoint(),
			"tokenUrl": e.idp.TokenEndpoint(), "userinfoUrl": e.idp.UserinfoEndpoint(), "subClaim": "not a claim"},
		{"kind": "oauth2", "name": "p4", "clientId": "c", "clientSecret": "s", "authUrl": e.idp.AuthEndpoint(),
			"tokenUrl": e.idp.TokenEndpoint(), "userinfoUrl": e.idp.UserinfoEndpoint()},
		{"kind": "saml", "name": "p5", "clientId": "c", "clientSecret": "s", "issuer": "https://idp.example"},
	} {
		e.do(req{method: "POST", path: "/api/auth/providers", cookie: c, csrf: true, body: body}).want(http.StatusBadRequest)
	}

	// An OpenID Connect provider still needs its issuer and the openid scope; a body that names no
	// kind is one, which is what every provider was before this feature.
	e.do(req{method: "POST", path: "/api/auth/providers", cookie: c, csrf: true, body: map[string]any{"name": "p6",
		"clientId": "c", "clientSecret": "s", "issuer": e.idp.URL, "scopes": "profile email"}}).want(http.StatusBadRequest)
	m := e.do(req{method: "POST", path: "/api/auth/providers", cookie: c, csrf: true, body: map[string]any{"name": "p7",
		"clientId": "c", "clientSecret": "s", "issuer": e.idp.URL}}).want(http.StatusCreated).json()
	if m["kind"] != "oidc" || m["scopes"] != "openid profile email" {
		t.Fatalf("default kind %v", m)
	}
}

// TestOAuth2NamespaceFollowsUserinfo: the accounts of an OAuth 2.0 provider are recorded under the
// address that answers who a person is, so a changed userinfo URL means new people. Without that
// binding a holder of auth.manage could repoint userinfo at a server of their own, answer the
// subject of an account the real provider had linked, and be let in as that person -- including a
// global Admin, whom the link guard would otherwise refuse.
func TestOAuth2NamespaceFollowsUserinfo(t *testing.T) {
	e := newOAuth2Env(t)
	c := e.session(e.admin)
	e.idp.SetUser(map[string]any{"id": "u-1", "mail": "ana@corp.example", "full_name": "Ana Lim", "login": "ana"})
	if _, cookie := e.signIn("/", nil); cookie == "" {
		t.Fatal("the first sign-in failed")
	}
	first, err := store.IdentityUser(ctx, e.pool, store.OAuth2Issuer(e.idp.UserinfoEndpoint(), "id"), "u-1")
	if err != nil {
		t.Fatal(err)
	}

	// The same fake answers at the same path, so only the stored address changes.
	moved := e.idp.UserinfoEndpoint() + "?v=2"
	e.do(req{method: "PUT", path: "/api/auth/providers/" + itoa(e.id), cookie: c, csrf: true, body: map[string]any{
		"kind": "oauth2", "name": "Portal", "clientId": "minzo", "enabled": true, "allowPrivate": true, "scopes": "profile email",
		"authUrl": e.idp.AuthEndpoint(), "tokenUrl": e.idp.TokenEndpoint(), "userinfoUrl": moved,
		"subClaim": "id", "emailClaim": "mail", "nameClaim": "full_name", "usernameClaim": "login", "trustEmail": true,
		"autoCreate": true,
	}}).want(http.StatusOK)
	if p, _ := store.GetOIDCProvider(ctx, e.pool, e.id); p.Issuer != store.OAuth2Issuer(moved, "id") {
		t.Fatalf("the namespace did not follow the userinfo URL: %q", p.Issuer)
	}
	// The userinfo URL never sees the secret, the token URL does: moving it needs the secret again.
	if r := e.do(req{method: "PUT", path: "/api/auth/providers/" + itoa(e.id), cookie: c, csrf: true, body: map[string]any{
		"kind": "oauth2", "name": "Portal", "clientId": "minzo", "enabled": false, "allowPrivate": true, "scopes": "profile email",
		"authUrl": e.idp.AuthEndpoint(), "tokenUrl": e.idp.TokenEndpoint() + "?v=2", "userinfoUrl": moved,
		"subClaim": "id", "emailClaim": "mail",
	}}).want(http.StatusBadRequest); !strings.Contains(r.Body.String(), "client secret again") {
		t.Fatal(r.Body.String())
	}

	// The same subject from the new address is a different person, not the one already linked.
	if _, cookie := e.signIn("/", nil); cookie == "" {
		t.Fatal("the sign-in after the change failed")
	}
	second, err := store.IdentityUser(ctx, e.pool, store.OAuth2Issuer(moved, "id"), "u-1")
	if err != nil {
		t.Fatal(err)
	}
	if second.ID == first.ID {
		t.Fatal("a repointed userinfo URL signed in as the account the old address had linked")
	}
	// The first account keeps its link under the old address.
	if again, err := store.IdentityUser(ctx, e.pool, store.OAuth2Issuer(e.idp.UserinfoEndpoint(), "id"), "u-1"); err != nil || again.ID != first.ID {
		t.Fatalf("the first link changed: %+v %v", again, err)
	}
}

// TestOAuth2NamespaceFollowsSubjectField: the same for the field the subject is read from. A holder of
// auth.manage who reads it from a field people can edit, in the stored provider or in a second one at
// the same address, must not reach the accounts linked by the real id.
func TestOAuth2NamespaceFollowsSubjectField(t *testing.T) {
	e := newOAuth2Env(t)
	c := e.session(e.admin)
	e.idp.SetUser(map[string]any{"id": "u-1", "mail": "ana@corp.example", "login": "ana"})
	if _, cookie := e.signIn("/", nil); cookie == "" {
		t.Fatal("the first sign-in failed")
	}
	// Mallory has put Ana's id in a field of their own profile.
	e.idp.SetUser(map[string]any{"id": "u-2", "nickname": "u-1", "mail": "mal@corp.example", "login": "mallory"})
	body := map[string]any{
		"kind": "oauth2", "name": "Portal", "clientId": "minzo", "clientSecret": "s3cret:&", "enabled": true, "allowPrivate": true,
		"scopes": "profile email", "authUrl": e.idp.AuthEndpoint(), "tokenUrl": e.idp.TokenEndpoint(), "userinfoUrl": e.idp.UserinfoEndpoint(),
		"subClaim": "nickname", "emailClaim": "mail", "usernameClaim": "login", "trustEmail": true, "autoCreate": true,
	}
	who := func(how string) {
		t.Helper()
		_, cookie := e.signIn("/", nil)
		if me := e.do(req{method: "GET", path: "/api/me", cookie: cookie}).want(http.StatusOK).json(); me["username"] != "mallory" {
			t.Fatalf("%s: signed in as %v", how, me["username"])
		}
	}
	e.do(req{method: "PUT", path: "/api/auth/providers/" + itoa(e.id), cookie: c, csrf: true, body: body}).want(http.StatusOK)
	who("the field changed")
	body["name"] = "Portal 2"
	e.id = int64(e.do(req{method: "POST", path: "/api/auth/providers", cookie: c, csrf: true, body: body}).want(http.StatusCreated).json()["id"].(float64))
	who("a second provider")
}

// TestOIDCProviderLinkNoEscalation: a provider that links by email opens the account of whoever it says
// owns the address, so an auth.manage holder who is less than an Admin cannot turn that on.
func TestOIDCProviderLinkNoEscalation(t *testing.T) {
	e := newSSOEnv(t)
	e.role("authmgr", map[string]string{"auth.manage": "all", "auth.view": "all"})
	mgr, admin := e.session(e.user("mgr", global("authmgr"))), e.session(e.admin)
	save := func(method, path, cookie string, enabled, link bool) resp {
		return e.do(req{method: method, path: path, cookie: cookie, csrf: true, body: map[string]any{"name": "Mine", "issuer": "https://mine.example",
			"clientId": "c", "clientSecret": "s", "enabled": enabled, "linkByEmail": link}})
	}
	if r := save("POST", "/api/auth/providers", mgr, true, true).want(http.StatusForbidden); r.code() != "escalation" {
		t.Fatal(r.Body.String())
	}
	id := int64(save("POST", "/api/auth/providers", admin, false, true).want(http.StatusCreated).json()["id"].(float64))
	path := "/api/auth/providers/" + itoa(id)
	save("PUT", path, mgr, true, true).want(http.StatusForbidden)
	if p, _ := store.GetOIDCProvider(ctx, e.pool, id); p.Enabled {
		t.Fatal("a refused change was kept")
	}
	save("PUT", path, mgr, false, false).want(http.StatusOK)
	save("PUT", path, admin, true, true).want(http.StatusOK)
	// Once it is on, the manager cannot save it with the switch on.
	save("PUT", path, mgr, true, true).want(http.StatusForbidden)
}

// TestOIDCProviderNeedsAdmin: every provider shares one redirect URI, so an enabled OpenID Connect
// provider whose issuer an auth.manage holder chose could be sent the codes another provider issues
// (a mix-up). Adding one, turning one on, or moving where one sends codes, also while it is off, needs
// every permission of the Admin role; other edits and turning one off do not.
func TestOIDCProviderNeedsAdmin(t *testing.T) {
	e := newSSOEnv(t)
	e.role("authmgr", map[string]string{"auth.manage": "all", "auth.view": "all"})
	mgr, admin := e.session(e.user("mgr", global("authmgr"))), e.session(e.admin)
	body := map[string]any{"name": "Mine", "issuer": "https://mine.example", "clientId": "c", "clientSecret": "s", "enabled": true}
	save := func(method, path, cookie string, change map[string]any) resp {
		t.Helper()
		maps.Copy(body, change)
		return e.do(req{method: method, path: path, cookie: cookie, csrf: true, body: body})
	}
	for _, on := range []bool{true, false} {
		if r := save("POST", "/api/auth/providers", mgr, map[string]any{"enabled": on}).want(http.StatusForbidden); r.code() != "escalation" {
			t.Fatal(r.Body.String())
		}
	}
	id := int64(save("POST", "/api/auth/providers", admin, nil).want(http.StatusCreated).json()["id"].(float64))
	path := "/api/auth/providers/" + itoa(id)
	save("PUT", path, mgr, map[string]any{"buttonLabel": "Staff sign-in"}).want(http.StatusOK)
	unchanged := func() {
		t.Helper()
		if p, _ := store.GetOIDCProvider(ctx, e.pool, id); p.Issuer != "https://mine.example" || p.AllowPrivate {
			t.Fatalf("a refused change was kept: %+v", p)
		}
		body["issuer"], body["allowPrivate"] = "https://mine.example", false
	}
	for _, moved := range []map[string]any{{"issuer": "https://evil.example"}, {"allowPrivate": true},
		{"issuer": "https://evil.example", "enabled": false}} { // off and moved in one save
		save("PUT", path, mgr, moved).want(http.StatusForbidden)
		unchanged()
		body["enabled"] = true
	}
	save("PUT", path, mgr, map[string]any{"enabled": false}).want(http.StatusOK)
	save("PUT", path, mgr, map[string]any{"enabled": true}).want(http.StatusForbidden)
	if p, _ := store.GetOIDCProvider(ctx, e.pool, id); p.Enabled {
		t.Fatal("a refused change was kept")
	}
	save("PUT", path, mgr, map[string]any{"enabled": false, "issuer": "https://evil.example"}).want(http.StatusForbidden)
	unchanged()
	save("PUT", path, admin, map[string]any{"enabled": true, "issuer": "https://evil.example"}).want(http.StatusOK)
}

// TestOIDCCallbackIssuer: a provider that names itself in the response (RFC 9207) must be the one the
// sign-in started with, and the code is then never sent to the token endpoint. One that says it always
// names itself is refused without the name.
func TestOIDCCallbackIssuer(t *testing.T) {
	e := newSSOEnv(t)
	e.idp.Iss = true // before the first sign-in reads the discovery document
	e.idp.SetUser(map[string]any{"sub": "u-1", "email": "ana@corp.example", "email_verified": true})
	if res, c := e.signIn("/", nil); c == "" {
		t.Fatal("a sign-in that names the right issuer failed:", res.Header.Get("Location"))
	}
	calls := e.idp.TokenCalls()
	for name, tamper := range map[string]func(url.Values){
		"another issuer":   func(q url.Values) { q.Set("iss", "https://evil.example") },
		"no issuer":        func(q url.Values) { q.Del("iss") },
		"two issuers":      func(q url.Values) { q.Add("iss", "https://evil.example") },
		"a trailing slash": func(q url.Values) { q.Set("iss", e.idp.URL+"/") },
		"an empty issuer":  func(q url.Values) { q.Set("iss", "") },
	} {
		res, c := e.signIn("/", tamper)
		if c != "" || res.Header.Get("Location") != "/login?sso_error=provider" {
			t.Errorf("%s: %s, cookie %q", name, res.Header.Get("Location"), c)
		}
	}
	if n := e.idp.TokenCalls() - calls; n != 0 {
		t.Fatalf("the token endpoint was called %d times for a response that named another issuer", n)
	}
	if es := e.audits("auth.login_failed"); len(es) == 0 || es[len(es)-1].Data["reason"] != "issuer_mismatch" {
		t.Fatalf("auth.login_failed rows %+v", es)
	}
}

// TestOIDCCallbackFlood: anyone can call the callback, and repeating it does not fill the audit log or
// use up the password attempts of the address.
func TestOIDCCallbackFlood(t *testing.T) {
	e := newSSOEnv(t)
	for range 20 {
		r := e.do(req{method: "GET", path: callbackPath + "?state=x&code=y"}).want(http.StatusSeeOther)
		if r.Header().Get("Location") != "/login?sso_error=expired" {
			t.Fatal(r.Header().Get("Location"))
		}
	}
	if n := len(e.audits("auth.login_failed")); n != store.AuthDefaults.LoginLimitAddress {
		t.Errorf("%d auth.login_failed rows, want %d", n, store.AuthDefaults.LoginLimitAddress)
	}
	if es := e.audits("auth.rate_limited"); len(es) != 1 || es[0].Data["limit"] != "sso" {
		t.Errorf("auth.rate_limited rows %+v", es)
	}
	e.do(req{method: "POST", path: "/api/auth/login", csrf: true, body: map[string]string{"username": "nobody", "password": "x"}}).want(http.StatusUnauthorized)
}

// TestOIDCLongDisplayName: a name longer than the server keeps is cut between letters, so a script of
// several bytes a letter does not break the first sign-in.
func TestOIDCLongDisplayName(t *testing.T) {
	e := newSSOEnv(t)
	e.idp.SetUser(map[string]any{"sub": "u-1", "email": "mali@corp.example", "email_verified": true, "name": "a" + strings.Repeat("ก", 150)})
	if res, c := e.signIn("/", nil); c == "" {
		t.Fatal(res.Header.Get("Location"))
	}
	if u, _ := store.UserByName(ctx, e.pool, "mali"); u.DisplayName != "a"+strings.Repeat("ก", 99) {
		t.Fatalf("display name %q", u.DisplayName)
	}
}

// TestOAuth2ProviderNeedsAdmin: the token address of an OAuth 2.0 provider says who signs in, so only
// someone who holds every permission of Admin may save one that is on.
func TestOAuth2ProviderNeedsAdmin(t *testing.T) {
	e := newEnv(t)
	e.role("signin", map[string]string{"auth.view": "all", "auth.manage": "all"})
	tok := e.token(e.user("lee", global("signin")))
	body := map[string]any{"name": "Corp", "kind": "oauth2", "clientId": "minzo", "clientSecret": "s", "scopes": "profile", "authUrl": "https://sso.example.test/authorize",
		"tokenUrl": "https://sso.example.test/token", "userinfoUrl": "https://sso.example.test/me", "enabled": true}
	save := func(bearer string) resp {
		return e.do(req{method: "POST", path: "/api/auth/providers", bearer: bearer, body: body})
	}
	if r := save(tok); r.Code != http.StatusForbidden {
		t.Fatalf("a role without every permission saves it: %d %s", r.Code, r.Body)
	}
	body["enabled"] = false
	if r := save(tok); r.Code != http.StatusForbidden {
		t.Fatalf("one that is off, which an Admin may turn on later: %d %s", r.Code, r.Body)
	}
	body["enabled"], body["name"] = true, "Corp 2"
	if r := save(e.token(e.user("ann", global("admin")))); r.Code >= 300 {
		t.Fatalf("an administrator: %d %s", r.Code, r.Body)
	}
}
