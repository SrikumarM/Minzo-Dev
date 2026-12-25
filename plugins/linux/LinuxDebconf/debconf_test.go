// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// entry is one question of the fake debconf database.
type entry struct {
	owners []string
	vtype  string
	value  string
	seen   bool
}

// fake is a debconf database that answers as the real tools do (captured on Debian trixie). It records each
// debconf-set-selections call and its stdin.
type fake struct {
	root    bool
	db      map[string]*entry
	missing []string // programs that are not on PATH
	calls   []string // changing calls
	stdins  []string
	ran     []string // every program run
	setFail *result  // what debconf-set-selections returns when set
	showErr *result
	commErr *result
}

func (f *fake) has(name string) bool { return !slices.Contains(f.missing, name) }

func (f *fake) run(stdin, name string, args ...string) (result, error) {
	f.ran = append(f.ran, name)
	switch name {
	case "debconf-show":
		if f.showErr != nil {
			return *f.showErr, nil
		}
		if len(args) != 2 || args[0] != "--" {
			return result{code: 2, errOut: "bad args"}, nil
		}
		var b strings.Builder
		qs := make([]string, 0, len(f.db))
		for q := range f.db {
			qs = append(qs, q)
		}
		sort.Strings(qs)
		for _, q := range qs {
			e := f.db[q]
			if !slices.Contains(e.owners, args[1]) {
				continue
			}
			v := e.value
			if e.vtype == "password" {
				if !f.root {
					continue // passwords.dat cannot be read, so the question is not listed
				}
				v = "(password omitted)"
			}
			mark := "  "
			if e.seen {
				mark = "* "
			}
			if v == "" {
				fmt.Fprintf(&b, "%s%s:\n", mark, q)
			} else {
				fmt.Fprintf(&b, "%s%s: %s\n", mark, q, v)
			}
		}
		return result{out: b.String()}, nil
	case "debconf-communicate":
		if f.commErr != nil {
			return *f.commErr, nil
		}
		q, ok := strings.CutPrefix(strings.TrimSuffix(stdin, "\n"), "GET ")
		e := f.db[q]
		if !ok || e == nil || e.vtype == "password" && !f.root {
			return result{out: "10 " + q + " doesn't exist\n", code: 10}, nil
		}
		return result{out: "0 " + e.value + "\n"}, nil
	case "debconf-set-selections":
		f.calls = append(f.calls, strings.TrimSpace(name+" "+strings.Join(args, " ")))
		f.stdins = append(f.stdins, stdin)
		if f.setFail != nil {
			return *f.setFail, nil
		}
		line := strings.TrimSuffix(stdin, "\n")
		owner, rest, _ := strings.Cut(line, " ")
		q, rest, _ := strings.Cut(rest, " ")
		typ, v, _ := strings.Cut(rest, " ")
		e := f.db[q]
		if typ == "seen" {
			if e == nil {
				return result{errOut: "error: Cannot find a question for " + q + "\n", code: 1}, nil
			}
			e.seen = v == "true"
			return result{}, nil
		}
		if e == nil {
			e = &entry{vtype: typ}
			f.db[q] = e
		}
		if !slices.Contains(e.owners, owner) {
			e.owners = append(e.owners, owner)
		}
		e.value, e.seen = v, !slices.Contains(args, "-u")
		return result{}, nil
	}
	return result{}, fmt.Errorf("exec: %q: executable file not found in $PATH", name)
}

