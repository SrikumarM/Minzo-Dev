// SPDX-License-Identifier: Apache-2.0

//go:build integration

package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

// TestServeFirstRunSetup walks the whole first-run path over HTTP against a real server on an empty
// database: the token serve wrote, the two setup calls, the file gone after the claim, and a sign-in
// with the password the operator chose.
//
// It is the only check that serve hands the API the same file path ensureSetupToken writes to: the
// unit tests set that option by hand, and deleting the claimed token is a stated requirement.
func TestServeFirstRunSetup(t *testing.T) {
	url := storetest.Database(t, false)
	state := t.TempDir()
	s := startServe(t, map[string]string{"MZ_DATABASE_URL": url, "MZ_LISTEN": "127.0.0.1:0", "MZ_GIT_CACHE_DIR": t.TempDir(),
		"MZ_STATE_DIR": state, "MZ_PUBLIC_URL": publicURL, "MZ_MASTER_KEY": masterKey, "MZ_S3_BUCKET": "minzo-artifacts"})

	file := filepath.Join(state, setupTokenName)
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("serve wrote no setup token: %v", err)
	}
	token := strings.TrimSpace(string(b))

	// The screen's step 1.
	if code, _, _ := call(t, s.base+"/api/setup/verify", "", map[string]string{"token": token + "x"}); code != http.StatusUnauthorized {
		t.Fatalf("a wrong token answered %d, want 401", code)
	}
	if code, _, _ := call(t, s.base+"/api/setup/verify", "", map[string]string{"token": token}); code != http.StatusNoContent {
		t.Fatalf("verify answered %d, want 204", code)
	}

	// Step 2, which creates the account and signs it in.
	const password = "the-password-the-operator-chose"
	code, body, cookie := call(t, s.base+"/api/setup", "", map[string]string{"token": token, "username": "first.admin",
		"email": "first.admin@example.internal", "displayName": "First Admin", "password": password})
	if code != http.StatusOK || cookie == "" {
		t.Fatalf("claim answered %d with cookie %q: %s", code, cookie, body)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("the claimed token file is still there: %v", err)
	}
	db := connect(t, url)
	if n, err := store.CountEnabledGlobalAdmins(ctx, db); err != nil || n != 1 {
		t.Fatalf("enabled global admins: %d, %v", n, err)
	}
	u, err := store.UserByName(ctx, db, "first.admin")
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := auth.CheckPassword(ctx, u.PasswordHash, password); !ok || u.MustChangePassword || len(u.Roles) != 1 || u.Roles[0].Role != "admin" {
		t.Fatalf("admin %+v, password ok %v", u, ok)
	}

	// The session the claim opened reads a route only a signed-in caller reaches.
	if code, body := get(t, s.base+"/api/me", cookie); code != http.StatusOK || !strings.Contains(body, `"first.admin"`) {
		t.Fatalf("GET /api/me with the claim's session: %d %s", code, body)
	}
	// And so does the password, through the ordinary sign-in.
	code, body, signedIn := call(t, s.base+"/api/auth/login", "", map[string]string{"username": "first.admin", "password": password})
	if code != http.StatusOK || signedIn == "" {
		t.Fatalf("login answered %d with cookie %q: %s", code, signedIn, body)
	}

	// The window is shut for everyone from here on.
	if code, _, _ := call(t, s.base+"/api/setup/verify", "", map[string]string{"token": token}); code != http.StatusNotFound {
		t.Errorf("verify after the claim answered %d, want 404", code)
	}
	if code, _ := get(t, s.base+"/api/setup", ""); code != http.StatusNotFound {
		t.Errorf("GET /api/setup after the claim answered %d, want 404", code)
	}
}

// call posts a JSON body to a public route, with the CSRF header those routes need, and returns the
// status, the body and the session cookie value when one was set. The cookie is __Host- and Secure,
// so no cookie jar would send it back over the test server's plain HTTP: it is passed by hand.
func call(t *testing.T, url, cookie string, body any) (int, string, string) {
	t.Helper()
	b, _ := json.Marshal(body)
	r, _ := http.NewRequest("POST", url, bytes.NewReader(b))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Requested-With", "minzo")
	if cookie != "" {
		r.Header.Set("Cookie", auth.CookieName+"="+cookie)
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	got := ""
	for _, c := range resp.Cookies() {
		if c.Name == auth.CookieName && c.Value != "" {
			got = c.Value
		}
	}
	return resp.StatusCode, string(out), got
}

func get(t *testing.T, url, cookie string) (int, string) {
	t.Helper()
	r, _ := http.NewRequest("GET", url, nil)
	r.Header.Set("X-Requested-With", "minzo")
	if cookie != "" {
		r.Header.Set("Cookie", auth.CookieName+"="+cookie)
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out)
}
