// SPDX-License-Identifier: Apache-2.0

package compiler

import "testing"

// TestFeedConnectionList: an input that lists connections separated by commas has each name
// checked, reported at the value.
func TestFeedConnectionList(t *testing.T) {
	feeds := func(_ *Context, r *fakeResolver) {
		r.conns["npm-a"], r.conns["npm-b"] = "package-feed", "package-feed"
	}
	step := func(conns string) map[string]string {
		return pipeline("  - task: NpmFeedAuth@1\n    inputs:\n      workingFile: .npmrc\n      customEndpoint: " + conns + "\n")
	}
	compileOK(t, step("npm-a, npm-b"), feeds)
	compileFails(t, step("npm-a,nosuch"), "pipeline.yml:6:23: input 'customEndpoint': connection 'nosuch' does not exist", feeds)
	compileFails(t, step("npm-a,registry"), "pipeline.yml:6:23: input 'customEndpoint': connection 'registry' is a registry connection, not package-feed", feeds)
}
