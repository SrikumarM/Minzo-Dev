// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/server/store"
)

// TestCloudConnection: a cloud connection takes a provider chosen at create and fixed thereafter,
// and that provider's credentials alone; it has no URL; the provider cannot change on edit; and no
// answer or audit row shows its secrets.
func TestCloudConnection(t *testing.T) {
	e := newGitEnv(t, "")
	store.CreateProject(ctx, e.pool, "platform")
	ociKey := "-----BEGIN PRIVATE KEY-----\nMIIB\n-----END PRIVATE KEY-----\n"
	for i, c := range []struct {
		provider string
		auth     map[string]any
		want     int
	}{
		{"aws", map[string]any{"accessKeyId": "AKIA", "secretAccessKey": "s"}, http.StatusCreated},
		{"aws", map[string]any{"roleArn": "arn:aws:iam::1:role/x"}, http.StatusCreated},
		{"aws", map[string]any{"ambient": true}, http.StatusCreated},
		{"azure", map[string]any{"tenantId": "t", "clientId": "c", "clientSecret": "cs"}, http.StatusCreated},
		{"oci", map[string]any{"userOcid": "u", "tenancyOcid": "tn", "fingerprint": "fp", "privateKey": ociKey}, http.StatusCreated},
		{"aws", map[string]any{"accessKeyId": "AKIA"}, http.StatusBadRequest},                                          // key without secret
		{"aws", map[string]any{"accessKeyId": "AKIA", "secretAccessKey": "s", "tenantId": "t"}, http.StatusBadRequest}, // cross-provider
		{"azure", map[string]any{"tenantId": "t", "clientId": "c"}, http.StatusBadRequest},                             // missing secret
		{"oci", map[string]any{"userOcid": "u", "tenancyOcid": "tn"}, http.StatusBadRequest},
		{"", map[string]any{"accessKeyId": "AKIA", "secretAccessKey": "s"}, http.StatusBadRequest}, // no provider
		{"gcp", map[string]any{"ambient": true}, http.StatusBadRequest},                            // unknown provider
	} {
		auth := map[string]any{"cloud": c.auth}
		b := map[string]any{"project": "platform", "name": "c" + itoa(int64(i)), "kind": "cloud", "provider": c.provider, "auth": auth}
		if got := e.call("POST", "/api/connections", b); got.Code != c.want {
			t.Errorf("provider %q auth %v: status %d, want %d: %s", c.provider, c.auth, got.Code, c.want, got.Body.String())
		}
	}

	// A non-cloud credential field on a cloud connection is refused.
	e.call("POST", "/api/connections", map[string]any{"project": "platform", "name": "mixed", "kind": "cloud", "provider": "aws",
		"auth": map[string]any{"token": "t"}}).want(http.StatusBadRequest)
	// provider and defaultRegion do not exist on the other kinds.
	e.call("POST", "/api/connections", map[string]any{"project": "platform", "name": "git", "kind": "github", "url": "https://github.com",
		"provider": "aws", "auth": map[string]any{"token": "t"}}).want(http.StatusBadRequest)

	created := e.call("POST", "/api/connections", map[string]any{"project": "platform", "name": "prod", "kind": "cloud", "provider": "aws",
		"defaultRegion": "ap-southeast-1", "auth": map[string]any{"cloud": map[string]any{"accessKeyId": "AKIAEXAMPLE", "secretAccessKey": "topsecret-xyz"}}}).
		want(http.StatusCreated)
	m := created.json()
	if m["provider"] != "aws" || m["defaultRegion"] != "ap-southeast-1" || m["url"] != "" || m["webhookUrl"] != nil {
		t.Errorf("created %v", m)
	}
	id := itoa(int64(m["id"].(float64)))
	// The provider cannot change; the region can.
	e.call("PATCH", "/api/connections/"+id, map[string]any{"provider": "azure"}).want(http.StatusBadRequest)
	e.call("PATCH", "/api/connections/"+id, map[string]any{"provider": "aws"}).want(http.StatusOK) // same value is fine
	patched := e.call("PATCH", "/api/connections/"+id, map[string]any{"defaultRegion": "us-east-1"}).want(http.StatusOK)
	if patched.json()["defaultRegion"] != "us-east-1" {
		t.Errorf("patched region %v", patched.json()["defaultRegion"])
	}

	for _, r := range []resp{created, patched, e.call("GET", "/api/connections", nil).want(http.StatusOK)} {
		body := r.Body.String()
		for _, secret := range []string{"topsecret-xyz", "secretAccessKey", "accessKeyId", "AKIAEXAMPLE"} {
			if strings.Contains(body, secret) {
				t.Errorf("answer shows %q: %s", secret, body)
			}
		}
	}
	for _, action := range []string{"connection.create", "connection.update"} {
		for _, a := range e.audits(action) {
			if _, ok := a.Data["auth"]; ok && a.Data["auth"] != "***" {
				t.Errorf("%s audit auth %v", action, a.Data["auth"])
			}
		}
	}
	kinds := map[string]bool{}
	for _, k := range e.call("GET", "/api/connection-kinds", nil).want(http.StatusOK).json()["items"].([]any) {
		kinds[k.(map[string]any)["kind"].(string)] = true
	}
	if !kinds["cloud"] {
		t.Errorf("kinds %v", kinds)
	}
}
