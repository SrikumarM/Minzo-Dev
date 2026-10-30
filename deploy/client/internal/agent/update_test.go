// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestUpdateResultCarriesVersion(t *testing.T) {
	work := t.TempDir()
	dir := filepath.Join(work, "_update")
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(updateState{Version: "1.2.3", Status: "failed", Error: "did not start"})
	if err := os.WriteFile(filepath.Join(dir, "state.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	version, status, message := UpdateResult(work)
	if version != "1.2.3" || status != "failed" || message != "did not start" {
		t.Fatalf("UpdateResult = %q, %q, %q", version, status, message)
	}
}

func TestSavedEnvironmentCanBeRemoved(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the private-file ACL requires an elevated Windows token")
	}
	dir := t.TempDir()
	t.Setenv("AGENTHALL_ENV_TEST", "before")
	if err := SaveEnv(dir, map[string]string{"AGENTHALL_ENV_TEST": "after"}); err != nil {
		t.Fatal(err)
	}
	if err := ApplyEnv(dir); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("AGENTHALL_ENV_TEST"); got != "after" {
		t.Fatalf("environment = %q, want after", got)
	}
	if err := RemoveEnv(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, EnvFile)); !os.IsNotExist(err) {
		t.Fatalf("env file still exists: %v", err)
	}
}
