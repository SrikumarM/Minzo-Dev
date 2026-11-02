// SPDX-License-Identifier: Apache-2.0

package api

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// TestAgentPackages covers the listing of the downloads page (ADR 0041): only present files, the
// version from the .version sidecar, size, SHA-256 (rehashed when the file changes) and the
// agents.view permission.
func TestAgentPackages(t *testing.T) {
	dir := t.TempDir()
	e := newEnvWith(t, Options{AgentDir: dir, AgentVersion: "1.0.0", PublicURL: "https://ci.example.test"})
	admin := e.token(e.user("admin", global("admin")))
	none := e.token(e.user("nora"))
	get := func(bearer string) resp { return e.do(req{method: "GET", path: "/api/agent-packages", bearer: bearer}) }

	e.do(req{method: "GET", path: "/api/agent-packages"}).want(http.StatusUnauthorized)
	get(none).want(http.StatusForbidden)

	// An empty folder lists nothing; the server URL is still reported.
	r := get(admin).want(http.StatusOK).json()
	if items := r["items"].([]any); len(items) != 0 || r["serverUrl"] != "https://ci.example.test" {
		t.Fatalf("empty folder: %v", r)
	}

	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("agenthall-client-linux-amd64", "linux-binary")
	write("agenthall-client-linux-amd64.version", "1.4.2\n")
	write("agenthall-client-linux-amd64.tar.gz", "tarball")
	write("install-agent.ps1", "script")
	write("agenthall-server", "not a package")
	os.Mkdir(filepath.Join(dir, "install-agent.sh"), 0o755) // a folder is no package

	list := func() map[string]map[string]any {
		out := map[string]map[string]any{}
		for _, it := range get(admin).want(http.StatusOK).json()["items"].([]any) {
			m := it.(map[string]any)
			out[m["name"].(string)] = m
		}
		return out
	}
	got := list()
	if len(got) != 3 {
		t.Fatalf("listed %v, want the 3 present packages", got)
	}
	sum := sha256.Sum256([]byte("linux-binary"))
	bin := got["agenthall-client-linux-amd64"]
	if bin["os"] != "linux" || bin["arch"] != "amd64" || bin["version"] != "1.4.2" || bin["size"] != float64(12) || bin["sha256"] != hex.EncodeToString(sum[:]) {
		t.Fatalf("binary: %v", bin)
	}
	if got["agenthall-client-linux-amd64.tar.gz"]["version"] != "1.4.2" {
		t.Fatalf("the package takes the Linux binary's version: %v", got["agenthall-client-linux-amd64.tar.gz"])
	}
	ps := got["install-agent.ps1"]
	if ps["os"] != "windows" || ps["version"] != nil || ps["arch"] != nil {
		t.Fatalf("script: %v", ps)
	}

	// A changed file is rehashed; a binary with no sidecar takes the server's version.
	write("agenthall-client-linux-amd64", "linux-binary-2")
	os.Remove(filepath.Join(dir, "agenthall-client-linux-amd64.version"))
	sum = sha256.Sum256([]byte("linux-binary-2"))
	bin = list()["agenthall-client-linux-amd64"]
	if bin["sha256"] != hex.EncodeToString(sum[:]) || bin["version"] != "1.0.0" {
		t.Fatalf("after change: %v", bin)
	}
}
