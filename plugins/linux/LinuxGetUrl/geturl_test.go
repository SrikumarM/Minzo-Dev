// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/textfile"
)

func ownedBy(fi os.FileInfo, id int) bool {
	uid, gid, ok := textfile.Owner(fi)
	return ok && uid == id && gid == id
}

func sum256(s string) string {
	x := sha256.Sum256([]byte(s))
	return hex.EncodeToString(x[:])
}

func sum1(s string) string {
	x := sha1.Sum([]byte(s))
	return hex.EncodeToString(x[:])
}

// files is a test server of named files; a missing one is a 404.
func files(t *testing.T, m map[string]string) *server {
	return newServer(t, func(w http.ResponseWriter, r *http.Request) {
		body, ok := m[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if cd := m["cd:"+r.URL.Path]; cd != "" {
			w.Header().Set("Content-Disposition", cd)
		}
		fmt.Fprint(w, body)
	})
}

func read(t *testing.T, p string) string {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestDownload(t *testing.T) {
	m := map[string]string{"/f/app.tgz": "v1"}
	s := files(t, m)
	dest := filepath.Join(t.TempDir(), "app.tgz")
	buf := inputs(t, map[string]string{"url": s.URL + "/f/app.tgz", "dest": dest})

	changed, out, err := runTask(t, true)
	if err != nil || !changed || !strings.Contains(buf.String(), "Would save") {
		t.Fatalf("checkOnly: changed %v, err %v\n%s", changed, err, buf)
	}
	if _, err := os.Stat(dest); err == nil {
		t.Fatal("checkOnly saved the file")
	}
	if out["checksumSrc"] != sum1("v1") || out["checksumDest"] != "" || out["statusCode"] != "200" || out["size"] != "2" {
		t.Errorf("checkOnly outputs %v", out)
	}

	changed, out, err = runTask(t, false)
	if err != nil || !changed || read(t, dest) != "v1" {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	want := map[string]string{"dest": dest, "checksumSrc": sum1("v1"), "checksumDest": sum1("v1"), "statusCode": "200",
		"size": "2", "url": s.URL + "/f/app.tgz", "backupFile": ""}
	for k, v := range want {
		if out[k] != v {
			t.Errorf("output %s = %q, want %q", k, out[k], v)
		}
	}

	// The file exists and force is false: no request at all.
	m["/f/app.tgz"] = "v2"
	hits := s.hits()
	changed, out, err = runTask(t, false)
	if err != nil || changed || s.hits() != hits || read(t, dest) != "v1" || out["checksumDest"] != sum1("v1") || out["statusCode"] != "" {
		t.Errorf("second run: changed %v, err %v, %d requests, outputs %v", changed, err, s.hits()-hits, out)
	}
}

func TestForceAndBackup(t *testing.T) {
	m := map[string]string{"/app.bin": "v1"}
	s := files(t, m)
	dir := t.TempDir()
	dest := filepath.Join(dir, "app.bin")
	os.WriteFile(dest, []byte("v1"), 0o640)
	os.Chmod(dest, 0o640)
	buf := inputs(t, map[string]string{"url": s.URL + "/app.bin", "dest": dest, "force": "true", "backup": "true"})

	changed, out, err := runTask(t, false)
	if err != nil || changed || s.hits() != 1 || out["backupFile"] != "" {
		t.Fatalf("same content: changed %v, err %v, %d requests, outputs %v", changed, err, s.hits(), out)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Errorf("a backup or temporary file is left: %v", ents)
	}
	m["/app.bin"] = "v2"
	if changed, _, err = runTask(t, true); err != nil || !changed || read(t, dest) != "v1" || !strings.Contains(buf.String(), "Would back up") {
		t.Fatalf("checkOnly: changed %v, err %v\n%s", changed, err, buf)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Errorf("checkOnly left %v", ents)
	}
	changed, out, err = runTask(t, false)
	if err != nil || !changed || read(t, dest) != "v2" || out["backupFile"] == "" || read(t, out["backupFile"]) != "v1" {
		t.Fatalf("changed %v, err %v, outputs %v", changed, err, out)
	}
	if !strings.HasPrefix(out["backupFile"], dest+".") || !strings.HasSuffix(out["backupFile"], "~") {
		t.Errorf("backup name %s", out["backupFile"])
	}
	if fi, _ := os.Stat(dest); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o640 {
		t.Errorf("the mode is not kept: %v", fi.Mode())
	}
}

func TestChecksum(t *testing.T) {
	m := map[string]string{"/d/tool.tar": "good", "/SHA256SUMS": sum256("other") + "  other.tar\n" + sum256("good") + " *tool.tar\n"}
	s := files(t, m)
	dir := t.TempDir()
	dest := filepath.Join(dir, "tool.tar")
	for _, ck := range []string{"sha256:" + sum256("good"), "SHA256:" + strings.ToUpper(sum256("good")), "sha256:" + s.URL + "/SHA256SUMS"} {
		os.Remove(dest)
		inputs(t, map[string]string{"url": s.URL + "/d/tool.tar", "dest": dest, "checksum": ck})
		if changed, _, err := runTask(t, false); err != nil || !changed || read(t, dest) != "good" {
			t.Fatalf("%s: changed %v, err %v", ck, changed, err)
		}
		// The file has the checksum: no download, also with force.
		hits := s.hits()
		if changed, _, err := runTask(t, false); err != nil || changed || s.hits() != hits && !strings.Contains(ck, "SUMS") {
			t.Errorf("%s second run: changed %v, err %v, %d requests", ck, changed, err, s.hits()-hits)
		}
	}
	// An existing file without the checksum is downloaded again, even with force false.
	os.WriteFile(dest, []byte("old"), 0o644)
	inputs(t, map[string]string{"url": s.URL + "/d/tool.tar", "dest": dest, "checksum": "sha256:" + sum256("good")})
	if changed, _, err := runTask(t, false); err != nil || !changed || read(t, dest) != "good" {
		t.Errorf("wrong file: changed %v, err %v", changed, err)
	}
	// A download without the checksum fails and keeps the old file.
	os.WriteFile(dest, []byte("old"), 0o644)
	buf := inputs(t, map[string]string{"url": s.URL + "/d/tool.tar", "dest": dest, "checksum": "md5:00000000000000000000000000000000"})
	if changed, _, err := runTask(t, false); err == nil || !strings.Contains(err.Error(), "checksum") || changed || read(t, dest) != "old" {
		t.Errorf("bad download: changed %v, err %v\n%s", changed, err, buf)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Errorf("left %v", ents)
	}
	// A list without the file's name.
	inputs(t, map[string]string{"url": s.URL + "/d/nope.tar", "dest": dest, "checksum": "sha256:" + s.URL + "/SHA256SUMS"})
	if _, _, err := runTask(t, false); err == nil || !strings.Contains(err.Error(), "input checksum") || !strings.Contains(err.Error(), "nope.tar") {
		t.Errorf("missing name: %v", err)
	}
}

// The credentials go to the url's host only, not to a checksum list on another host.
func TestCredentialsStayOnTheirHost(t *testing.T) {
	other := files(t, map[string]string{"/SUMS": sum256("x") + "  f\n"})
	s := files(t, map[string]string{"/f": "x"})
	dest := filepath.Join(t.TempDir(), "f")
	inputs(t, map[string]string{"url": s.URL + "/f", "dest": dest, "checksum": "sha256:" + other.URL + "/SUMS",
		"urlUsername": "joe", "urlPassword": "pw-1", "forceBasicAuth": "true", "headers": "Authorization: Bearer t-1\nX-A: b"})
	if _, _, err := runTask(t, false); err != nil {
		t.Fatal(err)
	}
	if h := other.last().header; h.Get("Authorization") != "" || h.Get("X-A") != "b" {
		t.Errorf("the checksum host got %v", h)
	}
	if u, p, ok := (&http.Request{Header: s.last().header}).BasicAuth(); !ok || u != "joe" || p != "pw-1" {
		t.Errorf("the url's host got %v", s.last().header)
	}
}

func TestFolderDest(t *testing.T) {
	s := files(t, map[string]string{"/get": "data", "cd:/get": `attachment; filename="named.bin"`, "/plain/file.txt": "p",
		"/bad": "b", "cd:/bad": `attachment; filename="../evil"`})
	dir := t.TempDir()
	inputs(t, map[string]string{"url": s.URL + "/get?id=3", "dest": dir})
	changed, out, err := runTask(t, false)
	if err != nil || !changed || read(t, filepath.Join(dir, "named.bin")) != "data" || out["dest"] != filepath.Join(dir, "named.bin") {
		t.Fatalf("changed %v, err %v, outputs %v", changed, err, out)
	}
	if changed, _, err = runTask(t, false); err != nil || changed {
		t.Errorf("second run: changed %v, err %v", changed, err)
	}
	inputs(t, map[string]string{"url": s.URL + "/plain/file.txt", "dest": dir})
	if _, _, err = runTask(t, false); err != nil || read(t, filepath.Join(dir, "file.txt")) != "p" {
		t.Errorf("name from the URL: %v", err)
	}
	inputs(t, map[string]string{"url": s.URL + "/bad", "dest": dir})
	if _, _, err = runTask(t, false); err == nil || !strings.Contains(err.Error(), "file name") {
		t.Errorf("a name with ..: %v", err)
	}
}

func TestModeAndOwner(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("modes and owners are for Linux agents")
	}
	s := files(t, map[string]string{"/f": "x"})
	dest := filepath.Join(t.TempDir(), "f")
	in := map[string]string{"url": s.URL + "/f", "dest": dest, "mode": "0600", "owner": strconv.Itoa(os.Getuid()), "group": strconv.Itoa(os.Getgid())}
	inputs(t, in)
	if changed, _, err := runTask(t, false); err != nil || !changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if fi, _ := os.Stat(dest); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	if changed, _, err := runTask(t, false); err != nil || changed {
		t.Errorf("second run: changed %v, err %v", changed, err)
	}
	os.Chmod(dest, 0o644)
	if changed, _, err := runTask(t, true); err != nil || !changed {
		t.Errorf("checkOnly mode: changed %v, err %v", changed, err)
	}
	if fi, _ := os.Stat(dest); fi.Mode().Perm() != 0o644 {
		t.Errorf("checkOnly set the mode")
	}
	in["owner"], in["mode"] = "1", ""
	inputs(t, in)
	changed, _, err := runTask(t, false)
	if os.Geteuid() == 0 {
		if err != nil || !changed {
			t.Errorf("root chown: changed %v, err %v", changed, err)
		}
		// A replaced file keeps its owner when owner is not set.
		os.Chown(dest, 2, 2)
		in["owner"], in["group"], in["force"] = "", "", "true"
		os.WriteFile(dest, []byte("old"), 0o644)
		os.Chown(dest, 2, 2)
		inputs(t, in)
		if changed, _, err := runTask(t, false); err != nil || !changed || read(t, dest) != "x" {
			t.Fatalf("replace: changed %v, err %v", changed, err)
		}
		if fi, _ := os.Stat(dest); !ownedBy(fi, 2) {
			t.Errorf("the replaced file lost its owner")
		}
	} else if err == nil || !strings.Contains(err.Error(), "needs root") {
		t.Errorf("chown as a user: %v", err)
	}
}

func TestStatusAndSecrets(t *testing.T) {
	s := files(t, map[string]string{})
	dest := filepath.Join(t.TempDir(), "f")
	buf := inputs(t, map[string]string{"url": strings.Replace(s.URL, "://", "://joe:pw-77@", 1) + "/gone", "dest": dest, "headers": "X-Auth-Token: tk-55"})
	_, out, err := runTask(t, false)
	if err == nil || !strings.Contains(err.Error(), "404") || out["statusCode"] != "404" {
		t.Fatalf("err %v, outputs %v", err, out)
	}
	if _, err := os.Stat(dest); err == nil {
		t.Error("a 404 was saved")
	}
	log := buf.String()
	for _, sec := range []string{"pw-77", "tk-55"} {
		if strings.Count(log, sec) != 1 || !strings.Contains(log, "##mz[task.setsecret]"+sec+"\n") || strings.Contains(err.Error(), sec) {
			t.Errorf("%s leaks:\n%s\n%v", sec, log, err)
		}
	}
}

func TestUnredirectedHeaders(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/r" {
			http.Redirect(w, r, "/real/file.bin", http.StatusFound)
			return
		}
		fmt.Fprint(w, "x")
	})
	dir := t.TempDir()
	inputs(t, map[string]string{"url": s.URL + "/r", "dest": dir, "headers": "X-Drop: d\nX-Keep: k", "unredirectedHeaders": "x-drop", "decompress": "false"})
	changed, out, err := runTask(t, false)
	if err != nil || !changed || read(t, filepath.Join(dir, "file.bin")) != "x" || out["url"] != s.URL+"/real/file.bin" {
		t.Fatalf("changed %v, err %v, outputs %v", changed, err, out)
	}
	if h := s.last().header; h.Get("X-Drop") != "" || h.Get("X-Keep") != "k" || h.Get("Accept-Encoding") != "identity" {
		t.Errorf("the redirected request got %v", h)
	}
}
