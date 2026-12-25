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
		{"version with absent", w("STATE", "absent", "NAMES", "six==1.0"), "only the states present and forcereinstall"},
		{"version with latest", w("STATE", "latest", "NAMES", "six>=1.0"), "only the states present and forcereinstall"},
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
		{"requirements pin with absent", req("six==1.0", "STATE", "absent"), "only the states present and forcereinstall"},
		{"version with two names", w("VERSION", "1.0"), "input version"},
		{"version with requirements", req("six", "VERSION", "1.0"), "input version"},
		{"version with a pinned name", w("NAMES", "six==1.0", "VERSION", "1.0"), "input version"},
		{"version text", w("NAMES", "six", "VERSION", "latest"), "input version"},
		{"version negative", w("NAMES", "six", "VERSION", "-1"), "input version"},
		{"version name part", w("NAMES", "six", "VERSION", ".x"), "input version"},
		{"version compatible one part", w("NAMES", "six", "VERSION", "~=1"), "input version"},
		{"version range", w("NAMES", "six", "VERSION", ">=1,<2"), "input version"},
		{"version input with absent", w("NAMES", "six", "VERSION", "1.0", "STATE", "absent"), "only the states present and forcereinstall"},
		{"version input with latest", w("NAMES", "six", "VERSION", "1.0", "STATE", "latest"), "only the states present and forcereinstall"},
		{"state force reinstall misspelt", w("STATE", "force-reinstall"), "input state"},
		{"virtualenvCommand without virtualenv", w("VIRTUALENV", "", "VIRTUALENVCOMMAND", "virtualenv"), "need the input virtualenv"},
		{"virtualenvPython without virtualenv", w("VIRTUALENV", "", "VIRTUALENVPYTHON", "python3"), "need the input virtualenv"},
		{"virtualenvSitePackages without virtualenv", w("VIRTUALENV", "", "VIRTUALENVSITEPACKAGES", "true"), "need the input virtualenv"},
		{"virtualenvCommand starts with an option", w("VIRTUALENVCOMMAND", "-m venv"), "input virtualenvCommand"},
		{"virtualenvCommand relative program", w("VIRTUALENVCOMMAND", "bin/virtualenv"), "input virtualenvCommand"},
		{"virtualenvCommand double dash", w("VIRTUALENVCOMMAND", "virtualenv --"), "input virtualenvCommand"},
		{"virtualenvCommand shell word", w("VIRTUALENVCOMMAND", "virtualenv x;y"), "input virtualenvCommand"},
		{"virtualenvCommand a quote", w("VIRTUALENVCOMMAND", "virtualenv 'a b'"), "input virtualenvCommand"},
		{"virtualenvCommand two lines", w("VIRTUALENVCOMMAND", "virtualenv\nrm"), "input virtualenvCommand"},
		{"virtualenvPython with a venv command", w("VIRTUALENVCOMMAND", "python3 -m venv", "VIRTUALENVPYTHON", "python3.12"), "input virtualenvPython"},
		{"virtualenvPython with pyvenv", w("VIRTUALENVCOMMAND", "/usr/bin/pyvenv-3.4", "VIRTUALENVPYTHON", "python3.12"), "input virtualenvPython"},
		{"virtualenvPython option", w("VIRTUALENVPYTHON", "-c"), "input virtualenvPython"},
		{"virtualenvPython relative", w("VIRTUALENVPYTHON", "bin/python3"), "input virtualenvPython"},
		{"virtualenvPython with a space", w("VIRTUALENVPYTHON", "python 3"), "input virtualenvPython"},
		{"virtualenvSitePackages yes", w("VIRTUALENVSITEPACKAGES", "yes"), "input virtualenvSitePackages"},
		{"executable with virtualenv", w("EXECUTABLE", "pip3"), "executable and virtualenv"},
		{"executable option", w("VIRTUALENV", "", "EXECUTABLE", "-V"), "input executable"},
		{"executable with a space", w("VIRTUALENV", "", "EXECUTABLE", "pip 3"), "input executable"},
		{"executable relative", w("VIRTUALENV", "", "EXECUTABLE", "bin/pip"), "input executable"},
		{"executable not clean", w("VIRTUALENV", "", "EXECUTABLE", "{dir}/a/../pip"), "input executable"},
		{"extraArgs not an option", w("EXTRAARGS", "six"), "input extraArgs"},
		{"extraArgs double dash", w("EXTRAARGS", "--no-deps -- six"), "input extraArgs"},
		{"extraArgs quote", w("EXTRAARGS", "--index-url 'http://x'"), "input extraArgs"},
		{"extraArgs backslash", w("EXTRAARGS", "--index-url a\\b"), "input extraArgs"},
		{"extraArgs two lines", w("EXTRAARGS", "--no-deps\n--user"), "input extraArgs"},
		{"extraArgs too long", w("EXTRAARGS", "--a "+strings.Repeat("b", 4100)), "input extraArgs"},
		{"editable yes", w("EDITABLE", "yes"), "input editable"},
		{"editable with requirements", req("six", "EDITABLE", "true"), "input editable"},
		{"editable with a name", w("EDITABLE", "true", "NAMES", "six"), "project folder"},
		{"editable relative", w("EDITABLE", "true", "NAMES", "proj"), "project folder"},
		{"editable parent path", w("EDITABLE", "true", "NAMES", "{dir}/a/../proj"), "project folder"},
		{"editable missing folder", w("EDITABLE", "true", "NAMES", "{dir}/nope"), "not a folder"},
		{"editable a file", w("EDITABLE", "true", "NAMES", "{dir}/file"), "not a folder"},
		{"editable not a project", w("EDITABLE", "true", "NAMES", "{dir}/a"), "no pyproject.toml"},
		{"editable listed twice", w("EDITABLE", "true", "NAMES", "{dir}/proj\n{dir}/proj"), "listed twice"},
		{"editable with latest", w("EDITABLE", "true", "NAMES", "{dir}/proj", "STATE", "latest"), "latest"},
		{"editable with version", w("EDITABLE", "true", "NAMES", "{dir}/proj", "VERSION", "1.0"), "input version"},
		{"editable URL", w("EDITABLE", "true", "NAMES", "git+https://example.com/x.git"), "project folder"},
		{"chdir relative", w("CHDIR", "a"), "input chdir"},
		{"chdir parent", w("CHDIR", "{dir}/a/.."), "input chdir"},
		{"chdir missing", w("CHDIR", "{dir}/nope"), "input chdir"},
		{"chdir a file", w("CHDIR", "{dir}/file"), "input chdir"},
		{"umask 999", w("UMASK", "999"), "input umask"},
		{"umask too big", w("UMASK", "01000"), "input umask"},
		{"umask negative", w("UMASK", "-1"), "input umask"},
		{"umask hex", w("UMASK", "0x12"), "input umask"},
		{"umask word", w("UMASK", "u=rwx"), "input umask"},
		{"breakSystemPackages yes", w("BREAKSYSTEMPACKAGES", "yes"), "input breakSystemPackages"},
	}
	cases = append(cases, negtest.Inject("NAMES", base, "input names")...)
	cases = append(cases, negtest.Inject("VERSION", negtest.With(base, "NAMES", "six"), "input version")...)
	cases = append(cases, negtest.Inject("UMASK", base, "input umask")...)
	cases = append(cases, negtest.Inject("CHDIR", base, "input chdir")...)
	cases = append(cases, negtest.Inject("VIRTUALENVCOMMAND", base, "input virtualenvCommand")...)
	cases = append(cases, negtest.Inject("EXECUTABLE", negtest.With(base, "VIRTUALENV", ""), "input executable")...)
	for _, c := range negtest.Inject("EXTRAARGS", base, "input extraArgs") {
		if !strings.HasPrefix(c.In["EXTRAARGS"], "-") { // -x and --x are options, which extraArgs is for
			cases = append(cases, c)
		}
	}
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

