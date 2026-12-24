// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

const supported = "C.UTF-8 UTF-8\nde_DE ISO-8859-1\nde_DE.UTF-8 UTF-8\nde_DE@euro ISO-8859-15\nen_US ISO-8859-1\nen_US.UTF-8 UTF-8\n"

// fake is a machine: locale -a lists have, locale-gen rebuilds have from root/etc/locale.gen,
// localedef and localectl change have and lang. Every changing call is recorded.
type fake struct {
	root   string
	tools  []string
	have   []string
	lang   string
	stuck  bool // locales stay whatever locale-gen does, as with locales-all
	calls  []string
	failOn string
}

func (f *fake) sys(admin bool) sys {
	return sys{root: f.root, admin: admin, has: func(n string) bool { return slices.Contains(f.tools, n) }, run: f.run}
}

func (f *fake) run(name string, args ...string) (string, error) {
	call := strings.TrimSpace(name + " " + strings.Join(args, " "))
	if call == f.failOn {
		return "", errors.New(call + ": boom")
	}
	switch {
	case call == "locale -a":
		return strings.Join(append([]string{"C", "POSIX", "C.utf8"}, f.have...), "\n") + "\n", nil
	case call == "localectl status":
		return "   System Locale: LANG=" + f.lang + "\n       VC Keymap: us\n", nil
	}
	f.calls = append(f.calls, call)
	switch {
	case f.stuck:
	case name == "locale-gen":
		data, _ := os.ReadFile(filepath.Join(f.root, "etc", "locale.gen"))
		f.have = nil
		for line := range strings.Lines(string(data)) {
			if l, commented, ok := genEntry(line); ok && !commented {
				f.have = append(f.have, strings.Replace(l, "UTF-8", "utf8", 1))
			}
		}
	case name == "localedef" && args[0] == "--delete-from-archive":
		f.have = slices.DeleteFunc(f.have, func(h string) bool { return h == args[2] })
	case name == "localedef":
		f.have = append(f.have, strings.Replace(args[5], "UTF-8", "utf8", 1))
	case name == "localectl":
		f.lang = strings.TrimPrefix(args[1], "LANG=")
	}
	return "", nil
}

// machine builds a root with the given files ("" content: no file) and returns its fake.
func machine(t *testing.T, files map[string]string, tools ...string) *fake {
	t.Helper()
	return machineAt(t, t.TempDir(), files, tools...)
}

func machineAt(t *testing.T, root string, files map[string]string, tools ...string) *fake {
	t.Helper()
	for p, c := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		dir := filepath.Dir(full)
		if strings.HasSuffix(p, "/") { // a folder only
			dir = full
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(p, "/") {
			continue
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return &fake{root: root, tools: tools}
}

func debianFiles() map[string]string {
	return map[string]string{
		"usr/share/i18n/SUPPORTED": supported,
		"etc/default/":             "",
		"etc/locale.gen":           "# This file lists locales that you wish to have built.\n\n# de_DE@euro ISO-8859-15\n# en_US.UTF-8 UTF-8\n",
	}
}

func read(t *testing.T, f *fake, p string) string {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(f.root, filepath.FromSlash(p)))
	return string(b)
}

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for k, v := range in {
		t.Setenv("INPUT_"+k, v)
	}
}

// twice runs the task, then again on the machine it left, which must then change nothing.
func twice(t *testing.T, f *fake) {
	t.Helper()
	r := &task.Run{}
	if err := run(r, f.sys(true)); err != nil {
		t.Fatal(err)
	}
	if !r.Changed {
		t.Fatalf("first run changed nothing; calls %q", f.calls)
	}
	n := len(f.calls)
	r = &task.Run{}
	if err := run(r, f.sys(true)); err != nil {
		t.Fatal(err)
	}
	if r.Changed || len(f.calls) != n {
		t.Fatalf("second run changed %v, calls %q", r.Changed, f.calls[n:])
	}
}

