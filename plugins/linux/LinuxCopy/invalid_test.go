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

// sandbox makes the files the cases point at: a folder src, a folder d and a file.
func sandbox(t *testing.T, dir string) {
	t.Helper()
	for _, p := range []string{"src/f", "src/in/g", "d/x", "file"} {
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
	base := map[string]string{"SRC": "{dir}/src/f", "DEST": "{dir}/out"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"dest missing", w("DEST", ""), "dest is required"},
		{"dest spaces", w("DEST", "   "), "dest is required"},
		{"dest only newlines", w("DEST", "\n\r\n"), "dest is required"},
		{"dest relative", w("DEST", "out"), "absolute path"},
		{"dest dot dot", w("DEST", ".."), "without .. parts"},
		{"dest with a dot dot part", w("DEST", "{dir}/d/../out"), "without .. parts"},
		{"dest tilde", w("DEST", "~/out"), "absolute path"},
		{"dest the root", w("DEST", "/"), "root folder"},
		{"dest a tab inside", w("DEST", "{dir}/o\tut"), "control character"},
		{"dest folder missing", w("DEST", "{dir}/nope/out"), "does not exist"},
		{"dest folder is a file", w("DEST", "{dir}/file/out"), "does not exist"},
		{"neither src nor content", w("SRC", ""), "src or the input content is required"},
		{"src spaces, content spaces", w("SRC", "  ", "CONTENT", "  \n "), "is required"},
		{"src and content", w("CONTENT", "x"), "not both"},
		{"src missing", w("SRC", "{dir}/nope"), "input src"},
		{"src relative missing", w("SRC", "nope"), "input src"},
		{"src dot dot", w("SRC", "../src"), "without .. parts"},
		{"src with a dot dot part", w("SRC", "{dir}/src/../src/f"), "without .. parts"},
		{"src the root", w("SRC", "/"), "root folder"},
		{"src relative with remoteSrc", w("SRC", "src/f", "REMOTESRC", "true"), "absolute path when remoteSrc"},
		{"src a device", w("SRC", "/dev/null"), "not a file or folder"},
		{"src folder into a file", w("SRC", "{dir}/src/", "DEST", "{dir}/file"), "is a file"},
		{"src folder into itself", w("SRC", "{dir}/src", "DEST", "{dir}/src/in"), "inside the folder"},
		{"src folder contents into itself", w("SRC", "{dir}/src/", "DEST", "{dir}/src"), "inside the folder"},
		{"src folder with checksum", w("SRC", "{dir}/src", "CHECKSUM", strings.Repeat("a", 40)), "not a folder"},
		{"content into a folder", w("SRC", "", "CONTENT", "x", "DEST", "{dir}/d"), "is a folder"},
		{"content dest ends in a slash", w("SRC", "", "CONTENT", "x", "DEST", "{dir}/d/"), "must name a file"},
		{"content with mode preserve", w("SRC", "", "CONTENT", "x", "MODE", "preserve"), "preserve"},
		{"content bad checksum", w("SRC", "", "CONTENT", "x", "CHECKSUM", strings.Repeat("a", 40)), "input checksum"},
		{"checksum wrong", w("CHECKSUM", strings.Repeat("0", 40)), "input checksum"},
		{"checksum short", w("CHECKSUM", "abc"), "input checksum"},
		{"checksum not hex", w("CHECKSUM", strings.Repeat("z", 40)), "input checksum"},
		{"checksum unknown algo", w("CHECKSUM", "crc32:abcd"), "input checksum"},
		{"checksum a URL", w("CHECKSUM", "sha1:https://example.invalid/x"), "input checksum"},
		{"remoteSrc yes", w("REMOTESRC", "yes"), "input remoteSrc"},
		{"force 1", w("FORCE", "1"), "input force"},
		{"backup yes", w("BACKUP", "yes"), "input backup"},
		{"follow on", w("FOLLOW", "on"), "input follow"},
		{"localFollow no", w("LOCALFOLLOW", "no"), "input localFollow"},
		{"unsafeWrites 0", w("UNSAFEWRITES", "0"), "input unsafeWrites"},
		{"diff y", w("DIFF", "y"), "input diff"},
		{"mode abc", w("MODE", "abc"), "input mode"},
		{"mode 999", w("MODE", "999"), "input mode"},
		{"mode 77777", w("MODE", "77777"), "input mode"},
		{"mode huge", w("MODE", strings.Repeat("7", 30)), "input mode"},
		{"mode 0x1ff", w("MODE", "0x1ff"), "input mode"},
		{"mode who only", w("MODE", "u"), "input mode"},
		{"mode bad letter", w("MODE", "u+q"), "input mode"},
		{"mode empty clause", w("MODE", "u+x,,g-w"), "input mode"},
		{"directoryMode preserve", w("DIRECTORYMODE", "preserve"), "input directoryMode"},
		{"directoryMode abc", w("DIRECTORYMODE", "abc"), "input directoryMode"},
		{"owner unknown", w("OWNER", "nosuchuser_mz"), "owner"},
		{"owner -1", w("OWNER", "-1"), "owner"},
		{"group unknown", w("GROUP", "nosuchgroup_mz"), "group"},
		{"attributes bad letter", w("ATTRIBUTES", "+q"), "input attributes"},
		{"attributes only a sign", w("ATTRIBUTES", "+"), "input attributes"},
		{"setype _default", w("SETYPE", "_default"), "_default"},
		{"seuser with a colon", w("SEUSER", "a:b"), "input seuser"},
		{"selevel a space", w("SELEVEL", "s0 x"), "input selevel"},
		{"validate without %s", w("VALIDATE", "true"), "input validate"},
		{"validate an option first", w("VALIDATE", "-c %s"), "input validate"},
		{"validate unknown program", w("VALIDATE", "nosuchprogram_mz %s"), "input validate"},
	}
	for _, in := range []struct{ name, want string }{
		{"SRC", "input src"}, {"DEST", "input dest"}, {"MODE", "input mode"}, {"DIRECTORYMODE", "input directoryMode"},
		{"OWNER", "owner"}, {"GROUP", "group"}, {"CHECKSUM", "input checksum"}, {"VALIDATE", "input validate"},
		{"ATTRIBUTES", "input attributes"}, {"SEUSER", "input seuser"}, {"SEROLE", "input serole"},
		{"SETYPE", "input setype"}, {"SELEVEL", "input selevel"}, {"FORCE", "input force"}, {"REMOTESRC", "input remoteSrc"},
	} {
		for _, c := range negtest.Inject(in.name, base, in.want) {
			// Valid on purpose: "-x" takes x away in a symbolic mode and in attributes.
			if (in.name == "MODE" || in.name == "DIRECTORYMODE" || in.name == "ATTRIBUTES") && strings.HasSuffix(c.Name, " dash") {
				continue
			}
			if in.name == "MODE" || in.name == "DIRECTORYMODE" {
				if strings.HasSuffix(c.Name, "double dash") {
					continue
				}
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
