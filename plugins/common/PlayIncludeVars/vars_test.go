// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

var inputNames = []string{"file", "dir", "depth", "filesMatching", "ignoreFiles", "extensions",
	"ignoreUnknownExtensions", "name", "hashBehaviour", "checkOnly"}

// result is what one run set: job variables, outputs, the log and the error.
type result struct {
	vars, outputs map[string]string
	out           string
	err           error
}

// try runs the task in a new working folder holding files (name -> text) with the inputs given.
func try(t *testing.T, files map[string]string, inputs map[string]string) result {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, files)
	t.Chdir(dir)
	return tryHere(t, inputs)
}

func tryHere(t *testing.T, inputs map[string]string) result {
	t.Helper()
	for _, n := range inputNames {
		t.Setenv("INPUT_"+task.EnvName(n), inputs[n])
	}
	var out bytes.Buffer
	task.Out = &out
	r := &task.Run{CheckOnly: inputs["checkOnly"] == "true"}
	err := run(r)
	if r.Changed {
		t.Fatal("the run reported a change")
	}
	res := result{vars: map[string]string{}, outputs: map[string]string{}, out: out.String(), err: err}
	for _, l := range strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n") {
		h, msg, ok := strings.Cut(strings.TrimPrefix(l, "##mz[task.setvariable variable="), "]")
		if !ok || !strings.HasPrefix(l, "##mz[task.setvariable ") {
			if strings.HasPrefix(l, "##") && !strings.HasPrefix(l, "##mz[task.logissue type=warning]") {
				t.Errorf("unexpected command line %q", l)
			}
			continue
		}
		if name, ok := strings.CutSuffix(h, ";isOutput=true"); ok {
			res.outputs[unescape(name)] = unescape(msg)
		} else {
			res.vars[unescape(h)] = unescape(msg)
		}
	}
	if err != nil && strings.Contains(res.out, "setvariable") {
		t.Errorf("a failed run set a variable:\n%s", res.out)
	}
	return res
}

func unescape(s string) string {
	return strings.NewReplacer("%3B", ";", "%0D", "\r", "%0A", "\n", "%5D", "]", "%25", "%").Replace(s)
}

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// want checks that each key is set, as a job variable and an output, to its value, and nothing else.
func (r result) want(t *testing.T, kv map[string]string) {
	t.Helper()
	if r.err != nil {
		t.Fatalf("run: %v\n%s", r.err, r.out)
	}
	for k, v := range kv {
		if r.vars[k] != v || r.outputs[k] != v {
			t.Errorf("%s: variable %q, output %q, want %q", k, r.vars[k], r.outputs[k], v)
		}
	}
	if len(r.vars) != len(kv) || len(r.outputs) != len(kv)+1 {
		t.Errorf("set %d variables and %d outputs, want %d and %d:\n%s", len(r.vars), len(r.outputs), len(kv), len(kv)+1, r.out)
	}
}

func TestFileYAML(t *testing.T) {
	yml := "# vars\nhost: db.example\nport: 5432\ndebug: false\nratio: 1.50\nnothing:\nlist: [a, 1, true]\n" +
		"nested:\n  b: 2\n  a: <x & y>\nmode: 0755\nanswer: yes\nmotd: |\n  hi\n  there\n"
	for _, checkOnly := range []string{"false", "true"} {
		r := try(t, map[string]string{"vars.yml": yml}, map[string]string{"file": "vars.yml", "checkOnly": checkOnly})
		r.want(t, map[string]string{"host": "db.example", "port": "5432", "debug": "false", "ratio": "1.5",
			"nothing": "", "list": `["a",1,true]`, "nested": `{"a":"<x & y>","b":2}`, "mode": "755", "answer": "yes",
			"motd": "hi\nthere\n"})
		wantFiles, _ := filepath.Abs("vars.yml")
		if got := r.outputs["includedVarFiles"]; got != `["`+strings.ReplaceAll(wantFiles, `\`, `\\`)+`"]` {
			t.Errorf("includedVarFiles = %s, want the absolute path of vars.yml", got)
		}
	}
}

func TestFileJSON(t *testing.T) {
	r := try(t, map[string]string{"v.JSON": "\xef\xbb\xbf{\"a\": 1, \"b\": 1.0, \"c\": 12345678901234567890, \"d\": {\"e\": [null]}, \"f\": \"x;y]z%\"}\n"},
		map[string]string{"file": "v.JSON"})
	r.want(t, map[string]string{"a": "1", "b": "1.0", "c": "12345678901234567890", "d": `{"e":[null]}`, "f": "x;y]z%"})
}

func TestEmptyFiles(t *testing.T) {
	for name, text := range map[string]string{"e.yml": "", "c.yml": "# only a comment\n", "d.yml": "---\n", "e.json": " \n", "m.json": "{}"} {
		r := try(t, map[string]string{name: text}, map[string]string{"file": name})
		r.want(t, map[string]string{})
		if r.outputs["includedVarFiles"] == "[]" {
			t.Errorf("%s: includedVarFiles is empty", name)
		}
	}
}

