// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: every case fails naming the input, and no file under the temp folder changes. The
// working folder is <tmp>/repo, so a relative path or a .. that got through would show there.
func TestInvalidInputs(t *testing.T) {
	_, base := setup(t, "{{ x | default('a') }}\n")
	tmp := filepath.Dir(filepath.Dir(base["dest"]))
	put(t, filepath.Join(tmp, "repo", "bad.j2"), "{% if %}")
	put(t, filepath.Join(tmp, "file"), "a\n")
	sep := string(filepath.Separator)
	in := func(name string) string { return filepath.Join(tmp, filepath.FromSlash(name)) }
	w := func(kv ...string) map[string]string {
		m := map[string]string{"src": base["src"], "dest": base["dest"]}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	cases := []checktest.Case{
		{"src missing", w("src", ""), "src is required"},
		{"src spaces", w("src", "   "), "src is required"},
		{"src newline only", w("src", "\n"), "src is required"},
		{"src not there", w("src", "nope.j2"), "the input src"},
		{"src dot dot", w("src", "../out/x"), "the input src"},
		{"src dot dot inside", w("src", "a/../app.j2"), "the input src"},
		{"src dot", w("src", "."), "the input src"},
		{"src a folder", w("src", in("out")), "the input src"},
		{"src new line", w("src", "app\n.j2"), "the input src"},
		{"src dash", w("src", "-rf"), "the input src"},
		{"src device", w("src", in("repo/NUL")), "the input src"},
		{"src broken template", w("src", "bad.j2"), "line 1"},
		{"dest missing", w("dest", ""), "dest is required"},
		{"dest spaces", w("dest", "  "), "dest is required"},
		{"dest newline only", w("dest", "\n"), "dest is required"},
		{"dest dash", w("dest", "-rf"), "the input dest"},
		{"dest dot", w("dest", "."), "the input dest"},
		{"dest dot dot", w("dest", ".."), "the input dest"},
		{"dest dot dot segment", w("dest", in("out")+sep+".."+sep+"x.conf"), "the input dest"},
		{"dest a folder", w("dest", in("out")), "the input dest"},
		{"dest ends with a separator", w("dest", in("out")+sep), "the input dest"},
		{"dest folder missing", w("dest", in("nope/x.conf")), "the input dest"},
		{"dest folder is a file", w("dest", in("file/x.conf")), "the input dest"},
		{"dest device", w("dest", in("out/NUL")), "the input dest"},
		{"dest device with extension", w("dest", in("out/com1.txt")), "the input dest"},
		{"dest device path", w("dest", `\\.\PhysicalDrive0`), "the input dest"},
		{"dest new line", w("dest", in("out/a\nb")), "the input dest"},
		{"dest stream", w("dest", in("out/a:b")), "the input dest"},
		{"dest name too long", w("dest", in("out/"+strings.Repeat("n", 256))), "the input dest"},
		{"variables a list", w("variables", "- a\n- b"), "input variables must be a mapping"},
		{"variables a scalar", w("variables", "hello"), "input variables must be a mapping"},
		{"variables bad YAML", w("variables", "a: [1, 2"), "input variables"},
		{"variables bad JSON", w("variables", `{"a": 1`), "input variables"},
		{"variables duplicate key", w("variables", "a: 1\na: 2"), "input variables"},
		{"variables key vars", w("variables", "vars: {}"), "key vars"},
		{"newlineSequence CRLF word", w("newlineSequence", "CRLF"), "input newlineSequence"},
		{"outputEncoding cp1252", w("outputEncoding", "cp1252"), "input outputEncoding"},
		{"blockStartString as commentStartString", w("blockStartString", "{#"), "delimiter"},
		{"commentEndString not UTF-8", w("commentEndString", "#\xff}"), "input commentEndString"},
		{"variableStartString a tab", w("variableStartString", "{\t{"), "input variableStartString"},
		{"trimBlocks yes", w("trimBlocks", "yes"), "input trimBlocks"},
		{"lstripBlocks 1", w("lstripBlocks", "1"), "input lstripBlocks"},
		{"force 1", w("force", "1"), "input force"},
		{"backup yes", w("backup", "yes"), "input backup"},
		{"diff y", w("diff", "y"), "input diff"},
	}
	// No shell sees a path, so only the injections that are bad path names must fail.
	for _, p := range checktest.Injections {
		cases = append(cases, checktest.Case{"src " + p, w("src", p), "the input src"})
		if strings.HasPrefix(p, "-") || strings.ContainsAny(p, `"|`) {
			cases = append(cases, checktest.Case{"dest " + p, w("dest", p), "the input dest"})
		}
		for _, name := range []string{"force", "trimBlocks", "outputEncoding", "newlineSequence"} {
			cases = append(cases, checktest.Case{name + " " + p, w(name, p), "input " + name})
		}
	}
	before := checktest.Snapshot(tmp)
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		err := run(r)
		var changes []string
		if after := checktest.Snapshot(tmp); after != before {
			changes = append(changes, "files changed:\n"+after)
		}
		return changes, err
	})
	if _, err := os.Stat(base["dest"]); err == nil {
		t.Fatal("dest was written")
	}
}
