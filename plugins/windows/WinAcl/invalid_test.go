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

// TestInvalidInputs: Lstat, Resolve and Get are the reads allowed; SetDACL and SetOwner are the
// changing calls, and none may happen. The work folder holds app and app.conf, so a relative path
// or a .. segment that got through would show there.
func TestInvalidInputs(t *testing.T) {
	dir, file, _ := paths(t)
	tmp := filepath.Dir(dir)
	t.Chdir(tmp)
	sep := string(os.PathSeparator)
	link := filepath.Join(tmp, "link")
	hasLink := os.Symlink(dir, link) == nil
	give := func(extra map[string]string) map[string]string {
		in := map[string]string{"path": dir, "user": "builder", "rights": "Read"}
		for k, v := range extra {
			in[k] = v
		}
		return in
	}
	cases := []checktest.Case{
		{"path missing", map[string]string{"user": "builder", "rights": "Read"}, "path is required"},
		{"path empty", give(map[string]string{"path": ""}), "path is required"},
		{"path spaces", give(map[string]string{"path": "   "}), "path is required"},
		{"path newline only", give(map[string]string{"path": "\n"}), "path is required"},
		{"relative", give(map[string]string{"path": "app"}), "the input path"},
		{"relative file", give(map[string]string{"path": "app.conf", "inherit": "none"}), "the input path"},
		{"dot", give(map[string]string{"path": "."}), "the input path"},
		{"dot dot", give(map[string]string{"path": ".."}), "the input path"},
		{"dot dot segment", give(map[string]string{"path": dir + sep + ".." + sep + "app"}), "the input path"},
		{"drive root", give(map[string]string{"path": filepath.VolumeName(tmp) + sep}), "the input path"},
		{"device path", give(map[string]string{"path": `\\.\PhysicalDrive0`}), "the input path"},
		{"long path prefix", give(map[string]string{"path": `\\?\` + dir}), "the input path"},
		{"device name", give(map[string]string{"path": filepath.Join(tmp, "NUL")}), "the input path"},
		{"data stream", give(map[string]string{"path": file + ":x"}), "the input path"},
		{"path with a new line", give(map[string]string{"path": dir + "\n" + tmp}), "the input path"},
		{"path missing on disk", give(map[string]string{"path": filepath.Join(tmp, "nope")}), "does not exist"},
		{"user newline only", give(map[string]string{"user": "\n", "rights": ""}), "nothing to manage"},
		{"user with a new line", give(map[string]string{"user": "builder\nother"}), "the input user"},
		{"user starts with a dash", give(map[string]string{"user": "-builder"}), "the input user"},
		{"user two backslashes", give(map[string]string{"user": `a\b\c`}), "the input user"},
		{"user empty domain", give(map[string]string{"user": `\builder`}), "the input user"},
		{"user empty name", give(map[string]string{"user": `PC\`}), "the input user"},
		{"user only dots", give(map[string]string{"user": `...`}), "the input user"},
		{"user too long", give(map[string]string{"user": strings.Repeat("u", 257)}), "the input user"},
		{"user semicolon", give(map[string]string{"user": "x;echo INJECTED"}), "the input user"},
		{"user subshell", give(map[string]string{"user": "$(echo INJECTED)"}), "the input user"},
		{"user backtick", give(map[string]string{"user": "x`whoami`"}), "the input user"},
		{"user double quote", give(map[string]string{"user": `x"y`}), "the input user"},
		{"user single quote", give(map[string]string{"user": `x'y`}), "the input user"},
		{"user pipe", give(map[string]string{"user": "x|whoami"}), "the input user"},
		{"user ampersand", give(map[string]string{"user": "x&echo INJECTED"}), "the input user"},
		{"user unknown", give(map[string]string{"user": "nobody"}), "the input user"},
		{"owner unknown", give(map[string]string{"owner": "nobody"}), "the input owner"},
		{"owner starts with a dash", give(map[string]string{"owner": "-other"}), "the input owner"},
		{"owner with a new line", give(map[string]string{"owner": "a\nb"}), "the input owner"},
		{"rights missing", give(map[string]string{"rights": ""}), "the input rights is required"},
		{"rights spaces", give(map[string]string{"rights": "   "}), "the input rights is required"},
		{"rights unknown", give(map[string]string{"rights": "Everything"}), "the input rights"},
		{"rights number", give(map[string]string{"rights": "123"}), "the input rights"},
		{"rights negative", give(map[string]string{"rights": "-1"}), "the input rights"},
		{"rights hex zero", give(map[string]string{"rights": "0x0"}), "the input rights"},
		{"rights hex too big", give(map[string]string{"rights": "0x100000000"}), "the input rights"},
		{"rights hex bad", give(map[string]string{"rights": "0xzz"}), "the input rights"},
		{"rights hex empty", give(map[string]string{"rights": "0x"}), "the input rights"},
		{"rights injection", give(map[string]string{"rights": "Read;echo INJECTED"}), "the input rights"},
		{"rights tab", give(map[string]string{"rights": "Read\tWrite"}), "the input rights"},
		{"type unknown", give(map[string]string{"type": "grant"}), "the input type"},
		{"state unknown", give(map[string]string{"state": "removed"}), "the input state"},
		{"inherit unknown", give(map[string]string{"inherit": "all"}), "the input inherit"},
		{"propagation unknown", give(map[string]string{"propagation": "yes"}), "the input propagation"},
		{"inheritance unknown", give(map[string]string{"inheritance": "disable"}), "the input inheritance"},
		{"follow yes", give(map[string]string{"follow": "yes"}), "the input follow"},
		{"follow number", give(map[string]string{"follow": "1"}), "the input follow"},
		{"nothing to manage", map[string]string{"path": dir}, "nothing to manage"},
		{"rights without a user", map[string]string{"path": dir, "rights": "Read", "owner": "other"}, "need the input user"},
		{"inherit without a user", map[string]string{"path": dir, "inherit": "both", "inheritance": "enable"}, "need the input user"},
		{"rights with absent", give(map[string]string{"state": "absent"}), "do not apply to the state absent"},
		{"inherit with absent", give(map[string]string{"state": "absent", "rights": "", "inherit": "both"}), "do not apply to the state absent"},
		{"propagation without inherit", give(map[string]string{"inherit": "none", "propagation": "inheritOnly"}), "the input propagation"},
		{"inherit on a file", give(map[string]string{"path": file, "inherit": "both"}), "folders only"},
		{"propagation on a file", give(map[string]string{"path": file, "inherit": "", "propagation": "noPropagate"}), "folders only"},
	}
	if hasLink {
		cases = append(cases, checktest.Case{Name: "symbolic link", Inputs: give(map[string]string{"path": link}), Want: "link or junction"})
		root := filepath.Join(tmp, "toroot")
		dangling := filepath.Join(tmp, "dangling")
		if os.Symlink(filepath.VolumeName(tmp)+sep, root) == nil && os.Symlink(filepath.Join(tmp, "gone"), dangling) == nil {
			cases = append(cases,
				checktest.Case{Name: "follow to a drive root", Inputs: give(map[string]string{"path": root, "follow": "true"}), Want: "drive or share root"},
				checktest.Case{Name: "follow a dangling link", Inputs: give(map[string]string{"path": dangling, "follow": "true"}), Want: "the input path"})
		}
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fakeObjects{sec: map[string]security{dir: {Owner: sidUser, Entries: parentEntries}, file: {Owner: sidUser}}}
		err := run(r, f)
		return f.calls, err
	})
}

// FuzzInputs: any inputs either fail before a change or succeed; a failed run makes no changing call.
func FuzzInputs(f *testing.F) {
	f.Add("", "builder", "ReadAndExecute", "allow", "present", "", "none", "keep", "")
	f.Add("app.conf", "S-1-5-21-1-2-3-1001", "Modify\nWrite", "deny", "present", "", "none", "disableCopy", "other")
	f.Add("", "builder", "", "allow", "absent", "", "none", "enable", "")
	f.Add("", "x;echo INJECTED", "$(echo INJECTED)", "allow", "present", "both", "inheritOnly", "keep", "-x")
	f.Add("..", "`whoami`", "0x100000000", "grant", "gone", "all", "yes", "disable", "a\nb")
	f.Add("app\\..\\..", `a\b\c`, "0x0", "deny", "absent", "none", "noPropagate", "disableRemove", "x|y")
	f.Fuzz(func(t *testing.T, rel, user, rights, typ, state, inherit, propagation, inheritance, owner string) {
		follow := map[bool]string{true: "true", false: ""}[len(user)%2 == 1]
		task.Out = io.Discard
		dir, file, fo := paths(t)
		// Not filepath.Join, which would clean away the .. segments the checks must see.
		path := dir + string(os.PathSeparator) + rel
		if rel != "" && unicode.IsLetter(rune(rel[0])) {
			path = rel
		}
		if rel == "app.conf" {
			path = file
		}
		in := map[string]string{"path": path, "user": user, "rights": rights, "type": typ, "state": state, "inherit": inherit,
			"propagation": propagation, "inheritance": inheritance, "owner": owner, "follow": follow}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		setInputs(t, in)
		r := &task.Run{}
		if err := run(r, fo); err != nil && len(fo.calls) > 0 {
			t.Fatalf("failed with %v after the changing calls %v", err, fo.calls)
		}
	})
}
