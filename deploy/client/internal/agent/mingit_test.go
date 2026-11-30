// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"archive/zip"
	"bytes"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

// zipOf builds an in-memory zip from name->content, so the extractor is tested without a real MinGit.
func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, body := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(f, body); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestBundledGitDirUnpacksAndReuses(t *testing.T) {
	work := t.TempDir()
	data := zipOf(t, map[string]string{"cmd/git.exe": "x", "mingw64/bin/README": "y"})

	dir, ok := bundledGitDir(data, work, "9.9.9", quietLog())
	if !ok {
		t.Fatal("first call did not unpack")
	}
	if want := filepath.Join(work, "_externals", "mingit-9.9.9", "cmd"); dir != want {
		t.Fatalf("cmd dir %q, want %q", dir, want)
	}
	if _, err := os.Stat(filepath.Join(dir, "git.exe")); err != nil {
		t.Fatalf("git.exe not extracted: %v", err)
	}

	// Remove git.exe, then call again: the .complete marker means it reuses the folder and does not
	// re-extract, so git.exe stays gone. That proves the fast path is the marker, not a file check.
	if err := os.Remove(filepath.Join(dir, "git.exe")); err != nil {
		t.Fatal(err)
	}
	if _, ok := bundledGitDir(data, work, "9.9.9", quietLog()); !ok {
		t.Fatal("second call did not report ok")
	}
	if _, err := os.Stat(filepath.Join(dir, "git.exe")); !os.IsNotExist(err) {
		t.Fatalf("expected no re-extract, git.exe err = %v", err)
	}
}

func TestBundledGitDirEmptyIsNoop(t *testing.T) {
	if _, ok := bundledGitDir(nil, t.TempDir(), "1.0.0", quietLog()); ok {
		t.Fatal("empty zip data should return ok=false (a build without -tags mingit)")
	}
}

func TestBundledGitDirRejectsArchiveWithoutGit(t *testing.T) {
	data := zipOf(t, map[string]string{"mingw64/bin/README": "y"})
	if _, ok := bundledGitDir(data, t.TempDir(), "1.0.0", quietLog()); ok {
		t.Fatal("an archive with no cmd/git.exe should return ok=false")
	}
}

func TestExtractZipContainsTraversal(t *testing.T) {
	dir := t.TempDir()
	data := zipOf(t, map[string]string{"../escape.txt": "nope"})
	if err := extractZip(data, dir); err == nil {
		t.Fatal("expected a traversal entry to be refused")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "escape.txt")); err == nil {
		t.Fatal("traversal escaped the target folder")
	}
}
