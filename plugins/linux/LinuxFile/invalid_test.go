// SPDX-License-Identifier: Apache-2.0

package main

import (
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
	}
	cases = append(cases, negtest.Inject("PATH", negtest.With(base, "STATE", "absent"), "absolute path")...)
	cases = append(cases, negtest.Inject("OWNER", base, "owner")...)
	cases = append(cases, negtest.Inject("GROUP", base, "group")...)
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		if err := os.WriteFile(filepath.Join(dir, "f"), []byte("a\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(dir, "d"), 0o755); err != nil {
			t.Fatal(err)
		}
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r)
			return r.Changed, nil, err
		}
	})
}
