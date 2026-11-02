// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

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
