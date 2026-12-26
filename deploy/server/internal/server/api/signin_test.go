// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"net/url"
	"testing"

	"minzo.dev/minzo/internal/server/store"
)

// methodsEnv is an ssoEnv whose provider links by verified email and creates nobody, with an admin's
// session.
func methodsEnv(t *testing.T) (*ssoEnv, string) {
	t.Helper()
	e := newSSOEnv(t)
	if _, err := e.pool.Exec(ctx, "UPDATE oidc_providers SET link_by_email = true, auto_create = false WHERE id = $1", e.id); err != nil {
		t.Fatal(err)
	}
	return e, e.session(e.admin)
}

// create makes user name, whose email is name@corp.example, and returns its id and one-time password.
func (e *ssoEnv) create(admin, name string, options map[string]any) (int64, string) {
	e.t.Helper()
	body := map[string]any{"username": name, "email": name + "@corp.example"}
	for k, v := range options {
		body[k] = v
	}
	m := e.do(req{method: "POST", path: "/api/users", cookie: admin, csrf: true, body: body}).want(http.StatusCreated).json()
	otp, _ := m["oneTimePassword"].(string)
	return int64(m["user"].(map[string]any)["id"].(float64)), otp
}

// as signs in through the provider as the owner of name@corp.example and returns the page the browser
// lands on and the session.
func (e *ssoEnv) as(name string, claims ...string) (string, string) {
	e.t.Helper()
	user := map[string]any{"sub": "sub-" + name, "email": name + "@corp.example", "email_verified": true}
	if len(claims) > 0 {
		user["groups"] = claims
	}
	e.idp.SetUser(user)
	res, c := e.signIn("/", nil)
	return res.Header.Get("Location"), c
}

func (e *ssoEnv) edit(cookie string, id int64, body map[string]any) resp {
	e.t.Helper()
	return e.do(req{method: "PATCH", path: "/api/users/" + itoa(id), cookie: cookie, csrf: true, body: body})
}

func (e *ssoEnv) get(cookie, path string) resp {
	e.t.Helper()
	return e.do(req{method: "GET", path: path, cookie: cookie})
}

// choose answers the password window; current is "" after single sign-on.
func (e *ssoEnv) choose(cookie, current, password string) resp {
	e.t.Helper()
	return e.do(req{method: "POST", path: "/api/me/password", cookie: cookie, csrf: true,
		body: map[string]string{"currentPassword": current, "newPassword": password}})
}

