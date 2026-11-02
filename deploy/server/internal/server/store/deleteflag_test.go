// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDeleteFlagName keeps the artifact delete guard's escape hatch out of every other file: only
// admin_delete_artifacts (migration 0021) may set it.
func TestDeleteFlagName(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || (!strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, ".sql")) ||
			strings.HasSuffix(path, "0021_pipeline_pool_delete_disable.sql") || strings.HasSuffix(path, "deleteflag_test.go") {
			return err
		}
		b, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(b), "ci.artifact_"+"delete") {
			t.Errorf("%s names the delete flag", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
