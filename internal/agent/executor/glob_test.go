// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

// globRel runs globFind under root and returns the matches relative to root, slash form.
func globRel(t *testing.T, root, text string, dirs, dots bool) []string {
	t.Helper()
	got, err := globFind(root, text, dirs, dots)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, p := range got {
		rel, err := filepath.Rel(root, p)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, filepath.ToSlash(rel))
	}
	return out
}

// TestGlobFind covers R2 and KTD2: ordered lines, ! removing earlier matches, backslashes, a
// bracketed literal, dot files, folders and sorted results.
func TestGlobFind(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"app.js": "", "app.js.map": "", "lib/b.js": "", "lib/b.js.map": "", "lib/a.js": "",
		".env": "", ".git/config": "", "src/.hidden/x.js": "", "lit/a[b.txt": "", "lit/axb.txt": "",
	})
	for _, c := range []struct {
		name, text string
		dirs, dots bool
		want       []string
	}{
		{"AE1", "**\n!**/*.map", false, true, []string{".env", ".git/config", "app.js", "lib/a.js", "lib/b.js", "lit/a[b.txt", "lit/axb.txt", "src/.hidden/x.js"}},
		{"a later line adds back", "**/*.js\n!lib/**\nlib/a.js", false, true, []string{"app.js", "lib/a.js", "src/.hidden/x.js"}},
		{"backslashes", `**\*.map`, false, true, []string{"app.js.map", "lib/b.js.map"}},
		{"bracketed literal", "lit/a[[]b.txt", false, true, []string{"lit/a[b.txt"}},
		{"no dot files", "**", false, false, []string{"app.js", "app.js.map", "lib/a.js", "lib/b.js", "lib/b.js.map", "lit/a[b.txt", "lit/axb.txt"}},
		{"a dot pattern without dots", ".*", false, false, []string{".env"}},
		{"folders", "*", true, false, []string{"app.js", "app.js.map", "lib", "lit", "src"}},
		{"a literal folder", "lib", true, true, []string{"lib"}},
		{"nothing", "nope/**", false, true, []string{}},
	} {
		if got := globRel(t, root, c.text, c.dirs, c.dots); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// TestGlobAbsolute covers KTD2's absolute prefix: an absolute line walks from its own folder,
// whatever the root.
func TestGlobAbsolute(t *testing.T) {
	root, other := t.TempDir(), t.TempDir()
	writeTree(t, other, map[string]string{"a.zip": "", "b.zip": "", "c.txt": ""})
	writeTree(t, root, map[string]string{"r.zip": ""})
	got, err := globFind(root, filepath.Join(other, "*.zip")+"\nr.zip\n!"+filepath.Join(other, "b.zip"), false, true)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(other, "a.zip"), filepath.Join(root, "r.zip")}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("%q, want %q", got, want)
	}
}

// TestGlobCase covers KTD2: a Windows agent matches without regard to case.
func TestGlobCase(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{"Web.Release.CONFIG": ""})
	want := []string{}
	if runtime.GOOS == "windows" {
		want = []string{"Web.Release.CONFIG"}
	}
	if got := globRel(t, root, "**/*.release.config", false, true); !slices.Equal(got, want) {
		t.Fatalf("%q, want %q", got, want)
	}
}

// TestGlobLinks covers KTD2: a folder link is matched as an item but not walked into.
func TestGlobLinks(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{"real/f.txt": ""})
	if err := os.Symlink(filepath.Join(root, "real"), filepath.Join(root, "link")); err != nil {
		t.Skip("links cannot be made here:", err)
	}
	if got := globRel(t, root, "**", true, true); !slices.Equal(got, []string{"link", "real", "real/f.txt"}) {
		t.Fatalf("%q", got)
	}
}