// TestSignInMethods: what each combination of the two options does at the first sign-in (ADR 0070).
func TestSignInMethods(t *testing.T) {
	e, admin := methodsEnv(t)

	// Local only: the one-time password, a chosen password, and no single sign-on. The refusal leaves
	// no link and gives no role.
	if _, err := e.pool.Exec(ctx, "UPDATE oidc_providers SET group_roles = '[{\"group\": \"ci-admins\", \"role\": \"admin\", \"project\": \"\"}]'"); err != nil {
		t.Fatal(err)
	}
	lee, otp := e.create(admin, "lee", nil)
	if to, c := e.as("lee", "ci-admins"); to != "/login?sso_error=not_allowed" || c != "" {
		t.Fatalf("local only, single sign-on: %s", to)
	}
	var links int
	e.pool.QueryRow(ctx, "SELECT count(*) FROM user_identities").Scan(&links)
	if u, _ := store.UserByID(ctx, e.pool, lee); links != 0 || len(u.Roles) != 0 || len(e.audits("user.identity_link")) != 0 {
		t.Fatalf("a refused sign-in left %d links and roles %v", links, u.Roles)
	}
	if es := e.audits("auth.login_failed"); len(es) != 1 || es[0].Data["reason"] != "sso_off" || es[0].TargetID != itoa(lee) {
		t.Fatalf("audit %+v", es)
	}
	r, c := e.login("lee", otp, "192.0.2.1")
	r.want(http.StatusOK)
	e.choose(c, "", "a new long password").want(http.StatusForbidden) // a local session always types the old one
	e.choose(c, otp, "a new long password").want(http.StatusNoContent)

	// Both: single sign-on meets the window too, and is asked only for the new password.
	_, otp = e.create(admin, "ben", map[string]any{"ssoLogin": true})
	to, c := e.as("ben")
	if to != "/" {
		t.Fatal(to)
	}
	if me := e.get(c, "/api/me").want(http.StatusOK).json(); me["mustChangePassword"] != true || me["sessionVia"] != "oidc" || me["localLogin"] != true {
		t.Fatalf("me %v", me)
	}
	if code := e.get(c, "/api/projects").want(http.StatusForbidden).code(); code != "password_change_required" {
		t.Fatal(code)
	}
	e.choose(c, "", otp).want(http.StatusBadRequest) // the one-time password is not a chosen one
	e.choose(c, "", "a new long password").want(http.StatusNoContent)
	e.get(c, "/api/projects").want(http.StatusOK)
	e.choose(c, "", "another long password").want(http.StatusForbidden) // only at the window
	r, _ = e.login("ben", "a new long password", "192.0.2.2")
	r.want(http.StatusOK)

	// Both, after the one-time password expired: no window, and the local way in is shut.
	ana, otp := e.create(admin, "ana", map[string]any{"ssoLogin": true})
	e.pool.Exec(ctx, "UPDATE users SET otp_expires_at = now() - interval '1 minute' WHERE id = $1", ana)
	_, c = e.as("ana")
	e.get(c, "/api/projects").want(http.StatusOK)
	e.choose(c, "", "a new long password").want(http.StatusForbidden)
	if r, _ := e.login("ana", otp, "192.0.2.3"); r.code() != "one_time_password_expired" {
		t.Fatal(r.Body.String())
	}

	// Single sign-on only: no password anywhere, and the local refusal points to single sign-on.
	kim, otp := e.create(admin, "kim", map[string]any{"localLogin": false, "ssoLogin": true})
	_, c = e.as("kim")
	if me := e.get(c, "/api/me").want(http.StatusOK).json(); otp != "" || me["mustChangePassword"] != false || me["localLogin"] != false {
		t.Fatalf("one-time password %q, me %v", otp, me)
	}
	e.get(c, "/api/projects").want(http.StatusOK)
	r, _ = e.login("kim", "whatever it is", "192.0.2.4")
	if code := r.want(http.StatusUnauthorized).code(); code != "sso_only" {
		t.Fatal(code)
	}
	if es := e.audits("auth.login_failed"); es[len(es)-1].Data["reason"] != "local_off" {
		t.Fatalf("audit %+v", es)
	}
	// An unknown name and a wrong password stay one answer.
	for _, name := range []string{"nobody", "ana"} {
		if r, _ := e.login(name, "whatever it is", "192.0.2.5"); r.want(http.StatusUnauthorized).code() != "unauthorized" {
			t.Fatal(name, r.Body.String())
		}
	}
	if code := e.choose(c, "", "a new long password").want(http.StatusConflict).code(); code != "local_off" {
		t.Fatal(code)
	}
	reset := e.do(req{method: "POST", path: "/api/users/" + itoa(kim) + "/password-reset", cookie: admin, csrf: true})
	if code := reset.want(http.StatusConflict).code(); code != "local_off" {
		t.Fatal(code)
	}

	// Neither, or a single sign-on that could reach nobody, is refused.
	for _, c := range []struct {
		body map[string]any
		want int
	}{
		{map[string]any{"username": "x", "localLogin": false}, http.StatusBadRequest},
		{map[string]any{"username": "x", "ssoLogin": true}, http.StatusBadRequest},
		{map[string]any{"username": "x", "ssoLogin": true, "email": "KIM@corp.example"}, http.StatusConflict},
	} {
		e.do(req{method: "POST", path: "/api/users", cookie: admin, csrf: true, body: c.body}).want(c.want)
	}
}

