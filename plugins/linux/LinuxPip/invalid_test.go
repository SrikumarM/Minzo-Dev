// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// reqContent is a test-only input: prepare writes it to {dir}/req.txt, <NUL> as a NUL byte.
const reqContent = "REQCONTENT"

func invalidCases() []negtest.Case {
	base := map[string]string{"NAMES": "six\nidna", "STATE": "present", "VIRTUALENV": "{dir}/venv", "PYTHON": "python3"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	req := func(content string, kv ...string) map[string]string {
		return negtest.With(base, append([]string{"NAMES", "", "REQUIREMENTS", "{dir}/req.txt", reqContent, content}, kv...)...)
	}
	cases := []negtest.Case{
		{"names and requirements missing", w("NAMES", ""), "names or requirements is required"},
		{"names spaces", w("NAMES", "   "), "names or requirements is required"},
		{"names only new lines", w("NAMES", "\n\r\n"), "names or requirements is required"},
		{"names only commas", w("NAMES", " , ,"), "names or requirements is required"},
		{"names and requirements both", w("REQUIREMENTS", "{dir}/req.txt"), "cannot both be set"},
		{"names URL", w("NAMES", "https://example.com/six-1.0-py3-none-any.whl"), "input names"},
		{"names VCS URL", w("NAMES", "git+https://example.com/six.git"), "input names"},
		{"names direct reference", w("NAMES", "six @ https://example.com/six.whl"), "input names"},
		{"names relative path", w("NAMES", "./six"), "input names"},
		{"names absolute path", w("NAMES", "/tmp/six"), "input names"},
		{"names parent path", w("NAMES", "../six"), "input names"},
		{"names wheel file", w("NAMES", "six-1.0.whl"), "input names"},
		{"names source archive", w("NAMES", "six-1.0.tar.gz"), "input names"},
		{"names zip upper case", w("NAMES", "SIX.ZIP"), "input names"},
		{"requirements archive", req("vendor.whl"), "line 1"},
		{"names option -r", w("NAMES", "-r"), "input names"},
		{"names option index", w("NAMES", "--index-url=http://example.com"), "input names"},
		{"names option editable", w("NAMES", "-e ."), "input names"},
		{"names extras", w("NAMES", "six[extra]"), "input names"},
		{"names marker", w("NAMES", "six; python_version<'3'"), "input names"},
		{"names range split by comma", w("NAMES", "six>=1,<2"), "input names"},
		{"names not equal", w("NAMES", "six!=1.0"), "input names"},
		{"names arbitrary equal", w("NAMES", "six===1.0"), "input names"},
		{"names greater", w("NAMES", "six>1.0"), "input names"},
		{"names empty version", w("NAMES", "six=="), "input names"},
		{"names text version", w("NAMES", "six==latest"), "input names"},
		{"names pre-release", w("NAMES", "six==1.0rc1"), "input names"},
		{"names wildcard", w("NAMES", "six==1.*"), "input names"},
		{"names compatible one part", w("NAMES", "six~=1"), "~= needs a version"},
		{"names ends with a dot", w("NAMES", "six."), "input names"},
		{"names starts with a dot", w("NAMES", ".six"), "input names"},
		{"names glob", w("NAMES", "si*"), "input names"},
		{"names too long", w("NAMES", strings.Repeat("a", 101)), "input names"},
		{"names version too long", w("NAMES", "six==1"+strings.Repeat(".1", 10)), "input names"},
		{"names second bad", w("NAMES", "six\n-rfoo"), "input names"},
		{"names unicode", w("NAMES", "s\u0131x"), "input names"},
		{"names listed twice", w("NAMES", "Zope_Interface\nzope.interface"), "listed twice"},
		{"state unknown", w("STATE", "installed"), "input state"},
		{"state injection", w("STATE", "present;echo INJECTED"), "input state"},
		{"state number", w("STATE", "1"), "input state"},
		{"version with absent", w("STATE", "absent", "NAMES", "six==1.0"), "only the state present"},
		{"version with latest", w("STATE", "latest", "NAMES", "six>=1.0"), "only the state present"},
		{"virtualenv relative", w("VIRTUALENV", "venv"), "input virtualenv"},
		{"virtualenv dot", w("VIRTUALENV", "."), "input virtualenv"},
		{"virtualenv parent", w("VIRTUALENV", "{dir}/a/../venv"), "input virtualenv"},
		{"virtualenv trailing slash", w("VIRTUALENV", "{dir}/venv/"), "input virtualenv"},
		{"virtualenv root", w("VIRTUALENV", "/"), "input virtualenv"},
		{"virtualenv root of the sandbox drive", w("VIRTUALENV", filepath.VolumeName(os.TempDir())+string(filepath.Separator)), "input virtualenv"},
		{"virtualenv with a shell character", w("VIRTUALENV", "{dir}/v;echo INJECTED"), "input virtualenv"},
		{"virtualenv with a dollar", w("VIRTUALENV", "{dir}/$(echo INJECTED)"), "input virtualenv"},
		{"virtualenv a file", w("VIRTUALENV", "{dir}/file"), "is a file"},
		{"virtualenv a folder that is not one", w("VIRTUALENV", "{dir}/a"), "not a virtualenv"},
		{"python option", w("PYTHON", "-c"), "input python"},
		{"python long option", w("PYTHON", "--version"), "input python"},
		{"python with a space", w("PYTHON", "python 3"), "input python"},
		{"python relative path", w("PYTHON", "bin/python3"), "input python"},
		{"python parent path", w("PYTHON", "../python3"), "input python"},
		{"python not clean", w("PYTHON", "{dir}/a/../python3"), "input python"},
		{"python with a shell character", w("PYTHON", "{dir}/py|x"), "input python"},
		{"requirements relative", req("six", "REQUIREMENTS", "req.txt"), "input requirements"},
		{"requirements parent", req("six", "REQUIREMENTS", "{dir}/a/../req.txt"), "input requirements"},
		{"requirements root", req("six", "REQUIREMENTS", "/"), "input requirements"},
		{"requirements missing file", req("six", "REQUIREMENTS", "{dir}/nope.txt"), "input requirements"},
		{"requirements a folder", req("six", "REQUIREMENTS", "{dir}/a"), "not a regular file"},
		{"requirements empty", req(""), "lists no package"},
		{"requirements only comments", req("# nothing\n\n   # here\n"), "lists no package"},
		{"requirements binary", req("six<NUL>"), "not a text file"},
		{"requirements nested file", req("six\n-r other.txt"), "line 2"},
		{"requirements constraints", req("-c constraints.txt"), "line 1"},
		{"requirements editable", req("-e git+https://example.com/x.git"), "line 1"},
		{"requirements index", req("--index-url http://example.com/simple\nsix"), "line 1"},
		{"requirements extra index", req("six\n--extra-index-url=http://example.com"), "line 2"},
		{"requirements URL", req("https://example.com/six.whl"), "line 1"},
		{"requirements local path", req("./vendor/six"), "line 1"},
		{"requirements hash option", req("six==1.16.0 --hash=sha256:00"), "line 1"},
		{"requirements marker", req("six; sys_platform == 'linux'"), "line 1"},
		{"requirements injection", req("six;echo INJECTED"), "line 1"},
		{"requirements backtick", req("`echo INJECTED`"), "line 1"},
		{"requirements twice", req("six\nSIX==1.0"), "listed twice"},
		{"requirements pin with absent", req("six==1.0", "STATE", "absent"), "only the state present"},
	}
	cases = append(cases, negtest.Inject("NAMES", base, "input names")...)
	for _, c := range negtest.Inject("PYTHON", base, "input python") {
		if strings.Contains(c.Name, "newline") { // a new line is a control character, said as such
			c.Want = "python must be one line"
		}
		cases = append(cases, c)
	}
	for _, c := range negtest.Inject("VIRTUALENV", base, "input virtualenv") {
		if strings.Contains(c.Name, "newline") {
			c.Want = "virtualenv must be one line"
		}
		cases = append(cases, c)
	}
	return cases
}

// Every bad input fails before pip, python or venv change anything; pip list is the only call allowed.
func TestInvalid(t *testing.T) {
	negtest.Run(t, invalidCases(), func(t *testing.T, dir string) (string, negtest.Try) {
		prepareSandbox(t, dir)
		f := &fake{installed: map[string]string{"six": "1.0"}, outdated: map[string]string{"six": "2.0"}}
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, f.run, yes)
			return r.Changed, f.calls, err
		}
	})
}

