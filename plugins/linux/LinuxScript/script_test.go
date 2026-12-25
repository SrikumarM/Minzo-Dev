// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// repo makes a working folder with scripts in it, none of them executable, and moves into it.
func repo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"scripts/args.sh":  "#!/bin/sh\nfor a in \"$@\"; do printf '%s|' \"$a\"; done\n",
		"scripts/crlf.sh":  "#!/bin/sh\r\necho crlf\n",
		"scripts/noline":   "echo no shebang; echo \"$0\"\n",
		"scripts/opt.sh":   "#! /bin/sh -e \nfalse\necho not here\n",
		"scripts/bash.sh":  "#!/usr/bin/env bash\necho \"${BASH_VERSION:+bash}\"\n",
		"scripts/where.sh": "#!/bin/sh\npwd\n",
		"scripts/fail.sh":  "#!/bin/sh\necho out\necho oops >&2\nexit 5\n",
		"scripts/make.sh":  "#!/bin/sh\necho x > made\n",
		"scripts/odd.sh":   "#!bin/sh\necho x\n",
		"scripts/empty.sh": "#!\necho x\n",
		"scripts/gone.sh":  "#!/mz/no/such/sh\necho x\n",
		"scripts/a b.sh":   "#!/bin/sh\necho spaced\n",
		"scripts/py":       "print('not python')\n",
		"sub/.keep":        "",
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	return dir
}

func TestArgs(t *testing.T) {
	repo(t)
	_, out, changed, err := try(t, false, "CMD", `scripts/args.sh one 'two words' "$HOME" '*' x;y`)
	if err != nil || !changed || out["stdout"] != "one|two words|$HOME|*|x;y|" || out["rc"] != "0" {
		t.Fatalf("err %v, changed %v, outputs %q", err, changed, out)
	}
}

func TestFreeFormAndSpacedPath(t *testing.T) {
	repo(t)
	_, out, _, err := try(t, false, "FREEFORM", `'scripts/a b.sh'`)
	if err != nil || out["stdout"] != "spaced" {
		t.Fatalf("err %v, outputs %q", err, out)
	}
}

func TestShebang(t *testing.T) {
	dir := repo(t)
	for _, tc := range []struct{ script, want string }{
		{"scripts/crlf.sh", "crlf"},
		{"scripts/noline", "no shebang\n" + filepath.Join(dir, "scripts/noline")},
		{"scripts/bash.sh", "bash"},
	} {
		_, out, _, err := try(t, false, "CMD", tc.script)
		if err != nil || out["stdout"] != tc.want {
			t.Errorf("%s: err %v, outputs %q", tc.script, err, out)
		}
	}
	// The #! line's argument, -e, stops the script at false.
	_, out, _, err := try(t, false, "CMD", "scripts/opt.sh")
	if err == nil || out["rc"] != "1" || out["stdout"] != "" {
		t.Errorf("opt.sh: err %v, outputs %q", err, out)
	}
}

func TestInterpreter(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		body string
		want []string
		bad  string
	}{
		{body: "#!/bin/sh\n", want: []string{"/bin/sh"}},
		{body: "#!/bin/sh", want: []string{"/bin/sh"}},
		{body: "#!  /usr/bin/env  python3 -u \n", want: []string{"/usr/bin/env", "python3 -u"}},
		{body: "#!/bin/sh\t-e\r\n", want: []string{"/bin/sh", "-e"}},
		{body: "echo\n", want: []string{"/bin/sh"}},
		{body: "", want: []string{"/bin/sh"}},
		{body: "#!\n", bad: "names no interpreter"},
		{body: "#!sh\n", bad: "not an absolute path"},
		{body: "#!/bin/sh" + strings.Repeat(" ", maxShebang), bad: "longer than"},
		{body: "#!/bin/s\x00h\n", bad: "NUL"},
	} {
		p := filepath.Join(dir, "s")
		os.WriteFile(p, []byte(tc.body), 0o644)
		got, err := interpreter(p)
		if tc.bad != "" {
			if err == nil || !strings.Contains(err.Error(), tc.bad) {
				t.Errorf("%q: %q, %v, want an error with %q", tc.body, got, err, tc.bad)
			}
		} else if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%q: %q, %v, want %q", tc.body, got, err, tc.want)
		}
	}
}

