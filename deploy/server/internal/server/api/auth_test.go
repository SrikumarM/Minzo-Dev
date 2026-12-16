// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/store"
)

func TestLogin(t *testing.T) {
	e := newEnv(t)
	u := e.user("dev.tan", global("developer"))
	off := e.user("old.ong")
	store.InTx(ctx, e.pool, func(tx pgx.Tx) error { return store.SetDisabled(ctx, tx, off.ID, true) })

	r, cookie := e.login("DEV.TAN", password("dev.tan"), "192.0.2.1")
	r.want(http.StatusOK)
	if cookie == "" {
		t.Fatal("no session cookie")
	}
	set := r.Header().Get("Set-Cookie")
	for _, flag := range []string{auth.CookieName + "=", "Path=/", "HttpOnly", "Secure", "SameSite=Strict"} {
		if !strings.Contains(set, flag) {
			t.Errorf("Set-Cookie %q lacks %s", set, flag)
		}
	}
	if strings.Contains(set, "Max-Age") || strings.Contains(set, "Expires") {
		t.Errorf("Set-Cookie %q is persistent", set)
	}
	if got := r.json()["user"].(map[string]any)["mustChangePassword"]; got != false {
		t.Errorf("mustChangePassword = %v", got)
	}
	if es := e.audits("auth.login"); len(es) != 1 || es[0].ActorID != u.ID {
		t.Fatalf("auth.login rows %+v", es)
	}
	e.do(req{method: "GET", path: "/api/me", cookie: cookie}).want(http.StatusOK)

	wrong, _ := e.login("dev.tan", "not-the-password", "192.0.2.2")
	unknown, _ := e.login("nobody", "not-the-password", "192.0.2.3")
	disabled, _ := e.login("old.ong", password("old.ong"), "192.0.2.4")
	for _, r := range []resp{wrong, unknown, disabled} {
		r.want(http.StatusUnauthorized)
		if r.Body.String() != wrong.Body.String() {
			t.Errorf("bodies differ: %q and %q", r.Body.String(), wrong.Body.String())
		}
	}
	failed := e.audits("auth.login_failed")
	if len(failed) != 3 {
		t.Fatalf("%d auth.login_failed rows", len(failed))
	}
	for i, want := range []string{"bad_password", "unknown_user", "disabled"} {
		if failed[i].Data["reason"] != want {
			t.Errorf("row %d reason %v, want %s", i, failed[i].Data["reason"], want)
		}
	}
	if failed[1].ActorID != 0 || failed[1].TargetID != "" || strings.Contains(failed[1].Data["address"].(string), "nobody") {
		t.Errorf("unknown-user row %+v keeps the submitted name", failed[1])
	}

	// Without the CSRF header no session starts.
	r = e.do(req{method: "POST", path: "/api/auth/login", body: map[string]string{"username": "dev.tan", "password": password("dev.tan")}})
	r.want(http.StatusForbidden)
	if r.Header().Get("Set-Cookie") != "" {
		t.Error("a cookie was set without the CSRF header")
	}
	e.do(req{method: "POST", path: "/api/auth/login", body: `{"username":"dev.tan"}`, csrf: true}).want(http.StatusBadRequest)
	e.do(req{method: "POST", path: "/api/auth/login", body: `{"username":"a","password":"b","extra":1}`, csrf: true}).want(http.StatusBadRequest)
}

