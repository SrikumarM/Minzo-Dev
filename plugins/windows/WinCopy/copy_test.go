// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

var inputNames = []string{"src", "dest", "content", "remoteSrc", "backup", "force", "localFollow"}

// tree makes <tmp>/repo (the working folder) holding app.conf and site/, and an empty <tmp>/out.
func tree(t testing.TB) string {
	tmp := t.TempDir()
	for name, data := range map[string]string{
		"repo/app.conf":         "hello\n",
		"repo/site/index.html":  "<p>hi</p>\n",
		"repo/site/css/a.css":   "p{}\n",
		"repo/site/empty/.keep": "",
	} {
		p := filepath.Join(tmp, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(data), 0o644)
	}
	os.Remove(filepath.Join(tmp, "repo", "site", "empty", ".keep"))
	os.Mkdir(filepath.Join(tmp, "out"), 0o755)
	return tmp
}

// do runs the task with inputs and returns whether it changed, its outputs and its whole log.
func do(t *testing.T, checkOnly bool, inputs map[string]string) (bool, map[string]string, string, error) {
	t.Helper()
	for _, k := range inputNames {
		t.Setenv("INPUT_"+task.EnvName(k), inputs[k])
	}
	var buf bytes.Buffer
	task.Out = &buf
	r := &task.Run{CheckOnly: checkOnly}
	err := run(r)
	outs := map[string]string{}
	for _, l := range strings.Split(buf.String(), "\n") {
		if rest, ok := strings.CutPrefix(l, "##mz[task.setvariable variable="); ok {
			name, v, _ := strings.Cut(rest, ";isOutput=true]")
			outs[name] = v
		}
	}
	return r.Changed, outs, buf.String(), err
}

// twice runs a real run that must change, then one that must not.
func twice(t *testing.T, inputs map[string]string) map[string]string {
	t.Helper()
	changed, outs, log, err := do(t, false, inputs)
	if err != nil || !changed {
		t.Fatalf("first run: changed %v, err %v\n%s", changed, err, log)
	}
	if changed, _, log, err := do(t, false, inputs); err != nil || changed {
		t.Fatalf("second run: changed %v, err %v\n%s", changed, err, log)
	}
	return outs
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestFileCopy(t *testing.T) {
	tmp := tree(t)
	t.Chdir(filepath.Join(tmp, "repo"))
	dest := filepath.Join(tmp, "out", "app.conf")
	in := map[string]string{"src": "app.conf", "dest": dest}

	if changed, _, _, err := do(t, true, in); err != nil || !changed {
		t.Fatalf("checkOnly: changed %v, err %v", changed, err)
	}
	if _, err := os.Stat(dest); err == nil {
		t.Fatal("checkOnly made the file")
	}
	outs := twice(t, in)
	if read(t, dest) != "hello\n" {
		t.Errorf("content %q", read(t, dest))
	}
	h := sha1.Sum([]byte("hello\n"))
	want := map[string]string{"dest": dest, "checksum": hex.EncodeToString(h[:]), "size": "6",
		"operation": "file_copy", "originalBasename": "app.conf", "backupFile": ""}
	for k, v := range want {
		if outs[k] != v {
			t.Errorf("output %s = %q, want %q", k, outs[k], v)
		}
	}
}

func TestFileIntoFolder(t *testing.T) {
	tmp := tree(t)
	t.Chdir(filepath.Join(tmp, "repo"))
	sep := string(filepath.Separator)

	outs := twice(t, map[string]string{"src": "app.conf", "dest": filepath.Join(tmp, "out")})
	if want := filepath.Join(tmp, "out", "app.conf"); outs["dest"] != want || read(t, want) != "hello\n" {
		t.Errorf("into an existing folder: dest %q", outs["dest"])
	}
	twice(t, map[string]string{"src": "app.conf", "dest": filepath.Join(tmp, "out", "new", "deep") + sep})
	if read(t, filepath.Join(tmp, "out", "new", "deep", "app.conf")) != "hello\n" {
		t.Error("dest with a separator was not made a folder")
	}
	_, _, _, err := do(t, false, map[string]string{"src": "app.conf", "dest": filepath.Join(tmp, "nope", "app.conf")})
	if err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("missing parent: %v", err)
	}
}

