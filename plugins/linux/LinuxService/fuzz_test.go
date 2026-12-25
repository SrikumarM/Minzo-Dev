// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
)

// FuzzInputs: no panic, and a check-only run runs no systemctl command but show and does not wait. active and
// file are the states the fake's show reports; the process list and the wait are fakes too.
func FuzzInputs(f *testing.F) {
	for _, s := range [][8]string{
		{"web", "started", "true", "true", "", "", "inactive", "disabled"},
		{"web.service", "restarted", "", "", "5", "", "active", "enabled"},
		{"web", "stopped", "false", "", "", "webd --serve", "active", "static"},
		{"getty@tty1", "reloaded", "", "false", "", "", "failed", "masked"},
		{"web", "", "true", "", "0", "", "", "bad"},
		{"/etc/passwd", "paused", "yes", "1", "-1", "a\nb", "x\nLoadState=not-found", ""},
		{"x;echo INJECTED", "started;echo INJECTED", "", "", "86401", "$(echo INJECTED)", "", ""},
	} {
		f.Add(s[0], s[1], s[2], s[3], s[4], s[5], s[6], s[7], false)
	}
	f.Fuzz(func(t *testing.T, name, state, enabled, daemonReload, sleep, pattern, active, file string, checkOnly bool) {
		task.Out = io.Discard
		in := map[string]string{"NAME": name, "STATE": state, "ENABLED": enabled, "DAEMONRELOAD": daemonReload, "SLEEP": sleep, "PATTERN": pattern}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				return // an environment variable cannot hold a NUL byte
			}
			t.Setenv("INPUT_"+k, v)
		}
		waited := false
		processes = func() ([]string, error) { return []string{"/usr/sbin/webd --serve", "sshd: root"}, nil }
		wait = func(time.Duration) { waited = true }
		defer func() { processes, wait = procCmdlines, time.Sleep }()
		fk := &fake{load: "loaded", active: active, file: file}
		run(&task.Run{CheckOnly: checkOnly}, fk.run)
		if checkOnly && (len(fk.calls) > 0 || waited) {
			t.Fatalf("a check-only run ran %q or waited %v", fk.calls, waited)
		}
	})
}
