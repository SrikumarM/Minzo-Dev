// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// Every bad input fails before debconf is changed; the fake records every changing call.
func TestInvalid(t *testing.T) {
	base := map[string]string{"NAME": "mzpkg", "QUESTION": "mzpkg/str", "VTYPE": "string", "VALUE": "bye"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"name missing", w("NAME", ""), "name is required"},
		{"name spaces", w("NAME", "   "), "name is required"},
		{"name only a newline", w("NAME", "\n"), "name is required"},
		{"name upper case", w("NAME", "MzPkg"), "input name"},
		{"name with a slash", w("NAME", "../../etc/passwd"), "input name"},
		{"name with a space", w("NAME", "mz pkg"), "input name"},
		{"name glob", w("NAME", "mz*"), "input name"},
		{"name too long", w("NAME", strings.Repeat("a", 129)), "input name"},
		{"question with a space", w("QUESTION", "mzpkg/a b"), "input question"},
		{"question with a colon", w("QUESTION", "mzpkg/a:b"), "input question"},
		{"question with a tab", w("QUESTION", "mzpkg/a\tb"), "input question"},
		{"question too long", w("QUESTION", strings.Repeat("q", 256)), "input question"},
		{"question starts with a slash", w("QUESTION", "/etc/passwd"), "input question"},
		{"vtype unknown", w("VTYPE", "integer"), "input vtype"},
		{"vtype injection", w("VTYPE", "string;echo INJECTED"), "input vtype"},
		{"vtype without question", w("QUESTION", ""), "input vtype needs the input question"},
		{"value without question", w("QUESTION", "", "VTYPE", ""), "input value needs"},
		{"value without vtype", w("VTYPE", ""), "input value needs the input vtype"},
		{"value with a newline", w("VALUE", "x\nmzpkg mzpkg/other string INJECTED"), "input value"},
		{"value with a carriage return", w("VALUE", "x\rINJECTED"), "input value"},
		{"value with an escape", w("VALUE", "x\x1b[31m"), "input value"},
		{"value too long", w("VALUE", strings.Repeat("v", 70000)), "input value is longer"},
		{"boolean yes", w("VTYPE", "boolean", "VALUE", "yes"), "input value must be true or false"},
		{"boolean empty", w("VTYPE", "boolean", "VALUE", ""), "input value must be true or false"},
		{"boolean number", w("VTYPE", "boolean", "VALUE", "1"), "input value must be true or false"},
		{"seen word", w("VTYPE", "seen", "VALUE", "maybe"), "input value must be true or false"},
		{"password empty", w("VTYPE", "password", "VALUE", ""), "input value is required with vtype password"},
		{"password spaces", w("VTYPE", "password", "VALUE", "   "), "input value is required with vtype password"},
		{"password newline only", w("VTYPE", "password", "VALUE", "\n"), "input value"},
		{"password with a newline", w("VTYPE", "password", "VALUE", "pw\nmzpkg x string y"), "input value holds a line break"},
		{"unseen yes", w("UNSEEN", "yes"), "input unseen"},
		{"unseen without an answer", w("VTYPE", "", "VALUE", "", "UNSEEN", "true"), "input unseen is used only"},
		{"unseen without a question", w("QUESTION", "", "VTYPE", "", "VALUE", "", "UNSEEN", "true"), "input unseen is used only"},
		{"diff number", w("DIFF", "1"), "input diff"},
		{"seen on a missing question", w("QUESTION", "mzpkg/none", "VTYPE", "seen", "VALUE", "true"), "has no question"},
	}
	cases = append(cases, negtest.Inject("NAME", base, "input name")...)
	cases = append(cases, negtest.Inject("QUESTION", base, "input question")...)
	cases = append(cases, negtest.Inject("VTYPE", base, "input vtype")...)
	cases = append(cases, negtest.Inject("NAME", negtest.With(base, "QUESTION", "", "VTYPE", "", "VALUE", ""), "input name")...)
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		s, f := machine(t)
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, s)
			return r.Changed, f.calls, err
		}
	})
}