// machine is a fake root machine where mzpkg has a string, a boolean, a multiselect, a select and a password.
func machine(t *testing.T) (*system, *fake) {
	t.Helper()
	t.Setenv("MZ_TEMP", t.TempDir())
	f := &fake{root: true, db: map[string]*entry{
		"mzpkg/str":   {owners: []string{"mzpkg"}, vtype: "string", value: "hello world", seen: true},
		"mzpkg/flag":  {owners: []string{"mzpkg"}, vtype: "boolean", value: "false"},
		"mzpkg/multi": {owners: []string{"mzpkg"}, vtype: "multiselect", value: "a, b, c", seen: true},
		"mzpkg/pick":  {owners: []string{"mzpkg"}, vtype: "select", value: "one", seen: true},
		"mzpkg/pw":    {owners: []string{"mzpkg"}, vtype: "password", value: " old secret ", seen: true},
		"other/q":     {owners: []string{"other"}, vtype: "string", value: "x"},
	}}
	return &system{isRoot: true, has: f.has, run: f.run}, f
}

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for k, v := range in {
		t.Setenv("INPUT_"+k, v)
	}
}

func TestRun(t *testing.T) {
	task.Out = io.Discard
	q := func(question, vtype, value string, kv ...string) map[string]string {
		m := map[string]string{"QUESTION": question, "VTYPE": vtype, "VALUE": value}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	tests := []struct {
		name      string
		in        map[string]string
		checkOnly bool
		calls     string
		stdin     string
		changed   bool
	}{
		{"string kept", q("mzpkg/str", "string", "hello world"), false, "", "", false},
		{"string changed", q("mzpkg/str", "string", "bye"), false, "debconf-set-selections", "mzpkg mzpkg/str string bye\n", true},
		{"new question", q("mzpkg/new", "string", "v 1"), false, "debconf-set-selections", "mzpkg mzpkg/new string v 1\n", true},
		{"new empty answer", q("mzpkg/empty", "string", ""), false, "debconf-set-selections", "mzpkg mzpkg/empty string \n", true},
		{"emptied answer", q("mzpkg/str", "string", ""), false, "debconf-set-selections", "mzpkg mzpkg/str string \n", true},
		{"other owner's question gets this owner", q("other/q", "string", "x"), false, "debconf-set-selections", "mzpkg other/q string x\n", true},
		{"boolean kept, any case", q("mzpkg/flag", "boolean", "FALSE"), false, "", "", false},
		{"boolean changed", q("mzpkg/flag", "boolean", "True"), false, "debconf-set-selections", "mzpkg mzpkg/flag boolean true\n", true},
		{"multiselect kept in another order", q("mzpkg/multi", "multiselect", "c,b , a"), false, "", "", false},
		{"multiselect changed", q("mzpkg/multi", "multiselect", "b,a"), false, "debconf-set-selections", "mzpkg mzpkg/multi multiselect b, a\n", true},
		{"multiselect emptied", q("mzpkg/multi", "multiselect", ""), false, "debconf-set-selections", "mzpkg mzpkg/multi multiselect \n", true},
		{"select kept", q("mzpkg/pick", "select", "one"), false, "", "", false},
		{"select changed", q("mzpkg/pick", "select", "two"), false, "debconf-set-selections", "mzpkg mzpkg/pick select two\n", true},
		{"seen set", q("mzpkg/flag", "seen", "true"), false, "debconf-set-selections", "mzpkg mzpkg/flag seen true\n", true},
		{"seen kept", q("mzpkg/str", "seen", "true"), false, "", "", false},
		{"seen cleared", q("mzpkg/str", "seen", "false"), false, "debconf-set-selections", "mzpkg mzpkg/str seen false\n", true},
		{"password kept, spaces count", q("mzpkg/pw", "password", " old secret "), false, "", "", false},
		{"password trimmed differs", q("mzpkg/pw", "password", "old secret"), false, "debconf-set-selections", "mzpkg mzpkg/pw password old secret\n", true},
		{"password new question", q("mzpkg/pw2", "password", "n3w"), false, "debconf-set-selections", "mzpkg mzpkg/pw2 password n3w\n", true},
		{"unseen", q("mzpkg/str", "string", "bye", "UNSEEN", "true"), false, "debconf-set-selections -u", "mzpkg mzpkg/str string bye\n", true},
		{"note type", q("mzpkg/n", "note", "read me"), false, "debconf-set-selections", "mzpkg mzpkg/n note read me\n", true},
		{"shell text is only data", q("mzpkg/str", "string", "x;echo INJECTED $(id) `id` | & ' \""), false,
			"debconf-set-selections", "mzpkg mzpkg/str string x;echo INJECTED $(id) `id` | & ' \"\n", true},
		{"diff", q("mzpkg/str", "string", "bye", "DIFF", "true"), false, "debconf-set-selections", "mzpkg mzpkg/str string bye\n", true},
		{"checkOnly change", q("mzpkg/str", "string", "bye"), true, "", "", true},
		{"checkOnly password change", q("mzpkg/pw", "password", "other"), true, "", "", true},
		{"checkOnly kept", q("mzpkg/str", "string", "hello world"), true, "", "", false},
		{"read one question", q("mzpkg/str", "", ""), false, "", "", false},
		{"read the package", q("", "", ""), false, "", "", false},
		{"read a missing package", q("", "", "", "NAME", "nopkg"), false, "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("INPUT_NAME", "mzpkg")
			setInputs(t, tt.in)
			s, f := machine(t)
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, s); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != tt.changed || strings.Join(f.stdins, "") != tt.stdin {
				t.Errorf("calls %q stdin %q changed %v, want %q %q %v", got, f.stdins, r.Changed, tt.calls, tt.stdin, tt.changed)
			}
			// The second identical run changes nothing.
			f.calls, f.stdins = nil, nil
			r = &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, s); err != nil {
				t.Fatal(err)
			}
			if !tt.checkOnly && (r.Changed || len(f.calls) != 0) {
				t.Errorf("second run: calls %q changed %v, want none", f.calls, r.Changed)
			}
		})
	}
}

