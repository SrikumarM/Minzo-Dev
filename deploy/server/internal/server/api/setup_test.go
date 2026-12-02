// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/store"
)

// setupEnv is an env whose database has a live setup token and no administrator, as a fresh install
// has. It returns the token value, which only the test and the hash know.
func setupEnv(t *testing.T, o Options) (*env, string) {
	t.Helper()
	e := newEnvWith(t, o)
	value, hash := auth.NewToken()
	if _, err := store.CreateSetupToken(ctx, e.pool, hash, time.Now().Add(auth.SetupTokenTTL)); err != nil {
		t.Fatal(err)
	}
	return e, value
}

// claim is the body of POST /api/setup for an account named name.
func claim(token, name string) map[string]string {
	return map[string]string{"token": token, "username": name, "email": name + "@example.internal",
		"displayName": "First Admin", "password": "a-password-the-operator-chose"}
}

func TestSetupClaim(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "setup-token")
	if err := os.WriteFile(file, []byte("the-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e, token := setupEnv(t, Options{SetupTokenFile: file})

	e.do(req{method: "GET", path: "/api/setup", csrf: true}).want(http.StatusOK)
	e.do(req{method: "POST", path: "/api/setup/verify", body: map[string]string{"token": token}, csrf: true, addr: "10.0.0.1"}).want(http.StatusNoContent)
	if got := e.do(req{method: "POST", path: "/api/setup/verify", body: map[string]string{"token": token + "x"}, csrf: true, addr: "10.0.0.2"}); got.Code != http.StatusUnauthorized || got.code() != "bad_token" {
		t.Fatalf("wrong token: status %d code %q", got.Code, got.code())
	}

	got := e.do(req{method: "POST", path: "/api/setup", body: claim(token, "first.admin"), csrf: true, addr: "10.0.0.3"}).want(http.StatusOK)
	user, _ := got.json()["user"].(map[string]any)
	if user["username"] != "first.admin" || user["mustChangePassword"] != false || user["email"] != "first.admin@example.internal" {
		t.Fatalf("user %+v", user)
	}
	var signedIn bool
	for _, c := range got.Result().Cookies() {
		signedIn = signedIn || (c.Name == auth.CookieName && c.Value != "")
	}
	if !signedIn {
		t.Error("the claim did not open a session")
	}
	u, err := store.UserByName(ctx, e.pool, "first.admin")
	if err != nil {
		t.Fatal(err)
	}
	if n, err := store.CountEnabledGlobalAdmins(ctx, e.pool); err != nil || n != 1 {
		t.Fatalf("enabled global admins: %d, %v", n, err)
	}
	if rows := e.audits("auth.setup_admin"); len(rows) != 1 || rows[0].ActorID != u.ID {
		t.Fatalf("audit rows %+v", rows)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("the token file was not deleted: %v", err)
	}

	// The window is shut: every route is 404, and the token is spent.
	for _, r := range []req{
		{method: "GET", path: "/api/setup", csrf: true},
		{method: "POST", path: "/api/setup/verify", body: map[string]string{"token": token}, csrf: true, addr: "10.0.0.4"},
		{method: "POST", path: "/api/setup", body: claim(token, "second.admin"), csrf: true, addr: "10.0.0.5"},
	} {
		if got := e.do(r); got.Code != http.StatusNotFound || got.code() != "not_found" {
			t.Errorf("%s %s after the claim: status %d code %q", r.method, r.path, got.Code, got.code())
		}
	}
}

// TestSetupClaimRefusals covers the bodies and tokens the claim refuses, and that none of them
// leaves a user behind.
func TestSetupClaimRefusals(t *testing.T) {
	e, token := setupEnv(t, Options{})
	e.user("taken.name")
	addr := 100
	post := func(body map[string]string) resp {
		addr++
		return e.do(req{method: "POST", path: "/api/setup", body: body, csrf: true, addr: "10.1.0." + itoa(int64(addr%250))})
	}
	bad := claim(token+"x", "wrong.token")
	short := claim(token, "short.password")
	short["password"] = "short"
	badName := claim(token, "not a username")
	for _, tc := range []struct {
		name string
		body map[string]string
		want int
		code string
	}{
		{"wrong token", bad, http.StatusUnauthorized, "bad_token"},
		{"username against the rule", badName, http.StatusBadRequest, "bad_request"},
		{"password under the policy", short, http.StatusBadRequest, "bad_request"},
		{"username taken", claim(token, "taken.name"), http.StatusConflict, "conflict"},
	} {
		if got := post(tc.body); got.Code != tc.want || got.code() != tc.code {
			t.Errorf("%s: status %d code %q, want %d %q", tc.name, got.Code, got.code(), tc.want, tc.code)
		}
	}
	// taken.name is not an admin, and nothing else was created.
	if n, err := store.CountEnabledGlobalAdmins(ctx, e.pool); err != nil || n != 0 {
		t.Fatalf("enabled global admins: %d, %v", n, err)
	}
	// The right token still works after every refusal: a refused claim must not spend it.
	post(claim(token, "late.admin")).want(http.StatusOK)
}

// TestSetupTokenReuse covers the single use: a second claim with the same token loses, whichever
// order the two arrive in.
func TestSetupTokenReuse(t *testing.T) {
	e, token := setupEnv(t, Options{})
	e.do(req{method: "POST", path: "/api/setup", body: claim(token, "one.admin"), csrf: true, addr: "10.2.0.1"}).want(http.StatusOK)
	// 404, not 401: the install now has an administrator, so the route is gone before the token is
	// looked at.
	e.do(req{method: "POST", path: "/api/setup", body: claim(token, "two.admin"), csrf: true, addr: "10.2.0.2"}).want(http.StatusNotFound)
}

// TestSetupRace covers two browsers claiming at once: exactly one wins, and the install ends with
// exactly one administrator.
func TestSetupRace(t *testing.T) {
	e, token := setupEnv(t, Options{})
	codes := make([]int, 2)
	var wg sync.WaitGroup
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i] = e.do(req{method: "POST", path: "/api/setup", body: claim(token, "race"+itoa(int64(i))),
				csrf: true, addr: "10.3.0." + itoa(int64(i+1))}).Code
		}()
	}
	wg.Wait()
	won := 0
	for _, c := range codes {
		switch c {
		case http.StatusOK:
			won++
		case http.StatusNotFound, http.StatusUnauthorized:
		default:
			t.Errorf("claim answered %d, want 200, 404 or 401", c)
		}
	}
	if won != 1 {
		t.Errorf("%d claims won, want 1 (%v)", won, codes)
	}
	if n, err := store.CountEnabledGlobalAdmins(ctx, e.pool); err != nil || n != 1 {
		t.Fatalf("enabled global admins: %d, %v", n, err)
	}
}

