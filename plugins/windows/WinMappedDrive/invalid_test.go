// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: Get and Local are the reads allowed; C: is a local disk and Y: maps to \\srv\old.
func TestInvalidInputs(t *testing.T) {
	cases := []checktest.Case{
		{"letter missing", map[string]string{"path": `\\srv\b`}, "letter is required"},
		{"letter empty", map[string]string{"letter": "", "path": `\\srv\b`}, "letter is required"},
		{"letter spaces", map[string]string{"letter": "  ", "path": `\\srv\b`}, "letter is required"},
		{"letter newline only", map[string]string{"letter": "\n", "path": `\\srv\b`}, "letter is required"},
		{"letter two", map[string]string{"letter": "ZZ", "path": `\\srv\b`}, "the input letter"},
		{"letter digit", map[string]string{"letter": "1", "path": `\\srv\b`}, "the input letter"},
		{"letter with a path", map[string]string{"letter": `Z:\`, "path": `\\srv\b`}, "the input letter"},
		{"letter dash", map[string]string{"letter": "-Z", "path": `\\srv\b`}, "the input letter"},
		{"letter a local disk", map[string]string{"letter": "c", "path": `\\srv\b`}, "the input letter"},
		{"state unknown", map[string]string{"letter": "Z", "path": `\\srv\b`, "state": "mapped"}, "the input state"},
		{"path missing for present", map[string]string{"letter": "Z"}, "path is required"},
		{"path spaces for present", map[string]string{"letter": "Z", "path": "   "}, "path is required"},
		{"path a local folder", map[string]string{"letter": "Z", "path": `C:\data`}, "the input path"},
		{"path relative", map[string]string{"letter": "Z", "path": `srv\b`}, "the input path"},
		{"path server only", map[string]string{"letter": "Z", "path": `\\srv`}, "the input path"},
		{"path forward slashes", map[string]string{"letter": "Z", "path": `//srv/b`}, "the input path"},
		{"path mixed slashes", map[string]string{"letter": "Z", "path": `\\srv/b`}, "the input path"},
		{"path empty name", map[string]string{"letter": "Z", "path": `\\srv\\b`}, "the input path"},
		{"path dot dot", map[string]string{"letter": "Z", "path": `\\srv\b\..\c`}, "the input path"},
		{"path device", map[string]string{"letter": "Z", "path": `\\.\PhysicalDrive0`}, "the input path"},
		{"path long prefix", map[string]string{"letter": "Z", "path": `\\?\UNC\srv\b`}, "the input path"},
		{"path stream", map[string]string{"letter": "Z", "path": `\\srv\b:x`}, "the input path"},
		{"path with a new line", map[string]string{"letter": "Z", "path": "\\\\srv\\b\n\\\\evil\\c"}, "the input path"},
		{"path server dash", map[string]string{"letter": "Z", "path": `\\-srv\b`}, "the input path"},
		{"absent other path", map[string]string{"letter": "Y", "state": "absent", "path": `\\srv\new`}, "the input path"},
		{"username with a new line", map[string]string{"letter": "Z", "path": `\\srv\b`, "username": "a\nb"}, "the input username"},
		{"username dash", map[string]string{"letter": "Z", "path": `\\srv\b`, "username": "-u"}, "the input username"},
		{"username too long", map[string]string{"letter": "Z", "path": `\\srv\b`, "username": strings.Repeat("u", 257)}, "the input username"},
		{"username with absent", map[string]string{"letter": "Y", "state": "absent", "username": "u"}, "username and password"},
		{"password with absent", map[string]string{"letter": "Y", "state": "absent", "password": "p"}, "username and password"},
	}
	for _, p := range checktest.Injections {
		cases = append(cases,
			checktest.Case{Name: "letter " + p, Inputs: map[string]string{"letter": p, "path": `\\srv\b`}, Want: "the input letter"},
			checktest.Case{Name: "path " + p, Inputs: map[string]string{"letter": "Z", "path": p}, Want: "the input path"},
			checktest.Case{Name: "path share " + p, Inputs: map[string]string{"letter": "Z", "path": `\\srv\` + p + `|`}, Want: "the input path"},
			checktest.Case{Name: "state " + p, Inputs: map[string]string{"letter": "Z", "path": `\\srv\b`, "state": p}, Want: "the input state"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := newFake()
		err := run(r, func() (drives, error) { return f, nil })
		return f.calls, err
	})
}

// TestPasswordNeverShown: a bad input fails after the password is masked, and the error does not hold it.
func TestPasswordNeverShown(t *testing.T) {
	setInputs(t, map[string]string{"letter": "ZZ", "path": `\\srv\b`, "password": "pw-secret"})
	var out bytes.Buffer
	task.Out = &out
	err := run(&task.Run{}, func() (drives, error) { return newFake(), nil })
	if err == nil || strings.Contains(err.Error(), "pw-secret") || !strings.HasPrefix(out.String(), "##mz[task.setsecret]pw-secret\n") {
		t.Errorf("err %v log %q", err, out.String())
	}
}

// FuzzInputs: any inputs either fail before a change or succeed; a failed run makes no changing call,
// and no error holds the password.
func FuzzInputs(f *testing.F) {
	f.Add("Z", `\\srv\builds`, "present", `CONTOSO\mz`, "pw", false)
	f.Add("Y", "", "absent", "", "", true)
	f.Add("c", `\\srv\b`, "present", "", "", false)
	f.Add("ZZ", `\\.\x`, "mapped", "-u", "x';Write-Output INJECTED;'", false)
	f.Add("Z:", `\\srv\..\b`, "absent", "a\nb", "$(Write-Output INJECTED)", true)
	f.Fuzz(func(t *testing.T, letter, path, state, user, password string, checkOnly bool) {
		task.Out = io.Discard
		in := map[string]string{"letter": letter, "path": path, "state": state, "username": user, "password": password}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		setInputs(t, in)
		fd := newFake()
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, func() (drives, error) { return fd, nil })
		if err != nil && len(fd.calls) > 0 {
			t.Fatalf("failed with %v after the changing calls %v", err, fd.calls)
		}
		if checkOnly && len(fd.calls) > 0 {
			t.Fatalf("checkOnly made the changing calls %v", fd.calls)
		}
		elsewhere := strings.Contains(letter+path+state+user, password) // the error may quote those inputs
		if err != nil && len(password) > 3 && !elsewhere && strings.Contains(err.Error(), password) {
			t.Fatalf("the error %v holds the password", err)
		}
	})
}
