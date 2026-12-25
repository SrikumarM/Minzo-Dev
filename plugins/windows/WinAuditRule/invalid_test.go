// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: Lstat, Resolve and Get are the reads allowed; Set is the changing call, and it may not happen.
func TestInvalidInputs(t *testing.T) {
	dir, file := paths(t)
	tmp := filepath.Dir(dir)
	t.Chdir(tmp)
	sep := string(os.PathSeparator)
	give := func(extra map[string]string) map[string]string {
		in := map[string]string{"path": dir, "user": "builder", "rights": "Read", "auditFlags": "Success"}
		for k, v := range extra {
			in[k] = v
		}
		return in
	}
	cases := []checktest.Case{
		{"path missing", map[string]string{"user": "builder", "rights": "Read", "auditFlags": "Success"}, "path is required"},
		{"path empty", give(map[string]string{"path": ""}), "path is required"},
		{"path spaces", give(map[string]string{"path": "   "}), "path is required"},
		{"path newline only", give(map[string]string{"path": "\n"}), "path is required"},
		{"relative", give(map[string]string{"path": "audit"}), "the input path"},
		{"relative file", give(map[string]string{"path": "app.conf"}), "the input path"},
		{"dot", give(map[string]string{"path": "."}), "the input path"},
		{"dot dot", give(map[string]string{"path": ".."}), "the input path"},
		{"dot dot segment", give(map[string]string{"path": dir + sep + ".." + sep + "audit"}), "the input path"},
		{"drive root", give(map[string]string{"path": filepath.VolumeName(tmp) + sep}), "the input path"},
		{"device path", give(map[string]string{"path": `\\.\PhysicalDrive0`}), "the input path"},
		{"long path prefix", give(map[string]string{"path": `\\?\` + dir}), "the input path"},
		{"device name", give(map[string]string{"path": filepath.Join(tmp, "NUL")}), "the input path"},
		{"data stream", give(map[string]string{"path": file + ":x"}), "the input path"},
		{"path with a new line", give(map[string]string{"path": dir + "\n" + tmp}), "the input path"},
		{"path missing on disk", give(map[string]string{"path": filepath.Join(tmp, "nope")}), "does not exist"},
		{"registry hive root", give(map[string]string{"path": `HKLM:\`}), "hive root"},
		{"registry hive only", give(map[string]string{"path": `HKLM:`}), "the input path"},
		{"registry empty segment", give(map[string]string{"path": `HKLM:\SOFTWARE\\Minzo`}), "the input path"},
		{"registry dot dot", give(map[string]string{"path": `HKLM:\SOFTWARE\..\SYSTEM`}), "the input path"},
		{"registry trailing backslash", give(map[string]string{"path": `HKLM:\SOFTWARE\`}), "the input path"},
		{"registry unknown hive", give(map[string]string{"path": `HKXX:\SOFTWARE`}), "the input path"},
		{"registry missing key", give(map[string]string{"path": `HKLM:\SOFTWARE\Nope`, "rights": "ReadKey"}), "does not exist"},
		{"registry with a file right", give(map[string]string{"path": `HKLM:\SOFTWARE\Minzo`, "rights": "ReadAndExecute"}), "the input rights"},
		{"user missing", give(map[string]string{"user": ""}), "the input user is required"},
		{"user newline only", give(map[string]string{"user": "\n"}), "the input user is required"},
		{"user with a new line", give(map[string]string{"user": "builder\nother"}), "the input user"},
		{"user starts with a dash", give(map[string]string{"user": "-builder"}), "the input user"},
		{"user two backslashes", give(map[string]string{"user": `a\b\c`}), "the input user"},
		{"user empty domain", give(map[string]string{"user": `\builder`}), "the input user"},
		{"user only dots", give(map[string]string{"user": `...`}), "the input user"},
		{"user too long", give(map[string]string{"user": strings.Repeat("u", 257)}), "the input user"},
		{"user unknown", give(map[string]string{"user": "nobody"}), "the input user"},
		{"rights missing", give(map[string]string{"rights": ""}), "the input rights is required"},
		{"rights spaces", give(map[string]string{"rights": "   "}), "the input rights is required"},
		{"rights unknown", give(map[string]string{"rights": "Everything"}), "the input rights"},
		{"rights key right on a folder", give(map[string]string{"rights": "SetValue"}), "the input rights"},
		{"rights number", give(map[string]string{"rights": "123"}), "the input rights"},
		{"rights negative", give(map[string]string{"rights": "-1"}), "the input rights"},
		{"rights hex zero", give(map[string]string{"rights": "0x0"}), "the input rights"},
		{"rights hex too big", give(map[string]string{"rights": "0x100000000"}), "the input rights"},
		{"rights hex bad", give(map[string]string{"rights": "0xzz"}), "the input rights"},
		{"rights tab", give(map[string]string{"rights": "Read\tWrite"}), "the input rights"},
		{"auditFlags missing", give(map[string]string{"auditFlags": ""}), "the input auditFlags is required"},
		{"auditFlags newline only", give(map[string]string{"auditFlags": "\n"}), "the input auditFlags is required"},
		{"auditFlags None", give(map[string]string{"auditFlags": "None"}), "the input auditFlags"},
		{"auditFlags unknown", give(map[string]string{"auditFlags": "Always"}), "the input auditFlags"},
		{"auditFlags bool", give(map[string]string{"auditFlags": "true"}), "the input auditFlags"},
		{"inheritanceFlags unknown", give(map[string]string{"inheritanceFlags": "Both"}), "the input inheritanceFlags"},
		{"inheritanceFlags None with more", give(map[string]string{"inheritanceFlags": "None,ObjectInherit"}), "cannot hold None"},
		{"propagationFlags unknown", give(map[string]string{"propagationFlags": "yes"}), "the input propagationFlags"},
		{"propagationFlags None with more", give(map[string]string{"propagationFlags": "InheritOnly,None"}), "cannot hold None"},
		{"propagation without inheritance", give(map[string]string{"inheritanceFlags": "None", "propagationFlags": "InheritOnly"}), "the input propagationFlags"},
		{"inheritance on a file", give(map[string]string{"path": file, "inheritanceFlags": "ObjectInherit"}), "folders and registry keys only"},
		{"propagation on a file", give(map[string]string{"path": file, "propagationFlags": "NoPropagateInherit"}), "folders and registry keys only"},
		{"state unknown", give(map[string]string{"state": "removed"}), "the input state"},
		{"state bool", give(map[string]string{"state": "true"}), "the input state"},
	}
	for _, inj := range append(checktest.Injections, "x;echo INJECTED", "$(echo INJECTED)", "x`whoami`", `x'y`) {
		cases = append(cases,
			checktest.Case{Name: "rights " + inj, Inputs: give(map[string]string{"rights": inj}), Want: "the input rights"},
			checktest.Case{Name: "auditFlags " + inj, Inputs: give(map[string]string{"auditFlags": inj}), Want: "the input auditFlags"},
			checktest.Case{Name: "inheritanceFlags " + inj, Inputs: give(map[string]string{"inheritanceFlags": inj}), Want: "the input inheritanceFlags"},
			// Refused by the account check, or not found by Resolve: either way the error names the input.
			checktest.Case{Name: "user " + inj, Inputs: give(map[string]string{"user": inj}), Want: "the input user"})
	}
	if os.Symlink(dir, filepath.Join(tmp, "link")) == nil {
		cases = append(cases, checktest.Case{Name: "symbolic link", Inputs: give(map[string]string{"path": filepath.Join(tmp, "link")}), Want: "link or junction"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fakeObjects{lists: map[string]sacl{dir: {}, file: {}, key: {}}}
		err := run(r, f.open)
		return f.calls, err
	})
}

// FuzzInputs: any inputs either fail before a change or succeed; a failed run makes no changing call.
func FuzzInputs(f *testing.F) {
	f.Add("", "builder", "Read", "", "", "Success", "", false)
	f.Add("app.conf", "S-1-1-0", "Modify\nWrite", "None", "None", "Success,Failure", "present", true)
	f.Add(`HKLM:\SOFTWARE\Minzo`, "builder", "ReadKey", "ContainerInherit", "InheritOnly", "Failure", "", false)
	f.Add("", "builder", "", "", "", "", "absent", false)
	f.Add("", "x;echo INJECTED", "$(echo INJECTED)", "Both", "yes", "None", "gone", false)
	f.Add("..", "`whoami`", "0x100000000", "None,ObjectInherit", "InheritOnly,None", "true", "absent", true)
	f.Add(`HKLM:\`, "-x", "0x0", "\n", "\n", "\n", "\n", false)
	f.Fuzz(func(t *testing.T, rel, user, rights, inherit, propagate, auditFlags, state string, checkOnly bool) {
		task.Out = io.Discard
		dir, file := paths(t)
		// Not filepath.Join, which would clean away the .. segments the checks must see.
		path := dir + string(os.PathSeparator) + rel
		if rel != "" && unicode.IsLetter(rune(rel[0])) {
			path = rel
		}
		if rel == "app.conf" {
			path = file
		}
		in := map[string]string{"path": path, "user": user, "rights": rights, "inheritanceFlags": inherit,
			"propagationFlags": propagate, "auditFlags": auditFlags, "state": state}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		setInputs(t, in)
		fo := &fakeObjects{lists: map[string]sacl{dir: {}, file: {}, key: {}}}
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, fo.open)
		if err != nil && len(fo.calls) > 0 {
			t.Fatalf("failed with %v after the changing calls %v", err, fo.calls)
		}
		if checkOnly && len(fo.calls) > 0 {
			t.Fatalf("checkOnly made the calls %v", fo.calls)
		}
	})
}
