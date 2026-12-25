// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// FuzzInputs: no panic; a check-only run sends nothing but a GET; a failed run leaves the sandbox as it was.
func FuzzInputs(f *testing.F) {
	var hits atomic.Int64
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path == "/r" {
			http.Redirect(w, r, "/x", http.StatusFound)
			return
		}
		io.WriteString(w, `{"ok": true}`)
	}))
	defer s.Close()
	u := s.URL
	f.Add(u+"/x", "GET", "", "", "", "", "", "{dir}/out", false)
	f.Add(u+"/r", "post", `{"a": 1}`, "json", "200,201", "X-A: b", "all", "", true)
	f.Add(u, "PUT", `{"a": [1, "b"]}`, "form-urlencoded", "", "", "none", "{dir}", false)
	f.Add("x;echo INJECTED", "$(echo INJECTED)", "`echo INJECTED`", "xml", "abc", "Bad Name: v", "maybe", "../out", true)
	f.Add(u+"/a b", "-X", "x'y", "", "-1", "NoColon", "", "out", false)
	f.Add("ftp://"+strings.TrimPrefix(u, "http://"), "DELETE", "", "json", "600", "X: a\x01b", "", "{dir}/../x", true)
	f.Add(u+"/x", "x|echo INJECTED", "\n", "", "99999999999999999999", "\n", "safe", "/", false)
	f.Fuzz(func(t *testing.T, url, method, body, format, status, headers, redirects, dest string, checkOnly bool) {
		dir := t.TempDir()
		dest = strings.ReplaceAll(dest, "{dir}", dir)
		if filepath.IsAbs(dest) && !strings.HasPrefix(dest, dir) {
			dest = filepath.Join(dir, dest) // a save stays in the sandbox
		}
		in := map[string]string{"URL": url, "METHOD": method, "BODY": body, "BODYFORMAT": format, "STATUSCODE": status,
			"HEADERS": headers, "FOLLOWREDIRECTS": redirects, "DEST": dest, "TIMEOUT": "2", "USENETRC": "false"}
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
		before, snap := hits.Load(), negtest.Snapshot(t, dir)
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r)
		sent := hits.Load() - before
		get := strings.ToUpper(strings.TrimSpace(method)) == "GET" || strings.TrimSpace(method) == ""
		switch {
		case checkOnly && !get && sent > 0:
			t.Fatalf("checkOnly sent %d requests for %q", sent, method)
		case (checkOnly || err != nil) && negtest.Snapshot(t, dir) != snap:
			t.Fatalf("the sandbox changed (checkOnly %v, err %v)", checkOnly, err)
		case err == nil && !get && !r.Changed && sent > 0:
			t.Fatalf("a %q request reported no change", method)
		}
	})
}
