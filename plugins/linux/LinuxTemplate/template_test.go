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
	"strconv"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

var inputs = []string{"src", "dest", "variables", "diff", "backup", "force", "follow", "validate", "newlineSequence",
	"blockStartString", "blockEndString", "variableStartString", "variableEndString", "commentStartString",
	"commentEndString", "trimBlocks", "lstripBlocks", "outputEncoding", "mode", "owner", "group", "attributes",
	"seuser", "serole", "setype", "selevel", "unsafeWrites"}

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

func linuxOnly(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux only")
	}
}

// setup makes a working folder holding app.j2 and returns the folder and the inputs for it.
func setup(t *testing.T, tmpl string) (string, map[string]string) {
	t.Helper()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "repo", "app.j2"), tmpl, 0o640)
	t.Chdir(filepath.Join(dir, "repo"))
	return dir, map[string]string{"src": "app.j2", "dest": filepath.Join(dir, "app.conf")}
}

func TestRenderCreatesThenKeeps(t *testing.T) {
	linuxOnly(t)
	t.Setenv("MZ_VAR_BUILD_BUILDNUMBER", "42")
	dir, in := setup(t, "port={{ port }}\n{% for h in hosts %}\nhost={{ h }}\n{% endfor %}\nbuild={{ vars.BUILD_BUILDNUMBER }}\n")
	in["variables"] = "port: 8080\nhosts: [a, b]\n"
	log := twice(t, in)
	want := "port=8080\nhost=a\nhost=b\nbuild=42\n"
	if got := read(t, filepath.Join(dir, "app.conf")); got != want {
		t.Fatalf("content %q, want %q", got, want)
	}
	h := sha1.Sum([]byte(want))
	for _, s := range []string{"checksum;isOutput=true]" + hex.EncodeToString(h[:]), "size;isOutput=true]" + strconv.Itoa(len(want)), "dest;isOutput=true]" + filepath.Join(dir, "app.conf")} {
		if !strings.Contains(log, s) {
			t.Errorf("log lacks %q:\n%s", s, log)
		}
	}
	if strings.Contains(log, "8080") || strings.Contains(log, "backupFile") {
		t.Errorf("the log shows a value or a backup:\n%s", log)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "app.conf")); fi.Mode().Perm() != 0o644 {
		t.Errorf("new file mode %v, want 0644", fi.Mode())
	}
}

func TestJSONVariables(t *testing.T) {
	linuxOnly(t)
	dir, in := setup(t, "{{ a.b | join(',') }} {{ n + 1 }}")
	in["variables"] = `{"a": {"b": ["x", "y"]}, "n": 2}`
	twice(t, in)
	if got := read(t, filepath.Join(dir, "app.conf")); got != "x,y 3" {
		t.Fatalf("content %q", got)
	}
}

func TestSecretVariableLeftOut(t *testing.T) {
	linuxOnly(t)
	t.Setenv("MZ_VAR_TOKEN", "hunter2")
	t.Setenv("MZ_SECRET_TOKEN", "hunter2")
	t.Setenv("MZ_VAR_PLAIN", "ok")
	dir, in := setup(t, "{{ vars.TOKEN is defined }} {{ vars.PLAIN }}\n")
	twice(t, in)
	if got := read(t, filepath.Join(dir, "app.conf")); got != "False ok\n" {
		t.Fatalf("content %q", got)
	}
}

func TestUpdateWithBackupAndDiff(t *testing.T) {
	linuxOnly(t)
	dir, in := setup(t, "a={{ a }}\n")
	dest := filepath.Join(dir, "app.conf")
	write(t, dest, "a=old\n", 0o600)
	in["variables"], in["backup"], in["diff"] = "a: new", "true", "true"
	log := twice(t, in)
	if got := read(t, dest); got != "a=new\n" {
		t.Fatalf("content %q", got)
	}
	if fi, _ := os.Stat(dest); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600 kept", fi.Mode())
	}
	backups, _ := filepath.Glob(dest + ".*~")
	if len(backups) != 1 || read(t, backups[0]) != "a=old\n" {
		t.Fatalf("backups %v", backups)
	}
	if !strings.Contains(log, "backupFile;isOutput=true]"+backups[0]) || !strings.Contains(log, "-a=old") || !strings.Contains(log, "+a=new") {
		t.Errorf("log lacks the backup output or the diff:\n%s", log)
	}
}

