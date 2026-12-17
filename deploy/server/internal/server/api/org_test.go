// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"minzo.dev/minzo/internal/server/store"
)

// seedLogo gives the install a one-pixel PNG so the public logo route answers 200.
func seedLogo(f *fixtures) {
	f.e.pool.Exec(ctx, "UPDATE org_settings SET logo = $1, logo_type = 'image/png' WHERE id", []byte("\x89PNG\r\n\x1a\n"))
}

// orgMatrixRows covers the organization tier routes (rebrand R2–R4): the public identity and logo,
// and the settings and brandings only a holder of the org permissions may reach.
func orgMatrixRows() []matrixRow {
	minzoID := func(f *fixtures) int64 {
		var id int64
		if err := f.e.pool.QueryRow(ctx, "SELECT id FROM brandings WHERE lower(name) = 'minzo default'").Scan(&id); err != nil {
			f.e.t.Fatal(err)
		}
		return id
	}
	custom := func(f *fixtures) int64 {
		id, err := store.CreateBranding(ctx, f.e.pool,
			store.Branding{Name: "cust" + f.next(), AppName: "Cust App", Font: "geist", Radius: "10px", Light: json.RawMessage("{}"), Dark: json.RawMessage("{}")}, f.target.ID)
		if err != nil {
			f.e.t.Fatal(err)
		}
		return id
	}
	settingsBody := func(f *fixtures) map[string]any {
		id := strconv.FormatInt(minzoID(f), 10)
		return map[string]any{"appName": "Minzo Dev", "activeBrandingId": id, "defaultBrandingId": id,
			"defaults": map[string]any{}, "locks": map[string]any{}}
	}
	brandBody := func(f *fixtures) map[string]any {
		return map[string]any{"name": "nb" + f.next(), "appName": "NB App", "font": "geist", "radius": "10px", "light": map[string]any{}, "dark": map[string]any{}}
	}
	return []matrixRow{
		{"GET", "/api/org/identity", "yyyyyyyy", static("/api/org/identity", nil)},
		{"GET", "/api/org/logo", "yyyyyyyy", func(f *fixtures, _ store.User) (string, any) { seedLogo(f); return "/api/org/logo", nil }},
		{"GET", "/api/org/settings", "ynnnnnnn", static("/api/org/settings", nil)},
		{"PUT", "/api/org/settings", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) { return "/api/org/settings", settingsBody(f) }},
		{"GET", "/api/org/smtp", "ynnnnnnn", static("/api/org/smtp", nil)},
		{"PUT", "/api/org/smtp", "ynnnnnnn", static("/api/org/smtp", map[string]any{"host": "", "port": 587, "tls": "starttls", "from": "", "username": ""})},
		// email is off here, so admin gets 200 {"ok": false}; everyone else 403 at the gate
		{"POST", "/api/org/smtp/test", "ynnnnnnn", static("/api/org/smtp/test", map[string]string{"to": "dev@example.com"})},
		// a JSON body is not a valid image, so admin gets 400 past the gates; everyone else 403
		{"GET", "/api/org/mcp", "ynnnnnnn", static("/api/org/mcp", nil)},
		{"PUT", "/api/org/mcp", "ynnnnnnn", static("/api/org/mcp", map[string]any{"enabled": true})},
		{"POST", "/api/org/logo", "vnnnnnnn", static("/api/org/logo", map[string]string{"not": "an image"})},
		{"DELETE", "/api/org/logo", "ynnnnnnn", static("/api/org/logo", nil)},
		{"GET", "/api/org/brandings", "ynnnnnnn", static("/api/org/brandings", nil)},
		{"PUT", "/api/org/active-branding", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/org/active-branding", map[string]any{"brandingId": strconv.FormatInt(custom(f), 10)}
		}},
		{"PUT", "/api/org/default-branding", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/org/default-branding", map[string]any{"brandingId": strconv.FormatInt(custom(f), 10)}
		}},
		{"POST", "/api/org/brandings", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) { return "/api/org/brandings", brandBody(f) }},
		{"PUT", "/api/org/brandings/{id}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/org/brandings/" + itoa(custom(f)), brandBody(f)
		}},
		{"DELETE", "/api/org/brandings/{id}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/org/brandings/" + itoa(custom(f)), nil
		}},
		{"GET", "/api/org/brandings/{id}/logo", "yyyyyyyy", func(f *fixtures, _ store.User) (string, any) {
			id := custom(f)
			f.e.pool.Exec(ctx, "UPDATE brandings SET logo = $1, logo_type = 'image/png' WHERE id = $2", []byte("\x89PNG\r\n\x1a\n"), id)
			return "/api/org/brandings/" + itoa(id) + "/logo", nil
		}},
		// a JSON body is not a valid image, so admin gets 400 past the gates; everyone else 403
		{"POST", "/api/org/brandings/{id}/logo", "vnnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/org/brandings/" + itoa(custom(f)) + "/logo", map[string]string{"not": "an image"}
		}},
		{"DELETE", "/api/org/brandings/{id}/logo", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return "/api/org/brandings/" + itoa(custom(f)) + "/logo", nil
		}},
	}
}

func TestProductSlug(t *testing.T) {
	for in, want := range map[string]string{"Minzo Dev": "minzo", "minzo dev": "minzo", "Acme Corp": "acme-corp", "New branding": "new-branding",
		"  ACME  CI!! ": "acme-ci", "2024 Builds": "builds", "Über Ops": "ber-ops", "!!!": "minzo", "123": "minzo",
		"A very long application name here": "a-very-long-applicat", "Twenty chars exactly-": "twenty-chars-exactly", "abc def ghi jkl mnopq": "abc-def-ghi-jkl-mnop"} {
		if got := productSlug(in); got != want {
			t.Errorf("productSlug(%q) = %q, want %q", in, got, want)
		}
	}
}

// A new or changed application name is at most 20 characters with no two spaces or symbols in a row;
// a longer one saved before the rule does not stop an edit of the rest.
func TestBrandingAppName(t *testing.T) {
	e := newEnv(t)
	admin := e.session(e.user("admin", store.Assignment{Role: "admin"}))
	save := func(method, path, appName string) resp {
		return e.do(req{method: method, path: path, cookie: admin, csrf: true, body: map[string]any{"name": "b" + appName, "appName": appName,
			"font": "geist", "radius": "8px", "light": map[string]any{}, "dark": map[string]any{}}})
	}
	for _, ok := range []string{"BatikAir CI/CD", "Twenty chars exactly", "Über Ops 2"} {
		save("POST", "/api/org/brandings", ok).want(http.StatusCreated)
	}
	for _, bad := range []string{"", "Twenty-one characters", "Acme  CI", "Acme--CI", "Acme - CI"} {
		save("POST", "/api/org/brandings", bad).want(http.StatusBadRequest)
	}
	long := "An application name from before"
	id, err := store.CreateBranding(ctx, e.pool, store.Branding{Name: "old", AppName: long, Font: "geist", Radius: "10px",
		Light: json.RawMessage("{}"), Dark: json.RawMessage("{}")}, e.user("maker").ID)
	if err != nil {
		t.Fatal(err)
	}
	save("PUT", "/api/org/brandings/"+itoa(id), long).want(http.StatusOK)
	save("PUT", "/api/org/brandings/"+itoa(id), long+" it").want(http.StatusBadRequest)
}
