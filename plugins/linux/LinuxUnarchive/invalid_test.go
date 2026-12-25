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

// sandbox makes dir/a.tgz (the sample), dir/out (an empty folder) and dir/f (a file that is no archive).
func sandbox(t *testing.T, dir string) {
	t.Helper()
	mkArchive(t, filepath.Join(dir, "a.tgz"), "tgz", sample)
	if err := os.Mkdir(filepath.Join(dir, "out"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "f"), []byte("plain text\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Every bad input fails before anything is extracted; the sandbox must stay as it was.
func TestInvalid(t *testing.T) {
	base := map[string]string{"SRC": "{dir}/a.tgz", "DEST": "{dir}/out"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"src missing", w("SRC", ""), "src is required"},
		{"src spaces", w("SRC", "   "), "src is required"},
		{"src only newlines", w("SRC", "\n\r\n"), "src is required"},
		{"src dot dot", w("SRC", "{dir}/out/../a.tgz"), "without .. parts"},
		{"src relative dot dot", w("SRC", "../a.tgz"), "without .. parts"},
		{"src starts with a dash", w("SRC", "-a.tgz"), "must not start with -"},
		{"src a tab inside", w("SRC", "{dir}/a\t.tgz"), "control character"},
		{"src not there", w("SRC", "{dir}/nope.tgz"), "not an existing file"},
		{"src relative, not there", w("SRC", "a.tgz"), "not an existing file"},
		{"src a folder", w("SRC", "{dir}/out"), "not an existing file"},
		{"src the root", w("SRC", "/"), "not an existing file"},
		{"src not an archive", w("SRC", "{dir}/f"), "is not a zip, tar"},
		{"src relative with remoteSrc", w("SRC", "a.tgz", "REMOTESRC", "true"), "absolute path when remoteSrc"},
		{"src URL without remoteSrc", w("SRC", "https://example.invalid/a.tgz"), "needs remoteSrc true"},
		{"src ftp URL", w("SRC", "ftp://example.invalid/a.tgz", "REMOTESRC", "true"), "not an http or https URL"},
		{"src URL without host", w("SRC", "http:///a.tgz", "REMOTESRC", "true"), "not an http or https URL"},
		{"src URL with a newline", w("SRC", "http://example.invalid/a\n.tgz", "REMOTESRC", "true"), "not an http or https URL"},
		{"src file URL", w("SRC", "file:///etc/passwd", "REMOTESRC", "true"), "not an http or https URL"},
		{"remoteSrc yes", w("REMOTESRC", "yes"), "input remoteSrc"},
		{"remoteSrc 1", w("REMOTESRC", "1"), "input remoteSrc"},
		{"dest missing", w("DEST", ""), "dest is required"},
		{"dest spaces", w("DEST", "  "), "dest is required"},
		{"dest only a newline", w("DEST", "\n"), "dest is required"},
		{"dest relative", w("DEST", "out"), "must be an absolute path"},
		{"dest dot", w("DEST", "."), "must be an absolute path"},
		{"dest dot dot", w("DEST", "{dir}/out/.."), "without .. parts"},
		{"dest tilde", w("DEST", "~/out"), "must be an absolute path"},
		{"dest the root", w("DEST", "/"), "root folder"},
		{"dest the root twice", w("DEST", "//"), "root folder"},
		{"dest not there", w("DEST", "{dir}/nope"), "not an existing folder"},
		{"dest a file", w("DEST", "{dir}/f"), "not an existing folder"},
		{"dest a newline inside", w("DEST", "{dir}/o\nut"), "control character"},
		{"creates relative", w("CREATES", "done"), "input creates"},
		{"creates dot dot", w("CREATES", "{dir}/../done"), "input creates"},
		{"creates control", w("CREATES", "{dir}/do\tne"), "input creates"},
		{"include and exclude", w("INCLUDE", "*.txt", "EXCLUDE", "*.log"), "cannot both be set"},
		{"include bad bracket", w("INCLUDE", "["), "input include"},
		{"include absolute", w("INCLUDE", "/etc/*"), "input include"},
		{"include dot dot", w("INCLUDE", "../*"), "input include"},
		{"include only a slash", w("INCLUDE", "/"), "input include"},
		{"exclude bad escape", w("EXCLUDE", `a\`), "input exclude"},
		{"exclude second line bad", w("EXCLUDE", "*.log\n[z-a"), "input exclude"},
		{"listFiles yes", w("LISTFILES", "yes"), "input listFiles"},
		{"keepNewer 1", w("KEEPNEWER", "1"), "input keepNewer"},
		{"validateCerts no", w("VALIDATECERTS", "no"), "input validateCerts"},
		{"unsafeWrites on", w("UNSAFEWRITES", "on"), "input unsafeWrites"},
		{"ioBufferSize abc", w("IOBUFFERSIZE", "abc"), "input ioBufferSize"},
		{"ioBufferSize -1", w("IOBUFFERSIZE", "-1"), "input ioBufferSize"},
		{"ioBufferSize 0", w("IOBUFFERSIZE", "0"), "input ioBufferSize"},
		{"ioBufferSize 1.5", w("IOBUFFERSIZE", "1.5"), "input ioBufferSize"},
		{"ioBufferSize too big", w("IOBUFFERSIZE", "67108865"), "input ioBufferSize"},
		{"ioBufferSize huge", w("IOBUFFERSIZE", strings.Repeat("9", 30)), "input ioBufferSize"},
		{"mode abc", w("MODE", "abc"), "input mode"},
		{"mode 99999", w("MODE", "99999"), "input mode"},
		{"mode 8", w("MODE", "8"), "input mode"},
		{"mode u+q", w("MODE", "u+q"), "input mode"},
		{"mode 0x1ff", w("MODE", "0x1ff"), "input mode"},
		{"mode -1", w("MODE", "-1"), "input mode"},
		{"owner unknown", w("OWNER", "mz-no-such-user"), "owner"},
		{"owner -1", w("OWNER", "-1"), "owner"},
		{"group unknown", w("GROUP", "mz-no-such-group"), "group"},
		{"attributes unknown letter", w("ATTRIBUTES", "+Q"), "input attributes"},
		{"attributes only a plus", w("ATTRIBUTES", "+"), "input attributes"},
		{"seuser with a space", w("SEUSER", "a b"), "input seuser"},
		{"serole with a colon", w("SEROLE", "a:b"), "input serole"},
		{"setype _default", w("SETYPE", "_default"), "input setype"},
	}
	cases = append(cases, negtest.Inject("SRC", base, "input src")...)
	cases = append(cases, negtest.Inject("DEST", base, "input dest")...)
	cases = append(cases, negtest.Inject("CREATES", base, "input creates")...)
	for _, c := range negtest.Inject("MODE", base, "input mode") {
		if !strings.HasPrefix(c.In["MODE"], "-") { // -x and --x are symbolic modes: take x from everyone
			cases = append(cases, c)
		}
	}
	cases = append(cases, negtest.Inject("OWNER", base, "owner")...)
	cases = append(cases, negtest.Inject("GROUP", base, "group")...)
	cases = append(cases, negtest.Inject("IOBUFFERSIZE", base, "input ioBufferSize")...)
	cases = append(cases, negtest.Inject("LISTFILES", base, "input listFiles")...)
	cases = append(cases, negtest.Inject("REMOTESRC", base, "input remoteSrc")...)
	for _, p := range negtest.Injections {
		if !strings.ContainsAny(p[1], "\n\x00") { // absolute, so the odd name itself is looked for and missing
			cases = append(cases, negtest.Case{Name: "SRC absolute " + p[0], In: w("SRC", "{dir}/"+p[1]), Want: "input src"})
			cases = append(cases, negtest.Case{Name: "DEST absolute " + p[0], In: w("DEST", "{dir}/"+p[1]), Want: "input dest"})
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
