// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
	"minzo.dev/plugins/linux/internal/fileattrs"
)

// try runs the task with the inputs and returns the run, the log and the error.
func try(t *testing.T, in map[string]string, checkOnly bool) (*task.Run, string, error) {
	t.Helper()
	var out bytes.Buffer
	task.Out = &out
	for _, k := range []string{"src", "content", "dest", "remoteSrc", "force", "backup", "mode", "owner", "group", "directoryMode", "follow", "localFollow", "checksum", "validate", "unsafeWrites", "attributes", "seuser", "serole", "setype", "selevel", "diff"} {
		t.Setenv("INPUT_"+task.EnvName(k), in[k])
	}
	r := &task.Run{CheckOnly: checkOnly}
	err := run(r)
	return r, out.String(), err
}

// twice runs the task: the first run must change, the second must not.
func twice(t *testing.T, in map[string]string) string {
	t.Helper()
	r, log, err := try(t, in, false)
	if err != nil || !r.Changed {
		t.Fatalf("first run: changed %v, error %v\n%s", r.Changed, err, log)
	}
	r, log2, err := try(t, in, false)
	if err != nil || r.Changed {
		t.Fatalf("second run: changed %v, error %v\n%s", r.Changed, err, log2)
	}
	return log
}

func write(t *testing.T, path, data string, mode fs.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func perm(t *testing.T, path string) fs.FileMode {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode() & fileattrs.ModeBits
}

func linuxOnly(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux only")
	}
}

func TestFileCopy(t *testing.T) {
	linuxOnly(t)
	dir := t.TempDir()
	write(t, dir+"/a.conf", "one\n", 0o755)
	log := twice(t, map[string]string{"src": dir + "/a.conf", "dest": dir + "/b.conf"})
	if read(t, dir+"/b.conf") != "one\n" || perm(t, dir+"/b.conf") != 0o644 {
		t.Errorf("content %q mode %v", read(t, dir+"/b.conf"), perm(t, dir+"/b.conf"))
	}
	if !strings.Contains(log, "checksum;isOutput=true]") || !strings.Contains(log, "size;isOutput=true]4") {
		t.Errorf("outputs missing:\n%s", log)
	}
	// Changed content is written again; the mode of the existing file stays.
	os.Chmod(dir+"/b.conf", 0o600)
	write(t, dir+"/a.conf", "two\n", 0o755)
	twice(t, map[string]string{"src": dir + "/a.conf", "dest": dir + "/b.conf"})
	if read(t, dir+"/b.conf") != "two\n" || perm(t, dir+"/b.conf") != 0o600 {
		t.Errorf("content %q mode %v", read(t, dir+"/b.conf"), perm(t, dir+"/b.conf"))
	}
}

func TestRelativeSrcFromWorkingFolder(t *testing.T) {
	linuxOnly(t)
	dir := t.TempDir()
	write(t, dir+"/repo/conf/app.ini", "x=1\n", 0o644)
	t.Chdir(dir + "/repo")
	twice(t, map[string]string{"src": "conf/app.ini", "dest": dir + "/out/"})
	if read(t, dir+"/out/app.ini") != "x=1\n" {
		t.Error("not copied into the dest folder")
	}
	if _, _, err := try(t, map[string]string{"src": "conf/app.ini", "dest": dir + "/x", "remoteSrc": "true"}, false); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Errorf("remoteSrc with a relative src: %v", err)
	}
}

func TestContentIsNeverLogged(t *testing.T) {
	linuxOnly(t)
	dir := t.TempDir()
	secret := "password=Sup3rSecretValue\n"
	write(t, dir+"/app.env", "password=old\n", 0o600)
	in := map[string]string{"content": secret, "dest": dir + "/app.env", "diff": "true", "backup": "true"}
	log := twice(t, in)
	if strings.Contains(log, "Sup3rSecretValue") || strings.Contains(log, "password=old") {
		t.Errorf("the content reached the log:\n%s", log)
	}
	if read(t, dir+"/app.env") != secret || perm(t, dir+"/app.env") != 0o600 {
		t.Error("content not written or mode lost")
	}
	if !strings.Contains(log, "checksum;isOutput=true]\n") {
		t.Errorf("the checksum output is not empty for content:\n%s", log)
	}
	if !strings.Contains(log, "backupFile;isOutput=true]"+dir+"/app.env.") {
		t.Errorf("no backupFile output:\n%s", log)
	}
}