// prepareSandbox lays out {dir}: a, a non-empty folder; file, a file; proj, a project folder; req.txt from REQCONTENT.
func prepareSandbox(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "file"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "proj"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "proj", "setup.py"), nil, 0o644); err != nil {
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
	f.Add("six\nidna==3.7", "", "present", "{dir}/venv", "python3", "", "", "", "")
	f.Add("", "six>=1.0\n# c\nidna", "latest", "", "", "", "--index-url https://x.example/simple", "", "")
	f.Add("six", "", "forcereinstall", "{dir}/venv", "", "1.0", "--no-deps", "virtualenv --always-copy", "")
	f.Add("six", "", "present", "", "", "", "", "", "pip3")
	for _, c := range invalidCases() {
		f.Add(c.In["NAMES"], c.In[reqContent], c.In["STATE"], c.In["VIRTUALENV"], c.In["PYTHON"], c.In["VERSION"], c.In["EXTRAARGS"], c.In["VIRTUALENVCOMMAND"], c.In["EXECUTABLE"])
	}
	task.Out = discard{}
	f.Fuzz(func(t *testing.T, names, req, state, venv, python, version, extra, vcmd, exe string) {
		dir := t.TempDir()
		for _, v := range []string{names, state, venv, python, version, extra, vcmd, exe} {
			if strings.ContainsRune(v, 0) {
				return // the environment cannot hold a NUL byte
			}
		}
		for k, v := range map[string]string{"NAMES": names, "STATE": state, "VIRTUALENV": strings.ReplaceAll(venv, "{dir}", dir), "PYTHON": python,
			"VERSION": version, "EXTRAARGS": extra, "VIRTUALENVCOMMAND": vcmd, "EXECUTABLE": exe} {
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
		for _, c := range fk.calls[fk.venvCalls:] {
			i := strings.LastIndex(c, " -- ") // a fuzzed virtualenv path may hold " -- " too
			if i < 0 {
				t.Fatalf("a call without --: %q", c)
			}
			after := c[i+4:]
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
