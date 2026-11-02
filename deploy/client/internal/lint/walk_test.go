// SPDX-License-Identifier: Apache-2.0

// Package lint holds repository-wide checks that run as ordinary Go tests.
package lint

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// repoRoot returns the directory that holds go.mod, searching up from the test's directory.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above the test directory")
		}
		dir = parent
	}
}

// walkText calls fn for every text file in the repository, with its slash-separated path
// relative to root. It skips .git/, the bin/ and web/dist/ build output and binary files.
func walkText(t *testing.T, root string, fn func(rel string, data []byte)) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == ".git" || rel == "bin" || rel == "web/dist" || rel == "web/node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		// UTF-16 text has NUL bytes and would pass as binary, unchecked.
		if bytes.HasPrefix(data, []byte{0xff, 0xfe}) || bytes.HasPrefix(data, []byte{0xfe, 0xff}) {
			t.Errorf("%s: UTF-16 text; save it as UTF-8", rel)
			return nil
		}
		if !isBinary(data) {
			fn(rel, data)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// isBinary reports whether data has a NUL byte in its first 8 KB.
func isBinary(data []byte) bool {
	return bytes.IndexByte(data[:min(len(data), 8192)], 0) >= 0
}

func TestWalkTextSkipsWebDist(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"web/dist/assets/main-abc.js", "web/src/main.jsx"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.Dir(rel)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, rel), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var seen []string
	walkText(t, root, func(rel string, _ []byte) { seen = append(seen, rel) })
	if len(seen) != 1 || seen[0] != "web/src/main.jsx" {
		t.Errorf("walked %q, want only web/src/main.jsx", seen)
	}
}

func TestIsBinary(t *testing.T) {
	if !isBinary([]byte("MZ\x00\x00binary")) {
		t.Error("a file with a NUL byte must count as binary")
	}
	if isBinary([]byte("plain text\n")) {
		t.Error("plain text must not count as binary")
	}
}
