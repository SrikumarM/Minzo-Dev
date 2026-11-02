// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// TestDownloadsAllowlist covers the names /download/ serves (ADR 0041): the binaries, the Linux
// package, the two install scripts and the old ci-agent aliases; nothing else in the folder.
func TestDownloadsAllowlist(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"agenthall-client-linux-amd64", "agenthall-client-linux-amd64.tar.gz", "agenthall-client-windows-amd64.exe",
		"install-agent.sh", "install-agent.ps1", "agenthall-server", "secret.txt"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("body of "+n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	mux.Handle("GET /download/{name}", downloads(dir))
	get := func(name string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/download/"+name, nil))
		return w
	}
	for name, body := range map[string]string{
		"agenthall-client-linux-amd64":        "body of agenthall-client-linux-amd64",
		"agenthall-client-linux-amd64.tar.gz": "body of agenthall-client-linux-amd64.tar.gz",
		"install-agent.sh":                    "body of install-agent.sh",
		"install-agent.ps1":                   "body of install-agent.ps1",
		"ci-agent-linux-amd64":                "body of agenthall-client-linux-amd64",
		"ci-agent-windows-amd64.exe":          "body of agenthall-client-windows-amd64.exe",
	} {
		if w := get(name); w.Code != http.StatusOK || w.Body.String() != body {
			t.Errorf("%s: %d %q", name, w.Code, w.Body.String())
		}
	}
	if w := get("install-agent.sh.sha256"); w.Code != http.StatusOK || len(w.Body.String()) < 64 {
		t.Errorf("checksum: %d %q", w.Code, w.Body.String())
	}
	for _, name := range []string{"agenthall-server", "secret.txt", "..%2fsecret.txt", "%2e%2e%2fagenthall-server", "install-agent.sh%2f..%2fsecret.txt", "agenthall-client-linux-amd64.tar"} {
		if w := get(name); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", name, w.Code)
		}
	}
}
