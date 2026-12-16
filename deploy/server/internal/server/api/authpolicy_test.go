// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"minzo.dev/minzo/internal/server/store"
)

// policyEnv is an admin session on a fresh server.
func policyEnv(t *testing.T) (*env, string) {
	t.Helper()
	e := newEnv(t)
	return e, e.session(e.user("root", global("admin")))
}

func (e *env) putPolicy(cookie string, body map[string]any) resp {
	e.t.Helper()
	return e.do(req{method: "PUT", path: "/api/auth/settings", cookie: cookie, csrf: true, body: body})
}

// TestAuthPolicyRanges: a holder of auth.manage may move a policy number inside its range and may
// not widen it or switch it off. Without this the settings would be a weaker control than the
// constants they replaced (ADR 0057).
func TestAuthPolicyRanges(t *testing.T) {
	e, c := policyEnv(t)
	for _, bad := range []map[string]any{
		{"passwordMinLength": 8},        // below the floor the server has always enforced
		{"passwordMinLength": 0},        // omitted as zero rather than left out
		{"passwordMinLength": 1000},     // a maximum no one can type
		{"sessionIdleMinutes": 0},       // no idle timeout at all
		{"sessionIdleMinutes": 525600},  // a year of idling
		{"sessionAbsoluteHours": 0},     // a session that never ends
		{"sessionAbsoluteHours": 87600}, // ten years, which is not a session
		{"tokenMaxDays": 0},
		{"tokenMaxDays": 3650},
		{"tokenDefaultDays": 400},
		{"loginLimitAddress": 0},
		{"loginLimitAddress": 100000}, // a limit a brute force would not notice
		{"loginLimitUserAddress": 100000},
		{"loginLimitUser": 100000},
	} {
		r := e.putPolicy(c, bad)
		if r.Code != http.StatusBadRequest {
			t.Errorf("%v: status %d, want 400: %s", bad, r.Code, r.Body.String())
		}
	}
	// tokenDefaultDays above tokenMaxDays would make every token creation fail.
	if r := e.putPolicy(c, map[string]any{"tokenDefaultDays": 90, "tokenMaxDays": 30}); r.Code != http.StatusBadRequest {
		t.Errorf("a default above the maximum: status %d, want 400", r.Code)
	}
	if got, _ := store.GetAuthSettings(ctx, e.pool); got != store.AuthDefaults {
		t.Fatalf("a refused call changed the row: %+v", got)
	}
	// Every floor and ceiling itself is allowed.
	for _, r := range store.AuthRanges {
		for _, v := range []int{r.Min, r.Max} {
			body := map[string]any{r.Key: v}
			if r.Key == "tokenMaxDays" {
				body["tokenDefaultDays"] = min(v, store.AuthDefaults.TokenDefaultDays)
			}
			if resp := e.putPolicy(c, body); resp.Code != http.StatusOK {
				t.Errorf("%s = %d refused: %s", r.Key, v, resp.Body.String())
			}
			e.putPolicy(c, map[string]any{r.Key: *r.Field(&store.AuthDefaults), "tokenDefaultDays": store.AuthDefaults.TokenDefaultDays})
		}
	}
}

// TestAuthPolicyNamesChangedKeys: the audit row says which keys changed, and a call that names one
// key leaves the rest alone.
func TestAuthPolicyNamesChangedKeys(t *testing.T) {
	e, c := policyEnv(t)
	// not requireMfa: requiring two-step would lock this session out of the next call.
	e.putPolicy(c, map[string]any{"passwordRequireUpper": true, "passwordMinLength": 16}).want(http.StatusOK)
	got, err := store.GetAuthSettings(ctx, e.pool)
	if err != nil {
		t.Fatal(err)
	}
	if !got.PasswordRequireUpper || got.PasswordMinLength != 16 || got.SessionIdleMinutes != store.AuthDefaults.SessionIdleMinutes {
		t.Fatalf("stored %+v", got)
	}
	rows := e.audits("auth.settings_update")
	if len(rows) != 1 {
		t.Fatalf("%d audit rows", len(rows))
	}
	changed, _ := rows[0].Data["changed"].([]any)
	if len(changed) != 2 || changed[0] != "passwordRequireUpper" || changed[1] != "passwordMinLength" {
		t.Errorf("changed = %v, want passwordRequireUpper and passwordMinLength", rows[0].Data["changed"])
	}
	// A second call naming nothing but the idle timeout keeps the first change.
	e.putPolicy(c, map[string]any{"sessionIdleMinutes": 60}).want(http.StatusOK)
	if got, _ := store.GetAuthSettings(ctx, e.pool); !got.PasswordRequireUpper || got.PasswordMinLength != 16 || got.SessionIdleMinutes != 60 {
		t.Fatalf("stored %+v", got)
	}
	if rows := e.audits("auth.settings_update"); len(rows) != 2 {
		t.Fatalf("%d audit rows", len(rows))
	}
}

