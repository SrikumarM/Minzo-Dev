// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// Every bad input fails with an error naming it. LinuxSlurp changes nothing, so there are no calls to record.
func TestInvalid(t *testing.T) {
	base := map[string]string{"SRC": "{dir}/f"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"src missing", w("SRC", ""), "src is required"},
		{"src spaces", w("SRC", "   "), "src is required"},
		{"src only a newline", w("SRC", "\n"), "src is required"},
		{"src relative", w("SRC", "f"), "absolute path"},
		{"src dot slash", w("SRC", "./f"), "absolute path"},
		{"src dot dot", w("SRC", ".."), "absolute path"},
		{"src tilde", w("SRC", "~/f"), "absolute path"},
		{"src with a dot dot part", w("SRC", "{wd}/../../f"), "without .. parts"},
		{"src newline inside", w("SRC", "{dir}/f\n/etc/shadow"), "one line"},
		{"src tab inside", w("SRC", "{dir}/f\tx"), "one line"},
		{"src escape", w("SRC", "{dir}/f\x1b[31m"), "one line"},
		{"src a folder", w("SRC", "{dir}"), "not a regular file"},
		{"src a root", w("SRC", "/"), "not a regular file"},
		{"src not there", w("SRC", "{dir}/nope"), "does not exist"},
		{"src too big", w("SRC", "{dir}/big"), "LinuxFetch"},
	}
	cases = append(cases, negtest.Inject("SRC", base, "input src")...)
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		write(t, dir)
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r)
			return r.Changed, nil, err
		}
	})
}

func write(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "f"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "big"), make([]byte, maxRaw+1), 0o644); err != nil {
		t.Fatal(err)
	}
}

// FuzzInputs: any src gives success or an error, never a panic, a change, or an output after an error.
// {dir} is the sandbox; a valid path outside it is not read, so the fuzzer never reads the host.
func FuzzInputs(f *testing.F) {
	for _, s := range []string{"{dir}/f", "{dir}/big", "{dir}", "{dir}/nope", "", "\n", "f", "{dir}/../f", "{dir}/f\nx", "-x"} {
		f.Add(s)
	}
	for _, p := range negtest.Injections {
		f.Add(p[1])
		f.Add("{dir}/" + p[1])
	}
	f.Fuzz(func(t *testing.T, src string) {
		dir := t.TempDir()
		write(t, dir)
		src = strings.ReplaceAll(src, "{dir}", dir)
		if strings.ContainsRune(src, 0) {
			return // an environment variable cannot hold a NUL byte, so the agent cannot pass one
		}
		t.Setenv("INPUT_SRC", src)
		task.Out = io.Discard
		if p, err := readInputs(); err == nil {
			if rel, err := filepath.Rel(dir, p); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return
			}
		}
		before := negtest.Snapshot(t, dir)
		var out strings.Builder
		task.Out = &out
		r := &task.Run{}
		err := run(r)
		if r.Changed {
			t.Fatal("the run reported a change")
		}
		if err != nil && strings.Contains(out.String(), "setvariable") {
			t.Fatalf("a failed run set outputs: %s", out.String())
		}
		if after := negtest.Snapshot(t, dir); after != before {
			t.Fatalf("the sandbox changed")
		}
	})
}
