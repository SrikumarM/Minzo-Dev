// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

var inputs = []string{"src", "dest", "variables", "diff", "backup", "force", "newlineSequence", "blockStartString",
	"blockEndString", "variableStartString", "variableEndString", "commentStartString", "commentEndString",
	"trimBlocks", "lstripBlocks", "outputEncoding"}

// try runs the task with the inputs and returns the run, the log and the error.
func try(t *testing.T, in map[string]string, checkOnly bool) (*task.Run, string, error) {
	t.Helper()
	var out bytes.Buffer
	task.Out = &out
	for _, k := range inputs {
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

func put(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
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

// setup makes <tmp>/repo (the working folder) holding app.j2, and an empty <tmp>/out.
func setup(t *testing.T, tmpl string) (string, map[string]string) {
	t.Helper()
	tmp := t.TempDir()
	put(t, filepath.Join(tmp, "repo", "app.j2"), tmpl)
	if err := os.Mkdir(filepath.Join(tmp, "out"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join(tmp, "repo"))
	return filepath.Join(tmp, "out", "app.conf"), map[string]string{"src": "app.j2", "dest": filepath.Join(tmp, "out", "app.conf")}
}

func TestCreateThenKeep(t *testing.T) {
	t.Setenv("MZ_VAR_BUILD_BUILDNUMBER", "7")
	t.Setenv("MZ_VAR_TOKEN", "hunter2")
	t.Setenv("MZ_SECRET_TOKEN", "hunter2")
	dest, in := setup(t, "{% for s in sites %}\n{{ s.name }}={{ s.port }}\n{% endfor %}\nbuild={{ vars.BUILD_BUILDNUMBER }} {{ vars.TOKEN | default('none') }}\n")
	in["variables"] = "sites:\n  - {name: web, port: 80}\n  - {name: api, port: 8443}\n"
	in["newlineSequence"] = `\r\n`
	log := twice(t, in)
	want := "web=80\r\napi=8443\r\nbuild=7 none\r\n"
	if got := read(t, dest); got != want {
		t.Fatalf("content %q, want %q", got, want)
	}
	h := sha1.Sum([]byte(want))
	for _, s := range []string{"checksum;isOutput=true]" + hex.EncodeToString(h[:]), "size;isOutput=true]" + strconv.Itoa(len(want)), "dest;isOutput=true]" + dest} {
		if !strings.Contains(log, s) {
			t.Errorf("log lacks %q:\n%s", s, log)
		}
	}
	if strings.Contains(log, "8443") || strings.Contains(log, "hunter2") {
		t.Errorf("the log shows a value:\n%s", log)
	}
}

func TestUpdateWithBackupAndDiff(t *testing.T) {
	dest, in := setup(t, "a={{ a }}\n")
	put(t, dest, "a=old\n")
	in["variables"], in["backup"], in["diff"] = `{"a": "new"}`, "true", "true"
	log := twice(t, in)
	if got := read(t, dest); got != "a=new\n" {
		t.Fatalf("content %q", got)
	}
	backups, _ := filepath.Glob(dest + ".*~")
	if len(backups) != 1 || read(t, backups[0]) != "a=old\n" {
		t.Fatalf("backups %v", backups)
	}
	if !strings.Contains(log, "backupFile;isOutput=true]"+backups[0]) || !strings.Contains(log, "+a=new") {
		t.Errorf("log lacks the backup output or the diff:\n%s", log)
	}
}

func TestReadOnlyFileStaysReadOnly(t *testing.T) {
	dest, in := setup(t, "new\n")
	put(t, dest, "old\n")
	if err := os.Chmod(dest, 0o444); err != nil {
		t.Fatal(err)
	}
	twice(t, in)
	fi, err := os.Stat(dest)
	if err != nil || read(t, dest) != "new\n" || fi.Mode().Perm()&0o200 != 0 {
		t.Fatalf("content %q, mode %v, err %v", read(t, dest), fi.Mode(), err)
	}
}

func TestForceFalseKeeps(t *testing.T) {
	dest, in := setup(t, "new\n")
	put(t, dest, "old\n")
	in["force"] = "false"
	if r, log, err := try(t, in, false); err != nil || r.Changed || read(t, dest) != "old\n" || !strings.Contains(log, "Kept") {
		t.Fatalf("changed %v, err %v\n%s", r.Changed, err, log)
	}
}

func TestCheckOnly(t *testing.T) {
	dest, in := setup(t, "x\n")
	r, log, err := try(t, in, true)
	if err != nil || !r.Changed || !strings.Contains(log, "Would create") {
		t.Fatalf("changed %v, err %v\n%s", r.Changed, err, log)
	}
	if _, err := os.Stat(dest); err == nil {
		t.Fatal("checkOnly created the file")
	}
	put(t, dest, "y\n")
	if r, log, err = try(t, in, true); err != nil || !r.Changed || !strings.Contains(log, "Would update") || read(t, dest) != "y\n" {
		t.Fatalf("changed %v, err %v\n%s", r.Changed, err, log)
	}
}

func TestOptions(t *testing.T) {
	for _, c := range []struct {
		name, tmpl string
		in         map[string]string
		want       string
	}{
		{"trimBlocks on by default", "{% if true %}\nyes\n{% endif %}\n", nil, "yes\n"},
		{"trimBlocks false", "{% if true %}\nyes\n{% endif %}\n", map[string]string{"trimBlocks": "false"}, "\nyes\n\n"},
		{"lstripBlocks", "  {% if true %}\nyes\n  {% endif %}\n", map[string]string{"lstripBlocks": "true"}, "yes\n"},
		{"delimiters", "<% if x %>[[ x ]]<% endif %>(* c *)\n", map[string]string{"variables": "x: 1",
			"blockStartString": "<%", "blockEndString": "%>", "variableStartString": "[[", "variableEndString": "]]",
			"commentStartString": "(*", "commentEndString": "*)"}, "1"}, // trimBlocks drops the line break after the comment
		{"newline CR", "a\nb\n", map[string]string{"newlineSequence": `\r`}, "a\rb\r"},
		{"newline from CRLF template", "a\r\nb\r\n", nil, "a\nb\n"},
		{"utf-16", "é\n", map[string]string{"outputEncoding": "utf-16"}, "\xff\xfe\xe9\x00\n\x00"},
		{"utf-16-be", "é", map[string]string{"outputEncoding": "utf-16-be"}, "\x00\xe9"},
		{"utf-16-le", "é", map[string]string{"outputEncoding": "utf-16-le"}, "\xe9\x00"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dest, in := setup(t, c.tmpl)
			for k, v := range c.in {
				in[k] = v
			}
			twice(t, in)
			if got := read(t, dest); got != c.want {
				t.Fatalf("content %q, want %q", got, c.want)
			}
		})
	}
}

func TestRelativeDestAndPlainNames(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	put(t, filepath.Join(dir, "$(Write-Output INJECTED).j2"), "x\n")
	twice(t, map[string]string{"src": "$(Write-Output INJECTED).j2", "dest": "x;echo INJECTED"})
	if read(t, filepath.Join(dir, "x;echo INJECTED")) != "x\n" {
		t.Fatal("not written under its literal name in the working folder")
	}
}

func TestTemplateErrors(t *testing.T) {
	for _, c := range []struct{ tmpl, want string }{
		{"a\n{{ nope }}\n", "line 2"}, {"{% for %}", "line 1"}, {"\xff", "not UTF-8"},
	} {
		dest, in := setup(t, c.tmpl)
		r, _, err := try(t, in, false)
		if err == nil || !strings.Contains(err.Error(), c.want) || r.Changed {
			t.Errorf("%q: changed %v, err %v, want %q", c.tmpl, r.Changed, err, c.want)
		}
		if _, err := os.Stat(dest); err == nil {
			t.Errorf("%q: dest written after an error", c.tmpl)
		}
	}
}

func TestAccessDeniedNeedsAdmin(t *testing.T) {
	dest, in := setup(t, "x\n")
	writeText = func(p string, _ []byte) error { return &fs.PathError{Op: "open", Path: p, Err: fs.ErrPermission} }
	t.Cleanup(func() { writeText = textfile.Write })
	r, _, err := try(t, in, false)
	if err == nil || !strings.Contains(err.Error(), "needs an agent running as administrator") || !r.Changed {
		t.Fatalf("changed %v, err %v", r.Changed, err)
	}
	if _, err := os.Stat(dest); err == nil {
		t.Fatal("dest written")
	}
}