// TestAuthSettingsPerKeyPermission: the one route backs three tabs, so setAuthSettings judges each
// changed key on its own manage. A holder of a single manage writes only the keys that manage
// covers and is refused (403) on the rest; a caller with a view but no manage cannot write even a
// no-op. This per-key gate is the route's only authorization, so it carries real weight (rebrand).
func TestAuthSettingsPerKeyPermission(t *testing.T) {
	e := newEnv(t)
	e.scopedRole("secmgr", "security.manage all")
	e.scopedRole("authmgr", "auth.manage all")
	e.scopedRole("mfamgr", "mfa.manage all")
	sec := e.session(e.user("sam", global("secmgr")))
	authm := e.session(e.user("alex", global("authmgr")))
	mfam := e.session(e.user("mimi", global("mfamgr")))

	// A policy field needs security.manage, the MFA requirement mfa.manage, and auth.manage writes
	// nothing here. First the writes that must be refused: a holder of one manage is turned away on the
	// other key. Each refusal asserts the body names the permission the gate wants,
	// not merely a 403, so a later 403 for another reason cannot hide a broken per-key check. These
	// run while every key is still at its default, so each body is a real change the gate must judge
	// (an unchanged key is no change, so it would never be refused).
	for _, tc := range []struct {
		who  string
		c    string
		body map[string]any
		want string // the permission the refusal must name
	}{
		{"security.manage cannot require MFA", sec, map[string]any{"requireMfa": true}, "mfa.manage"},
		{"auth.manage cannot change a policy field", authm, map[string]any{"passwordMinLength": 20}, "security.manage"},
		{"auth.manage cannot require MFA", authm, map[string]any{"requireMfa": true}, "security.manage"},
		{"mfa.manage cannot change a policy field", mfam, map[string]any{"passwordMinLength": 24}, "security.manage"},
	} {
		if r := e.putPolicy(tc.c, tc.body); r.Code != http.StatusForbidden ||
			!strings.Contains(r.Body.String(), "missing permission "+tc.want) {
			t.Errorf("%s: status %d, want 403 naming %q: %s", tc.who, r.Code, tc.want, r.Body.String())
		}
	}
	// Nothing above changed: the defaults stand.
	if got, _ := store.GetAuthSettings(ctx, e.pool); got != store.AuthDefaults {
		t.Errorf("a refused key changed the row: %+v", got)
	}
	// A caller with a view but no manage cannot write even a no-op: the floor refuses it, naming a
	// manage.
	e.scopedRole("secview", "security.view all")
	view := e.session(e.user("vic", global("secview")))
	if r := e.putPolicy(view, map[string]any{"passwordMinLength": 16}); r.Code != http.StatusForbidden ||
		!strings.Contains(r.Body.String(), "missing permission security.manage") {
		t.Errorf("a view-only caller was not refused by the floor: status %d: %s", r.Code, r.Body.String())
	}
	// Now the writes that must succeed, each a real change its holder's manage covers. Requiring
	// MFA is last, because once stored it blocks every non-enrolled session.
	e.putPolicy(sec, map[string]any{"passwordMinLength": 16}).want(http.StatusOK)
	e.putPolicy(mfam, map[string]any{"requireMfa": true}).want(http.StatusOK)
}

// TestRequireSsoIsGone: the setting became an option of each user (ADR 0070); a script that still sends
// it is told so instead of believing it worked.
func TestRequireSsoIsGone(t *testing.T) {
	e, c := policyEnv(t)
	e.putPolicy(c, map[string]any{"requireSso": true}).want(http.StatusBadRequest)
}

// TestAuthPolicyAppliesToPasswords: the stored minimum, not the old constant, decides. The policy
// is saved through the route, which clears this replica's cache, so the next call sees it.
func TestAuthPolicyAppliesToPasswords(t *testing.T) {
	e := newEnv(t)
	admin := e.user("root", global("admin"))
	c := e.session(admin)
	change := func(pw string) resp {
		return e.do(req{method: "POST", path: "/api/me/password", cookie: c, csrf: true,
			body: map[string]string{"currentPassword": password("root"), "newPassword": pw}})
	}
	e.putPolicy(c, map[string]any{"passwordMinLength": 24}).want(http.StatusOK)
	r := change("twelve-chars")
	if r.Code != http.StatusBadRequest || !strings.Contains(r.Body.String(), "24 to 256") {
		t.Fatalf("status %d: %s", r.Code, r.Body.String())
	}
	change("a-password-of-at-least-24-characters").want(http.StatusNoContent)
}