// capture runs the task with its log in a buffer.
func capture(t *testing.T, r *task.Run, s *system) (string, error) {
	t.Helper()
	var b bytes.Buffer
	task.Out = &b
	defer func() { task.Out = io.Discard }()
	err := run(r, s)
	return b.String(), err
}

func TestOutputs(t *testing.T) {
	t.Setenv("INPUT_NAME", "mzpkg")
	t.Setenv("INPUT_QUESTION", "mzpkg/str")
	t.Setenv("INPUT_VTYPE", "string")
	t.Setenv("INPUT_VALUE", "bye")
	s, _ := machine(t)
	out, err := capture(t, &task.Run{}, s)
	if err != nil {
		t.Fatal(err)
	}
	// value and json hold the answers as they are after the change.
	if !strings.Contains(out, "variable=value;isOutput=true]bye\n") {
		t.Errorf("no value output:\n%s", out)
	}
	var file string
	for l := range strings.Lines(out) {
		if v, ok := strings.CutPrefix(l, "##mz[task.setvariable variable=resultFile;isOutput=true]"); ok {
			file = strings.TrimSpace(v)
		}
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("resultFile %q: %v\n%s", file, err, out)
	}
	var got map[string]string
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got["mzpkg/str"] != "bye" || got["mzpkg/pw"] != "(password omitted)" || got["mzpkg/multi"] != "a, b, c" || len(got) != 5 {
		t.Errorf("json %v", got)
	}
	// checkOnly reports the answer as it is now.
	t.Setenv("INPUT_VALUE", "again")
	out, err = capture(t, &task.Run{CheckOnly: true}, s)
	if err != nil || !strings.Contains(out, "variable=value;isOutput=true]bye\n") || !strings.Contains(out, "Would set mzpkg/str") {
		t.Errorf("err %v\n%s", err, out)
	}
}