// A wrong checksum for content fails without the content's own checksum, which could be guessed back.
func TestContentChecksumErrorHidesHash(t *testing.T) {
	dir := t.TempDir()
	secret := "Sup3rSecretValue"
	h := sha1.Sum([]byte(secret))
	r, log, err := try(t, map[string]string{"content": secret, "dest": dir + "/app.env", "checksum": strings.Repeat("0", 40)}, false)
	if err == nil || r.Changed || !strings.Contains(err.Error(), "input checksum") {
		t.Fatalf("changed %v, error %v", r.Changed, err)
	}
	if got := hex.EncodeToString(h[:]); strings.Contains(err.Error(), got) || strings.Contains(log, got) {
		t.Errorf("the content's checksum is in the error or the log: %v", err)
	}
}

func TestContentNewFileWithMode(t *testing.T) {
	linuxOnly(t)
	dir := t.TempDir()
	twice(t, map[string]string{"content": "a\n", "dest": dir + "/k", "mode": "0600"})
	if perm(t, dir+"/k") != 0o600 {
		t.Errorf("mode %v", perm(t, dir+"/k"))
	}
}

func TestCheckOnlyChangesNothing(t *testing.T) {
	linuxOnly(t)
	dir := t.TempDir()
	write(t, dir+"/src/a", "a\n", 0o644)
	write(t, dir+"/dest/old", "x\n", 0o644)
	for _, in := range []map[string]string{
		{"src": dir + "/src", "dest": dir + "/dest/new/"},
		{"src": dir + "/src/a", "dest": dir + "/dest/old", "mode": "0600", "backup": "true"},
		{"content": "c\n", "dest": dir + "/dest/c"},
	} {
		r, log, err := try(t, in, true)
		if err != nil || !r.Changed || !strings.Contains(log, "Would ") {
			t.Errorf("%v: changed %v, error %v\n%s", in, r.Changed, err, log)
		}
	}
	entries, _ := os.ReadDir(dir + "/dest")
	if len(entries) != 1 || read(t, dir+"/dest/old") != "x\n" || perm(t, dir+"/dest/old") != 0o644 {
		t.Errorf("checkOnly changed the folder: %v", entries)
	}
}

func TestFolderCopyTrailingSlash(t *testing.T) {
	linuxOnly(t)
	dir := t.TempDir()
	write(t, dir+"/site/index.html", "<p>\n", 0o644)
	write(t, dir+"/site/css/a.css", "b{}\n", 0o644)
	write(t, dir+"/site/.hidden", "h\n", 0o644)
	twice(t, map[string]string{"src": dir + "/site", "dest": dir + "/www", "directoryMode": "0750"})
	if read(t, dir+"/www/site/css/a.css") != "b{}\n" || read(t, dir+"/www/site/.hidden") != "h\n" {
		t.Error("folder not copied into dest")
	}
	if perm(t, dir+"/www/site/css") != 0o750 || perm(t, dir+"/www") != 0o750 {
		t.Errorf("new folder modes %v %v", perm(t, dir+"/www/site/css"), perm(t, dir+"/www"))
	}
	twice(t, map[string]string{"src": dir + "/site/", "dest": dir + "/flat"})
	if read(t, dir+"/flat/index.html") != "<p>\n" || perm(t, dir+"/flat/css") != 0o755 {
		t.Error("contents not copied into dest")
	}
	// One changed file: only it changes; an extra file in dest stays.
	write(t, dir+"/flat/extra", "e\n", 0o644)
	write(t, dir+"/site/index.html", "<p>2\n", 0o644)
	r, log, err := try(t, map[string]string{"src": dir + "/site/", "dest": dir + "/flat"}, false)
	if err != nil || !r.Changed || strings.Count(log, "Changing:") != 1 || read(t, dir+"/flat/extra") != "e\n" {
		t.Errorf("changed %v err %v\n%s", r.Changed, err, log)
	}
}

