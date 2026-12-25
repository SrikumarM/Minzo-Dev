// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// tree lists the entries under dir with each file's mode and content. Unlike negtest.Snapshot it leaves out
// times: a download that fails its checksum still made and removed a temporary file in the folder.
func tree(t *testing.T, dir string) string {
	var b strings.Builder
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		var data []byte
		if fi.Mode().IsRegular() {
			if data, err = os.ReadFile(p); err != nil {
				return err
			}
		}
		fmt.Fprintf(&b, "%s %v %q\n", p, fi.Mode(), data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// FuzzInputs: no panic; a check-only or failed run leaves the sandbox as it was.
func FuzzInputs(f *testing.F) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/r":
			http.Redirect(w, r, "/f.txt", http.StatusFound)
		case "/SUMS":
			io.WriteString(w, sum256("data")+"  f.txt\n")
		default:
			io.WriteString(w, "data")
		}
	}))
	defer s.Close()
	u := s.URL
	f.Add(u+"/f.txt", "{dir}/out", "", "", "", "", false)
	f.Add(u+"/r", "{dir}", "sha256:"+u+"/SUMS", "X-A: b", "0640", "true", true)
	f.Add(u+"/f.txt", "{dir}/f", "sha256:"+sum256("data"), "", "", "false", false)
	f.Add("x;echo INJECTED", "$(echo INJECTED)", "`echo INJECTED`", "Bad Name: v", "u+x", "yes", true)
	f.Add(u+"/a b", "../out", "md5:zz", "NoColon", "-1", "1", false)
	f.Add("ftp://"+strings.TrimPrefix(u, "http://"), "{dir}/../x", "sha256:ftp://x/y", "X: a\x01b", "99999999999999999999", "", true)
	f.Add(u+"/f.txt", "/", "sha1:"+strings.Repeat("0", 40), "\n", "7777", "", false)
	f.Fuzz(func(t *testing.T, url, dest, checksum, headers, mode, force string, checkOnly bool) {
		dir := t.TempDir()
		dest = strings.ReplaceAll(dest, "{dir}", dir)
		if filepath.IsAbs(dest) && !strings.HasPrefix(dest, dir) {
			dest = filepath.Join(dir, dest) // a download stays in the sandbox
		}
		in := map[string]string{"URL": url, "DEST": dest, "CHECKSUM": checksum, "HEADERS": headers, "MODE": mode,
			"FORCE": force, "TIMEOUT": "2", "USENETRC": "false"}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				return // the environment cannot hold a NUL byte, so the agent can never pass one
			}
		}
		t.Chdir(dir)
		for k, v := range in {
			t.Setenv("INPUT_"+k, v)
		}
		task.Out = io.Discard
		defer func() { task.Out = os.Stdout }()
		snap := tree(t, dir)
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r)
		if (checkOnly || err != nil) && tree(t, dir) != snap {
			t.Fatalf("the sandbox changed (checkOnly %v, err %v)", checkOnly, err)
		}
		if err == nil && !checkOnly && r.Changed && tree(t, dir) == snap {
			t.Fatal("a change that changed nothing")
		}
	})
}
