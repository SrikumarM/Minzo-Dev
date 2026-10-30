// SPDX-License-Identifier: Apache-2.0

package api

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestAgentReleaseIsHashedAndCached(t *testing.T) {
	dir := t.TempDir()
	name := "Agenthall-linux-amd64"
	contents := []byte("release one")
	if err := os.WriteFile(filepath.Join(dir, name), contents, 0o755); err != nil {
		t.Fatal(err)
	}
	s := &Server{opts: Options{AgentDir: dir, AgentVersion: "1.2.3"}}
	release, err := s.agentRelease("Linux", "X64")
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(contents)
	if release.Version != "1.2.3" || release.URL != "/download/"+name || release.SHA256 != hex.EncodeToString(h[:]) {
		t.Fatalf("unexpected release: %+v", release)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("changed without restart"), 0o755); err != nil {
		t.Fatal(err)
	}
	cached, err := s.agentRelease("linux", "amd64")
	if err != nil || cached != release {
		t.Fatalf("cached release = %+v, %v; want %+v", cached, err, release)
	}
}