func TestCRLFAndAbsolutePath(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"w.yaml": "a: 1\r\nb: |\r\n  x\r\n  y\r\n"})
	t.Chdir(t.TempDir())
	r := tryHere(t, map[string]string{"file": filepath.Join(dir, "w.yaml")})
	r.want(t, map[string]string{"a": "1", "b": "x\ny\n"})
}

func TestEscapedValues(t *testing.T) {
	r := try(t, map[string]string{"v.yml": "a: \"two\\nlines; [x]\"\nb: \"##mz[task.complete result=Failed]\"\n"}, map[string]string{"file": "v.yml"})
	r.want(t, map[string]string{"a": "two\nlines; [x]", "b": "##mz[task.complete result=Failed]"})
	if strings.Contains(r.out, "\n##mz[task.complete") {
		t.Error("a value passed for a command")
	}
}

func TestName(t *testing.T) {
	r := try(t, map[string]string{"v.yml": "b: 2\na: x\n"}, map[string]string{"file": "v.yml", "name": "cfg"})
	r.want(t, map[string]string{"cfg": `{"a":"x","b":2}`})
	r = try(t, map[string]string{"v.yml": ""}, map[string]string{"file": "v.yml", "name": "cfg"})
	r.want(t, map[string]string{"cfg": `{}`})
}

func TestDir(t *testing.T) {
	files := map[string]string{
		"10-base.yml":      "a: base\nm: {x: 1, y: 1}\nl: [1]\n",
		"20-over.yaml":     "a: over\nm: {y: 2}\nl: [2]\n",
		"sub/30-sub.json":  `{"s": "sub"}`,
		"sub/deep/40.yml":  "d: deep\n",
		"notes.txt":        "not: read\n",
		"secrets.yml":      "secret: x\n",
		"old.yml.bak":      "bak: x\n",
		"sub/aa/z.yml":     "a: from-aa\n",
		"sub/README":       "x",
		"empty-dir/.keep2": "",
	}
	base := map[string]string{"dir": ".", "ignoreUnknownExtensions": "true"}
	with := func(kv ...string) map[string]string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	all := map[string]string{"m": `{"y":2}`, "l": "[2]", "s": "sub", "d": "deep", "secret": "x"}

	r := try(t, files, with())
	// sub/30-sub.json is read before sub/aa/z.yml and sub/deep: files of a folder come before its subfolders.
	r.want(t, merged(all, "a", "from-aa"))
	if got := r.outputs["includedVarFiles"]; !strings.Contains(got, "10-base.yml") || strings.Index(got, "30-sub.json") > strings.Index(got, "z.yml") {
		t.Errorf("includedVarFiles = %s", got)
	}

	r = try(t, files, with("depth", "1"))
	r.want(t, map[string]string{"a": "over", "m": `{"y":2}`, "l": "[2]", "secret": "x"})

	r = try(t, files, with("depth", "2"))
	r.want(t, map[string]string{"a": "over", "m": `{"y":2}`, "l": "[2]", "secret": "x", "s": "sub"})

	r = try(t, files, with("hashBehaviour", "merge", "depth", "1"))
	r.want(t, map[string]string{"a": "over", "m": `{"x":1,"y":2}`, "l": "[2]", "secret": "x"})

	r = try(t, files, with("ignoreFiles", "secrets.yml\n\\.bak", "depth", "1"))
	r.want(t, map[string]string{"a": "over", "m": `{"y":2}`, "l": "[2]"})

	r = try(t, files, with("filesMatching", "^[0-9]+-", "depth", "1"))
	r.want(t, map[string]string{"a": "over", "m": `{"y":2}`, "l": "[2]"})

	r = try(t, files, with("extensions", ".yml", "depth", "1"))
	r.want(t, map[string]string{"a": "base", "m": `{"x":1,"y":1}`, "l": "[1]", "secret": "x"})

	r = try(t, files, with("extensions", "YML,json", "filesMatching", `^(10|30)`))
	r.want(t, map[string]string{"a": "base", "m": `{"x":1,"y":1}`, "l": "[1]", "s": "sub"})

	// A file with another extension fails the step unless skipped.
	r = try(t, files, with("ignoreUnknownExtensions", "false"))
	if r.err == nil || !strings.Contains(r.err.Error(), "notes.txt") {
		t.Errorf("err = %v, want notes.txt named", r.err)
	}

	// No file left: success with nothing set.
	r = try(t, files, with("filesMatching", "^nothing$"))
	r.want(t, map[string]string{})
}

func merged(m map[string]string, kv ...string) map[string]string {
	out := map[string]string{}
	for k, v := range m {
		out[k] = v
	}
	for i := 0; i < len(kv); i += 2 {
		out[kv[i]] = kv[i+1]
	}
	return out
}