// prepareSandbox lays out {dir}: a, a non-empty folder; file, a file; req.txt from REQCONTENT.
func prepareSandbox(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "file"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if c, ok := os.LookupEnv("INPUT_" + reqContent); ok {
		c = strings.ReplaceAll(c, "<NUL>", "\x00")
		if err := os.WriteFile(filepath.Join(dir, "req.txt"), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// FuzzInputs: any inputs either succeed or fail, never panic, and never change anything after an error.
// A pip call that does run gets only checked names after --.
func FuzzInputs(f *testing.F) {
	f.Add("six\nidna==3.7", "", "present", "{dir}/venv", "python3")
	f.Add("", "six>=1.0\n# c\nidna", "latest", "", "")
	for _, c := range invalidCases() {
		f.Add(c.In["NAMES"], c.In[reqContent], c.In["STATE"], c.In["VIRTUALENV"], c.In["PYTHON"])
	}
	task.Out = discard{}
	f.Fuzz(func(t *testing.T, names, req, state, venv, python string) {
		dir := t.TempDir()
		for _, v := range []string{names, state, venv, python} {
			if strings.ContainsRune(v, 0) {
				return // the environment cannot hold a NUL byte
			}
		}
		for k, v := range map[string]string{"NAMES": names, "STATE": state, "VIRTUALENV": strings.ReplaceAll(venv, "{dir}", dir), "PYTHON": python} {
			t.Setenv("INPUT_"+k, v)
		}
		t.Setenv("INPUT_REQUIREMENTS", "")
		if req != "" {
			p := filepath.Join(dir, "req.txt")
			if err := os.WriteFile(p, []byte(req), 0o644); err != nil {
				t.Fatal(err)
			}
			t.Setenv("INPUT_REQUIREMENTS", p)
		}
		fk := &fake{installed: map[string]string{"six": "1.0"}, outdated: map[string]string{"six": "2.0"}, dry: true}
		r := &task.Run{CheckOnly: len(names)%2 == 1}
		err := run(r, fk.run, yes)
		if err != nil && (len(fk.calls) > 0 || r.Changed) {
			t.Fatalf("error %v after the changes %q", err, fk.calls)
		}
		for _, c := range fk.calls {
			_, after, ok := strings.Cut(c, " -- ")
			if !ok {
				t.Fatalf("a call without --: %q", c)
			}
			if strings.Contains(c, " venv -- ") {
				continue
			}
			for _, a := range strings.Fields(after) {
				if !specRe.MatchString(a) || strings.HasPrefix(a, "-") {
					t.Fatalf("pip got %q in %q", a, c)
				}
			}
		}
	})
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }
