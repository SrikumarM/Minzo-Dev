// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// These tests run the real svn on a throwaway file:// repo in t.TempDir(), and skip where svn is missing.

func svnEnv(t *testing.T) {
	for _, p := range []string{"svn", "svnadmin"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skip(p + " is not installed")
		}
	}
	t.Setenv("HOME", t.TempDir()) // svn writes its config folder there
}

func cmd(t *testing.T, dir string, name string, args ...string) string {
	t.Helper()
	c := exec.Command(name, args...)
	c.Dir = dir
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// newRepo makes a repo with trunk/a.txt in revision 1 and a branches folder, and returns its URL and
// a working copy of trunk to commit from.
func newRepo(t *testing.T) (string, string) {
	base := t.TempDir()
	cmd(t, base, "svnadmin", "create", "repo")
	url := "file://" + filepath.Join(base, "repo")
	os.MkdirAll(filepath.Join(base, "import", "trunk"), 0o755)
	os.MkdirAll(filepath.Join(base, "import", "branches"), 0o755)
	os.WriteFile(filepath.Join(base, "import", "trunk", "a.txt"), []byte("one\n"), 0o644)
	cmd(t, base, "svn", "import", "-q", "-m", "init", "import", url)
	cmd(t, base, "svn", "checkout", "-q", url+"/trunk", "work")
	return url, filepath.Join(base, "work")
}

func edit(t *testing.T, work, text string) {
	os.WriteFile(filepath.Join(work, "a.txt"), []byte(text+"\n"), 0o644)
	cmd(t, work, "svn", "commit", "-q", "-m", text)
}

func realRun(t *testing.T, checkOnly bool, in map[string]string) (bool, map[string]string, error) {
	t.Helper()
	for k, v := range in {
		t.Setenv("INPUT_"+k, v)
	}
	var out bytes.Buffer
	task.Out = &out
	defer func() { task.Out = io.Discard }()
	r := &task.Run{CheckOnly: checkOnly}
	err := run(r, newSvn)
	outputs := map[string]string{}
	for _, m := range regexp.MustCompile(`variable=(\w+);isOutput=true\](.*)`).FindAllStringSubmatch(out.String(), -1) {
		outputs[m[1]] = m[2]
	}
	return r.Changed, outputs, err
}

func want(t *testing.T, step string, changed bool, err error, wantChanged bool) {
	t.Helper()
	if err != nil || changed != wantChanged {
		t.Fatalf("%s: changed %v, error %v; want changed %v", step, changed, err, wantChanged)
	}
}

func TestRealSvn(t *testing.T) {
	svnEnv(t)
	url, work := newRepo(t)
	dest := filepath.Join(t.TempDir(), "wc")
	in := map[string]string{"REPO": url + "/trunk", "DEST": dest}

	c, o, err := realRun(t, true, in)
	want(t, "checkOnly checkout", c, err, true)
	if _, err := os.Stat(dest); err == nil || o["after"] != "1" {
		t.Fatalf("checkOnly made dest, or after %q", o["after"])
	}
	c, o, err = realRun(t, false, in)
	want(t, "checkout", c, err, true)
	if o["after"] != "1" {
		t.Fatalf("after %q", o["after"])
	}
	c, _, err = realRun(t, false, in)
	want(t, "checkout again", c, err, false)

	edit(t, work, "two")
	c, o, err = realRun(t, true, in)
	want(t, "checkOnly sees the commit", c, err, true)
	if b, _ := os.ReadFile(filepath.Join(dest, "a.txt")); string(b) != "one\n" || o["after"] != "2" {
		t.Fatalf("checkOnly updated, or after %q", o["after"])
	}
	c, o, err = realRun(t, false, in)
	want(t, "update", c, err, true)
	if b, _ := os.ReadFile(filepath.Join(dest, "a.txt")); string(b) != "two\n" || o["before"] != "1" || o["after"] != "2" {
		t.Fatalf("not updated: %q %v", b, o)
	}
	c, _, err = realRun(t, false, in)
	want(t, "update again", c, err, false)

	cmd(t, work, "svn", "mkdir", "-q", "-m", "elsewhere", url+"/branches/other")
	c, _, err = realRun(t, false, in)
	want(t, "a commit outside trunk", c, err, false)

	in["REVISION"] = "1"
	c, _, err = realRun(t, false, in)
	want(t, "back to revision 1", c, err, true)
	c, _, err = realRun(t, false, in)
	want(t, "revision 1 again", c, err, false)
	in["REVISION"] = ""

	os.WriteFile(filepath.Join(dest, "a.txt"), []byte("local\n"), 0o644)
	if _, _, err = realRun(t, false, in); err == nil || !strings.Contains(err.Error(), "local changes") {
		t.Fatalf("local changes: %v", err)
	}
	in["FORCE"] = "true"
	c, _, err = realRun(t, false, in)
	want(t, "force", c, err, true)
	c, _, err = realRun(t, false, in)
	want(t, "force again", c, err, false)
	in["FORCE"] = ""

	cmd(t, work, "svn", "copy", "-q", "-m", "branch", url+"/trunk", url+"/branches/b")
	in["REPO"] = url + "/branches/b"
	in["SWITCH"] = "false"
	c, _, err = realRun(t, false, in)
	want(t, "switch false", c, err, false)
	in["SWITCH"] = "true"
	c, _, err = realRun(t, false, in)
	want(t, "switch", c, err, true)
	if got := cmd(t, "", "svn", "info", "--show-item", "url", dest); got != url+"/branches/b" {
		t.Fatalf("url %s", got)
	}
	c, _, err = realRun(t, false, in)
	want(t, "switch again", c, err, false)

	exp := filepath.Join(t.TempDir(), "export")
	ein := map[string]string{"REPO": url + "/trunk", "DEST": exp, "EXPORT": "true", "SWITCH": "", "FORCE": ""}
	c, _, err = realRun(t, false, ein)
	want(t, "export", c, err, true)
	if _, err := os.Stat(filepath.Join(exp, ".svn")); err == nil {
		t.Fatal("the export is a working copy")
	}
	c, _, err = realRun(t, false, ein)
	want(t, "export again", c, err, false)

	over := filepath.Join(t.TempDir(), "over")
	os.MkdirAll(over, 0o755)
	os.WriteFile(filepath.Join(over, "a.txt"), []byte("two\n"), 0o644)
	oin := map[string]string{"REPO": url + "/trunk", "DEST": over, "EXPORT": "false"}
	if _, _, err = realRun(t, false, oin); err == nil || !strings.Contains(err.Error(), "inPlace") {
		t.Fatalf("files in the way: %v", err)
	}
	oin["INPLACE"] = "true"
	c, _, err = realRun(t, false, oin)
	want(t, "in place", c, err, true)
	c, _, err = realRun(t, false, oin)
	want(t, "in place again", c, err, false)
}
