// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// Every bad input fails before the path, its owner or its mode changes; the sandbox must stay as it was.
// The working folder is inside the sandbox, so even a relative path that slipped through stays in it.
func TestInvalid(t *testing.T) {
	base := map[string]string{"PATH": "{dir}/f", "STATE": "file"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	rootWant := "does not remove /"
	if runtime.GOOS == "windows" {
		rootWant = "absolute path" // / has no drive here
	}
	cases := []negtest.Case{
		{"path missing", w("PATH", ""), "path is required"},
		{"path spaces", w("PATH", "   "), "path is required"},
		{"path only a newline", w("PATH", "\n"), "path is required"},
		{"path relative", w("PATH", "f"), "absolute path"},
		{"path dot slash", w("PATH", "./f"), "absolute path"},
		{"path the working folder, relative, absent", w("PATH", ".", "STATE", "absent"), "absolute path"},
		{"path dot dot, absent", w("PATH", "..", "STATE", "absent"), "absolute path"},
		{"path dot dot twice, absent", w("PATH", "../..", "STATE", "absent"), "absolute path"},
		{"path with a dot dot part, absent", w("PATH", "{wd}/../../f", "STATE", "absent"), "without .. parts"},
		{"path the root, absent", w("PATH", "/", "STATE", "absent"), rootWant},
		{"path the working folder, absent", w("PATH", "{wd}", "STATE", "absent"), "holds the working folder"},
		{"path above the working folder, absent", w("PATH", "{dir}", "STATE", "absent"), "holds the working folder"},
		{"path too long", w("PATH", "{dir}/"+strings.Repeat("a", 300), "STATE", "touch"), "aaaa"},
		{"path a folder, state file", w("PATH", "{dir}/d"), "is not a file"},
		{"path a missing file, state file", w("PATH", "{dir}/nope"), "does not exist"},
		{"state unknown", w("STATE", "gone"), "input state"},
		{"link without src", w("PATH", "{dir}/l", "STATE", "link"), "src is required"},
		{"hard without src", w("PATH", "{dir}/h", "STATE", "hard"), "src is required"},
		{"hard with a relative src", w("PATH", "{dir}/h", "STATE", "hard", "SRC", "f"), "input src"},
		{"src with state file", w("SRC", "{dir}/f"), "only for the states link"},
		{"src with state absent", w("STATE", "absent", "SRC", "{dir}/f"), "only for the states link"},
		{"recurse with state file", w("RECURSE", "true"), "only for the state directory"},
		{"mode on a link", w("PATH", "{dir}/l", "STATE", "link", "SRC", "f", "MODE", "0644"), "does not apply"},
		{"mode with absent", w("STATE", "absent", "MODE", "0644"), "do not apply"},
		{"owner with absent", w("STATE", "absent", "OWNER", "0"), "do not apply"},
		{"group with absent", w("STATE", "absent", "GROUP", "0"), "do not apply"},
		{"mode 999", w("MODE", "999"), "input mode"},
		{"mode u+x", w("MODE", "u+x"), "input mode"},
		{"mode rwxr-xr-x", w("MODE", "rwxr-xr-x"), "input mode"},
		{"mode 17777", w("MODE", "17777"), "input mode"},
		{"mode -1", w("MODE", "-1"), "input mode"},
		{"mode 1.5", w("MODE", "1.5"), "input mode"},
		{"mode 0x1ff", w("MODE", "0x1ff"), "input mode"},
		{"mode 25 digits", w("MODE", strings.Repeat("7", 25)), "input mode"},
		{"owner with a colon", w("OWNER", "root:root"), "owner"},
		{"owner with a space", w("OWNER", "no such"), "owner"},
		{"owner unknown", w("OWNER", "no-such-user"), "owner"},
		{"owner negative", w("OWNER", "-1"), "owner"},
		{"owner 25 digits", w("OWNER", strings.Repeat("9", 25)), "owner"},
		{"group with a colon", w("GROUP", "root:root"), "group"},
		{"group unknown", w("GROUP", "no-such-group"), "group"},
		{"recurse yes", w("RECURSE", "yes"), "input recurse"},
		{"force 1", w("FORCE", "1"), "input force"},
		{"force maybe", w("FORCE", "maybe"), "input force"},
		{"follow yes", w("FOLLOW", "yes"), "input follow"},
		{"follow 0", w("FOLLOW", "0"), "input follow"},
		{"follow false on a link, state file", w("PATH", "{dir}/l", "FOLLOW", "false"), "symbolic link"},
		{"follow false on a link, state directory", w("PATH", "{dir}/l", "STATE", "directory", "FOLLOW", "false"), "symbolic link"},
		{"modificationTime words", w("MODIFICATIONTIME", "yesterday"), "input modificationTime"},
		{"modificationTime other format", w("MODIFICATIONTIME", "2026-12-25 10:30:00"), "input modificationTime"},
		{"modificationTime too short", w("MODIFICATIONTIME", "2026"), "input modificationTime"},
		{"modificationTime month 13", w("MODIFICATIONTIME", "202613011030.00"), "input modificationTime"},
		{"modificationTime negative", w("MODIFICATIONTIME", "-1"), "input modificationTime"},
		{"modificationTime NOW in capitals", w("MODIFICATIONTIME", "NOW"), "input modificationTime"},
		{"accessTime words", w("ACCESSTIME", "later"), "input accessTime"},
		{"accessTime not the given format", w("ACCESSTIME", "202612251030.00", "ACCESSTIMEFORMAT", "%Y-%m-%d"), "input accessTime"},
		{"modificationTimeFormat unknown letter", w("MODIFICATIONTIMEFORMAT", "%Y%Q"), "input modificationTimeFormat"},
		{"modificationTimeFormat a lone percent", w("MODIFICATIONTIMEFORMAT", "%Y%"), "input modificationTimeFormat"},
		{"modificationTimeFormat Go layout", w("MODIFICATIONTIMEFORMAT", "2006-01-02"), "input modificationTimeFormat"},
		{"modificationTimeFormat text", w("MODIFICATIONTIMEFORMAT", "%Y at %H"), "input modificationTimeFormat"},
		{"accessTimeFormat injection", w("ACCESSTIMEFORMAT", "%Y;echo INJECTED"), "input accessTimeFormat"},
		{"times with absent", w("STATE", "absent", "MODIFICATIONTIME", "now"), "do not apply"},
		{"access time with absent", w("STATE", "absent", "ACCESSTIME", "202612251030.00"), "do not apply"},
		{"attributes unknown letter", w("ATTRIBUTES", "+Q"), "input attributes"},
		{"attributes only a sign", w("ATTRIBUTES", "+"), "input attributes"},
		{"attributes two signs", w("ATTRIBUTES", "+-i"), "input attributes"},
		{"attributes a word", w("ATTRIBUTES", "immutable"), "input attributes"},
		{"attributes on a link", w("PATH", "{dir}/l", "STATE", "link", "SRC", "f", "ATTRIBUTES", "+i"), "does not apply to a symbolic link"},
		{"attributes with absent", w("STATE", "absent", "ATTRIBUTES", "+i"), "do not apply"},
		{"seuser with a colon", w("SEUSER", "system_u:object_r"), "input seuser"},
		{"serole with a space", w("SEROLE", "object r"), "input serole"},
		{"setype default", w("SETYPE", "_default"), "input setype"},
		{"setype injection", w("SETYPE", "x;echo INJECTED"), "input setype"},
		{"setype too long", w("SETYPE", strings.Repeat("t", 256)), "input setype"},
		{"selevel with a tab", w("SELEVEL", "s0\tx"), "input selevel"},
		{"selevel newline", w("SELEVEL", "s0\necho INJECTED"), "input selevel"},
		{"setype with absent", w("STATE", "absent", "SETYPE", "tmp_t"), "do not apply"},
	}
	cases = append(cases, negtest.Inject("PATH", negtest.With(base, "STATE", "absent"), "absolute path")...)
	cases = append(cases, negtest.Inject("OWNER", base, "owner")...)
	cases = append(cases, negtest.Inject("GROUP", base, "group")...)
	cases = append(cases, negtest.Inject("MODIFICATIONTIME", base, "input modificationTime")...)
	cases = append(cases, negtest.Inject("ACCESSTIMEFORMAT", base, "input accessTimeFormat")...)
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		if err := os.WriteFile(filepath.Join(dir, "f"), []byte("a\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(dir, "d"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("f", filepath.Join(dir, "l")); err != nil {
			t.Skip("no symbolic links here:", err)
		}
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r)
			return r.Changed, nil, err
		}
	})
}

