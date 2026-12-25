// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/server/gitprovider"
	"minzo.dev/minzo/internal/server/store"
)

// TestWinRMConnection: a winrm connection takes winrm://host[:port] and a username with a
// password, its authentication, HTTPS or HTTP and a thumbprint, under the rules of CheckAuth; the
// thumbprint is stored cleaned; no answer or audit row shows the password; and an edit that leaves
// auth out keeps the sealed password.
func TestWinRMConnection(t *testing.T) {
	e := newGitEnv(t, "")
	store.CreateProject(ctx, e.pool, "platform")
	sha1 := strings.Repeat("A1", 20)
	for i, c := range []struct {
		url  string
		auth map[string]any
		want int
	}{
		{"winrm://web1.example", map[string]any{"username": `.\deploy`, "password": "p"}, http.StatusCreated},
		{"winrm://web1.example:5986", map[string]any{"username": "u", "password": "p", "authentication": "Kerberos", "thumbprint": sha1}, http.StatusCreated},
		{"winrm://web1.example:5985", map[string]any{"username": "u", "password": "p", "useHttps": false}, http.StatusCreated},
		{"winrm://web1.example", map[string]any{"username": "u", "password": "p", "authentication": "Basic", "useHttps": false}, http.StatusBadRequest},
		{"winrm://web1.example", map[string]any{"username": "u", "password": "p", "authentication": "Basic", "thumbprint": sha1}, http.StatusBadRequest},
		{"winrm://web1.example", map[string]any{"username": "u", "password": "p", "useHttps": false, "thumbprint": sha1}, http.StatusBadRequest},
		{"winrm://web1.example", map[string]any{"username": "u", "password": "p", "thumbprint": "123"}, http.StatusBadRequest},
		{"winrm://web1.example", map[string]any{"username": "u", "password": "p", "authentication": "Credssp"}, http.StatusBadRequest},
		{"winrm://web1.example", map[string]any{"username": "u"}, http.StatusBadRequest},
		{"winrm://web1.example", map[string]any{"username": "u", "password": "p", "privateKey": "k"}, http.StatusBadRequest},
		{"https://web1.example:5986", map[string]any{"username": "u", "password": "p"}, http.StatusBadRequest},
		{"winrm://u@web1.example", map[string]any{"username": "u", "password": "p"}, http.StatusBadRequest},
		{"winrm://web1.example/wsman", map[string]any{"username": "u", "password": "p"}, http.StatusBadRequest},
	} {
		b := map[string]any{"project": "platform", "name": "w" + itoa(int64(i)), "kind": "winrm", "url": c.url, "auth": c.auth}
		if got := e.call("POST", "/api/connections", b); got.Code != c.want {
			t.Errorf("%s auth %v: status %d, want %d: %s", c.url, c.auth, got.Code, c.want, got.Body.String())
		}
	}
	e.call("POST", "/api/connections", map[string]any{"project": "platform", "name": "g", "kind": "generic", "url": "https://h",
		"auth": map[string]any{"username": "u", "password": "p", "thumbprint": sha1}}).want(http.StatusBadRequest)

	created := e.call("POST", "/api/connections", map[string]any{"project": "platform", "name": "app03", "kind": "winrm",
		"url": "winrm://app03.example", "auth": map[string]any{"username": `.\deploy`, "password": "word-xyz-1",
			"thumbprint": "\u200ea1 b2 " + strings.Repeat("c3", 18)}}).want(http.StatusCreated)
	id := itoa(int64(created.json()["id"].(float64)))
	renamed := e.call("PATCH", "/api/connections/"+id, map[string]any{"name": "app03-web"}).want(http.StatusOK)
	stored := func() gitprovider.Auth {
		t.Helper()
		c, err := store.ConnectionByName(ctx, e.pool, "platform", "app03-web")
		if err != nil {
			t.Fatal(err)
		}
		a, err := gitprovider.OpenAuth(e.sealer, c)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	if a := stored(); a.Username != `.\deploy` || a.Password != "word-xyz-1" || a.Thumbprint != "A1B2"+strings.Repeat("C3", 18) || a.UseHTTPS != nil {
		t.Errorf("after a rename the stored auth is %+v", a)
	}
	e.call("PATCH", "/api/connections/"+id, map[string]any{"url": "winrm://other.example"}).want(http.StatusBadRequest)
	patched := e.call("PATCH", "/api/connections/"+id, map[string]any{"auth": map[string]any{"username": "ops", "password": "word-xyz-2",
		"authentication": "Kerberos"}}).want(http.StatusOK)
	if a := stored(); a.Password != "word-xyz-2" || a.Authentication != "Kerberos" || a.Thumbprint != "" {
		t.Errorf("after a new auth the stored auth is %+v", a)
	}
	for _, r := range []resp{created, renamed, patched, e.call("GET", "/api/connections", nil).want(http.StatusOK)} {
		body := r.Body.String()
		for _, secret := range []string{"word-xyz", "password", "deploy", "thumbprint", "Kerberos"} {
			if strings.Contains(body, secret) {
				t.Errorf("answer shows %q: %s", secret, body)
			}
		}
	}
	if m := created.json(); m["url"] != "winrm://app03.example" || m["kind"] != "winrm" || m["webhookUrl"] != nil {
		t.Errorf("created %v", m)
	}
	for _, action := range []string{"connection.create", "connection.update"} {
		for _, a := range e.audits(action) {
			data, _ := json.Marshal(a.Data)
			if a.Data["auth"] != nil && a.Data["auth"] != "***" || strings.Contains(string(data), "word-xyz") {
				t.Errorf("%s audit %s", action, data)
			}
		}
	}
	kinds := map[string]bool{}
	for _, k := range e.call("GET", "/api/connection-kinds", nil).want(http.StatusOK).json()["items"].([]any) {
		kinds[k.(map[string]any)["kind"].(string)] = true
	}
	if !kinds["winrm"] {
		t.Errorf("kinds %v", kinds)
	}
}