func TestForceFalse(t *testing.T) {
	linuxOnly(t)
	dir := t.TempDir()
	write(t, dir+"/a", "new\n", 0o644)
	write(t, dir+"/b", "old\n", 0o644)
	r, _, err := try(t, map[string]string{"src": dir + "/a", "dest": dir + "/b", "force": "false"}, false)
	if err != nil || r.Changed || read(t, dir+"/b") != "old\n" {
		t.Errorf("force false replaced the file: %v %v", r.Changed, err)
	}
	twice(t, map[string]string{"src": dir + "/a", "dest": dir + "/c", "force": "false"})
}

func TestModes(t *testing.T) {
	linuxOnly(t)
	dir := t.TempDir()
	write(t, dir+"/run.sh", "#!/bin/sh\n", 0o750)
	twice(t, map[string]string{"src": dir + "/run.sh", "dest": dir + "/p.sh", "mode": "preserve"})
	if perm(t, dir+"/p.sh") != 0o750 {
		t.Errorf("preserve gave %v", perm(t, dir+"/p.sh"))
	}
	twice(t, map[string]string{"src": dir + "/run.sh", "dest": dir + "/s.sh", "mode": "u+x,g-r"})
	if perm(t, dir+"/s.sh") != 0o704 {
		t.Errorf("symbolic gave %04o", fileattrs.Octal(perm(t, dir+"/s.sh")))
	}
	// Only the mode differs: one change, content left.
	r, log, err := try(t, map[string]string{"src": dir + "/run.sh", "dest": dir + "/s.sh", "mode": "0640"}, false)
	if err != nil || !r.Changed || !strings.Contains(log, "set the mode") || strings.Contains(log, "update ") {
		t.Errorf("mode change: %v %v\n%s", r.Changed, err, log)
	}
}

func TestFollow(t *testing.T) {
	linuxOnly(t)
	dir := t.TempDir()
	write(t, dir+"/src", "new\n", 0o644)
	write(t, dir+"/target", "old\n", 0o644)
	os.Symlink(dir+"/target", dir+"/link")
	twice(t, map[string]string{"src": dir + "/src", "dest": dir + "/link", "follow": "true"})
	if fi, _ := os.Lstat(dir + "/link"); fi.Mode()&fs.ModeSymlink == 0 || read(t, dir+"/target") != "new\n" {
		t.Error("follow true did not write through the link")
	}
	write(t, dir+"/target", "old\n", 0o644)
	twice(t, map[string]string{"src": dir + "/src", "dest": dir + "/link"})
	if fi, _ := os.Lstat(dir + "/link"); fi.Mode()&fs.ModeSymlink != 0 || read(t, dir+"/target") != "old\n" {
		t.Error("follow false did not replace the link")
	}
	// A link whose target already holds the content stays a link.
	os.Remove(dir + "/link")
	os.Symlink(dir+"/src", dir+"/link")
	if r, _, err := try(t, map[string]string{"src": dir + "/src", "dest": dir + "/link"}, false); err != nil || r.Changed {
		t.Errorf("same content through a link: %v %v", r.Changed, err)
	}
}

