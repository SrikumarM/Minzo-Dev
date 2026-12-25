// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRunsWithoutAShell(t *testing.T) {
	for _, tc := range []struct{ name, cmd, want string }{
		{"quotes", `echo hello 'big  world' "a\"b"`, `hello big  world a"b`},
		{"semicolon", "echo x;echo INJECTED", "x;echo INJECTED"},
		{"dollar", "echo $(echo INJECTED)", "$(echo INJECTED)"},
		{"backtick", "echo `echo INJECTED`", "`echo INJECTED`"},
		{"pipe and redirect", "echo x | cat > out && echo INJECTED", "x | cat > out && echo INJECTED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			log, out, changed, err := try(t, false, "CMD", tc.cmd)
			if err != nil || !changed {
				t.Fatalf("err %v, changed %v\n%s", err, changed, log)
			}
			if out["stdout"] != tc.want || out["rc"] != "0" {
				t.Errorf("outputs %q, want stdout %q and rc 0", out, tc.want)
			}
			if _, err := os.Stat("out"); err == nil {
				t.Error("a redirect made a file")
			}
		})
	}
}

func TestFreeForm(t *testing.T) {
	_, out, changed, err := try(t, false, "FREEFORM", "echo free")
	if err != nil || !changed || out["stdout"] != "free" {
		t.Fatalf("err %v, changed %v, outputs %q", err, changed, out)
	}
}

func TestArgv(t *testing.T) {
	_, out, _, err := try(t, false, "ARGV", "printf\n%s|\na  b\n\n'q' \"r\"\n$NOT_SET_MZ\n")
	if err != nil || out["stdout"] != `a  b|'q' "r"|$NOT_SET_MZ|` {
		t.Fatalf("err %v, outputs %q", err, out)
	}
}

func TestExpandArgumentVars(t *testing.T) {
	t.Setenv("MZ_T_X", "v 1")
	t.Setenv("HOME", "/home/mz")
	cmd := `printf %s| $MZ_T_X ${MZ_T_X} '$MZ_T_X' $MZ_T_UNSET ~/x a~`
	_, out, _, err := try(t, false, "CMD", cmd)
	if want := "v 1|v 1|v 1|$MZ_T_UNSET|/home/mz/x|a~|"; err != nil || out["stdout"] != want {
		t.Fatalf("err %v, stdout %q, want %q", err, out["stdout"], want)
	}
	_, out, _, err = try(t, false, "CMD", cmd, "EXPANDARGUMENTVARS", "false")
	if want := "$MZ_T_X|${MZ_T_X}|$MZ_T_X|$MZ_T_UNSET|~/x|a~|"; err != nil || out["stdout"] != want {
		t.Fatalf("err %v, stdout %q, want %q", err, out["stdout"], want)
	}
}

