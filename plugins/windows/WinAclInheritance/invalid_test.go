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

// TestInvalidInputs: SetDACL is the only changing call, and none may happen. The work folder holds app,
// so a relative path or a .. segment that got through would show there.
func TestInvalidInputs(t *testing.T) {
	dir, _ := folder(t, security{})
	tmp := filepath.Dir(dir)
	t.Chdir(tmp)
	sep := string(os.PathSeparator)
	link := filepath.Join(tmp, "link")
	hasLink := os.Symlink(dir, link) == nil
	give := func(extra map[string]string) map[string]string {
		in := map[string]string{"path": dir, "state": "absent", "reorganize": "true"}
		for k, v := range extra {
			in[k] = v
		}
		return in
	}
	cases := []checktest.Case{
		{"path missing", map[string]string{"state": "absent"}, "path is required"},
		{"path empty", give(map[string]string{"path": ""}), "path is required"},
		{"path spaces", give(map[string]string{"path": "   "}), "path is required"},
		{"path newline only", give(map[string]string{"path": "\n"}), "path is required"},
		{"relative", give(map[string]string{"path": "app"}), "the input path"},
		{"dot", give(map[string]string{"path": "."}), "the input path"},
		{"dot dot", give(map[string]string{"path": ".."}), "the input path"},
		{"dot dot segment", give(map[string]string{"path": dir + sep + ".." + sep + "app"}), "the input path"},
		{"drive root", give(map[string]string{"path": filepath.VolumeName(tmp) + sep}), "the input path"},
		{"device path", give(map[string]string{"path": `\\.\PhysicalDrive0`}), "the input path"},
		{"long path prefix", give(map[string]string{"path": `\\?\` + dir}), "the input path"},
		{"device name", give(map[string]string{"path": filepath.Join(tmp, "CON.txt")}), "the input path"},
		{"data stream", give(map[string]string{"path": dir + ":x"}), "the input path"},
		{"registry key", give(map[string]string{"path": `HKLM:\SOFTWARE\x`}), "the input path"},
		{"path with a new line", give(map[string]string{"path": dir + "\n" + tmp}), "the input path"},
		{"path injection", give(map[string]string{"path": dir + "|whoami"}), "the input path"},
		{"path missing on disk", give(map[string]string{"path": filepath.Join(tmp, "nope")}), "does not exist"},
		{"state unknown", give(map[string]string{"state": "disabled"}), "the input state"},
		{"state injection", give(map[string]string{"state": "absent;echo INJECTED"}), "the input state"},
		{"state dash", give(map[string]string{"state": "-absent"}), "the input state"},
		{"reorganize yes", give(map[string]string{"reorganize": "yes"}), "the input reorganize"},
		{"reorganize number", give(map[string]string{"reorganize": "1"}), "the input reorganize"},
		{"reorganize subshell", give(map[string]string{"reorganize": "$(echo INJECTED)"}), "the input reorganize"},
	}
	if hasLink {
		cases = append(cases, checktest.Case{Name: "symbolic link", Inputs: give(map[string]string{"path": link}), Want: "link or junction"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fakeObjects{sec: map[string]security{dir: {Entries: parentEntries}, link: {Entries: parentEntries}}}
		err := run(r, f)
		return f.calls, err
	})
}

// FuzzInputs: any inputs either fail before a change or succeed; a failed run makes no changing call, a
// check-only run makes none and agrees with a real run, and a second real run changes nothing.
func FuzzInputs(f *testing.F) {
	f.Add("", "absent", "true", false)
	f.Add("", "present", "false", true)
	f.Add("..", "gone", "yes", false)
	f.Add("app\\..\\..", "absent;echo INJECTED", "$(echo INJECTED)", true)
	f.Add("x:y", "-present", "1", false)
	f.Fuzz(func(t *testing.T, rel, state, reorganize string, protected bool) {
		task.Out = io.Discard
		dir, fo := folder(t, security{Protected: protected, Entries: []ace{userRX}})
		// Not filepath.Join, which would clean away the .. segments the checks must see.
		path := dir + string(os.PathSeparator) + rel
		if rel != "" && unicode.IsLetter(rune(rel[0])) {
			path = rel
		}
		in := map[string]string{"path": path, "state": state, "reorganize": reorganize}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		setInputs(t, in)
		check := &task.Run{CheckOnly: true}
		checkErr := run(check, fo)
		if len(fo.calls) > 0 {
			t.Fatalf("a check-only run made the changing calls %v", fo.calls)
		}
		r := &task.Run{}
		err := run(r, fo)
		if err != nil && len(fo.calls) > 0 {
			t.Fatalf("failed with %v after the changing calls %v", err, fo.calls)
		}
		if (err == nil) != (checkErr == nil) {
			t.Fatalf("check-only error %v, real run error %v", checkErr, err)
		}
		if err != nil {
			return
		}
		if r.Changed != check.Changed || r.Changed != (len(fo.calls) > 0) {
			t.Fatalf("check-only changed %v, real run changed %v with the calls %v", check.Changed, r.Changed, fo.calls)
		}
		fo.calls = nil
		again := &task.Run{}
		if err := run(again, fo); err != nil || again.Changed || len(fo.calls) > 0 {
			t.Fatalf("second run: err %v changed %v calls %v", err, again.Changed, fo.calls)
		}
	})
}
