// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// FuzzInputs: no panic, and a check-only run makes no Install or Remove call, on Windows Server and client.
func FuzzInputs(f *testing.F) {
	for _, s := range [][5]string{
		{"Telnet-Client", "", "", "", ""},
		{"web-server, Telnet-Client\nWeb-Http-Redirect", "present", "true", "true", `D:\sources\sxs`},
		{"Web-Server", "absent", "false", "false", ""},
		{" , ,\n", "installed", "yes", "1", "a\nb"},
		{"x';Write-Output INJECTED;'", "", "", "", "$(Write-Output INJECTED)"},
	} {
		f.Add(s[0], s[1], s[2], s[3], s[4], false, false)
	}
	f.Fuzz(func(t *testing.T, names, state, sub, tools, source string, server, checkOnly bool) {
		task.Out = io.Discard
		in := map[string]string{"names": names, "state": state, "includeSubFeatures": sub, "includeManagementTools": tools, "source": source}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				return // an environment variable cannot hold a NUL byte
			}
			t.Setenv("INPUT_"+task.EnvName(k), v)
		}
		// A sub feature loop must not make the installed check run forever.
		list := append([]feature{{Name: "Loop-A", Installed: true, Sub: []string{"Loop-B"}}, {Name: "Loop-B", Installed: true, Sub: []string{"Loop-A"}}}, serverList...)
		fk := &fake{server: server, list: list}
		run(&task.Run{CheckOnly: checkOnly}, func() (features, error) { return fk, nil })
		if checkOnly && len(fk.calls) > 0 {
			t.Fatalf("a check-only run made the calls %q", fk.calls)
		}
	})
}