func TestReplaceWithBackup(t *testing.T) {
	tmp := tree(t)
	t.Chdir(filepath.Join(tmp, "repo"))
	dest := filepath.Join(tmp, "out", "app.conf")
	os.WriteFile(dest, []byte("hellp\n"), 0o640) // same size: only the checksum tells them apart

	outs := twice(t, map[string]string{"src": "app.conf", "dest": dest, "backup": "true"})
	if read(t, dest) != "hello\n" {
		t.Errorf("not replaced: %q", read(t, dest))
	}
	if b := outs["backupFile"]; !strings.HasPrefix(b, dest+".") || read(t, b) != "hellp\n" {
		t.Errorf("backupFile %q", b)
	}
	if fi, _ := os.Stat(dest); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o640 {
		t.Errorf("mode %v, want the old file's 0640", fi.Mode().Perm())
	}
}

func TestForceFalse(t *testing.T) {
	tmp := tree(t)
	t.Chdir(filepath.Join(tmp, "repo"))
	dest := filepath.Join(tmp, "out", "app.conf")
	os.WriteFile(dest, []byte("mine\n"), 0o644)
	if changed, _, _, err := do(t, false, map[string]string{"src": "app.conf", "dest": dest, "force": "false"}); err != nil || changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if read(t, dest) != "mine\n" {
		t.Error("force false replaced the file")
	}
	twice(t, map[string]string{"src": "app.conf", "dest": filepath.Join(tmp, "out", "b.conf"), "force": "false"})
}

func TestReadOnlyDest(t *testing.T) {
	tmp := tree(t)
	t.Chdir(filepath.Join(tmp, "repo"))
	dest := filepath.Join(tmp, "out", "app.conf")
	os.WriteFile(dest, []byte("old\n"), 0o444)
	twice(t, map[string]string{"src": "app.conf", "dest": dest})
	if fi, _ := os.Stat(dest); fi.Mode().Perm()&0o200 != 0 || read(t, dest) != "hello\n" {
		t.Errorf("mode %v, content %q; want read-only and replaced", fi.Mode().Perm(), read(t, dest))
	}
}

func TestContent(t *testing.T) {
	tmp := tree(t)
	t.Chdir(filepath.Join(tmp, "repo"))
	dest := filepath.Join(tmp, "out", "c.txt")
	content := "  password=Sup3rS3cret!  \n}\n\n"
	in := map[string]string{"content": content, "dest": dest}
	changed, outs, log, err := do(t, false, in)
	if err != nil || !changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if read(t, dest) != content {
		t.Errorf("content %q, want it byte for byte", read(t, dest))
	}
	if sum, set := outs["checksum"]; !set || sum != "" {
		t.Errorf("checksum output %q (set %v); content must leave it empty", sum, set)
	}
	if outs["size"] != "29" || outs["originalBasename"] != "" || outs["operation"] != "file_copy" {
		t.Errorf("outputs %v", outs)
	}
	if strings.Contains(log, "Sup3rS3cret") {
		t.Errorf("the content reached the log:\n%s", log)
	}
	if changed, _, _, err := do(t, false, in); err != nil || changed {
		t.Errorf("second run: changed %v, err %v", changed, err)
	}
	_, _, _, err = do(t, false, map[string]string{"content": "x", "dest": filepath.Join(tmp, "out")})
	if err == nil || !strings.Contains(err.Error(), "is a folder") {
		t.Errorf("content onto a folder: %v", err)
	}
}

