// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// serveDownload runs one GET /download/<name> against e's server.
func serveDownload(e *env, name string) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	mux.Handle("GET /download/{name}", e.s.Downloads())
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/download/"+name, nil))
	return w
}

// TestDownloadsAllowlist covers the names /download/ serves (ADR 0041) when nothing is uploaded,
// so the server falls back to the folder the image was built with: the binaries, the Linux
// package, the two install scripts and the old ci-agent aliases; nothing else in the folder.
func TestDownloadsAllowlist(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"minzo-client-linux-amd64", "minzo-client-linux-amd64.tar.gz", "minzo-client-windows-amd64.exe",
		"install-agent.sh", "install-agent.ps1", "minzo-server", "secret.txt"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("body of "+n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	e := newEnvWith(t, Options{AgentDir: dir})
	get := func(name string) *httptest.ResponseRecorder { return serveDownload(e, name) }
	for name, body := range map[string]string{
		"minzo-client-linux-amd64":        "body of minzo-client-linux-amd64",
		"minzo-client-linux-amd64.tar.gz": "body of minzo-client-linux-amd64.tar.gz",
		"install-agent.sh":                "body of install-agent.sh",
		"install-agent.ps1":               "body of install-agent.ps1",
		"ci-agent-linux-amd64":            "body of minzo-client-linux-amd64",
		"ci-agent-windows-amd64.exe":      "body of minzo-client-windows-amd64.exe",
	} {
		if w := get(name); w.Code != http.StatusOK || w.Body.String() != body {
			t.Errorf("%s: %d %q", name, w.Code, w.Body.String())
		}
	}
	if w := get("install-agent.sh.sha256"); w.Code != http.StatusOK || len(w.Body.String()) < 64 {
		t.Errorf("checksum: %d %q", w.Code, w.Body.String())
	}
	for _, name := range []string{"minzo-server", "secret.txt", "..%2fsecret.txt", "%2e%2e%2fminzo-server",
		"install-agent.sh%2f..%2fsecret.txt", "minzo-client-linux-amd64.tar",
		// A versioned name parses, but nothing is uploaded under it, so there is no version to
		// serve and the disk copy is never offered as one.
		"minzo-client-linux-amd64-1.4.0"} {
		if w := get(name); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", name, w.Code)
		}
	}
}