// A value is data on debconf-set-selections' stdin: shell syntax and quotes in it are kept as they are,
// and only a line break (which would add a second answer) is refused.
func TestValueInjectionIsData(t *testing.T) {
	task.Out = io.Discard
	for _, p := range negtest.Injections {
		t.Run(p[0], func(t *testing.T) {
			if strings.ContainsRune(p[1], 0) {
				return // the environment cannot hold a NUL byte
			}
			setInputs(t, map[string]string{"NAME": "mzpkg", "QUESTION": "mzpkg/str", "VTYPE": "string", "VALUE": p[1]})
			s, f := machine(t)
			err := run(&task.Run{}, s)
			if strings.ContainsAny(p[1], "\n\r") {
				if err == nil || len(f.calls) != 0 {
					t.Errorf("err %v calls %q", err, f.calls)
				}
				return
			}
			if err != nil || len(f.stdins) != 1 || f.stdins[0] != "mzpkg mzpkg/str string "+p[1]+"\n" || f.calls[0] != "debconf-set-selections" {
				t.Errorf("err %v calls %q stdin %q", err, f.calls, f.stdins)
			}
		})
	}
}

// checkOnly itself is validated by task.Main; a bad value must fail there too.
func TestInvalidCheckOnly(t *testing.T) {
	t.Setenv("INPUT_CHECKONLY", "yes")
	if _, _, err := task.Bool("checkOnly"); err == nil || !strings.Contains(err.Error(), "checkOnly") {
		t.Errorf("err %v", err)
	}
}

// FuzzInputs: any inputs either succeed or fail, never panic, never change anything after an error or in
// checkOnly, and never send more than one answer line.
func FuzzInputs(f *testing.F) {
	f.Add("mzpkg", "mzpkg/str", "string", "bye", "false", "false", "false")
	f.Add("mzpkg", "mzpkg/pw", "password", " s3 cret ", "true", "true", "false")
	f.Add("mzpkg", "mzpkg/multi", "multiselect", "c, a", "", "", "true")
	f.Add("mzpkg", "mzpkg/str", "seen", "TRUE", "", "", "")
	f.Add("mzpkg", "", "", "", "", "", "")
	f.Add("-x", "--x", "boolean", "yes", "maybe", "1", "yes")
	f.Add("x;echo INJECTED", "$(echo INJECTED)", "`echo INJECTED`", "x|y", "true", "true", "TRUE")
	f.Add("mzpkg", "mzpkg/str", "string", "x\nmzpkg mzpkg/o string y", "", "", "")
	f.Add("..", "../q", "PASSWORD", "\n", "", "", "")
	dir := f.TempDir()
	f.Fuzz(func(t *testing.T, name, question, vtype, value, unseen, diff, checkOnly string) {
		task.Out = io.Discard
		in := map[string]string{"NAME": name, "QUESTION": question, "VTYPE": vtype, "VALUE": value, "UNSEEN": unseen, "DIFF": diff,
			"CHECKONLY": checkOnly, "MZ_TEMP": dir}
		for k, v := range in {
			if k != "MZ_TEMP" {
				k = "INPUT_" + k
			}
			if err := os.Setenv(k, v); err != nil {
				return // the environment cannot hold a NUL byte, so the agent never passes one
			}
		}
		defer func() {
			for k := range in {
				os.Unsetenv("INPUT_" + k)
			}
		}()
		fk := &fake{root: true, db: map[string]*entry{
			"mzpkg/str":   {owners: []string{"mzpkg"}, vtype: "string", value: "hello", seen: true},
			"mzpkg/multi": {owners: []string{"mzpkg"}, vtype: "multiselect", value: "a, b"},
			"mzpkg/pw":    {owners: []string{"mzpkg"}, vtype: "password", value: "old"},
		}}
		s := &system{isRoot: true, has: fk.has, run: fk.run}
		co, _, err := task.Bool("checkOnly")
		if err != nil {
			return // task.Main fails before run
		}
		err = run(&task.Run{CheckOnly: co}, s)
		if err != nil && len(fk.calls) != 0 {
			t.Fatalf("calls %q after error %v", fk.calls, err)
		}
		if co && len(fk.calls) != 0 {
			t.Fatalf("checkOnly made calls %q", fk.calls)
		}
		for _, in := range fk.stdins {
			if strings.Count(in, "\n") != 1 || !strings.HasSuffix(in, "\n") || strings.ContainsRune(in, '\r') {
				t.Fatalf("stdin %q is not one answer line", in)
			}
		}
	})
}