func TestExecutable(t *testing.T) {
	repo(t)
	_, out, _, err := try(t, false, "CMD", "scripts/py", "EXECUTABLE", "cat")
	if err != nil || out["stdout"] != "print('not python')" {
		t.Fatalf("err %v, outputs %q", err, out)
	}
	_, out, _, err = try(t, false, "CMD", "scripts/odd.sh", "EXECUTABLE", "/bin/sh")
	if err != nil || out["stdout"] != "x" {
		t.Fatalf("executable over a bad #! line: err %v, outputs %q", err, out)
	}
}

// chdir moves where the script runs, not where a relative script path is found.
func TestChdir(t *testing.T) {
	dir := repo(t)
	_, out, _, err := try(t, false, "CMD", "scripts/where.sh", "CHDIR", "sub")
	if err != nil || out["stdout"] != filepath.Join(dir, "sub") {
		t.Fatalf("err %v, outputs %q", err, out)
	}
	abs := filepath.Join(dir, "scripts/where.sh")
	t.Chdir("/")
	_, out, _, err = try(t, false, "CMD", abs, "CHDIR", dir)
	if err != nil || out["stdout"] != dir {
		t.Fatalf("absolute path: err %v, outputs %q", err, out)
	}
}

func TestCreatesTwice(t *testing.T) {
	dir := repo(t)
	for i, want := range []bool{true, false} {
		log, _, changed, err := try(t, false, "CMD", "scripts/make.sh", "CHDIR", "sub", "CREATES", "made")
		if err != nil || changed != want {
			t.Fatalf("run %d: err %v, changed %v\n%s", i+1, err, changed, log)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "sub", "made")); err != nil {
		t.Error("the script did not run in chdir")
	}
}

func TestRemoves(t *testing.T) {
	repo(t)
	_, _, changed, err := try(t, false, "CMD", "scripts/fail.sh", "REMOVES", "nothing*")
	if err != nil || changed {
		t.Fatalf("err %v, changed %v", err, changed)
	}
}

func TestCheckOnly(t *testing.T) {
	dir := repo(t)
	log, out, changed, err := try(t, true, "CMD", "scripts/make.sh", "CHDIR", "sub")
	want := "Would run /bin/sh " + filepath.Join(dir, "scripts/make.sh")
	if err != nil || !changed || !strings.Contains(log, want) || out["rc"] != "0" {
		t.Fatalf("err %v, changed %v, outputs %q\n%s", err, changed, out, log)
	}
	if _, err := os.Stat(filepath.Join(dir, "sub", "made")); err == nil {
		t.Error("checkOnly ran the script")
	}
}

func TestFailure(t *testing.T) {
	repo(t)
	_, out, changed, err := try(t, false, "CMD", "scripts/fail.sh")
	if err == nil || !strings.Contains(err.Error(), "exited with code 5") || !changed {
		t.Fatalf("err %v, changed %v", err, changed)
	}
	if out["rc"] != "5" || out["stdout"] != "out" || out["stderr"] != "oops" {
		t.Errorf("outputs %q", out)
	}
}

func TestMissing(t *testing.T) {
	repo(t)
	for _, tc := range []struct {
		in   []string
		want string
	}{
		{[]string{"CMD", "scripts/nope.sh"}, "input cmd: the script"},
		{[]string{"CMD", "scripts"}, "is not a file"},
		{[]string{"CMD", "scripts/gone.sh"}, "input cmd: the interpreter /mz/no/such/sh is not found"},
		{[]string{"CMD", "scripts/odd.sh"}, "names bin/sh, not an absolute path"},
		{[]string{"CMD", "scripts/empty.sh"}, "names no interpreter"},
		{[]string{"CMD", "scripts/args.sh", "EXECUTABLE", "mz-no-such-sh"}, "input executable: the interpreter mz-no-such-sh is not found on PATH"},
		{[]string{"CMD", "scripts/args.sh", "EXECUTABLE", "/mz/no/sh"}, "input executable"},
	} {
		for _, checkOnly := range []bool{false, true} {
			_, _, changed, err := try(t, checkOnly, append([]string{"EXECUTABLE", ""}, tc.in...)...)
			if err == nil || !strings.Contains(err.Error(), tc.want) || changed {
				t.Errorf("%q checkOnly=%v: err %v, changed %v", tc.in, checkOnly, err, changed)
			}
		}
	}
}
