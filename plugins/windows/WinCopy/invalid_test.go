// SPDX-License-Identifier: Apache-2.0

package main

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: every case fails naming the input, and no file under the temp folder changes. The
// working folder is <tmp>/repo, so a relative path or a .. that got through would show there.
func TestInvalidInputs(t *testing.T) {
	tmp := tree(t)
	t.Chdir(filepath.Join(tmp, "repo"))
	sep := string(filepath.Separator)
	in := func(name string) string { return filepath.Join(tmp, filepath.FromSlash(name)) }
	ok := in("out/app.conf")
	cases := []checktest.Case{
		{"nothing", map[string]string{}, "src or the input content is required"},
		{"src spaces", map[string]string{"src": "   ", "dest": ok}, "src or the input content is required"},
		{"src newline only", map[string]string{"src": "\n", "dest": ok}, "src or the input content is required"},
		{"src and content", map[string]string{"src": "app.conf", "content": "x", "dest": ok}, "not both"},
		{"dest missing", map[string]string{"src": "app.conf"}, "dest is required"},
		{"dest spaces", map[string]string{"src": "app.conf", "dest": "  "}, "dest is required"},
		{"dest newline only", map[string]string{"content": "x", "dest": "\n"}, "dest is required"},
		{"dest relative", map[string]string{"src": "app.conf", "dest": "app2.conf"}, "the input dest"},
		{"dest dash", map[string]string{"src": "app.conf", "dest": "-rf"}, "the input dest"},
		{"dest dot", map[string]string{"src": "app.conf", "dest": "."}, "the input dest"},
		{"dest dot dot", map[string]string{"src": "app.conf", "dest": ".."}, "the input dest"},
		{"dest dot dot segment", map[string]string{"src": "app.conf", "dest": in("out") + sep + ".." + sep + "repo" + sep + "app.conf"}, "the input dest"},
		{"dest device", map[string]string{"src": "app.conf", "dest": in("out/NUL")}, "the input dest"},
		{"dest device with extension", map[string]string{"src": "app.conf", "dest": in("out/com1.txt")}, "the input dest"},
		{"dest device path", map[string]string{"src": "app.conf", "dest": `\\.\PhysicalDrive0`}, "the input dest"},
		{"dest long prefix without a drive", map[string]string{"src": "app.conf", "dest": `\\?\UNC\server\share\x`}, "the input dest"},
		{"dest new line", map[string]string{"src": "app.conf", "dest": in("out/a\nb")}, "the input dest"},
		{"dest stream", map[string]string{"src": "app.conf", "dest": in("out/a:b")}, "the input dest"},
		{"dest name too long", map[string]string{"src": "app.conf", "dest": in("out/" + strings.Repeat("n", 256))}, "the input dest"},
		{"src dot dot", map[string]string{"src": "../out/x", "dest": ok}, "the input src"},
		{"src dot dot inside", map[string]string{"src": "site/../app.conf", "dest": ok}, "the input src"},
		{"src dot", map[string]string{"src": ".", "dest": in("out")}, "the input src"},
		{"src new line", map[string]string{"src": "app\n.conf", "dest": ok}, "the input src"},
		{"src missing", map[string]string{"src": "nope.conf", "dest": ok}, "the input src"},
		{"src dash", map[string]string{"src": "-rf", "dest": ok}, "the input src"},
		{"src root", map[string]string{"src": filepath.VolumeName(tmp) + sep, "dest": in("out"), "remoteSrc": "true"}, "the input src"},
		{"src file with separator", map[string]string{"src": "app.conf" + sep, "dest": ok}, "the input src"},
		{"remoteSrc relative", map[string]string{"src": "app.conf", "dest": ok, "remoteSrc": "true"}, "the input src"},
		{"remoteSrc with content", map[string]string{"content": "x", "dest": ok, "remoteSrc": "true"}, "the input remoteSrc"},
		{"content dest separator", map[string]string{"content": "x", "dest": in("out") + sep}, "the input dest"},
		{"content dest folder", map[string]string{"content": "x", "dest": in("out")}, "the input dest"},
		{"content missing parent", map[string]string{"content": "x", "dest": in("nope/c.txt")}, "the input dest"},
		{"file missing parent", map[string]string{"src": "app.conf", "dest": in("nope/app.conf")}, "the input dest"},
		{"file dest separator on a file", map[string]string{"src": "app.conf", "dest": in("repo/app.conf") + sep}, "the input dest"},
		{"folder onto a file", map[string]string{"src": "site", "dest": in("repo/app.conf")}, "the input dest"},
		{"folder into itself", map[string]string{"src": "site", "dest": in("repo/site/css")}, "the input dest"},
		{"folder onto itself", map[string]string{"src": "site/", "dest": in("repo/site")}, "the input dest"},
		{"backup yes", map[string]string{"src": "app.conf", "dest": ok, "backup": "yes"}, "the input backup"},
		{"force 1", map[string]string{"src": "app.conf", "dest": ok, "force": "1"}, "the input force"},
		{"remoteSrc maybe", map[string]string{"src": "app.conf", "dest": ok, "remoteSrc": "maybe"}, "the input remoteSrc"},
		{"localFollow no", map[string]string{"src": "app.conf", "dest": ok, "localFollow": "no"}, "the input localFollow"},
	}
	for _, c := range `<>|?*"` {
		cases = append(cases, checktest.Case{Name: "dest reserved " + string(c), Inputs: map[string]string{"src": "app.conf", "dest": in("out/a" + string(c) + "b")}, Want: "the input dest"})
	}
	// Markers are fine file names here, as no shell or command line sees them: the source does not exist.
	for _, m := range append(checktest.Injections, "x;echo INJECTED", "$(echo INJECTED)", "x'y") {
		if strings.ContainsAny(m, `|"/`) {
			continue
		}
		cases = append(cases, checktest.Case{Name: "src marker " + m, Inputs: map[string]string{"src": m, "dest": ok}, Want: "the input src"})
	}
	if runtime.GOOS == "windows" {
		cases = append(cases,
			checktest.Case{Name: "src rooted without a drive", Inputs: map[string]string{"src": `\Windows\win.ini`, "dest": ok}, Want: "the input src"},
			checktest.Case{Name: "src drive relative", Inputs: map[string]string{"src": "C:win.ini", "dest": ok}, Want: "the input src"},
			checktest.Case{Name: "dest drive relative", Inputs: map[string]string{"src": "app.conf", "dest": "C:x.conf"}, Want: "the input dest"})
	}
	for _, k := range inputNames { // a case sets only its own inputs
		t.Setenv("INPUT_"+task.EnvName(k), "")
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		before := checktest.Snapshot(tmp)
		err := run(r)
		if after := checktest.Snapshot(tmp); after != before {
			return []string{"files changed:\n" + after}, err
		}
		return nil, err
	})
}
