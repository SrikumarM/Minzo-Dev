// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestShellText(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MZ_T_X", "from env")
	script := "echo \"$MZ_T_X\" | tr a-z A-Z\ncd sub 2>/dev/null || echo no sub >&2\necho $(( 2 + 3 )) > n.txt\ncat n.txt"
	log, out, changed, err := try(t, false, "CMD", script, "CHDIR", dir)
	if err != nil || !changed {
		t.Fatalf("err %v, changed %v\n%s", err, changed, log)
	}
	if out["stdout"] != "FROM ENV\n5" || out["stderr"] != "no sub" || out["rc"] != "0" {
		t.Errorf("outputs %q", out)
	}
	if !strings.Contains(log, "Changing: run /bin/sh -c echo \"$MZ_T_X\" | tr a-z A-Z ...") {
		t.Errorf("the log does not name the run:\n%s", log)
	}
}

func TestFreeForm(t *testing.T) {
	_, out, _, err := try(t, false, "FREEFORM", "echo a; echo b")
	if err != nil || out["stdout"] != "a\nb" {
		t.Fatalf("err %v, outputs %q", err, out)
	}
}

// Commands that start with - or + are run, not taken as options of the shell.
func TestLeadingDash(t *testing.T) {
	for _, shell := range []string{"", "/bin/bash", "bash"} {
		_, out, _, err := try(t, false, "CMD", "-x 2>/dev/null; echo ran $?", "EXECUTABLE", shell)
		if err != nil || out["stdout"] != "ran 127" {
			t.Errorf("executable %q: err %v, outputs %q", shell, err, out)
		}
		_, out, _, err = try(t, false, "CMD", "+e 2>/dev/null; echo ran", "EXECUTABLE", shell)
		if err != nil || out["stdout"] != "ran" {
			t.Errorf("executable %q, +e: err %v, outputs %q", shell, err, out)
		}
	}
}

func TestExecutable(t *testing.T) {
	if _, err := os.Stat("/bin/bash"); err != nil {
		t.Skip("no bash")
	}
	_, out, _, err := try(t, false, "CMD", `echo "${BASH_VERSION:+bash}"`, "EXECUTABLE", "/bin/bash")
	if err != nil || out["stdout"] != "bash" {
		t.Fatalf("err %v, outputs %q", err, out)
	}
}

func TestCreatesTwice(t *testing.T) {
	dir := t.TempDir()
	for i, want := range []bool{true, false} {
		log, out, changed, err := try(t, false, "CMD", "echo x > made", "CHDIR", dir, "CREATES", "made")
		if err != nil || changed != want || out["rc"] != "0" {
			t.Fatalf("run %d: err %v, changed %v, outputs %q\n%s", i+1, err, changed, out, log)
		}
	}
}

func TestRemoves(t *testing.T) {
	dir := t.TempDir()
	_, _, changed, err := try(t, false, "CMD", "exit 9", "CHDIR", dir, "REMOVES", "*.tmp")
	if err != nil || changed {
		t.Fatalf("missing removes path: err %v, changed %v", err, changed)
	}
	os.WriteFile(filepath.Join(dir, "a.tmp"), nil, 0o644)
	_, _, changed, err = try(t, false, "CMD", "rm *.tmp", "CHDIR", dir, "REMOVES", "*.tmp")
	if err != nil || !changed {
		t.Fatalf("present removes path: err %v, changed %v", err, changed)
	}
}

func TestCheckOnly(t *testing.T) {
	dir := t.TempDir()
	log, out, changed, err := try(t, true, "CMD", "touch made", "CHDIR", dir)
	if err != nil || !changed || !strings.Contains(log, "Would run /bin/sh -c touch made") || out["rc"] != "0" {
		t.Fatalf("err %v, changed %v, outputs %q\n%s", err, changed, out, log)
	}
	if _, err := os.Stat(filepath.Join(dir, "made")); err == nil {
		t.Error("checkOnly ran the shell")
	}
	_, _, changed, err = try(t, true, "CMD", "touch made", "CHDIR", dir, "REMOVES", "made")
	if err != nil || changed {
		t.Fatalf("checkOnly with a removes that is missing: err %v, changed %v", err, changed)
	}
}

func TestFailure(t *testing.T) {
	_, out, changed, err := try(t, false, "CMD", "echo out; echo oops >&2; exit 4")
	if err == nil || !strings.Contains(err.Error(), "exited with code 4") || !changed {
		t.Fatalf("err %v, changed %v", err, changed)
	}
	if out["rc"] != "4" || out["stdout"] != "out" || out["stderr"] != "oops" {
		t.Errorf("outputs %q", out)
	}
}

func TestStdin(t *testing.T) {
	for _, tc := range []struct{ add, want string }{{"", "6"}, {"true", "6"}, {"false", "5"}} {
		_, out, _, err := try(t, false, "CMD", "wc -c", "STDIN", "  a\nb\n\n", "STDINADDNEWLINE", tc.add)
		if err != nil || strings.TrimSpace(out["stdout"]) != tc.want {
			t.Errorf("stdinAddNewline %q: err %v, stdout %q, want %s", tc.add, err, out["stdout"], tc.want)
		}
	}
}

func TestMissingShell(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "plain"), []byte("x"), 0o644)
	for _, tc := range []struct{ shell, want string }{
		{"mz-no-such-shell", "the shell mz-no-such-shell is not found on PATH"},
		{dir + "/nope", "is not found"},
		{dir + "/plain", "is not an executable file"},
		{dir, "is not an executable file"},
	} {
		for _, checkOnly := range []bool{false, true} {
			_, _, changed, err := try(t, checkOnly, "CMD", "true", "EXECUTABLE", tc.shell)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "input executable") || changed {
				t.Errorf("%s checkOnly=%v: err %v, changed %v", tc.shell, checkOnly, err, changed)
			}
		}
	}
}
