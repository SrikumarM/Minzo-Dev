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

// TestInvalidInputs: SetCompressed is the only changing call, and none may happen. The work folder holds
// app, so a relative path or a .. segment that got through would show there.
func TestInvalidInputs(t *testing.T) {
	dir, _ := tree(t)
	tmp := filepath.Dir(dir)
	t.Chdir(tmp)
	sep := string(os.PathSeparator)
	link := filepath.Join(tmp, "link")
	hasLink := os.Symlink(dir, link) == nil
	give := func(extra map[string]string) map[string]string {
		in := map[string]string{"path": dir, "state": "present", "recurse": "true", "force": "true"}
		for k, v := range extra {
			in[k] = v
		}
		return in
	}
	cases := []checktest.Case{
		{"path missing", map[string]string{"state": "present"}, "path is required"},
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
		{"device name", give(map[string]string{"path": filepath.Join(tmp, "COM1")}), "the input path"},
		{"data stream", give(map[string]string{"path": dir + ":x"}), "the input path"},
		{"path with a new line", give(map[string]string{"path": dir + "\n" + tmp}), "the input path"},
		{"path injection", give(map[string]string{"path": dir + "&echo INJECTED"}), "does not exist"},
		{"path wildcard", give(map[string]string{"path": filepath.Join(tmp, "*")}), "the input path"},
		{"path missing on disk", give(map[string]string{"path": filepath.Join(tmp, "nope")}), "does not exist"},
		{"state unknown", give(map[string]string{"state": "compressed"}), "the input state"},
		{"state injection", give(map[string]string{"state": "present;echo INJECTED"}), "the input state"},
		{"state dash", give(map[string]string{"state": "-present"}), "the input state"},
		{"recurse yes", give(map[string]string{"recurse": "yes"}), "the input recurse"},
		{"recurse number", give(map[string]string{"recurse": "1"}), "the input recurse"},
		{"force yes", give(map[string]string{"force": "yes"}), "the input force"},
		{"force backtick", give(map[string]string{"force": "`true`"}), "the input force"},
	}
	if hasLink {
		cases = append(cases, checktest.Case{Name: "symbolic link", Inputs: give(map[string]string{"path": link}), Want: "link or junction"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		_, f := tree(t)
		err := run(r, f)
		return f.calls, err
	})
}

// FuzzInputs: any inputs either fail before a change or succeed; a failed run makes no changing call, a
// check-only run makes none and agrees with a real run, and a second real run changes nothing.
func FuzzInputs(f *testing.F) {
	f.Add("", "present", "true", "false")
	f.Add("a.txt", "absent", "false", "")
	f.Add("..", "compressed", "yes", "1")
	f.Add("app\\..\\..", "present;echo INJECTED", "$(echo INJECTED)", "`x`")
	f.Add("sub:x", "-absent", "TRUE", "False")
	f.Fuzz(func(t *testing.T, rel, state, recurse, force string) {
		task.Out = io.Discard
		dir, fo := tree(t)
		// Not filepath.Join, which would clean away the .. segments the checks must see.
		path := dir + string(os.PathSeparator) + rel
		if rel != "" && unicode.IsLetter(rune(rel[0])) && !strings.HasPrefix(rel, "a.txt") && !strings.HasPrefix(rel, "sub") {
			path = rel
		}
		in := map[string]string{"path": path, "state": state, "recurse": recurse, "force": force}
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