// The password never reaches the log, the outputs, an error or a command line; only the setsecret line holds it.
func TestSecretNeverShown(t *testing.T) {
	const secret = "Pa55 w0rd-zz9"
	for _, tc := range []struct {
		name      string
		checkOnly bool
		root      bool
		fail      bool
		question  string
	}{
		{"set", false, true, false, "mzpkg/pw"},
		{"new", false, true, false, "mzpkg/pwnew"},
		{"checkOnly", true, true, false, "mzpkg/pw"},
		{"not root checkOnly", true, false, false, "mzpkg/pw"},
		{"not root", false, false, false, "mzpkg/pw"},
		{"tool fails and echoes it", false, true, true, "mzpkg/pw"},
		{"kept", false, true, false, "mzpkg/same"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setInputs(t, map[string]string{"NAME": "mzpkg", "QUESTION": tc.question, "VTYPE": "password", "VALUE": secret, "DIFF": "true"})
			s, f := machine(t)
			f.db["mzpkg/same"] = &entry{owners: []string{"mzpkg"}, vtype: "password", value: secret, seen: true}
			s.isRoot, f.root = tc.root, tc.root
			if tc.fail {
				f.setFail = &result{code: 1, errOut: "error: cannot store mzpkg mzpkg/pw password " + secret + "\n"}
			}
			out, err := capture(t, &task.Run{CheckOnly: tc.checkOnly}, s)
			if err != nil && strings.Contains(err.Error(), secret) {
				t.Errorf("the error shows the secret: %v", err)
			}
			if wantErr := tc.fail || !tc.root && !tc.checkOnly; (err != nil) != wantErr {
				t.Errorf("err %v, want an error %v", err, wantErr)
			}
			lines := strings.Split(out, "\n")
			if !strings.HasPrefix(lines[0], "##mz[task.setsecret]") {
				t.Errorf("the first line is %q, not the setsecret command", lines[0])
			}
			for _, l := range lines[1:] {
				if strings.Contains(l, secret) || strings.Contains(l, task.Escape(secret)) {
					t.Errorf("a log line shows the secret: %q", l)
				}
			}
			for _, c := range f.calls {
				if strings.Contains(c, secret) {
					t.Errorf("the command line holds the secret: %q", c)
				}
			}
		})
	}
}

func TestDiffLog(t *testing.T) {
	setInputs(t, map[string]string{"NAME": "mzpkg", "QUESTION": "mzpkg/str", "VTYPE": "string", "VALUE": "bye", "DIFF": "true"})
	s, _ := machine(t)
	out, err := capture(t, &task.Run{CheckOnly: true}, s)
	if err != nil || !strings.Contains(out, "-mzpkg/str: hello world\n") || !strings.Contains(out, "+mzpkg/str: bye\n") {
		t.Errorf("err %v\n%s", err, out)
	}
	t.Setenv("INPUT_VTYPE", "password")
	out, err = capture(t, &task.Run{CheckOnly: true}, s)
	if err != nil || !strings.Contains(out, "+mzpkg/str: (new password, not shown)") || strings.Contains(out, "+mzpkg/str: bye") {
		t.Errorf("err %v\n%s", err, out)
	}
	t.Setenv("INPUT_DIFF", "false")
	out, _ = capture(t, &task.Run{CheckOnly: true}, s)
	if strings.Contains(out, "+++") {
		t.Errorf("diff false still logs a diff:\n%s", out)
	}
}

func TestNotRoot(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"NAME": "mzpkg", "QUESTION": "mzpkg/str", "VTYPE": "string", "VALUE": "bye"})
	s, f := machine(t)
	s.isRoot, f.root = false, false
	r := &task.Run{}
	err := run(r, s)
	// The root check runs before r.Change: nothing changed, so changed stays false.
	if err == nil || !strings.Contains(err.Error(), "needs root: run the agent as root") || len(f.calls) != 0 || r.Changed {
		t.Errorf("err %v calls %q changed %v", err, f.calls, r.Changed)
	}
	// checkOnly only reads, so it works without root.
	r = &task.Run{CheckOnly: true}
	if err := run(r, s); err != nil || !r.Changed || len(f.calls) != 0 {
		t.Errorf("checkOnly: err %v changed %v calls %q", err, r.Changed, f.calls)
	}
	// Without root a password cannot be read, so it is not even tried.
	t.Setenv("INPUT_VTYPE", "password")
	f.ran = nil
	r = &task.Run{CheckOnly: true}
	if err := run(r, s); err != nil || !r.Changed || slices.Contains(f.ran, "debconf-communicate") {
		t.Errorf("password: err %v changed %v ran %q", err, r.Changed, f.ran)
	}
}