// TestEditSignInMethods: each option turned on and off later ends only the sessions that began with it.
func TestEditSignInMethods(t *testing.T) {
	e, admin := methodsEnv(t)
	id, _ := e.create(admin, "kim", map[string]any{"localLogin": false, "ssoLogin": true})
	_, sso := e.as("kim")
	u, _ := store.UserByID(ctx, e.pool, id)
	token := e.token(u)

	// Local on: one one-time password, shown once; the session and the tokens go on, the session at the
	// window. Saying it again changes nothing.
	m := e.edit(admin, id, map[string]any{"localLogin": true}).want(http.StatusOK).json()
	otp, _ := m["oneTimePassword"].(string)
	if otp == "" || m["oneTimePasswordExpiresAt"] == nil || m["localLogin"] != true || m["ssoLogin"] != true {
		t.Fatalf("answer %v", m)
	}
	if m := e.edit(admin, id, map[string]any{"localLogin": true, "displayName": "Kim"}).want(http.StatusOK).json(); m["oneTimePassword"] != nil {
		t.Fatalf("answer %v", m)
	}
	e.get(sso, "/api/projects").want(http.StatusForbidden)
	e.do(req{method: "GET", path: "/api/projects", bearer: token}).want(http.StatusOK)
	r, local := e.login("kim", otp, "192.0.2.1")
	r.want(http.StatusOK)
	e.choose(sso, "", "a new long password").want(http.StatusNoContent)
	e.do(req{method: "GET", path: "/api/projects", bearer: token}).want(http.StatusOK)
	e.get(local, "/api/me").want(http.StatusUnauthorized) // began with the one-time password

	// Single sign-on off: its session ends, the local one stays, and the link waits.
	r, local = e.login("kim", "a new long password", "192.0.2.2")
	r.want(http.StatusOK)
	e.edit(admin, id, map[string]any{"ssoLogin": false}).want(http.StatusOK)
	e.get(sso, "/api/me").want(http.StatusUnauthorized)
	e.get(local, "/api/me").want(http.StatusOK)
	if to, _ := e.as("kim"); to != "/login?sso_error=not_allowed" {
		t.Fatal(to)
	}
	e.edit(admin, id, map[string]any{"localLogin": false}).want(http.StatusBadRequest)

	// On again, by the link, whatever the email is now; then Local off: the password is gone.
	e.edit(admin, id, map[string]any{"ssoLogin": true, "email": ""}).want(http.StatusOK)
	_, sso = e.as("kim")
	e.edit(admin, id, map[string]any{"localLogin": false}).want(http.StatusOK)
	e.get(local, "/api/me").want(http.StatusUnauthorized)
	e.get(sso, "/api/projects").want(http.StatusOK)
	if u, _ := store.UserByID(ctx, e.pool, id); u.PasswordHash != "" || u.LocalLogin {
		t.Fatalf("%+v", u)
	}
	changes := 0
	for _, ev := range e.audits("user.update") {
		_, l := ev.Data["localLogin"]
		_, s := ev.Data["ssoLogin"]
		if l || s {
			changes++
		}
		if ev.Data["oneTimePassword"] != nil {
			t.Error("the one-time password reached the audit log")
		}
	}
	if changes != 4 {
		t.Errorf("%d audit rows name a changed option, want 4", changes)
	}

	// Two-step sign-in is a rule for local accounts: without one, API tokens keep working.
	store.SetAuthSettings(ctx, e.pool, requireMFA(true))
	e.do(req{method: "GET", path: "/api/projects", bearer: token}).want(http.StatusOK)
}