func TestExpand(t *testing.T) {
	env := map[string]string{"A": "1", "B_2": "two", "HOME": "/h", "E": ""}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	for in, want := range map[string]string{
		"":          "",
		"$":         "$",
		"$$A":       "$1",
		"$A$B_2":    "1two",
		"${A}x":     "1x",
		"$Ax":       "$Ax",
		"${A":       "${A",
		"${}":       "${}",
		"${1}":      "${1}",
		"$1":        "$1",
		"x$E.y":     "x.y",
		"$Z":        "$Z",
		"~":         "/h",
		"~/a":       "/h/a",
		"~a":        "~a",
		"a/~":       "a/~",
		"${A}${B_2": "1${B_2",
	} {
		if got := expand(in, lookup); got != want {
			t.Errorf("expand(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSplit(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want []string
		bad  bool
	}{
		{in: "", want: nil},
		{in: "echo hi there", want: []string{"echo", "hi", "there"}},
		{in: " a\t b ", want: []string{"a", "b"}},
		{in: `echo 'a b' "c d"`, want: []string{"echo", "a b", "c d"}},
		{in: `a "" b`, want: []string{"a", "", "b"}},
		{in: `a'b'"c"d`, want: []string{"abcd"}},
		{in: `"a\"b\\c\$d\e"`, want: []string{`a"b\c$d\e`}},
		{in: `a\ b \'c`, want: []string{"a b", "'c"}},
		{in: `'open`, bad: true},
		{in: `"open`, bad: true},
		{in: `end\`, bad: true},
	} {
		got, err := split(tc.in)
		if tc.bad != (err != nil) || !tc.bad && !slices.Equal(got, tc.want) {
			t.Errorf("split(%q) = %q, %v, want %q (error %v)", tc.in, got, err, tc.want, tc.bad)
		}
	}
}

// With creates, a second run is no change, as the first made the file.
func TestCreatesTwice(t *testing.T) {
	dir := t.TempDir()
	for i, want := range []bool{true, false} {
		log, out, changed, err := try(t, false, "CMD", "touch made", "CHDIR", dir, "CREATES", "made")
		if err != nil || changed != want || out["rc"] != "0" {
			t.Fatalf("run %d: err %v, changed %v, outputs %q\n%s", i+1, err, changed, out, log)
		}
		if !want && !strings.Contains(log, "Skipped: made exists") {
			t.Errorf("run %d does not say why it skipped:\n%s", i+1, log)
		}
	}
}

func TestRemoves(t *testing.T) {
	dir := t.TempDir()
	_, _, changed, err := try(t, false, "CMD", "rm gone", "CHDIR", dir, "REMOVES", "gone")
	if err != nil || changed {
		t.Fatalf("missing removes path: err %v, changed %v", err, changed)
	}
	os.WriteFile(filepath.Join(dir, "x.tmp"), nil, 0o644)
	_, _, changed, err = try(t, false, "CMD", "rm x.tmp", "CHDIR", dir, "REMOVES", "*.tmp")
	if err != nil || !changed {
		t.Fatalf("present removes path: err %v, changed %v", err, changed)
	}
	if _, err := os.Stat(filepath.Join(dir, "x.tmp")); err == nil {
		t.Error("the command did not run")
	}
}

func TestCheckOnly(t *testing.T) {
	dir := t.TempDir()
	log, out, changed, err := try(t, true, "CMD", "touch made", "CHDIR", dir)
	if err != nil || !changed || !strings.Contains(log, "Would run touch made") || out["rc"] != "0" {
		t.Fatalf("err %v, changed %v, outputs %q\n%s", err, changed, out, log)
	}
	if _, err := os.Stat(filepath.Join(dir, "made")); err == nil {
		t.Error("checkOnly ran the command")
	}
	os.WriteFile(filepath.Join(dir, "made"), nil, 0o644)
	_, _, changed, err = try(t, true, "CMD", "touch other", "CHDIR", dir, "CREATES", "made")
	if err != nil || changed {
		t.Fatalf("checkOnly with a creates that exists: err %v, changed %v", err, changed)
	}
}

func TestFailure(t *testing.T) {
	_, out, changed, err := try(t, false, "ARGV", "sh\n-c\necho out; echo oops >&2; exit 3")
	if err == nil || !strings.Contains(err.Error(), "exited with code 3") || !changed {
		t.Fatalf("err %v, changed %v", err, changed)
	}
	if out["rc"] != "3" || out["stdout"] != "out" || out["stderr"] != "oops" {
		t.Errorf("outputs %q", out)
	}
}

func TestStdin(t *testing.T) {
	for _, tc := range []struct{ add, want string }{{"", "6"}, {"true", "6"}, {"false", "5"}} {
		_, out, _, err := try(t, false, "ARGV", "wc\n-c", "STDIN", "  a\nb\n\n", "STDINADDNEWLINE", tc.add)
		if err != nil || strings.TrimSpace(out["stdout"]) != tc.want {
			t.Errorf("stdinAddNewline %q: err %v, stdout %q, want %s", tc.add, err, out["stdout"], tc.want)
		}
	}
	_, out, _, err := try(t, false, "ARGV", "wc\n-c", "STDIN", "", "STDINADDNEWLINE", "true")
	if err != nil || strings.TrimSpace(out["stdout"]) != "0" {
		t.Errorf("no stdin: err %v, stdout %q", err, out["stdout"])
	}
}

func TestChdirAndRelativeProgram(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "sub"), 0o755)
	os.WriteFile(filepath.Join(dir, "sub", "hi.sh"), []byte("#!/bin/sh\npwd\n"), 0o755)
	t.Chdir(dir)
	_, out, _, err := try(t, false, "CMD", "./hi.sh", "CHDIR", "sub")
	if err != nil || out["stdout"] != filepath.Join(dir, "sub") {
		t.Fatalf("err %v, outputs %q", err, out)
	}
}

func TestMissingProgram(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "plain"), []byte("x"), 0o644)
	for _, tc := range []struct{ cmd, want string }{
		{"mz-no-such-program arg", "the program mz-no-such-program is not found on PATH"},
		{"./nope", "is not found"},
		{"./plain", "is not an executable file"},
		{dir, "is not an executable file"},
	} {
		for _, checkOnly := range []bool{false, true} {
			_, _, changed, err := try(t, checkOnly, "CMD", tc.cmd, "CHDIR", dir)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "input cmd") || changed {
				t.Errorf("%s checkOnly=%v: err %v, changed %v", tc.cmd, checkOnly, err, changed)
			}
		}
	}
	// A gate that skips comes first, as the program may be what the step would install.
	os.WriteFile(filepath.Join(dir, "done"), nil, 0o644)
	if _, _, changed, err := try(t, false, "CMD", "mz-no-such-program", "CHDIR", dir, "CREATES", "done"); err != nil || changed {
		t.Errorf("skipped by creates: err %v, changed %v", err, changed)
	}
}

// stripEmptyEnds false keeps the trailing line breaks in the outputs.
func TestStripEmptyEnds(t *testing.T) {
	log, out, _, err := try(t, false, "ARGV", "printf\na\\n\\n", "STRIPEMPTYENDS", "false")
	if err != nil || out["stdout"] != "a\n\n" || strings.Contains(log, "warning") {
		t.Fatalf("err %v, outputs %q\n%s", err, out, log)
	}
	log, _, _, err = try(t, false, "ARGV", "", "CMD", "true", "STRIPEMPTYENDS", "true")
	if err != nil || strings.Contains(log, "warning") {
		t.Fatalf("err %v\n%s", err, log)
	}
}

func TestLongOutputIsCut(t *testing.T) {
	_, out, _, err := try(t, false, "ARGV", "sh\n-c\nhead -c 40000 /dev/zero | tr '\\0' a")
	if err != nil || len(out["stdout"]) != 16<<10 {
		t.Fatalf("err %v, stdout length %d", err, len(out["stdout"]))
	}
}