func TestDebianGenerate(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"NAME": "en_us.utf8"})
	f := machine(t, debianFiles(), "locale", "locale-gen", "localedef")
	twice(t, f)
	if got := read(t, f, "etc/locale.gen"); !strings.Contains(got, "\nen_US.UTF-8 UTF-8\n") || !strings.Contains(got, "# de_DE@euro") {
		t.Errorf("locale.gen:\n%s", got)
	}
	if strings.Join(f.calls, "|") != "locale-gen" || !slices.Contains(f.have, "en_US.utf8") {
		t.Errorf("calls %q have %q", f.calls, f.have)
	}
}

func TestDebianAppendsMissingLine(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"NAME": "de_DE"})
	f := machine(t, debianFiles(), "locale", "locale-gen")
	twice(t, f)
	if got := read(t, f, "etc/locale.gen"); !strings.HasSuffix(got, "\nde_DE ISO-8859-1\n") {
		t.Errorf("locale.gen:\n%s", got)
	}
}

func TestDebianRemove(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"NAME": "en_US.UTF-8", "STATE": "absent"})
	files := debianFiles()
	files["etc/locale.gen"] = "en_US.UTF-8 UTF-8\nde_DE@euro ISO-8859-15\n"
	f := machine(t, files, "locale", "locale-gen")
	f.have = []string{"en_US.utf8", "de_DE@euro"}
	twice(t, f)
	if got := read(t, f, "etc/locale.gen"); got != "# en_US.UTF-8 UTF-8\nde_DE@euro ISO-8859-15\n" {
		t.Errorf("locale.gen:\n%s", got)
	}
	if !slices.Equal(f.have, []string{"de_DE@euro"}) {
		t.Errorf("have %q", f.have)
	}
}

func TestDebianStaleArchive(t *testing.T) {
	task.Out = io.Discard
	// The line is already commented out, but locale-gen has not run since: the locale must still go.
	setInputs(t, map[string]string{"NAME": "en_US.UTF-8", "STATE": "absent"})
	f := machine(t, debianFiles(), "locale", "locale-gen")
	f.have = []string{"en_US.utf8"}
	twice(t, f)
}

func TestDebianPresentButNotEnabled(t *testing.T) {
	task.Out = io.Discard
	// Listed by locale -a but commented out: the next locale-gen would drop it, so the line is enabled.
	setInputs(t, map[string]string{"NAME": "en_US.UTF-8"})
	f := machine(t, debianFiles(), "locale", "locale-gen")
	f.have = []string{"en_US.utf8"}
	twice(t, f)
}

func TestAlreadyPresent(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"NAME": "en_US.UTF-8"})
	files := debianFiles()
	files["etc/locale.gen"] = "en_US.UTF-8 UTF-8\n"
	f := machine(t, files, "locale", "locale-gen")
	f.have = []string{"en_US.utf8"}
	r := &task.Run{}
	if err := run(r, f.sys(false)); err != nil || r.Changed || len(f.calls) != 0 {
		t.Errorf("err %v changed %v calls %q", err, r.Changed, f.calls)
	}
}

func TestAlreadyAbsent(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"NAME": "xx_YY.UTF-8", "STATE": "absent"})
	f := machine(t, debianFiles(), "locale", "locale-gen")
	r := &task.Run{}
	if err := run(r, f.sys(false)); err != nil || r.Changed || len(f.calls) != 0 {
		t.Errorf("err %v changed %v calls %q", err, r.Changed, f.calls)
	}
}

func TestBuiltIn(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"NAME": "C.UTF-8"})
	f := machine(t, nil, "locale") // neither locale-gen nor localedef is needed
	r := &task.Run{}
	if err := run(r, f.sys(false)); err != nil || r.Changed || len(f.calls) != 0 {
		t.Errorf("err %v changed %v calls %q", err, r.Changed, f.calls)
	}
}

