// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// Every bad input fails with an error naming it before any manager is looked for or read.
func TestInvalid(t *testing.T) {
	base := map[string]string{}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"manager unknown", w("MANAGER", "yum"), "input manager"},
		{"manager one bad of two", w("MANAGER", "apt,dnf"), "input manager"},
		{"manager path", w("MANAGER", "/usr/bin/rpm"), "input manager"},
		{"manager with spaces inside", w("MANAGER", "apt rpm"), "input manager"},
		{"manager pkg_info", w("MANAGER", "pkg_info"), "input manager"},
		{"strategy any", w("STRATEGY", "any"), "input strategy"},
		{"strategy two", w("STRATEGY", "first,all"), "input strategy"},
		{"strategy true", w("STRATEGY", "true"), "input strategy"},
	}
	cases = append(cases, negtest.Inject("MANAGER", base, "input manager")...)
	cases = append(cases, negtest.Inject("STRATEGY", base, "input strategy")...)
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		calls := machine(t, map[string]string{"dpkg-query": dpkgOut, "rpm": rpmOut}, true)
		looked := 0
		old := lookPath
		lookPath = func(n string) bool { looked++; return old(n) }
		t.Setenv("MZ_TEMP", dir+"/a")
		return dir, func(bool) (bool, []string, error) {
			err := run()
			if looked > 0 {
				*calls = append(*calls, "looked for a manager")
			}
			return false, *calls, err
		}
	})
}

// FuzzInputs: any inputs give success or an error, never a panic, and no query or output after a bad input.
func FuzzInputs(f *testing.F) {
	f.Add("", "")
	f.Add("auto", "all")
	f.Add("APK,rpm, pacman\nportage", "FIRST")
	f.Add("yum", "any")
	f.Add("apt;rpm", "first all")
	for _, p := range negtest.Injections {
		f.Add(p[1], p[1])
	}
	f.Fuzz(func(t *testing.T, manager, strategy string) {
		for _, v := range []string{manager, strategy} {
			if strings.ContainsRune(v, 0) {
				return // an environment variable cannot hold a NUL byte, so the agent cannot pass one
			}
		}
		t.Setenv("INPUT_MANAGER", manager)
		t.Setenv("INPUT_STRATEGY", strategy)
		calls := machine(t, map[string]string{"dpkg-query": dpkgOut, "rpm": rpmOut}, true)
		var out strings.Builder
		task.Out = &out
		defer func() { task.Out = io.Discard }()
		_, inErr := readInputs()
		err := run()
		if inErr != nil && (err == nil || len(*calls) != 0) {
			t.Fatalf("bad input %v: run error %v, calls %q", inErr, err, *calls)
		}
		if err != nil && strings.Contains(out.String(), "setvariable") {
			t.Fatalf("a failed run set outputs: %s", out.String())
		}
	})
}