func TestDirLinks(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"real/a.yml": "a: 1\n", "other/b.yml": "b: 2\n"})
	if err := os.Symlink(filepath.Join(dir, "other"), filepath.Join(dir, "real", "linkdir")); err != nil {
		t.Skip("no symlinks here:", err)
	}
	if err := os.Symlink(filepath.Join(dir, "other", "b.yml"), filepath.Join(dir, "real", "c.yml")); err != nil {
		t.Fatal(err)
	}
	os.Symlink(filepath.Join(dir, "missing.yml"), filepath.Join(dir, "real", "dangling.yml"))
	t.Chdir(dir)
	r := tryHere(t, map[string]string{"dir": "real"})
	r.want(t, map[string]string{"a": "1", "b": "2"}) // c.yml is a link to b.yml; linkdir is not followed
}

func TestMergeExisting(t *testing.T) {
	t.Setenv("CFG", `{"keep": 1, "deep": {"x": 1}}`)
	t.Setenv("PLAIN", "not json")
	files := map[string]string{"v.yml": "cfg: {deep: {y: 2}, new: 3}\nplain: {a: 1}\nscalar: 1\n"}
	r := try(t, files, map[string]string{"file": "v.yml", "hashBehaviour": "merge"})
	r.want(t, map[string]string{"cfg": `{"deep":{"x":1,"y":2},"keep":1,"new":3}`, "plain": `{"a":1}`, "scalar": "1"})
	r = try(t, files, map[string]string{"file": "v.yml", "hashBehaviour": "Replace"})
	r.want(t, map[string]string{"cfg": `{"deep":{"y":2},"new":3}`, "plain": `{"a":1}`, "scalar": "1"})
	// With name, the one variable is merged.
	r = try(t, map[string]string{"v.yml": "deep: {z: 3}\n"}, map[string]string{"file": "v.yml", "name": "cfg", "hashBehaviour": "merge"})
	r.want(t, map[string]string{"cfg": `{"deep":{"x":1,"z":3},"keep":1}`})
}

func TestBadFiles(t *testing.T) {
	cases := []struct{ name, text, want string }{
		{"list.yml", "- a\n", "mapping of names"},
		{"scalar.yml", "hello\n", "mapping of names"},
		{"list.json", "[1]", "mapping of names"},
		{"bad.yml", "a: &x 1\n", "anchors"},
		{"two.yml", "a: 1\n---\nb: 2\n", "second document"},
		{"bad.json", "{\"a\": }", "not valid JSON"},
		{"trail.json", "{} {}", "text after the value"},
		{"inf.yml", "a: .inf\n", ".inf and .nan"},
		{"nan.yml", "a: [.nan]\n", ".inf and .nan"},
		{"key.yml", "\"bad key\": 1\n", "not a usable variable name"},
		{"dash.yml", "-x: 1\n", "not a usable variable name"},
		{"predef.yml", "System.AccessToken: x\n", "predefined"},
		{"predef2.yml", "build.buildId: 1\n", "predefined"},
		{"changed.yml", "changed: true\n", "output of this task"},
		{"files.yml", "includedvarfiles: x\n", "output of this task"},
		{"case.yml", "Foo: 1\nfoo: 2\n", "differ only in letter case"},
		{"huge.yml", "a: " + strings.Repeat("x", lineMax) + "\n", "over the"},
		{"escaped.yml", "a: \"" + strings.Repeat(";", lineMax/3+10) + "\"\n", "once escaped"},
	}
	for _, c := range cases {
		r := try(t, map[string]string{c.name: c.text}, map[string]string{"file": c.name})
		if r.err == nil || !strings.Contains(r.err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", c.name, r.err, c.want)
		}
	}
	// System.Debug is the one predefined name a step may set.
	r := try(t, map[string]string{"d.yml": "System.Debug: true\n"}, map[string]string{"file": "d.yml"})
	r.want(t, map[string]string{"System.Debug": "true"})
}

func TestBigOutputsWarn(t *testing.T) {
	var b strings.Builder
	for i := range 5 {
		b.WriteString("k" + string(rune('a'+i)) + ": " + strings.Repeat("x", 20000) + "\n")
	}
	r := try(t, map[string]string{"v.yml": b.String()}, map[string]string{"file": "v.yml"})
	if r.err != nil || !strings.Contains(r.out, "type=warning]These outputs hold about") {
		t.Errorf("err = %v, want a warning about the outputs' size", r.err)
	}
}

// A folder of so many files that their list passes one logging command line still sets its variables.
func TestLongFileList(t *testing.T) {
	files := map[string]string{}
	for i := range 400 {
		files[fmt.Sprintf("%s%03d.yml", strings.Repeat("n", 100), i)] = fmt.Sprintf("k%d: v\n", i)
	}
	r := try(t, files, map[string]string{"dir": "."})
	if _, set := r.outputs["includedVarFiles"]; r.err != nil || set || r.vars["k399"] != "v" ||
		!strings.Contains(r.out, "type=warning]The list of files read is over 32 KiB") {
		t.Errorf("err %v, includedVarFiles set %v, k399 %q", r.err, set, r.vars["k399"])
	}
}