// TestLoginLimit covers AE4.
func TestLoginLimit(t *testing.T) {
	e := newEnv(t)
	dev := e.user("dev.tan")
	for range 5 {
		r, _ := e.login("dev.tan", "wrong-password", "192.0.2.1")
		r.want(http.StatusUnauthorized)
	}
	r, _ := e.login("dev.tan", password("dev.tan"), "192.0.2.1")
	if r.want(http.StatusTooManyRequests).code() != "rate_limited" {
		t.Fatalf("body %s", r.Body.String())
	}
	limited := e.audits("auth.rate_limited")
	if len(limited) != 1 {
		t.Fatalf("%d auth.rate_limited rows, want 1", len(limited))
	}
	if limited[0].TargetType != "user" || limited[0].TargetID != itoa(dev.ID) || limited[0].Data["limit"] != "address" {
		t.Errorf("auth.rate_limited row %+v", limited[0])
	}
	e.login("dev.tan", password("dev.tan"), "192.0.2.1")
	if n := len(e.audits("auth.rate_limited")); n != 1 {
		t.Fatalf("%d auth.rate_limited rows after a second refusal, want 1", n)
	}

	// The address is now over its limit for any username.
	e.user("ops.wong")
	r, _ = e.login("ops.wong", password("ops.wong"), "192.0.2.1")
	r.want(http.StatusTooManyRequests)
	// The same username from another address still signs in.
	r, _ = e.login("dev.tan", password("dev.tan"), "192.0.2.2")
	r.want(http.StatusOK)

	// Attempts refused for the address do not count against the username, so one address
	// cannot lock another user out.
	for range 60 {
		e.login("ops.wong", "wrong-password", "192.0.2.4")
	}
	r, _ = e.login("ops.wong", password("ops.wong"), "192.0.2.5")
	r.want(http.StatusOK)

	// A limit passed with an unknown name records the address, never the name: people sometimes
	// type their password into the username field.
	for range 5 {
		e.login("nobody", "wrong-password", "192.0.2.6")
	}
	r, _ = e.login("Secret-Password-1", "x", "192.0.2.6")
	r.want(http.StatusTooManyRequests)
	for _, ev := range e.audits("auth.rate_limited") {
		if strings.Contains(strings.ToLower(fmt.Sprint(ev)), "secret-password-1") {
			t.Errorf("auth.rate_limited row %+v keeps the submitted name", ev)
		}
	}

	// IPv6 clients are counted by /64, so rotating addresses within one does not help.
	for i := range 5 {
		e.login("nobody", "wrong-password", fmt.Sprintf("2001:db8::%d", i+1))
	}
	r, _ = e.login("dev.tan", password("dev.tan"), "2001:db8::99")
	r.want(http.StatusTooManyRequests)
	r, _ = e.login("dev.tan", password("dev.tan"), "2001:db8:0:1::1")
	r.want(http.StatusOK)

	// 50 attempts for one username across addresses within a minute; the 51st is refused.
	e.pool.Exec(ctx, "UPDATE login_attempts SET count = 50 WHERE key = $1", "u:"+e.s.loginKey("dev.tan"))
	r, _ = e.login("dev.tan", password("dev.tan"), "192.0.2.3")
	r.want(http.StatusTooManyRequests)
}

func TestLogout(t *testing.T) {
	e := newEnv(t)
	u := e.user("dev.tan")
	c := e.session(u)
	e.do(req{method: "POST", path: "/api/auth/logout", cookie: c}).want(http.StatusForbidden)
	r := e.do(req{method: "POST", path: "/api/auth/logout", cookie: c, csrf: true}).want(http.StatusNoContent)
	if !strings.Contains(r.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Errorf("logout does not clear the cookie: %q", r.Header().Get("Set-Cookie"))
	}
	r = e.do(req{method: "GET", path: "/api/me", cookie: c}).want(http.StatusUnauthorized)
	if !strings.Contains(r.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Error("a dead cookie is not cleared")
	}
	if len(e.audits("auth.logout")) != 1 {
		t.Error("no auth.logout row")
	}
	e.do(req{method: "POST", path: "/api/auth/logout", bearer: e.token(u)}).want(http.StatusForbidden)
}

// TestOneTimePassword covers the API half of AE3.
func TestOneTimePassword(t *testing.T) {
	e := newEnv(t)
	admin := e.user("admin", global("admin"))
	r := e.do(req{method: "POST", path: "/api/users", cookie: e.session(admin), csrf: true,
		body: map[string]any{"username": "new.admin", "roles": []map[string]any{{"role": "admin", "project": nil}}}}).want(http.StatusCreated)
	otp := r.json()["oneTimePassword"].(string)

	r, c := e.login("new.admin", otp, "192.0.2.9")
	r.want(http.StatusOK)
	if r.json()["user"].(map[string]any)["mustChangePassword"] != true {
		t.Fatal("mustChangePassword not reported")
	}
	if e.do(req{method: "GET", path: "/api/users", cookie: c}).want(http.StatusForbidden).code() != "password_change_required" {
		t.Fatal("wrong code")
	}
	e.do(req{method: "GET", path: "/api/me", cookie: c}).want(http.StatusOK)
	change := func(cur, next string) resp {
		return e.do(req{method: "POST", path: "/api/me/password", cookie: c, csrf: true,
			body: map[string]string{"currentPassword": cur, "newPassword": next}})
	}
	change(otp, otp).want(http.StatusBadRequest)
	change(otp, "short").want(http.StatusBadRequest)
	change("wrong-current-password", "a new long password").want(http.StatusForbidden)
	change(otp, "a new long password").want(http.StatusNoContent)
	e.do(req{method: "GET", path: "/api/users", cookie: c}).want(http.StatusOK)
	if len(e.audits("auth.password_change")) != 1 {
		t.Error("no auth.password_change row")
	}
}

