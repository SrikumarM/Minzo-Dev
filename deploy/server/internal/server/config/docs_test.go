// SPDX-License-Identifier: Apache-2.0

//go:build integration

package config

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestEnvironmentVariablesDocumented checks that the table rows of docs/configuration.md name
// exactly the MZ_ variables the server and the agent read (plan KTD9, ADR 0023).
func TestEnvironmentVariablesDocumented(t *testing.T) {
	const root = "../../.."
	literal := regexp.MustCompile(`"(MZ_[A-Z0-9_]+)"`)
	code := map[string]bool{}
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && strings.HasSuffix(d.Name(), "test") {
				return fs.SkipDir // test helper packages such as storetest
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			src, err := os.ReadFile(path)
			for _, m := range literal.FindAllSubmatch(src, -1) {
				code[string(m[1])] = true
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	doc, err := os.ReadFile(filepath.Join(root, "docs", "configuration.md"))
	if err != nil {
		t.Fatal(err)
	}
	documented := map[string]bool{}
	for _, m := range regexp.MustCompile("(?m)^\\| `(MZ_[A-Z0-9_]+)` \\|").FindAllSubmatch(doc, -1) {
		documented[string(m[1])] = true
	}

	for v := range code {
		if !documented[v] {
			t.Errorf("%s is read by the code but has no table row in docs/configuration.md", v)
		}
	}
	for v := range documented {
		if !code[v] {
			t.Errorf("%s has a table row in docs/configuration.md but no code reads it", v)
		}
	}
	// Both sides are matched by a regex carrying the MZ_ prefix, so renaming the prefix in the code
	// and not here would leave two empty sets and a test that passes while checking nothing. The
	// floor is well under the number of settings that exist and well over zero.
	if len(code) < 20 || len(documented) < 20 {
		t.Fatalf("found %d MZ_ literals under cmd/ or internal/ and %d table rows in docs/configuration.md; "+
			"one side matched almost nothing, so the regexes here no longer match the names in use",
			len(code), len(documented))
	}
}
