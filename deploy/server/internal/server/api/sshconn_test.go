// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/server/store"
)

// TestSSHConnection: an ssh connection takes ssh://host[:port] and a username with a private key
// or a password, not both; the ssh fields and URL belong to it alone; and no answer or audit row
// shows its secrets.
func TestSSHConnection(t *testing.T) {
	e := newGitEnv(t, "")
	store.CreateProject(ctx, e.pool, "platform")
	key := "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjE\n-----END OPENSSH PRIVATE KEY-----\n"
	for i, c := range []struct {
		kind, url string
		auth      map[string]any
		want      int
	}{
		{"ssh", "ssh://web1.example", map[string]any{"username": "u", "privateKey": key}, http.StatusCreated},
		{"ssh", "ssh://web1.example:2222", map[string]any{"username": "u", "privateKey": key, "passphrase": "p", "knownHosts": "h k"}, http.StatusCreated},
		{"ssh", "ssh://web1.example", map[string]any{"username": "u", "password": "p", "knownHosts": "h k"}, http.StatusCreated},
		{"ssh", "ssh://web1.example", map[string]any{"username": "u", "password": "p", "privateKey": key}, http.StatusBadRequest},
		{"ssh", "ssh://web1.example", map[string]any{"username": "u", "password": "p", "passphrase": "x"}, http.StatusBadRequest},
		{"ssh", "ssh://web1.example", map[string]any{"privateKey": key}, http.StatusBadRequest},
		{"ssh", "ssh://web1.example", map[string]any{"token": "t"}, http.StatusBadRequest},
		{"ssh", "ssh://web1.example", map[string]any{}, http.StatusBadRequest},
		{"ssh", "https://web1.example", map[string]any{"username": "u", "password": "p"}, http.StatusBadRequest},
		{"ssh", "ssh://u@web1.example", map[string]any{"username": "u", "password": "p"}, http.StatusBadRequest},
		{"ssh", "ssh://web1.example/x", map[string]any{"username": "u", "password": "p"}, http.StatusBadRequest},
		{"ssh", "ssh://web1.example:99999", map[string]any{"username": "u", "password": "p"}, http.StatusBadRequest},
		{"registry", "ssh://web1.example", map[string]any{"username": "u", "password": "p"}, http.StatusBadRequest},
		{"generic", "https://web1.example", map[string]any{"username": "u", "password": "p", "knownHosts": "h k"}, http.StatusBadRequest},
	} {
		b := map[string]any{"project": "platform", "name": "s" + itoa(int64(i)), "kind": c.kind, "url": c.url, "auth": c.auth}
		if got := e.call("POST", "/api/connections", b); got.Code != c.want {
			t.Errorf("%s %s auth %v: status %d, want %d: %s", c.kind, c.url, c.auth, got.Code, c.want, got.Body.String())
		}
	}
	e.call("POST", "/api/connections", map[string]any{"project": "platform", "name": "polled", "kind": "ssh", "url": "ssh://h",
		"auth": map[string]any{"username": "u", "password": "p"}, "triggerMode": "poll"}).want(http.StatusBadRequest)
	e.call("POST", "/api/connections/test", map[string]any{"project": "platform", "kind": "ssh", "url": "ssh://h",
		"auth": map[string]any{"username": "u", "password": "p"}}).want(http.StatusOK)

	created := e.call("POST", "/api/connections", map[string]any{"project": "platform", "name": "web", "kind": "ssh", "url": "ssh://web.example:2200",
		"auth": map[string]any{"username": "deploy", "privateKey": key, "passphrase": "phrase-xyz", "knownHosts": "h k"}}).want(http.StatusCreated)
	id := itoa(int64(created.json()["id"].(float64)))
	patched := e.call("PATCH", "/api/connections/"+id, map[string]any{"auth": map[string]any{"username": "deploy", "password": "word-xyz"}}).want(http.StatusOK)
	for _, r := range []resp{created, patched, e.call("GET", "/api/connections", nil).want(http.StatusOK)} {
		body := r.Body.String()
		for _, secret := range []string{"b3BlbnNzaC1rZXktdjE", "phrase-xyz", "word-xyz", "privateKey", "passphrase", "password", "deploy"} {
			if strings.Contains(body, secret) {
				t.Errorf("answer shows %q: %s", secret, body)
			}
		}
	}
	if m := created.json(); m["url"] != "ssh://web.example:2200" || m["kind"] != "ssh" || m["webhookUrl"] != nil {
		t.Errorf("created %v", m)
	}
	for _, action := range []string{"connection.create", "connection.update"} {
		for _, a := range e.audits(action) {
			if a.Data["auth"] != "***" {
				t.Errorf("%s audit auth %v", action, a.Data["auth"])
			}
		}
	}
	kinds := map[string]bool{}
	for _, k := range e.call("GET", "/api/connection-kinds", nil).want(http.StatusOK).json()["items"].([]any) {
		kinds[k.(map[string]any)["kind"].(string)] = true
	}
	if !kinds["ssh"] {
		t.Errorf("kinds %v", kinds)
	}
}