// TestOneTimePasswordExpires: the sign-in policy says how long a one-time password works. After that
// only someone who types it right is told so, and a reset gives a new one.
func TestOneTimePasswordExpires(t *testing.T) {
	e := newEnv(t)
	admin := e.session(e.user("admin", global("admin")))
	e.putPolicy(admin, map[string]any{"oneTimePasswordHours": 2}).want(http.StatusOK)
	created := e.do(req{method: "POST", path: "/api/users", cookie: admin, csrf: true, body: map[string]any{"username": "dev.tan"}}).
		want(http.StatusCreated).json()
	user, otp := created["user"].(map[string]any), created["oneTimePassword"].(string)
	until, err := time.Parse(time.RFC3339, user["oneTimePasswordExpiresAt"].(string))
	if left := time.Until(until); err != nil || left < 119*time.Minute || left > 121*time.Minute {
		t.Fatalf("expires in %v, %v; want 2 hours", left, err)
	}
	u, _ := store.UserByName(ctx, e.pool, "dev.tan")
	r, early := e.login("dev.tan", otp, "192.0.2.1")
	r.want(http.StatusOK)

	e.pool.Exec(ctx, "UPDATE users SET otp_expires_at = now() - interval '1 minute' WHERE id = $1", u.ID)
	r, _ = e.login("dev.tan", otp, "192.0.2.2")
	if code := r.want(http.StatusForbidden).code(); code != "one_time_password_expired" {
		t.Fatal(code)
	}
	r, _ = e.login("dev.tan", "a wrong password", "192.0.2.2")
	if code := r.want(http.StatusUnauthorized).code(); code != "unauthorized" {
		t.Fatal(code)
	}
	if es := e.audits("auth.login_failed"); len(es) != 2 || es[0].Data["reason"] != "otp_expired" && es[1].Data["reason"] != "otp_expired" {
		t.Fatalf("audit rows %+v", es)
	}
	// A session from before the expiry still has to choose a password.
	if code := e.do(req{method: "GET", path: "/api/projects", cookie: early}).want(http.StatusForbidden).code(); code != "password_change_required" {
		t.Fatal(code)
	}

	again := e.do(req{method: "POST", path: "/api/users/" + itoa(u.ID) + "/password-reset", cookie: admin, csrf: true}).want(http.StatusOK).json()
	if s, _ := again["oneTimePasswordExpiresAt"].(string); s == "" {
		t.Fatalf("reset answer %v", again)
	}
	r, c := e.login("dev.tan", again["oneTimePassword"].(string), "192.0.2.3")
	r.want(http.StatusOK)
	e.do(req{method: "POST", path: "/api/me/password", cookie: c, csrf: true,
		body: map[string]string{"currentPassword": again["oneTimePassword"].(string), "newPassword": "a new long password"}}).want(http.StatusNoContent)
	if me := e.do(req{method: "GET", path: "/api/me", cookie: c}).want(http.StatusOK).json(); me["oneTimePasswordExpiresAt"] != nil {
		t.Fatalf("a chosen password expires: %v", me)
	}
}

func TestPasswordChangeEndsOtherSessionsAndTokens(t *testing.T) {
	e := newEnv(t)
	u := e.user("dev.tan")
	keep, other, tok := e.session(u), e.session(u), e.token(u)
	e.do(req{method: "POST", path: "/api/me/password", cookie: keep, csrf: true,
		body: map[string]string{"currentPassword": password("dev.tan"), "newPassword": "another long password"}}).want(http.StatusNoContent)
	// The session the change was sent from stays signed in; every other session ends.
	e.do(req{method: "GET", path: "/api/me", cookie: keep}).want(http.StatusOK)
	e.do(req{method: "GET", path: "/api/me", cookie: other}).want(http.StatusUnauthorized)
	// API tokens are revoked, so a token that may have leaked with the old password stops working.
	e.do(req{method: "GET", path: "/api/me", bearer: tok}).want(http.StatusUnauthorized)
}