func TestLocaledef(t *testing.T) {
	task.Out = io.Discard
	for _, tt := range []struct {
		name, supported, call string
	}{
		{"en_US.UTF-8", supported, "localedef -i en_US -f UTF-8 -- en_US.UTF-8"},
		{"de_DE@euro", supported, "localedef -i de_DE@euro -f ISO-8859-15 -- de_DE@euro"},
		{"fr_FR.UTF-8", "", "localedef -i fr_FR -f UTF-8 -- fr_FR.UTF-8"},       // no SUPPORTED: taken from the name
		{"en_us.utf8", supported, "localedef -i en_US -f UTF-8 -- en_US.UTF-8"}, // written as SUPPORTED lists it
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("INPUT_NAME", tt.name)
			files := map[string]string{}
			if tt.supported != "" {
				files["usr/share/i18n/SUPPORTED"] = tt.supported
			}
			f := machine(t, files, "locale", "localedef")
			twice(t, f)
			if strings.Join(f.calls, "|") != tt.call {
				t.Errorf("calls %q, want %q", f.calls, tt.call)
			}
		})
	}
}

func TestLocaledefRemove(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"NAME": "en_US.UTF-8", "STATE": "absent"})
	f := machine(t, nil, "locale", "localedef")
	f.have = []string{"en_US.utf8"}
	twice(t, f)
	if strings.Join(f.calls, "|") != "localedef --delete-from-archive -- en_US.utf8" {
		t.Errorf("calls %q", f.calls)
	}
}

func TestSetDefaultLocalectl(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"NAME": "en_US.UTF-8", "SETDEFAULT": "true"})
	files := debianFiles()
	files["etc/locale.gen"] = "en_US.UTF-8 UTF-8\n"
	files["run/systemd/system/"] = ""
	f := machine(t, files, "locale", "locale-gen", "localectl")
	f.have, f.lang = []string{"en_US.utf8"}, "C.UTF-8"
	twice(t, f)
	if strings.Join(f.calls, "|") != "localectl set-locale LANG=en_US.UTF-8" {
		t.Errorf("calls %q", f.calls)
	}
}

func TestSetDefaultFile(t *testing.T) {
	task.Out = io.Discard
	for _, tt := range []struct {
		name, file, before, after string
		tools                     []string
	}{
		{"debian new file", "etc/default/locale", "", "LANG=en_US.UTF-8\n", []string{"locale", "locale-gen"}},
		{"debian replaces", "etc/default/locale", "# set by setup\nLANG=C.UTF-8\nLC_TIME=C\n", "# set by setup\nLANG=en_US.UTF-8\nLC_TIME=C\n", []string{"locale", "locale-gen"}},
		{"quoted export", "etc/locale.conf", "export LANG=\"C\"\r\n", "LANG=en_US.UTF-8\r\n", []string{"locale", "locale-gen"}},
		{"red hat new file", "etc/locale.conf", "", "LANG=en_US.UTF-8\n", []string{"locale", "localedef"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			setInputs(t, map[string]string{"NAME": "en_US.UTF-8", "SETDEFAULT": "true"})
			files := debianFiles()
			files["etc/locale.gen"] = "en_US.UTF-8 UTF-8\n"
			files["etc/default/"] = ""
			if tt.before != "" {
				files[tt.file] = tt.before
			}
			f := machine(t, files, tt.tools...)
			f.have = []string{"en_US.utf8"}
			twice(t, f)
			if got := read(t, f, tt.file); got != tt.after {
				t.Errorf("%s: %q, want %q", tt.file, got, tt.after)
			}
		})
	}
}

func TestSetDefaultSameUnderOtherSpelling(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"NAME": "en_US.UTF-8", "SETDEFAULT": "true"})
	files := debianFiles()
	files["etc/locale.gen"] = "en_US.UTF-8 UTF-8\n"
	files["etc/default/locale"] = "LANG='en_us.utf8'\n"
	f := machine(t, files, "locale", "locale-gen")
	f.have = []string{"en_US.utf8"}
	r := &task.Run{}
	if err := run(r, f.sys(false)); err != nil || r.Changed {
		t.Errorf("err %v changed %v", err, r.Changed)
	}
}