func TestErrors(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name  string
		in    map[string]string
		setup func(f *fake)
		want  string
	}{
		{"no debconf-show", map[string]string{}, func(f *fake) { f.missing = []string{"debconf-show"} }, "debconf-show is not on PATH"},
		{"no debconf-set-selections", map[string]string{"QUESTION": "mzpkg/str", "VTYPE": "string", "VALUE": "x"},
			func(f *fake) { f.missing = []string{"debconf-set-selections"} }, "debconf-set-selections is not on PATH"},
		{"no debconf-communicate", map[string]string{"QUESTION": "mzpkg/pw", "VTYPE": "password", "VALUE": "x"},
			func(f *fake) { f.missing = []string{"debconf-communicate"} }, "debconf-communicate is not on PATH"},
		{"seen on a missing question", map[string]string{"QUESTION": "mzpkg/none", "VTYPE": "seen", "VALUE": "true"}, nil, "has no question mzpkg/none"},
		{"debconf-show fails", map[string]string{}, func(f *fake) { f.showErr = &result{code: 1, errOut: "config.dat is locked by another process"} }, "locked"},
		{"debconf-communicate fails", map[string]string{"QUESTION": "mzpkg/pw", "VTYPE": "password", "VALUE": "x"},
			func(f *fake) { f.commErr = &result{code: 1, out: "20 x", errOut: "noise\nconfig.dat is locked"} }, "could not read mzpkg/pw: it exited with code 1: config.dat is locked"},
		{"debconf-communicate odd answer", map[string]string{"QUESTION": "mzpkg/pw", "VTYPE": "password", "VALUE": "x"},
			func(f *fake) { f.commErr = &result{out: "1 secret"} }, "not understood"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("INPUT_NAME", "mzpkg")
			setInputs(t, tt.in)
			s, f := machine(t)
			if tt.setup != nil {
				tt.setup(f)
			}
			err := run(&task.Run{}, s)
			if err == nil || !strings.Contains(err.Error(), tt.want) || len(f.calls) != 0 {
				t.Errorf("err %v calls %q, want an error with %q and no calls", err, f.calls, tt.want)
			}
			if err != nil && strings.Contains(err.Error(), "secret") {
				t.Errorf("the error shows the tool's output: %v", err)
			}
		})
	}
	// A failed set is an error after the change was started: changed stays true.
	setInputs(t, map[string]string{"NAME": "mzpkg", "QUESTION": "mzpkg/str", "VTYPE": "string", "VALUE": "x"})
	s, f := machine(t)
	f.setFail = &result{code: 1, errOut: "error: boom"}
	r := &task.Run{}
	if err := run(r, s); err == nil || !strings.Contains(err.Error(), "exited with code 1: error: boom") || !r.Changed {
		t.Errorf("err %v changed %v", err, r.Changed)
	}
}

func TestParseShow(t *testing.T) {
	// Captured from debconf-show tzdata and a preseeded package on Debian trixie.
	got := parseShow("* tzdata/Areas: Etc\n  tzdata/Zones/Africa:\n* mzpkg/pw: (password omitted)\n  mzpkg/b: true\n" +
		"* mzpkg/m: a, b, c\n* mzpkg/t: \ttab: x\nnoise line\n")
	want := map[string]answer{
		"tzdata/Areas": {"Etc", true}, "tzdata/Zones/Africa": {"", false}, "mzpkg/pw": {"(password omitted)", true},
		"mzpkg/b": {"true", false}, "mzpkg/m": {"a, b, c", true}, "mzpkg/t": {"\ttab: x", true},
	}
	if len(got) != len(want) {
		t.Errorf("got %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %+v, want %+v", k, got[k], v)
		}
	}
}