func TestForceFalseKeeps(t *testing.T) {
	linuxOnly(t)
	dir, in := setup(t, "new\n")
	dest := filepath.Join(dir, "app.conf")
	write(t, dest, "old\n", 0o644)
	in["force"] = "false"
	r, log, err := try(t, in, false)
	if err != nil || r.Changed || read(t, dest) != "old\n" {
		t.Fatalf("changed %v, err %v, content %q\n%s", r.Changed, err, read(t, dest), log)
	}
	// A missing file is still created.
	os.Remove(dest)
	twice(t, in)
	if read(t, dest) != "new\n" {
		t.Fatal("not created")
	}
}

func TestCheckOnly(t *testing.T) {
	linuxOnly(t)
	dir, in := setup(t, "x\n")
	dest := filepath.Join(dir, "app.conf")
	in["validate"] = "false %s" // not run in checkOnly
	r, log, err := try(t, in, true)
	if err != nil || !r.Changed || !strings.Contains(log, "Would create") {
		t.Fatalf("changed %v, err %v\n%s", r.Changed, err, log)
	}
	if _, err := os.Stat(dest); err == nil {
		t.Fatal("checkOnly created the file")
	}
	write(t, dest, "x\n", 0o644)
	if r, _, err = try(t, in, true); err != nil || r.Changed {
		t.Fatalf("same content: changed %v, err %v", r.Changed, err)
	}
	in["mode"] = "0600"
	if r, _, err = try(t, in, true); err != nil || !r.Changed {
		t.Fatalf("mode differs: changed %v, err %v", r.Changed, err)
	}
	if fi, _ := os.Stat(dest); fi.Mode().Perm() != 0o644 {
		t.Fatal("checkOnly changed the mode")
	}
}

func TestOptions(t *testing.T) {
	linuxOnly(t)
	for _, c := range []struct {
		name, tmpl string
		in         map[string]string
		want       string
	}{
		{"trimBlocks on by default", "{% if true %}\nyes\n{% endif %}\n", nil, "yes\n"},
		{"trimBlocks false", "{% if true %}\nyes\n{% endif %}\n", map[string]string{"trimBlocks": "false"}, "\nyes\n\n"},
		{"lstripBlocks", "  {% if true %}\nyes\n  {% endif %}\n", map[string]string{"lstripBlocks": "true"}, "yes\n"},
		{"no lstripBlocks", "  {% if true %}\nyes\n  {% endif %}\n", nil, "  yes\n  "},
		{"comment kept out", "a{# note #}b\n", nil, "ab\n"},
		{"delimiters", "<% if x %>[[ x ]]<% endif %>(* c *)\n", map[string]string{"variables": "x: 1",
			"blockStartString": "<%", "blockEndString": "%>", "variableStartString": "[[", "variableEndString": "]]",
			"commentStartString": "(*", "commentEndString": "*)"}, "1"}, // trimBlocks drops the line break after the comment
		{"newline CRLF", "a\nb\n", map[string]string{"newlineSequence": `\r\n`}, "a\r\nb\r\n"},
		{"newline CR", "a\nb\n", map[string]string{"newlineSequence": `\r`}, "a\rb\r"},
		{"utf-16", "é\n", map[string]string{"outputEncoding": "utf-16"}, "\xff\xfe\xe9\x00\n\x00"},
		{"utf-16-be", "é\n", map[string]string{"outputEncoding": "UTF-16-BE"}, "\x00\xe9\x00\n"},
		{"utf-16-le", "é", map[string]string{"outputEncoding": "utf-16-le"}, "\xe9\x00"},
		{"utf-8", "é", map[string]string{"outputEncoding": "utf-8"}, "é"},
		{"undefined with default", "{{ nope | default('d') }}", nil, "d"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, in := setup(t, c.tmpl)
			for k, v := range c.in {
				in[k] = v
			}
			twice(t, in)
			if got := read(t, filepath.Join(dir, "app.conf")); got != c.want {
				t.Fatalf("content %q, want %q", got, c.want)
			}
		})
	}
}