// TestSignInMethodGuards: turning an option on or off can open an account, so it takes what a password
// reset takes.
func TestSignInMethodGuards(t *testing.T) {
	e, admin := methodsEnv(t)
	e.role("editor", map[string]string{"users.view": "all", "users.edit": "all"})
	e.role("helpdesk", map[string]string{"users.view": "all", "users.edit": "all", "users.resetpassword": "all"})
	editor, helpdesk := e.session(e.user("edi", global("editor"))), e.session(e.user("hel", global("helpdesk")))
	viewer := e.session(e.user("vic", global("viewer")))
	id, _ := e.create(admin, "lee", nil)
	on := map[string]any{"ssoLogin": true}

	e.edit(viewer, id, on).want(http.StatusForbidden)
	e.edit(editor, id, on).want(http.StatusForbidden)
	e.edit(editor, id, map[string]any{"displayName": "Lee"}).want(http.StatusOK)
	// A new email can hand the account to an SSO identity that links by email, so it is held the same.
	e.edit(editor, id, map[string]any{"email": "lee2@corp.example"}).want(http.StatusForbidden)
	e.do(req{method: "PATCH", path: "/api/users/" + itoa(id), bearer: e.token(e.admin), body: map[string]any{"email": "lee2@corp.example"}}).want(http.StatusForbidden)
	e.edit(helpdesk, id, map[string]any{"email": "lee2@corp.example"}).want(http.StatusOK)
	e.edit(helpdesk, e.admin.ID, map[string]any{"ssoLogin": true, "email": "hel@corp.example"}).want(http.StatusForbidden)
	e.do(req{method: "PATCH", path: "/api/users/" + itoa(id), bearer: e.token(e.admin), body: on}).want(http.StatusForbidden)
	if es := e.audits("access.denied"); es[len(es)-1].Data["reason"] != "session_only" {
		t.Fatalf("%+v", es[len(es)-1])
	}
	if u, _ := store.UserByID(ctx, e.pool, id); u.SSOLogin {
		t.Fatal("a refused change was kept")
	}
	e.edit(helpdesk, id, on).want(http.StatusOK)

	// An administrator with both options links by verified email like anyone else.
	e.edit(admin, e.admin.ID, map[string]any{"ssoLogin": true, "email": "root@corp.example"}).want(http.StatusOK)
	_, c := e.as("root")
	if me := e.get(c, "/api/me").want(http.StatusOK).json(); me["username"] != "root" {
		t.Fatal(me)
	}
}

// TestSignInOptionTurnedOffDuringSSO: an option turned off, or a disable, while the provider's answer is
// on its way gives no session.
func TestSignInOptionTurnedOffDuringSSO(t *testing.T) {
	e, admin := methodsEnv(t)
	id, _ := e.create(admin, "kim", map[string]any{"localLogin": false, "ssoLogin": true})
	if _, c := e.as("kim"); c == "" {
		t.Fatal("first sign-in failed")
	}
	for change, want := range map[string]string{
		"local_login = true, sso_login = false": "sso_off",
		"disabled = true":                       "disabled",
	} {
		// The lock lets the sign-in find the user, then stops it before the session is made.
		_, c := e.signIn("/", func(url.Values) {
			tx, err := e.pool.Begin(ctx)
			if err != nil {
				t.Error(err)
				return
			}
			if _, err := tx.Exec(ctx, "UPDATE users SET "+change+" WHERE id = $1", id); err != nil {
				t.Error(err)
			}
			go func() {
				defer tx.Commit(ctx)
				for waiting := 0; waiting == 0; {
					if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
						WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
						t.Error(err)
						return
					}
				}
			}()
		})
		if c != "" {
			t.Errorf("%s: signed in", want)
		}
		if es := e.audits("auth.login_failed"); len(es) == 0 || es[len(es)-1].Data["reason"] != want {
			t.Errorf("%s: audit %+v", want, es)
		}
		e.pool.Exec(ctx, "UPDATE users SET local_login = false, sso_login = true, disabled = false WHERE id = $1", id)
	}
}