// TestCSRF covers AE5. POST /api/users is session-only (R6), so the bearer half uses
// POST /api/projects.
func TestCSRF(t *testing.T) {
	e := newEnv(t)
	admin := e.user("admin", global("admin"))
	c := e.session(admin)
	body := map[string]any{"username": "dev.tan"}
	e.do(req{method: "POST", path: "/api/users", cookie: c, body: body}).want(http.StatusForbidden)
	e.do(req{method: "POST", path: "/api/users", cookie: c, body: body,
		headers: map[string]string{"X-Requested-With": "CI"}}).want(http.StatusForbidden)
	if denied := e.audits("access.denied"); len(denied) != 2 || denied[0].Data["reason"] != "csrf" {
		t.Fatalf("access.denied rows %+v", denied)
	}
	e.do(req{method: "POST", path: "/api/projects", bearer: e.token(admin), body: map[string]string{"name": "platform"}}).want(http.StatusCreated)
	e.do(req{method: "POST", path: "/api/users", cookie: c, csrf: true, body: body}).want(http.StatusCreated)
}

// TestDisable covers AE6.
func TestDisable(t *testing.T) {
	e := newEnv(t)
	admin := e.user("admin", global("admin"))
	u := e.user("dev.tan", global("developer"))
	c, tok := e.session(u), e.token(u)
	patch := func(disabled bool) {
		path := "/api/users/" + itoa(u.ID) + "/enable"
		if disabled {
			path = "/api/users/" + itoa(u.ID) + "/disable"
		}
		e.do(req{method: "POST", path: path, bearer: e.token(admin)}).want(http.StatusOK)
	}
	patch(true)
	e.do(req{method: "GET", path: "/api/me", cookie: c}).want(http.StatusUnauthorized)
	e.do(req{method: "GET", path: "/api/me", bearer: tok}).want(http.StatusUnauthorized)
	patch(false)
	e.do(req{method: "GET", path: "/api/me", cookie: c}).want(http.StatusUnauthorized)
	e.do(req{method: "GET", path: "/api/me", bearer: tok}).want(http.StatusUnauthorized)
	if len(e.audits("user.disable")) != 1 || len(e.audits("user.enable")) != 1 {
		t.Error("missing user.disable or user.enable row")
	}
}

func TestResetPassword(t *testing.T) {
	e := newEnv(t)
	admin := e.user("admin", global("admin"))
	u := e.user("dev.tan")
	c, tok := e.session(u), e.token(u)
	path := "/api/users/" + itoa(u.ID) + "/password-reset"
	e.do(req{method: "POST", path: path, bearer: e.token(admin)}).want(http.StatusForbidden)
	e.do(req{method: "POST", path: "/api/users", bearer: e.token(admin), body: map[string]string{"username": "x"}}).want(http.StatusForbidden)
	r := e.do(req{method: "POST", path: path, cookie: e.session(admin), csrf: true}).want(http.StatusOK)
	otp := r.json()["oneTimePassword"].(string)
	e.do(req{method: "GET", path: "/api/me", cookie: c}).want(http.StatusUnauthorized)
	e.do(req{method: "GET", path: "/api/me", bearer: tok}).want(http.StatusUnauthorized)
	r, _ = e.login("dev.tan", otp, "192.0.2.7")
	r.want(http.StatusOK)
	if len(e.audits("user.password_reset")) != 1 {
		t.Error("no user.password_reset row")
	}
}

func TestStoreFailure(t *testing.T) {
	e := newEnv(t)
	u := e.user("dev.tan")
	c := e.session(u)
	e.pool.Close()
	if r := e.do(req{method: "GET", path: "/api/me", cookie: c}); r.Code != http.StatusInternalServerError || r.code() != "internal" {
		t.Fatalf("status %d body %s", r.Code, r.Body.String())
	}
}

func TestUnknownRoute(t *testing.T) {
	e := newEnv(t)
	if r := e.do(req{method: "GET", path: "/api/nothing"}); r.Code != http.StatusNotFound || r.code() != "not_found" {
		t.Fatalf("status %d body %s", r.Code, r.Body.String())
	}
}

func TestLimitAddr(t *testing.T) {
	for in, want := range map[string]string{
		"192.0.2.1":        "192.0.2.1",
		"2001:db8::1":      "2001:db8::/64",
		"2001:db8::ffff:1": "2001:db8::/64",
		"2001:db8:0:1::1":  "2001:db8:0:1::/64",
		"::ffff:192.0.2.1": "192.0.2.1",
		"not-an-address":   "not-an-address",
	} {
		if got := limitAddr(in); got != want {
			t.Errorf("limitAddr(%q) = %q, want %q", in, got, want)
		}
	}
}
