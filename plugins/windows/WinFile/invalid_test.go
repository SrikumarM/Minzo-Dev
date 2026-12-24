// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// recAttrs records the Set calls of a fakeAttrs.
type recAttrs struct {
	fakeAttrs
	calls *[]string
}

func (a recAttrs) Set(p string, ro, hid bool) error {
	*a.calls = append(*a.calls, "set "+p)
	return a.fakeAttrs.Set(p, ro, hid)
}

// TestInvalidInputs: Lstat, Stat and the fake's Get are the reads allowed. The work folder is a temp folder
// holding victim.txt and sub, so a relative path or a .. segment that got through would show there.
// Paths outside the temp folder use the state file only, which never changes anything.
func TestInvalidInputs(t *testing.T) {
	tmp := t.TempDir()
	t.Chdir(tmp)
	os.WriteFile(filepath.Join(tmp, "victim.txt"), []byte("keep"), 0o644)
	os.Mkdir(filepath.Join(tmp, "sub"), 0o755)
	sep := string(os.PathSeparator)
	in := func(name string) string { return tmp + sep + name }
	cases := []checktest.Case{
		{"path missing", map[string]string{}, "path is required"},
		{"path empty", map[string]string{"path": ""}, "path is required"},
		{"path spaces", map[string]string{"path": "   "}, "path is required"},
		{"path newline only", map[string]string{"path": "\n"}, "path is required"},
		{"relative", map[string]string{"path": "victim.txt", "state": "absent"}, "the input path"},
		{"relative folder", map[string]string{"path": "sub", "state": "absent"}, "the input path"},
		{"dot", map[string]string{"path": "."}, "the input path"},
		{"dot dot", map[string]string{"path": ".."}, "the input path"},
		{"dot dot segment", map[string]string{"path": in("sub" + sep + ".." + sep + "victim.txt"), "state": "absent"}, "the input path"},
		{"dot segment", map[string]string{"path": in("." + sep + "victim.txt"), "state": "absent"}, "the input path"},
		{"drive root", map[string]string{"path": filepath.VolumeName(tmp) + sep}, "the input path"},
		{"drive root with attributes", map[string]string{"path": filepath.VolumeName(tmp) + sep, "hidden": "true"}, "the input path"},
		{"device CON", map[string]string{"path": in("CON")}, "the input path"},
		{"device nul.txt", map[string]string{"path": in("nul.txt")}, "the input path"},
		{"device COM1", map[string]string{"path": in("COM1")}, "the input path"},
		{"device as a folder name", map[string]string{"path": in("lpt1" + sep + "x.txt")}, "the input path"},
		{"device path", map[string]string{"path": `\\.\PhysicalDrive0`}, "the input path"},
		{"long path prefix", map[string]string{"path": `\\?\` + in("victim.txt"), "state": "absent"}, "the input path"},
		{"alternate data stream", map[string]string{"path": in("victim.txt:hidden"), "state": "touch"}, "the input path"},
		{"name too long", map[string]string{"path": in(strings.Repeat("n", 256)), "state": "touch"}, "the input path"},
		{"new line", map[string]string{"path": in("a\nb.txt"), "state": "touch"}, "the input path"},
		{"state unknown", map[string]string{"path": in("victim.txt"), "state": "link"}, "the input state"},
		{"readonly yes", map[string]string{"path": in("victim.txt"), "readonly": "yes"}, "the input readonly"},
		{"readonly 1", map[string]string{"path": in("victim.txt"), "readonly": "1"}, "the input readonly"},
		{"hidden maybe", map[string]string{"path": in("victim.txt"), "hidden": "maybe"}, "the input hidden"},
		{"attributes with absent", map[string]string{"path": in("victim.txt"), "state": "absent", "readonly": "false"}, "do not apply"},
		{"file missing", map[string]string{"path": in("nope.txt"), "hidden": "true"}, "does not exist"},
		{"file is a folder", map[string]string{"path": in("sub"), "readonly": "true"}, "is a folder"},
	}
	for _, c := range `<>|?*"` {
		cases = append(cases, checktest.Case{Name: "reserved " + string(c), Inputs: map[string]string{"path": in("a" + string(c) + "b"), "state": "touch"}, Want: "the input path"})
	}
	if runtime.GOOS == "windows" {
		cases = append(cases, checktest.Case{Name: "share root", Inputs: map[string]string{"path": `\\mz-invalid.invalid\share`}, Want: "the input path"},
			checktest.Case{Name: "drive relative", Inputs: map[string]string{"path": filepath.VolumeName(tmp) + "victim.txt"}, Want: "the input path"},
			checktest.Case{Name: "rooted without a drive", Inputs: map[string]string{"path": tmp[len(filepath.VolumeName(tmp)):] + `\victim.txt`}, Want: "the input path"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		before := checktest.Snapshot(tmp)
		f := recAttrs{fakeAttrs{}, new([]string)}
		err := run(r, f)
		if after := checktest.Snapshot(tmp); after != before {
			*f.calls = append(*f.calls, "files changed:\n"+after)
		}
		return *f.calls, err
	})
}