func TestCheckOnly(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"NAME": "en_US.UTF-8", "SETDEFAULT": "true"})
	f := machine(t, debianFiles(), "locale", "locale-gen")
	before := read(t, f, "etc/locale.gen")
	r := &task.Run{CheckOnly: true}
	if err := run(r, f.sys(false)); err != nil {
		t.Fatal(err)
	}
	if !r.Changed || len(f.calls) != 0 || read(t, f, "etc/locale.gen") != before || read(t, f, "etc/default/locale") != "" {
		t.Errorf("changed %v calls %q", r.Changed, f.calls)
	}
}

func TestErrors(t *testing.T) {
	task.Out = io.Discard
	for _, tt := range []struct {
		name   string
		in     map[string]string
		tools  []string
		files  map[string]string
		admin  bool
		stuck  bool
		failOn string
		want   string
	}{
		{"no locale tool", map[string]string{"NAME": "en_US.UTF-8"}, nil, debianFiles(), true, false, "", "locale is not on PATH"},
		{"no generator", map[string]string{"NAME": "en_US.UTF-8"}, []string{"locale", "locale-gen"}, nil, true, false, "", "needs locale-gen with /etc/locale.gen"},
		{"not supported on debian", map[string]string{"NAME": "xx_YY.UTF-8"}, []string{"locale", "locale-gen"}, debianFiles(), true, false, "", "not listed in /usr/share/i18n/SUPPORTED"},
		{"not supported for localedef", map[string]string{"NAME": "xx_YY.UTF-8"}, []string{"locale", "localedef"}, map[string]string{"usr/share/i18n/SUPPORTED": supported}, true, false, "", "not listed"},
		{"localedef without a charset", map[string]string{"NAME": "fr_FR"}, []string{"locale", "localedef"}, nil, true, false, "", "needs a charset"},
		{"not root", map[string]string{"NAME": "en_US.UTF-8"}, []string{"locale", "locale-gen"}, debianFiles(), false, false, "", "needs root"},
		{"locales-all keeps it", map[string]string{"NAME": "de_DE@euro", "STATE": "absent"}, []string{"locale", "locale-gen"}, map[string]string{"etc/locale.gen": "de_DE@euro ISO-8859-15\n"}, true, true, "", "still lists de_DE@euro"},
		{"generation does nothing", map[string]string{"NAME": "en_US.UTF-8"}, []string{"locale", "localedef"}, nil, true, true, "", "does not list en_US.UTF-8 after"},
		{"locale -a fails", map[string]string{"NAME": "en_US.UTF-8"}, []string{"locale", "localedef"}, nil, true, false, "locale -a", "boom"},
		{"locale-gen fails", map[string]string{"NAME": "en_US.UTF-8"}, []string{"locale", "locale-gen"}, debianFiles(), true, false, "locale-gen", "boom"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			setInputs(t, tt.in)
			f := machine(t, tt.files, tt.tools...)
			f.stuck, f.failOn = tt.stuck, tt.failOn
			if tt.stuck {
				f.have = []string{"de_DE@euro"}
			}
			err := run(&task.Run{}, f.sys(tt.admin))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err %v, want %q", err, tt.want)
			}
		})
	}
}

func TestNorm(t *testing.T) {
	for in, want := range map[string]string{"en_US.UTF-8": "en_us.utf8", "en_US.utf8": "en_us.utf8", "de_DE@euro": "de_de@euro",
		"de_DE.ISO-8859-15@Euro": "de_de.iso885915@euro", "C": "c"} {
		if got := norm(in); got != want {
			t.Errorf("norm(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSetDefaultTakesListedCase(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"NAME": "en_us.UTF-8", "SETDEFAULT": "true"})
	files := debianFiles()
	files["etc/locale.gen"] = "en_US.UTF-8 UTF-8\n"
	f := machine(t, files, "locale", "locale-gen")
	f.have = []string{"en_US.utf8"}
	twice(t, f)
	if got := read(t, f, "etc/default/locale"); got != "LANG=en_US.utf8\n" {
		t.Errorf("etc/default/locale: %q", got)
	}
	if langValue("de_DE@euro", "de_DE@euro") != "de_DE@euro" || langValue("fr_FR.UTF-8", "") != "fr_FR.UTF-8" {
		t.Error("langValue changed a name it should keep")
	}
}
