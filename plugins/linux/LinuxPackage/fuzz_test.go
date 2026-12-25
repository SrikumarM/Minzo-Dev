// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// FuzzInputs: no panic, and a check-only run makes no changing call. tools picks the package manager on the
// fake's PATH and whether its simulated upgrade exits 100; sim is what the simulated upgrade prints.
func FuzzInputs(f *testing.F) {
	for _, s := range [][5]string{
		{"curl", "", "", "", ""},
		{"git, curl\nvim", "latest", "true", "apt", "Inst git [1] (2 Debian:13/stable [amd64])\n"},
		{"git", "absent", "false", "auto", ""},
		{"httpd", "latest", "", "dnf", "httpd.x86_64 2.4 baseos\ngit.noarch\n 2.1 appstream\n"},
		{"git", "latest", "", "zypper", "v | repo | git | 1 | 2 | x86_64\n"},
		{"git", "latest", "", "apk", "(1/1) Upgrading git (1 -> 2)\n"},
		{"*", "removed", "yes", "pacman", ""},
		{"x;echo INJECTED", "", "", "$(echo INJECTED)", "Inst\nInst :\n|||||\n."},
	} {
		f.Add(s[0], s[1], s[2], s[3], s[4], uint8(0), false)
	}
	f.Fuzz(func(t *testing.T, names, state, updateCache, use, sim string, tools uint8, checkOnly bool) {
		task.Out = io.Discard
		in := map[string]string{"NAMES": names, "STATE": state, "UPDATECACHE": updateCache, "USE": use}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				return // an environment variable cannot hold a NUL byte
			}
			t.Setenv("INPUT_"+k, v)
		}
		fk := &fake{tools: []string{"apt-get", "dnf yum", "yum", "zypper", "apk", "apt-get dnf zypper apk", "", "rpm"}[tools%8],
			installed: map[string]string{"git": ok, "vim": "deinstall ok config-files|" + ok, "provides:httpd": "x"}, sim: sim}
		if tools&8 != 0 {
			fk.simCode = 100
		}
		run(&task.Run{CheckOnly: checkOnly}, fk.run, fk.has)
		if checkOnly && len(fk.calls) > 0 {
			t.Fatalf("a check-only run made the calls %q", fk.calls)
		}
	})
}
