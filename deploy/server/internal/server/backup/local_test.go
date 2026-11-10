// SPDX-License-Identifier: Apache-2.0

package backup

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestCheckLocalPath(t *testing.T) {
	for _, ok := range []string{"prod", "agenthall/prod", "a.b_c-d/e"} {
		if err := CheckLocalPath(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "/etc", "/", "..", "a/..", "../x", "a/./b", ".", "a//b", "a/", `a\b`, "a b", strings.Repeat("a", 201)} {
		if err := CheckLocalPath(bad); err == nil {
			t.Errorf("%q: accepted", bad)
		}
	}
}

func TestLocal(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	l := Local{Base: base, Sub: "prod/db"}
	key := ObjectKey("", "nightly", time.Now(), 3)
	n, err := l.Upload(ctx, key, strings.NewReader("backup"))
	if err != nil || n != 6 {
		t.Fatal(n, err)
	}
	file := filepath.Join(base, "prod", "db", filepath.FromSlash(key))
	if runtime.GOOS != "windows" {
		for p, want := range map[string]os.FileMode{file: 0o600, filepath.Dir(file): 0o700, filepath.Join(base, "prod"): 0o700} {
			if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != want {
				t.Errorf("%s: %v %v, want %v", p, fi.Mode(), err, want)
			}
		}
	}
	if _, err := os.Stat(file + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("the temporary file stayed: %v", err)
	}
	r, err := l.Get(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r)
	r.Close()
	if string(b) != "backup" {
		t.Fatal(string(b))
	}
	if err := l.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if err := l.Delete(ctx, key); err != nil { // gone already: pruning goes on
		t.Fatal(err)
	}
	if _, err := l.Get(ctx, key); err == nil {
		t.Fatal("read a deleted backup")
	}
	if err := (Local{Base: base, Sub: "../x"}).Put(ctx, "k", nil); err == nil {
		t.Fatal("wrote outside the base")
	}
	if err := (Local{Base: filepath.Join(base, "missing"), Sub: "x"}).Put(ctx, "k", nil); err == nil || !strings.Contains(err.Error(), "CI_BACKUP_DIR") {
		t.Fatal(err)
	}
}

// A symlink in the base that leads out of it is refused, as a folder and as a key.
func TestLocalSymlinkEscape(t *testing.T) {
	ctx := context.Background()
	base, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(base, "out")); err != nil {
		t.Skipf("symlinks: %v", err)
	}
	if err := (Local{Base: base, Sub: "out"}).Put(ctx, "k", []byte("x")); err == nil {
		t.Fatal("wrote through a symlink folder")
	}
	if err := os.Mkdir(filepath.Join(base, "in"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(base, "in", "link")); err != nil {
		t.Fatal(err)
	}
	if err := (Local{Base: base, Sub: "in"}).Put(ctx, "link/k", []byte("x")); err == nil {
		t.Fatal("wrote through a symlink key")
	}
	if es, _ := os.ReadDir(outside); len(es) != 0 {
		t.Fatalf("wrote %v outside the base", es)
	}
}