func TestModeOwnerPreserve(t *testing.T) {
	linuxOnly(t)
	dir, in := setup(t, "x\n")
	dest := filepath.Join(dir, "app.conf")
	in["mode"] = "preserve"
	twice(t, in)
	if fi, _ := os.Stat(dest); fi.Mode().Perm() != 0o640 {
		t.Fatalf("mode %v, want the template's 0640", fi.Mode())
	}
	in["mode"] = "u+x,o+r"
	twice(t, in)
	if fi, _ := os.Stat(dest); fi.Mode().Perm() != 0o744 {
		t.Fatalf("mode %v, want 0744", fi.Mode())
	}
	in["mode"], in["owner"], in["group"] = "", strconv.Itoa(os.Getuid()), strconv.Itoa(os.Getgid()) // our own ids: no root needed, no change
	if r, _, err := try(t, in, false); err != nil || r.Changed {
		t.Fatalf("own owner: changed %v, err %v", r.Changed, err)
	}
}

func TestValidate(t *testing.T) {
	linuxOnly(t)
	dir, in := setup(t, "new\n")
	dest := filepath.Join(dir, "app.conf")
	write(t, dest, "old\n", 0o644)
	in["validate"], in["mode"] = "false %s", "0600"
	r, _, err := try(t, in, false)
	if err == nil || !strings.Contains(err.Error(), "validate") || r.Changed {
		t.Fatalf("changed %v, err %v", r.Changed, err)
	}
	if fi, _ := os.Stat(dest); read(t, dest) != "old\n" || fi.Mode().Perm() != 0o644 {
		t.Fatal("a refused content changed the file or its mode")
	}
	in["validate"] = "grep -q new %s"
	twice(t, in)
	if read(t, dest) != "new\n" {
		t.Fatal("not written after a passing check")
	}
}

func TestFollow(t *testing.T) {
	linuxOnly(t)
	dir, in := setup(t, "new\n")
	target, link := filepath.Join(dir, "real.conf"), filepath.Join(dir, "app.conf")
	write(t, target, "old\n", 0o644)
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	in["follow"] = "true"
	twice(t, in)
	if fi, _ := os.Lstat(link); fi.Mode()&fs.ModeSymlink == 0 || read(t, target) != "new\n" {
		t.Fatal("follow true did not write through the link")
	}
	write(t, target, "old\n", 0o644)
	in["follow"] = "false"
	twice(t, in)
	if fi, _ := os.Lstat(link); fi.Mode()&fs.ModeSymlink != 0 || read(t, target) != "old\n" || read(t, link) != "new\n" {
		t.Fatal("follow false did not replace the link by the file")
	}
}

func TestTemplateErrors(t *testing.T) {
	linuxOnly(t)
	for _, c := range []struct{ tmpl, variables, want string }{
		{"a\n{{ nope }}\n", "", "line 2"},
		{"{% if x %}", "x: 1", "line 1"},
		{"{{ x | nosuchfilter }}", "x: 1", "nosuchfilter"},
		{"\xff\xfe", "", "not UTF-8"},
	} {
		dir, in := setup(t, c.tmpl)
		in["variables"] = c.variables
		r, _, err := try(t, in, false)
		if err == nil || !strings.Contains(err.Error(), c.want) || r.Changed {
			t.Errorf("%q: changed %v, err %v, want %q", c.tmpl, r.Changed, err, c.want)
		}
		if _, err := os.Stat(filepath.Join(dir, "app.conf")); err == nil {
			t.Errorf("%q: dest written after an error", c.tmpl)
		}
	}
}

// No shell sees a path, so shell syntax in a file name is part of the name.
func TestPlainNames(t *testing.T) {
	linuxOnly(t)
	dir := t.TempDir()
	t.Chdir(dir)
	write(t, filepath.Join(dir, "$(echo INJECTED).j2"), "x\n", 0o644)
	in := map[string]string{"src": "$(echo INJECTED).j2", "dest": "x;echo INJECTED"}
	twice(t, in)
	if read(t, filepath.Join(dir, "x;echo INJECTED")) != "x\n" {
		t.Fatal("not written under its literal name")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Fatalf("entries %v, want only the two files", entries)
	}
}
