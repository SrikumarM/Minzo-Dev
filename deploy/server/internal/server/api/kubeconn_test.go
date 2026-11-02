// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"testing"

	"github.com/batikair/pipelines/internal/server/store"
)

// TestKubernetesConnection: a kubernetes connection takes a kubeconfig, or a token with an
// optional PEM CA certificate or insecure, never both; the kubernetes fields belong to it alone.
func TestKubernetesConnection(t *testing.T) {
	e := newGitEnv(t, "")
	store.CreateProject(ctx, e.pool, "platform")
	pem := "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n"
	for i, c := range []struct {
		kind string
		auth map[string]any
		want int
	}{
		{"kubernetes", map[string]any{"kubeconfig": "apiVersion: v1"}, http.StatusCreated},
		{"kubernetes", map[string]any{"token": "t"}, http.StatusCreated},
		{"kubernetes", map[string]any{"token": "t", "caCert": pem}, http.StatusCreated},
		{"kubernetes", map[string]any{"token": "t", "insecure": true}, http.StatusCreated},
		{"kubernetes", map[string]any{"token": "t", "caCert": pem, "insecure": true}, http.StatusBadRequest},
		{"kubernetes", map[string]any{"token": "t", "caCert": "not a certificate"}, http.StatusBadRequest},
		{"kubernetes", map[string]any{"kubeconfig": "apiVersion: v1", "token": "t"}, http.StatusBadRequest},
		{"kubernetes", map[string]any{"kubeconfig": "apiVersion: v1", "insecure": true}, http.StatusBadRequest},
		{"kubernetes", map[string]any{"username": "u", "password": "p"}, http.StatusBadRequest},
		{"kubernetes", map[string]any{}, http.StatusBadRequest},
		{"generic", map[string]any{"token": "t", "insecure": true}, http.StatusBadRequest},
		{"registry", map[string]any{"username": "u", "password": "p", "kubeconfig": "x"}, http.StatusBadRequest},
		{"generic-git", map[string]any{"caCert": pem}, http.StatusBadRequest},
	} {
		b := map[string]any{"project": "platform", "name": "k" + itoa(int64(i)), "kind": c.kind, "url": "https://k8s.example:6443", "auth": c.auth}
		if got := e.call("POST", "/api/connections", b); got.Code != c.want {
			t.Errorf("%s auth %v: status %d, want %d: %s", c.kind, c.auth, got.Code, c.want, got.Body.String())
		}
	}
	got := e.call("POST", "/api/connections", map[string]any{"project": "platform", "name": "polled", "kind": "kubernetes",
		"url": "https://k8s.example", "auth": map[string]any{"token": "t"}, "triggerMode": "poll"})
	got.want(http.StatusBadRequest)
	e.call("POST", "/api/connections/test", map[string]any{"project": "platform", "kind": "kubernetes", "url": "https://k8s.example",
		"auth": map[string]any{"token": "t"}}).want(http.StatusOK)
	kinds := map[string]bool{}
	for _, k := range e.call("GET", "/api/connection-kinds", nil).want(http.StatusOK).json()["items"].([]any) {
		kinds[k.(map[string]any)["kind"].(string)] = true
	}
	if !kinds["kubernetes"] {
		t.Errorf("kinds %v", kinds)
	}
}
