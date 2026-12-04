// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"net/http"
	"testing"
)

// TestResolvePageSize: the effective page size follows the org default when the user leaves it at the
// 0 sentinel, a user override wins when unlocked, and a lock forces the org value (rebrand).
func TestResolvePageSize(t *testing.T) {
	base := defaultPreferences() // user PageSize 0 = follow org
	if eff, _ := resolve(base, orgDefaults{}, nil); eff.PageSize != 10 {
		t.Errorf("no org default: %d, want the shipped 10", eff.PageSize)
	}
	if eff, _ := resolve(base, orgDefaults{PageSize: 50}, nil); eff.PageSize != 50 {
		t.Errorf("org default: %d, want 50", eff.PageSize)
	}
	over := base
	over.PageSize = 100
	if eff, _ := resolve(over, orgDefaults{PageSize: 50}, nil); eff.PageSize != 100 {
		t.Errorf("unlocked user override: %d, want 100", eff.PageSize)
	}
	if eff, lk := resolve(over, orgDefaults{PageSize: 50}, map[string]bool{"pageSize": true}); eff.PageSize != 50 || !lk["pageSize"] {
		t.Errorf("locked: size %d lock %v, want 50 and locked", eff.PageSize, lk["pageSize"])
	}
}

// TestCheckDefaultsPageSize: the org appearance defaults accept only the offered page sizes.
func TestCheckDefaultsPageSize(t *testing.T) {
	for _, v := range []int{0, 10, 50, 100} {
		if err := checkDefaults([]byte(fmt.Sprintf(`{"pageSize":%d}`, v))); err != nil {
			t.Errorf("pageSize %d rejected: %v", v, err)
		}
	}
	for _, v := range []int{1, 7, 25, 200} {
		if err := checkDefaults([]byte(fmt.Sprintf(`{"pageSize":%d}`, v))); err == nil {
			t.Errorf("pageSize %d accepted", v)
		}
	}
}

// Preferences are the caller's own: the route has no user id, a stranger sees the defaults, a
// signed-out caller is refused, and every value is checked on the way in.
func TestMyPreferences(t *testing.T) {
	e := newEnv(t)
	alice := e.token(e.user("alice"))
	bob := e.token(e.user("bob"))
	get := func(tok string) map[string]any {
		return e.do(req{method: "GET", path: "/api/me/preferences", bearer: tok}).want(http.StatusOK).json()
	}
	put := func(tok string, body any) resp {
		return e.do(req{method: "PUT", path: "/api/me/preferences", bearer: tok, body: body})
	}

	e.do(req{method: "GET", path: "/api/me/preferences"}).want(http.StatusUnauthorized)
	e.do(req{method: "PUT", path: "/api/me/preferences", body: map[string]any{}}).want(http.StatusUnauthorized)
	// pageSize has no org setting here, so it resolves to the shipped default of 10 (rebrand).
	if g := get(alice); g["theme"] != "system" || g["pageSize"] != float64(10) || g["timestamps"] != "relative" || g["motion"] != "system" {
		t.Fatalf("defaults %v", g)
	}

	saved := put(alice, map[string]any{"theme": "dark", "motion": "full", "timeZone": "Asia/Jakarta", "timeFormat": "24h",
		"timestamps": "absolute", "dateFormat": "iso", "landingPage": "pipelines", "defaultProject": "web", "logWrap": true,
		"logTimestamps": true, "logFontSize": "large", "sidebarCollapsed": true, "pageSize": 100}).want(http.StatusOK).json()
	if saved["theme"] != "dark" || saved["pageSize"] != float64(100) {
		t.Fatalf("saved %v", saved)
	}
	// timeZone is an organization-locked field (rebrand R2): a user's save of it is ignored, so the
	// effective value stays the org default (empty here). landingPage and motion are not locked.
	if g := get(alice); g["motion"] != "full" || g["timeZone"] != "" || g["landingPage"] != "pipelines" || g["logWrap"] != true {
		t.Fatalf("alice reads %v", g)
	}
	if locked := get(alice)["locked"].(map[string]any); locked["timeZone"] != true || locked["landingPage"] != false {
		t.Fatalf("lock map %v", locked)
	}
	if g := get(bob); g["theme"] != "system" || g["defaultProject"] != "" {
		t.Fatalf("bob reads alice's preferences: %v", g)
	}
	// A PUT replaces: a field left out is back at its default.
	if g := put(alice, map[string]any{"theme": "light"}).want(http.StatusOK).json(); g["pageSize"] != float64(10) || g["motion"] != "system" {
		t.Fatalf("replaced %v", g)
	}
	var audited int
	if err := e.pool.QueryRow(ctx, "SELECT count(*) FROM audit_log WHERE action = 'user.preferences_update'").Scan(&audited); err != nil || audited != 2 {
		t.Errorf("%d audit rows (%v), want 2", audited, err)
	}

	for name, body := range map[string]map[string]any{
		"theme":      {"theme": "neon"},
		"motion":     {"motion": "sometimes"},
		"pageSize":   {"pageSize": 7},
		"timeZone":   {"timeZone": "../../etc"},
		"landing":    {"landingPage": "settings"},
		"gone field": {"notifyEmail": "alice@example.com"}, // personal channels now (ADR 0049)
		"unknown":    {"userId": 1},
	} {
		if r := put(alice, body); r.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400: %s", name, r.Code, r.Body)
		}
	}
	if g := get(alice); g["theme"] != "light" {
		t.Errorf("a refused PUT changed the stored preferences: %v", g)
	}
}