// TestSetupRateLimited covers R5: the attempts are counted against the client address, and one
// address past the limit cannot lock another one out, because there is no username key to share.
func TestSetupRateLimited(t *testing.T) {
	e, token := setupEnv(t, Options{})
	st, err := e.s.policy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	limited := false
	for i := 0; i <= st.LoginLimitAddress; i++ {
		got := e.do(req{method: "POST", path: "/api/setup/verify", body: map[string]string{"token": token + "x"}, csrf: true, addr: "10.4.0.1"})
		limited = limited || got.Code == http.StatusTooManyRequests
	}
	if !limited {
		t.Errorf("no 429 after %d wrong tokens from one address", st.LoginLimitAddress+1)
	}
	e.do(req{method: "POST", path: "/api/setup/verify", body: map[string]string{"token": token}, csrf: true, addr: "10.4.0.2"}).want(http.StatusNoContent)
}

// TestSetupTokenExpired covers the 24-hour expiry: an expired row is no token at all.
func TestSetupTokenExpired(t *testing.T) {
	e := newEnv(t)
	value, hash := auth.NewToken()
	if _, err := store.CreateSetupToken(ctx, e.pool, hash, time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	// The install has no administrator, so the route is there; the token is not.
	e.do(req{method: "GET", path: "/api/setup", csrf: true}).want(http.StatusOK)
	e.do(req{method: "POST", path: "/api/setup/verify", body: map[string]string{"token": value}, csrf: true, addr: "10.5.0.1"}).want(http.StatusUnauthorized)
}

// TestSetupTokenRows covers the store side: the live token is the newest unused, unexpired row,
// claiming it is once only, and a rotation leaves nothing live.
func TestSetupTokenRows(t *testing.T) {
	e := newEnv(t)
	if _, err := store.LiveSetupToken(ctx, e.pool); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("empty table: %v", err)
	}
	_, old := auth.NewToken()
	if _, err := store.CreateSetupToken(ctx, e.pool, old, time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LiveSetupToken(ctx, e.pool); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expired only: %v", err)
	}
	_, hash := auth.NewToken()
	made, err := store.CreateSetupToken(ctx, e.pool, hash, time.Now().Add(auth.SetupTokenTTL))
	if err != nil {
		t.Fatal(err)
	}
	live, err := store.LiveSetupToken(ctx, e.pool)
	if err != nil || live.ID != made.ID {
		t.Fatalf("live token %+v, want %d: %v", live, made.ID, err)
	}
	if err := store.UseSetupToken(ctx, e.pool, made.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.UseSetupToken(ctx, e.pool, made.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("second use: %v", err)
	}
	if _, err := store.LiveSetupToken(ctx, e.pool); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("after the claim: %v", err)
	}
	_, next := auth.NewToken()
	if _, err := store.CreateSetupToken(ctx, e.pool, next, time.Now().Add(auth.SetupTokenTTL)); err != nil {
		t.Fatal(err)
	}
	if err := store.ExpireSetupTokens(ctx, e.pool); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LiveSetupToken(ctx, e.pool); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("after a rotation: %v", err)
	}
}

// TestSetupUnderRequireMFA covers R8: a policy that requires a second factor does not lock the new
// administrator out. The account signs in, and every route but enrolment answers
// mfa_enrolment_required, which is what sends the web UI to the enrolment screen - the same handling
// an administrator who turns the policy on gets.
func TestSetupUnderRequireMFA(t *testing.T) {
	e, token := setupEnv(t, Options{})
	if err := store.SetAuthSettings(ctx, e.pool, requireMFA(true)); err != nil {
		t.Fatal(err)
	}
	got := e.do(req{method: "POST", path: "/api/setup", body: claim(token, "mfa.admin"), csrf: true, addr: "10.6.0.1"}).want(http.StatusOK)
	cookie := ""
	for _, c := range got.Result().Cookies() {
		if c.Name == auth.CookieName {
			cookie = c.Value
		}
	}
	me := e.do(req{method: "GET", path: "/api/me", cookie: cookie}).want(http.StatusOK).json()
	if me["mfaEnrolmentRequired"] != true {
		t.Fatalf("GET /api/me says %v for mfaEnrolmentRequired", me["mfaEnrolmentRequired"])
	}
	// The enrolment route is open to that session; an ordinary route is not.
	e.do(req{method: "GET", path: "/api/me/mfa", cookie: cookie}).want(http.StatusOK)
	if refused := e.do(req{method: "GET", path: "/api/projects", cookie: cookie}); refused.Code != http.StatusForbidden || refused.code() != "mfa_enrolment_required" {
		t.Fatalf("GET /api/projects: status %d code %q", refused.Code, refused.code())
	}
}
