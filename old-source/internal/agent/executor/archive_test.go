// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"archive/tar"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestItemPattern(t *testing.T) {
	for _, tc := range []struct {
		patterns string
		name     string
		want     bool
	}{
		{"**", "a/b/c.txt", true},
		{"", "a.txt", true},
		{"*.dll", "a.dll", true},
		{"*.dll", "bin/a.dll", false},
		{"**/*.dll", "a.dll", true},
		{"**/*.dll", "bin/x/a.dll", true},
		{"bin/**", "bin/x/a.dll", true},
		{"bin/**", "obj/a.dll", false},
		{"a?c", "abc", true},
		{"a?c", "a/c", false},
		{"**/test/**", "x/test/y.dll", true},
		{"!**/test/**", "x/test/y.dll", false},
		{"!**/test/**", "x/y.txt", true},
		// A ! line does not remove a file another line matched (step 5).
		{"**/*.dll\n!**/test/**", "test/y.dll", true},
		{"**/*.dll\n!**/test/**", "test/z.txt", false},
		{"  *.exe  \r\n\n", "a.exe", true},
	} {
		if got := newItemPattern(tc.patterns).keep(tc.name); got != tc.want {
			t.Errorf("%q keeps %q: %v, want %v", tc.patterns, tc.name, got, tc.want)
		}
	}
}

func TestScanArchiveRefusals(t *testing.T) { // R10, R45, R50
	for _, tc := range []struct {
		entry tarEntry
		want  string
	}{
		{file("../../etc/x", "x"), "../../etc/x"},
		{file("/etc/x", "x"), "/etc/x"},
		{file(`..\x`, "x"), `..\\x`},
		{file("C:x", "x"), "C:x"},
		{file("x:stream", "x"), "x:stream"},
		{file("", "x"), `""`},
		{tarEntry{name: "h", typ: tar.TypeLink, body: "a.txt"}, `"h"`},
		{tarEntry{name: "dev", typ: tar.TypeChar}, `"dev"`},
		{tarEntry{name: "fifo", typ: tar.TypeFifo}, `"fifo"`},
		{tarEntry{name: "root", typ: tar.TypeSymlink, body: "/"}, `"root"`},
		{tarEntry{name: "d/up", typ: tar.TypeSymlink, body: "../../x"}, `"d/up"`},
		{tarEntry{name: "bs", typ: tar.TypeSymlink, body: `..\x`}, `"bs"`},
	} {
		t.Run(tc.entry.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "a.tar.gz")
			if err := os.WriteFile(path, tarGz(t, file("a.txt", "a"), tc.entry), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := scanArchive(context.Background(), path)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("scan: %v, want %s", err, tc.want)
			}
		})
	}
}

func TestScanArchiveCountsFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.tar.gz")
	entries := []tarEntry{file("a.txt", "a"), {name: "d/", typ: tar.TypeDir, mode: 0o755}, file("d/b.txt", "b"),
		{name: "d/l", typ: tar.TypeSymlink, body: "b.txt"}, {name: "d/m", typ: tar.TypeSymlink, body: "../a.txt"}}
	if err := os.WriteFile(path, tarGz(t, entries...), 0o600); err != nil {
		t.Fatal(err)
	}
	n, err := scanArchive(context.Background(), path)
	if runtime.GOOS == "windows" {
		if err == nil || !strings.Contains(err.Error(), `"d/l"`) {
			t.Fatalf("scan: %v", err)
		}
		return
	}
	if err != nil || n != 4 {
		t.Fatalf("scan: %d files, %v", n, err)
	}
}

func TestScanArchiveRefusesLinkChains(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a Windows agent refuses every link")
	}
	dot := tarEntry{name: "l", typ: tar.TypeSymlink, body: "."}
	for _, tc := range []struct {
		name    string
		entries []tarEntry
		want    string
	}{
		{"entry under a link", []tarEntry{dot, {name: "l/m", typ: tar.TypeSymlink, body: ".."}}, `"l/m" lies under the link "l"`},
		{"file under a link", []tarEntry{dot, file("l/x", "x")}, `"l/x" lies under the link "l"`},
		{"target through a link", []tarEntry{dot, {name: "m", typ: tar.TypeSymlink, body: "l/.."}}, `"m" points to "l/..", through another link`},
		{"target through a later link", []tarEntry{{name: "m", typ: tar.TypeSymlink, body: "d/l/.."},
			{name: "d/", typ: tar.TypeDir, mode: 0o755}, {name: "d/l", typ: tar.TypeSymlink, body: ".."}}, `"m" points to "d/l/.."`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "a.tar.gz")
			if err := os.WriteFile(path, tarGz(t, tc.entries...), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := scanArchive(context.Background(), path); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("scan: %v, want %s", err, tc.want)
			}
		})
	}
}

func TestExtractArchiveRefusesLinkThroughLinkOnDisk(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a Windows agent refuses every link")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "a.tar.gz")
	if err := os.WriteFile(path, tarGz(t, tarEntry{name: "m", typ: tar.TypeSymlink, body: "d/.."}), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "target")
	if err := os.MkdirAll(filepath.Join(target, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("sub", filepath.Join(target, "d")); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(target)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if _, err := scanArchive(context.Background(), path); err != nil {
		t.Fatalf("scan: %v", err)
	}
	_, err = extractArchive(context.Background(), path, root, func(string) bool { return true })
	if err == nil || !strings.Contains(err.Error(), "through a link in the target folder") {
		t.Fatalf("extract: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(target, "m")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the link m was written: %v", err)
	}
}
