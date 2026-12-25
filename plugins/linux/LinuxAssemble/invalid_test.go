// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// sandbox makes a fragments folder, another folder and a file.
func sandbox(t *testing.T, dir string) {
	t.Helper()
	for _, p := range []string{"frag/10-a", "frag/20-b", "d/x", "file"} {
		p = filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("a\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// Every bad input fails before anything is written; the sandbox must stay as it was.
func TestInvalid(t *testing.T) {
	linuxOnly(t)
	base := map[string]string{"SRC": "{dir}/frag", "DEST": "{dir}/out"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"src missing", w("SRC", ""), "src is required"},
		{"src spaces", w("SRC", "  "), "src is required"},
		{"src only newlines", w("SRC", "\n\n"), "src is required"},
		{"src relative", w("SRC", "frag"), "absolute path when remoteSrc"},
		{"src relative, remoteSrc false, missing", w("SRC", "frag", "REMOTESRC", "false"), "input src"},
		{"src dot dot", w("SRC", "{dir}/frag/../frag"), "without .. parts"},
		{"src a file", w("SRC", "{dir}/file"), "not a folder"},
		{"src does not exist", w("SRC", "{dir}/nope"), "input src"},
		{"src a tab", w("SRC", "{dir}/fr\tag"), "control character"},
		{"dest missing", w("DEST", ""), "dest is required"},
		{"dest relative", w("DEST", "out"), "absolute path"},
		{"dest dot dot", w("DEST", "{dir}/d/../out"), "without .. parts"},
		{"dest the root", w("DEST", "/"), "root folder"},
		{"dest a folder", w("DEST", "{dir}/d"), "is a folder"},
		{"dest ends in a slash", w("DEST", "{dir}/new/"), "must name a file"},
		{"dest folder missing", w("DEST", "{dir}/nope/out"), "does not exist"},
		{"dest inside src", w("DEST", "{dir}/frag/all"), "fragment of itself"},
		{"remoteSrc yes", w("REMOTESRC", "yes"), "input remoteSrc"},
		{"ignoreHidden 1", w("IGNOREHIDDEN", "1"), "input ignoreHidden"},
		{"backup on", w("BACKUP", "on"), "input backup"},
		{"diff y", w("DIFF", "y"), "input diff"},
		{"unsafeWrites no", w("UNSAFEWRITES", "no"), "input unsafeWrites"},
		{"regexp bad", w("REGEXP", "("), "input regexp"},
		{"regexp lookahead", w("REGEXP", "(?=a)"), "input regexp"},
		{"delimiter bad hex", w("DELIMITER", `\xz1`), "input delimiter"},
		{"mode preserve", w("MODE", "preserve"), "input mode"},
		{"mode abc", w("MODE", "abc"), "input mode"},
		{"mode 99999", w("MODE", "99999"), "input mode"},
		{"owner unknown", w("OWNER", "nosuchuser_mz"), "owner"},
		{"group unknown", w("GROUP", "nosuchgroup_mz"), "group"},
		{"attributes bad", w("ATTRIBUTES", "+z"), "input attributes"},
		{"setype _default", w("SETYPE", "_default"), "_default"},
		{"selevel a space", w("SELEVEL", "s0 x"), "input selevel"},
		{"validate without %s", w("VALIDATE", "true"), "input validate"},
		{"validate an option first", w("VALIDATE", "-x %s"), "input validate"},
		{"validate unknown program", w("VALIDATE", "nosuchprogram_mz %s"), "input validate"},
	}
	for _, in := range []struct{ name, want string }{
		{"SRC", "input src"}, {"DEST", "input dest"}, {"MODE", "input mode"}, {"OWNER", "owner"}, {"GROUP", "group"},
		{"VALIDATE", "input validate"}, {"ATTRIBUTES", "input attributes"}, {"SEUSER", "input seuser"},
		{"SETYPE", "input setype"}, {"SELEVEL", "input selevel"}, {"REMOTESRC", "input remoteSrc"},
	} {
		for _, c := range negtest.Inject(in.name, base, in.want) {
			// Valid on purpose: "-x" takes x away in a symbolic mode and in attributes.
			if (in.name == "MODE" && strings.HasSuffix(c.Name, "dash")) || (in.name == "ATTRIBUTES" && strings.HasSuffix(c.Name, " dash")) {
				continue
			}
			cases = append(cases, c)
		}
	}
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		sandbox(t, dir)
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r)
			return r.Changed, nil, err
		}
	})
}
