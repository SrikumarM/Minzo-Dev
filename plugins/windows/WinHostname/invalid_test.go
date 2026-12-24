// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: a bad name fails before the machine is even read, so the fake records no call at all.
func TestInvalidInputs(t *testing.T) {
	cases := []checktest.Case{
		{"name missing", map[string]string{}, "name is required"},
		{"name empty", map[string]string{"name": ""}, "name is required"},
		{"name spaces", map[string]string{"name": "   "}, "name is required"},
		{"name newline only", map[string]string{"name": "\n"}, "name is required"},
		{"name tabs and newlines", map[string]string{"name": "\t\r\n"}, "name is required"},
		{"name 16 characters", map[string]string{"name": strings.Repeat("a", 16)}, "at most 15"},
		{"name very long", map[string]string{"name": strings.Repeat("a", 30000)}, "the input name"},
		{"name only digits", map[string]string{"name": "12345"}, "only digits"},
		{"name zero", map[string]string{"name": "0"}, "only digits"},
		{"name minus one", map[string]string{"name": "-1"}, "hyphen"},
		{"name leading hyphen", map[string]string{"name": "-build"}, "hyphen"},
		{"name trailing hyphen", map[string]string{"name": "build-"}, "hyphen"},
		{"name only a hyphen", map[string]string{"name": "-"}, "hyphen"},
		{"name double dash option", map[string]string{"name": "--force"}, "hyphen"},
		{"name full DNS name", map[string]string{"name": "build.example.com"}, "without dots"},
		{"name trailing dot", map[string]string{"name": "build."}, "without dots"},
		{"name dot", map[string]string{"name": "."}, "without dots"},
		{"name dot dot", map[string]string{"name": ".."}, "without dots"},
		{"name inner space", map[string]string{"name": "build 01"}, "space"},
		{"name inner newline", map[string]string{"name": "build\n01"}, "control character"},
		{"name inner tab", map[string]string{"name": "build\t01"}, "control character"},
		{"name inner CR", map[string]string{"name": "build\r01"}, "control character"},
		{"name DEL", map[string]string{"name": "build\x7f"}, "control character"},
		{"name underscore", map[string]string{"name": "build_01"}, "the input name"},
		{"name accented letter", map[string]string{"name": "büild"}, "the input name"},
		{"name emoji", map[string]string{"name": "build\U0001F600"}, "the input name"},
		{"name fullwidth letter", map[string]string{"name": "ｂuild"}, "the input name"},
		{"name relative path", map[string]string{"name": `..\..\Windows`}, "the input name"},
		{"name absolute path", map[string]string{"name": `C:\Windows`}, "the input name"},
		{"name UNC", map[string]string{"name": `\\server\share`}, "the input name"},
		{"name root", map[string]string{"name": `\`}, "the input name"},
		{"name slash root", map[string]string{"name": "/"}, "the input name"},
		{"name shell", map[string]string{"name": "x;echo INJECTED"}, "the input name"},
		{"name subshell", map[string]string{"name": "$(echo INJECTED)"}, "the input name"},
		{"name backtick", map[string]string{"name": "x`whoami`"}, "the input name"},
		{"name single quote", map[string]string{"name": "x'y"}, "the input name"},
		{"name double quote", map[string]string{"name": `x"y`}, `cannot hold any of`},
		{"name bar", map[string]string{"name": "x|echo"}, `cannot hold any of`},
		{"name ampersand", map[string]string{"name": "x&echo"}, "the input name"},
		{"name percent variable", map[string]string{"name": "%COMSPEC%"}, "the input name"},
		{"name logging command", map[string]string{"name": "##mz[task.complete result=Succeeded]"}, "the input name"},
	}
	for _, c := range `\/:*?"<>|` {
		cases = append(cases, checktest.Case{Name: "name with " + string(c), Inputs: map[string]string{"name": "a" + string(c) + "b"}, Want: "cannot hold any of"})
	}
	for _, p := range checktest.Injections {
		cases = append(cases, checktest.Case{Name: "name " + p, Inputs: map[string]string{"name": p}, Want: "the input name"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fake{active: "DESKTOP-1", pending: "DESKTOP-1"}
		opened := false
		err := run(r, func() (host, error) { opened = true; return f, nil })
		if opened {
			f.calls = append(f.calls, "opened")
		}
		return f.calls, err
	})
}

// TestInvalidNUL: an environment variable cannot hold a NUL, so the check is called directly.
func TestInvalidNUL(t *testing.T) {
	for _, n := range []string{"build\x00", "\x00", "a\x00b", "a\nb"} {
		if err := validName(n); err == nil || !strings.Contains(err.Error(), "the input name") {
			t.Errorf("validName(%q) = %v", n, err)
		}
	}
}

// TestInvalidCheckOnly: task.Main reads checkOnly before run, and fails on anything but true or false.
func TestInvalidCheckOnly(t *testing.T) {
	task.Out = io.Discard
	for _, v := range []string{"yes", "1", "no", "maybe", "-1"} {
		t.Setenv("INPUT_CHECKONLY", v)
		if _, _, err := task.Bool("checkOnly"); err == nil || !strings.Contains(err.Error(), "checkOnly") {
			t.Errorf("checkOnly %q: %v", v, err)
		}
	}
}

func FuzzInputs(f *testing.F) {
	for _, s := range []string{"MZ-BUILD", "DESKTOP-1", "", " ", "\n", strings.Repeat("a", 16), "123", "-x", "x-", "a.b", "a b",
		"x;echo INJECTED", "$(echo INJECTED)", "x`", `x"`, "x|y", "x&y", "a\x00b", "a\nb", `..\x`, `C:\`, "büild"} {
		f.Add(s, false)
		f.Add(s, true)
	}
	task.Out = io.Discard
	f.Fuzz(func(t *testing.T, name string, checkOnly bool) {
		fk := &fake{active: "DESKTOP-1", pending: "DESKTOP-1"}
		r := &task.Run{CheckOnly: checkOnly}
		err := rename(r, strings.TrimSpace(name), fk.open)
		if err != nil {
			if len(fk.calls) > 0 || r.Changed {
				t.Fatalf("%q: error %v, yet calls %q, changed %v", name, err, fk.calls, r.Changed)
			}
			return
		}
		if validName(strings.TrimSpace(name)) != nil {
			t.Fatalf("%q: accepted an invalid name", name)
		}
		if checkOnly && len(fk.calls) > 0 {
			t.Fatalf("%q: checkOnly made calls %q", name, fk.calls)
		}
		if n := strings.TrimSpace(name); len(n) > maxName || strings.HasPrefix(n, "-") || strings.ContainsAny(n, ". \\/:*?\"<>|;$`'&%\x00\n") {
			t.Fatalf("%q: accepted", name)
		}
	})
}