func TestLocalFollow(t *testing.T) {
	linuxOnly(t)
	dir := t.TempDir()
	write(t, dir+"/s/real", "r\n", 0o644)
	os.Symlink("real", dir+"/s/ln")
	twice(t, map[string]string{"src": dir + "/s/", "dest": dir + "/a"})
	if fi, _ := os.Lstat(dir + "/a/ln"); !fi.Mode().IsRegular() {
		t.Error("localFollow true kept the link")
	}
	twice(t, map[string]string{"src": dir + "/s/", "dest": dir + "/b", "localFollow": "false"})
	if to, err := os.Readlink(dir + "/b/ln"); err != nil || to != "real" {
		t.Errorf("localFollow false: %q %v", to, err)
	}
	// A link back up the tree is a loop.
	os.Symlink("..", dir+"/s/up")
	if _, _, err := try(t, map[string]string{"src": dir + "/s/", "dest": dir + "/c"}, false); err == nil || !strings.Contains(err.Error(), "leads back") {
		t.Errorf("loop: %v", err)
	}
}

func TestChecksumAndValidate(t *testing.T) {
	linuxOnly(t)
	dir := t.TempDir()
	write(t, dir+"/a", "hello\n", 0o644)
	h := sha1.Sum([]byte("hello\n"))
	good := hex.EncodeToString(h[:])
	twice(t, map[string]string{"src": dir + "/a", "dest": dir + "/b", "checksum": good, "validate": "grep -q hello %s"})
	bad := strings.Repeat("0", 40)
	if r, _, err := try(t, map[string]string{"src": dir + "/a", "dest": dir + "/c", "checksum": bad}, false); err == nil || r.Changed || !strings.Contains(err.Error(), "checksum") {
		t.Errorf("bad checksum: %v %v", r.Changed, err)
	}
	write(t, dir+"/b", "keep\n", 0o644)
	if r, _, err := try(t, map[string]string{"src": dir + "/a", "dest": dir + "/b", "validate": "grep -q nothere %s", "mode": "0600"}, false); err == nil || r.Changed || read(t, dir+"/b") != "keep\n" || perm(t, dir+"/b") != 0o644 {
		t.Errorf("failed validate: %v %v", r.Changed, err)
	}
}

func TestDiff(t *testing.T) {
	linuxOnly(t)
	dir := t.TempDir()
	write(t, dir+"/a", "one\ntwo\n", 0o644)
	write(t, dir+"/b", "one\n", 0o644)
	_, log, err := try(t, map[string]string{"src": dir + "/a", "dest": dir + "/b", "diff": "true"}, true)
	if err != nil || !strings.Contains(log, "+two") {
		t.Errorf("no diff: %v\n%s", err, log)
	}
}

func TestOwner(t *testing.T) {
	linuxOnly(t)
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	dir := t.TempDir()
	write(t, dir+"/s/a", "a\n", 0o644)
	twice(t, map[string]string{"src": dir + "/s", "dest": dir + "/d/", "owner": "1234", "group": "4321", "mode": "0640"})
	for _, p := range []string{dir + "/d/s", dir + "/d/s/a"} {
		fi, _ := os.Stat(p)
		if uid, gid, _ := textfile.Owner(fi); uid != 1234 || gid != 4321 {
			t.Errorf("%s owner %d:%d", p, uid, gid)
		}
	}
	// An existing file with another owner.
	write(t, dir+"/e", "a\n", 0o644)
	r, log, err := try(t, map[string]string{"src": dir + "/s/a", "dest": dir + "/e", "owner": "1234"}, false)
	if err != nil || !r.Changed || !strings.Contains(log, "set the owner") {
		t.Errorf("owner change: %v %v\n%s", r.Changed, err, log)
	}
}

func TestAttributesAndSELinuxSkipWhereMissing(t *testing.T) {
	linuxOnly(t)
	dir := t.TempDir()
	write(t, dir+"/a", "a\n", 0o644)
	fileattrs.ForgetWarnings()
	in := map[string]string{"src": dir + "/a", "dest": dir + "/b", "setype": "etc_t", "attributes": "+d"}
	log := twice(t, in)
	if _, err := os.Stat("/sys/fs/selinux/enforce"); err != nil && !strings.Contains(log, "SELinux is not enabled") {
		t.Errorf("no SELinux warning:\n%s", log)
	}
}