// FuzzInputs: any inputs either succeed or fail, never panic, and change nothing after an error or in checkOnly.
func FuzzInputs(f *testing.F) {
	f.Add("touch", "0640", "202001021504.05", "", "+A", "tmp_t", "true")
	f.Add("directory", "2775", "now", "%Y-%m-%d %H", "-i", "", "false")
	f.Add("file", "u+x", "2026-12-25 10", "%Y-%m-%d %H", "+Q", "x:y", "yes")
	f.Add("absent", "", "", "%Y;echo INJECTED", "", "_default", "")
	task.Out = io.Discard
	f.Fuzz(func(t *testing.T, state, mode, mtime, mformat, attrs, setype, follow string) {
		in := map[string]string{"STATE": state, "MODE": mode, "MODIFICATIONTIME": mtime, "MODIFICATIONTIMEFORMAT": mformat,
			"ATTRIBUTES": attrs, "SETYPE": setype, "FOLLOW": follow}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				return // the environment cannot hold a NUL byte
			}
		}
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "f"), []byte("a\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, k := range allInputs {
			t.Setenv("INPUT_"+k, in[k])
		}
		t.Setenv("INPUT_PATH", filepath.Join(dir, "f"))
		before := negtest.Snapshot(t, dir)
		// Attributes only in checkOnly: as root, a fuzzed +i would leave a file the test cannot remove.
		r := &task.Run{CheckOnly: len(mtime)%2 == 1 || attrs != ""}
		err := run(r)
		if after := negtest.Snapshot(t, dir); (err != nil || r.CheckOnly) && after != before {
			t.Fatalf("error %v, checkOnly %v, yet the folder changed:\n%s\nwas:\n%s", err, r.CheckOnly, after, before)
		}
		if err != nil && r.Changed {
			t.Fatalf("error %v after a change", err)
		}
	})
}