func TestFolderCopy(t *testing.T) {
	tmp := tree(t)
	t.Chdir(filepath.Join(tmp, "repo"))
	out := filepath.Join(tmp, "out")

	if changed, _, _, err := do(t, true, map[string]string{"src": "site", "dest": out}); err != nil || !changed {
		t.Fatalf("checkOnly: changed %v, err %v", changed, err)
	}
	if _, err := os.Stat(filepath.Join(out, "site")); err == nil {
		t.Fatal("checkOnly made the folder")
	}
	outs := twice(t, map[string]string{"src": "site", "dest": out})
	if outs["dest"] != filepath.Join(out, "site") || outs["operation"] != "folder_copy" || outs["originalBasename"] != "site" {
		t.Errorf("outputs %v", outs)
	}
	if read(t, filepath.Join(out, "site", "css", "a.css")) != "p{}\n" {
		t.Error("nested file not copied")
	}
	if fi, err := os.Stat(filepath.Join(out, "site", "empty")); err != nil || !fi.IsDir() {
		t.Error("empty folder not made")
	}

	// Only the file that differs changes; a file only in dest stays.
	os.WriteFile(filepath.Join(out, "site", "extra.txt"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(out, "site", "index.html"), []byte("old"), 0o644)
	changed, _, log, err := do(t, false, map[string]string{"src": "site", "dest": out})
	if err != nil || !changed || strings.Count(log, "Changing:") != 1 || !strings.Contains(log, "replace "+filepath.Join(out, "site", "index.html")) {
		t.Errorf("changed %v, err %v, log:\n%s", changed, err, log)
	}
	if _, err := os.Stat(filepath.Join(out, "site", "extra.txt")); err != nil {
		t.Error("an extra file in dest was removed")
	}

	// A separator at the end copies what is inside, into a folder made with its parents.
	inner := filepath.Join(tmp, "inner", "x")
	twice(t, map[string]string{"src": "site" + string(filepath.Separator), "dest": inner})
	if read(t, filepath.Join(inner, "index.html")) != "<p>hi</p>\n" {
		t.Error("contents not copied")
	}
	twice(t, map[string]string{"src": filepath.Join(tmp, "repo", "site") + "/", "dest": filepath.Join(tmp, "slash"), "remoteSrc": "true"})
}

func TestLinks(t *testing.T) {
	tmp := tree(t)
	site := filepath.Join(tmp, "repo", "site")
	if err := os.Symlink(filepath.Join(tmp, "repo", "app.conf"), filepath.Join(site, "conf.lnk")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	os.Symlink(filepath.Join(site, "css"), filepath.Join(site, "style"))
	t.Chdir(filepath.Join(tmp, "repo"))

	twice(t, map[string]string{"src": "site", "dest": filepath.Join(tmp, "follow")})
	if fi, err := os.Lstat(filepath.Join(tmp, "follow", "site", "conf.lnk")); err != nil || !fi.Mode().IsRegular() {
		t.Errorf("a followed file link is not a file: %v", err)
	}
	if read(t, filepath.Join(tmp, "follow", "site", "style", "a.css")) != "p{}\n" {
		t.Error("a followed folder link was not copied")
	}

	twice(t, map[string]string{"src": "site", "dest": filepath.Join(tmp, "keep"), "localFollow": "false"})
	if to, err := os.Readlink(filepath.Join(tmp, "keep", "site", "style")); err != nil || to != filepath.Join(site, "css") {
		t.Errorf("link not made again: %q, %v", to, err)
	}

	os.Symlink(site, filepath.Join(site, "css", "up"))
	_, _, _, err := do(t, false, map[string]string{"src": "site", "dest": filepath.Join(tmp, "loop")})
	if err == nil || !strings.Contains(err.Error(), "links back") {
		t.Errorf("link loop: %v", err)
	}
}

func TestStripLong(t *testing.T) {
	for in, want := range map[string]string{`\\?\C:\a\b`: `C:\a\b`, `\\?\d:/x`: `d:/x`, `\\?\UNC\s\x`: `\\?\UNC\s\x`,
		`\\?\x`: `\\?\x`, `\\?\`: `\\?\`, `C:\a`: `C:\a`, `\\?\1:\a`: `\\?\1:\a`} {
		if got := stripLong(in); got != want {
			t.Errorf("stripLong(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestIsLink: an irregular entry is a link only when it reads as one, as a junction does on Windows.
func TestIsLink(t *testing.T) {
	tmp := tree(t)
	lnk, file := filepath.Join(tmp, "lnk"), filepath.Join(tmp, "repo", "app.conf")
	if err := os.Symlink(file, lnk); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	if !isLink(lnk, os.ModeSymlink) || !isLink(lnk, os.ModeIrregular) || isLink(file, os.ModeIrregular) || isLink(lnk, 0) {
		t.Error("isLink is wrong")
	}
}
