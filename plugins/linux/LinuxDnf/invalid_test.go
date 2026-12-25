// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/LinuxDnf/dnfcore/dnffake"
)

// Every bad input fails before a package changes. The fake answers the read-only queries (rpm, dnf
// --version, check-update, group and module lists) and records every other call; none is allowed here.
// The cases are in dnffake, shared with the other dnf task.
func TestInvalid(t *testing.T) { dnffake.RunInvalid(t, options, false) }

// checkOnly itself is validated by task.Main; a bad value must fail there too.
func TestInvalidCheckOnly(t *testing.T) {
	t.Setenv("INPUT_CHECKONLY", "yes")
	if _, _, err := task.Bool("checkOnly"); err == nil || !strings.Contains(err.Error(), "checkOnly") {
		t.Errorf("err %v", err)
	}
}

// FuzzInputs: any inputs either succeed or fail, never panic, and never change anything after an error
// or in a check.
func FuzzInputs(f *testing.F) {
	f.Add("zsh", "latest", "", "fedora", "30", "\x00\x00")
	f.Add("git, curl", "absent", "", "", "", "\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00")
	f.Add("", "", "installed", "", "0", "")
	f.Add("*", "latest", "", "*", "5", "\x00\x00\x00\x00\x01\x01")
	f.Add("@Development Tools", "present", "", "", "30", "\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x01")
	f.Add("curl >= 8, /usr/bin/cowsay", "latest", "", "", "30", "\x02\x02\x02")
	f.Add("-x", "purged", "repos", "-y", "-1", "yes")
	f.Add("x;echo INJECTED", "$(echo INJECTED)", "`echo INJECTED`", "a b", "abc", "\x03\x07")
	f.Add("../evil, /", "LATEST", "a\nb", "x|y", "99999999999999999999", "\x01\x01\x01\x01\x01\x01\x01\x01\x01\x01\x01\x01\x01\x01\x01\x01\x01")
	f.Add("https://example.test/a.rpm?x", "installed", "", "", "30", "")
	f.Fuzz(func(t *testing.T, name, state, list, repo, lock, flags string) {
		dnffake.FuzzOne(t, options, false, name, state, list, repo, lock, flags)
	})
}
