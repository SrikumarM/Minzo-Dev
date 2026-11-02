// SPDX-License-Identifier: Apache-2.0

package compiler

import (
	"strings"
	"testing"
)

// TestGatedTasks: a Gated task fails the compile, naming CI_ALLOW_REMOTE_LOGIN_TASKS, until the
// setting is on. CommandLine stands in for a Gated task, so the test needs no Gated manifest.
func TestGatedTasks(t *testing.T) {
	cat := newCompiler(t).Tasks()
	task, err := cat.Resolve("CommandLine@1")
	if err != nil {
		t.Fatal(err)
	}
	tier := task.Tier
	t.Cleanup(func() { task.Tier, cat.AllowRemoteLogin = tier, false })
	task.Tier = "Gated"
	files := pipeline("  - task: CommandLine@1\n    inputs:\n      script: echo hi\n")

	res := compileFiles(t, files)
	found := false
	for _, d := range res.Diagnostics {
		found = found || strings.Contains(d.String(), "task 'CommandLine@1' logs in to another machine; an admin must set CI_ALLOW_REMOTE_LOGIN_TASKS=true")
	}
	if res.Plan != nil || !found {
		t.Fatalf("setting off: diagnostics %v", res.Diagnostics)
	}
	cat.AllowRemoteLogin = true
	compileOK(t, files)
}