// TestAuthPolicyAppliesToTokens: the default and maximum lifetime of a token come from the policy,
// for an API token and for a registration token, which are one concept's two shapes (ADR 0056).
func TestAuthPolicyAppliesToTokens(t *testing.T) {
	e, c := policyEnv(t)
	e.putPolicy(c, map[string]any{"tokenDefaultDays": 7, "tokenMaxDays": 30}).want(http.StatusOK)

	out := e.do(req{method: "POST", path: "/api/me/tokens", cookie: c, csrf: true,
		body: map[string]any{"name": "scripted"}}).want(http.StatusCreated).json()
	expires, err := time.Parse(time.RFC3339, out["expiresAt"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Until(expires).Hours(); d < 6*24 || d > 7*24 {
		t.Errorf("the default lifetime is %.0f hours, want about 7 days", d)
	}
	r := e.do(req{method: "POST", path: "/api/me/tokens", cookie: c, csrf: true,
		body: map[string]any{"name": "long", "expiresInDays": 90}})
	if r.Code != http.StatusBadRequest || !strings.Contains(r.Body.String(), "1 to 30") {
		t.Fatalf("status %d: %s", r.Code, r.Body.String())
	}

	store.CreatePool(ctx, e.pool, "policy-pool", "", false)
	n := 0
	reg := func(days int) resp {
		n++
		return e.do(req{method: "POST", path: "/api/regtokens", cookie: c, csrf: true,
			body: map[string]any{"name": fmt.Sprintf("policy-token-%d", n), "allowedPools": []string{"policy-pool"},
				"expiresAt": time.Now().AddDate(0, 0, days).Format(time.RFC3339)}})
	}
	if r := reg(60); r.Code != http.StatusBadRequest || !strings.Contains(r.Body.String(), "next 30 days") {
		t.Fatalf("a 60-day registration token: status %d: %s", r.Code, r.Body.String())
	}
	reg(20).want(http.StatusCreated)
}

// TestAuthPolicyAppliesToLoginLimit: the stored limit decides how many attempts an address gets.
func TestAuthPolicyAppliesToLoginLimit(t *testing.T) {
	e, c := policyEnv(t)
	e.putPolicy(c, map[string]any{"loginLimitAddress": 2}).want(http.StatusOK)
	e.user("dev.tan")
	for i, want := range []int{http.StatusOK, http.StatusOK, http.StatusTooManyRequests} {
		r, _ := e.login("dev.tan", password("dev.tan"), "192.0.2.77")
		if r.Code != want {
			t.Fatalf("attempt %d: status %d, want %d", i+1, r.Code, want)
		}
	}
}

// TestAuthPolicyPasswordComplexity: the required character classes, the distinct-character floor
// and the length ceiling are all enforced by the stored policy on a password the user chooses.
func TestAuthPolicyPasswordComplexity(t *testing.T) {
	e := newEnv(t)
	c := e.session(e.user("root", global("admin")))
	change := func(pw string) resp {
		return e.do(req{method: "POST", path: "/api/me/password", cookie: c, csrf: true,
			body: map[string]string{"currentPassword": password("root"), "newPassword": pw}})
	}
	e.putPolicy(c, map[string]any{"passwordMaxLength": 20, "passwordMinUnique": 6,
		"passwordRequireUpper": true, "passwordRequireLower": true,
		"passwordRequireDigit": true, "passwordRequireSymbol": true}).want(http.StatusOK)
	for _, bad := range []struct{ pw, want string }{
		{"aaaaaaaaaaaaA1!", "at least 6 different characters"}, // 4 distinct, below the floor
		{"abcdefghijkl1!", "uppercase letter"},
		{"ABCDEFGHIJKL1!", "lowercase letter"},
		{"Abcdefghijklmn!", "digit"},
		{"Abcdefghijkl123", "symbol"},
		{"Abcdefghijklmnopqr1!", "12 to 20 characters"}, // 20 runes ok; 21 is over
	} {
		pw := bad.pw
		if bad.want == "12 to 20 characters" {
			pw = "Abcdefghijklmnopqrs1!" // 21 runes
		}
		r := change(pw)
		if r.Code != http.StatusBadRequest || !strings.Contains(r.Body.String(), bad.want) {
			t.Errorf("%q: status %d, want 400 naming %q: %s", pw, r.Code, bad.want, r.Body.String())
		}
	}
	change("Abcdefghijk1!").want(http.StatusNoContent) // 13 runes, all four classes, 13 distinct
}

// TestAuthPolicyLockout: after lockoutThreshold wrong passwords an ordinary account is locked, and
// then even the correct password is refused with the same error a wrong one gives; a global Admin
// is never locked; clearing the counters lets the account back in.
func TestAuthPolicyLockout(t *testing.T) {
	e, c := policyEnv(t)
	// A high login limit so the rate limiter does not fire before lockout does.
	e.putPolicy(c, map[string]any{"lockoutThreshold": 3, "loginLimitAddress": 50, "loginLimitUserAddress": 50, "loginLimitUser": 100}).want(http.StatusOK)
	u := e.user("mallory")
	addr := "203.0.113.9"
	for i := 0; i < 3; i++ {
		if r, _ := e.login("mallory", "wrong", addr); r.Code != http.StatusUnauthorized {
			t.Fatalf("wrong-password attempt %d: status %d, want 401", i+1, r.Code)
		}
	}
	// The correct password is now refused, with the same 401 as a wrong one (no user enumeration).
	if r, cookie := e.login("mallory", password("mallory"), addr); r.Code != http.StatusUnauthorized || cookie != "" {
		t.Fatalf("locked account with the right password: status %d, cookie %q", r.Code, cookie)
	}
	// The audit trail, not the response, records the lock.
	rows := e.audits("auth.login_failed")
	if last := rows[len(rows)-1]; last.Data["reason"] != "locked" {
		t.Errorf("last failure reason = %v, want locked", last.Data["reason"])
	}
	// Clearing the counters (as an admin reset or re-enable does) lets the account sign in again.
	if err := store.ClearLoginFailures(ctx, e.pool, u.ID); err != nil {
		t.Fatal(err)
	}
	if r, cookie := e.login("mallory", password("mallory"), addr); r.Code != http.StatusOK || cookie == "" {
		t.Fatalf("after the reset: status %d, cookie %q: %s", r.Code, cookie, r.Body.String())
	}

	// A correct sign-in clears the counters through the login route itself: two wrong, one right,
	// two wrong again still signs in (the count never reaches 3).
	e.user("carol")
	for _, c := range []struct {
		pw   string
		want int
	}{{"wrong", http.StatusUnauthorized}, {"wrong", http.StatusUnauthorized}, {password("carol"), http.StatusOK},
		{"wrong", http.StatusUnauthorized}, {"wrong", http.StatusUnauthorized}, {password("carol"), http.StatusOK}} {
		if r, _ := e.login("carol", c.pw, "203.0.113.20"); r.Code != c.want {
			t.Fatalf("carol %q: status %d, want %d", c.pw, r.Code, c.want)
		}
	}

	// A global Admin is exempt: wrong passwords past the threshold never lock the account.
	e.user("boss", global("admin"))
	for i := 0; i < 5; i++ {
		e.login("boss", "wrong", "203.0.113.10")
	}
	if r, cookie := e.login("boss", password("boss"), "203.0.113.10"); r.Code != http.StatusOK || cookie == "" {
		t.Fatalf("admin after %d wrong passwords: status %d, cookie %q", 5, r.Code, cookie)
	}
}

// TestAuthPolicyCacheTTL: a policy written straight into the database, as another replica's call
// would, is picked up within authPolicyTTL and no later.
func TestAuthPolicyCacheTTL(t *testing.T) {
	if authPolicyTTL > 10*time.Second {
		t.Fatalf("authPolicyTTL is %v: too long to bound a replica's staleness", authPolicyTTL)
	}
	e := newEnv(t)
	if _, err := e.s.policy(ctx); err != nil { // fill the cache
		t.Fatal(err)
	}
	st := store.AuthDefaults
	st.PasswordMinLength = 32
	if err := store.SetAuthSettings(ctx, e.pool, st); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.s.policy(ctx); got.PasswordMinLength != store.AuthDefaults.PasswordMinLength {
		t.Errorf("the cache was not used: %+v", got)
	}
	// Age the cached copy by the TTL instead of waiting for it.
	c := e.s.authPolicy.Load()
	e.s.authPolicy.Store(&cachedPolicy{settings: c.settings, read: c.read.Add(-authPolicyTTL)})
	if got, _ := e.s.policy(ctx); got.PasswordMinLength != 32 {
		t.Errorf("still stale after the TTL: %+v", got)
	}
}
