// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/protocol"
)

// A ; or , in the platform or configuration input stays inside its one MSBuild property, so a
// queued value cannot set another property such as PreBuildEvent.
func TestMsBuildArgsEscapeProperties(t *testing.T) {
	s := &stepRun{inputs: map[string]string{"platform": "x64,PreBuildEvent=calc", "configuration": "Release;Foo=bar"}}
	got := msbuildArgs(s, "App.sln", nil, nil, false, false)
	want := []string{"App.sln", "/nologo", "/nr:false", "/p:Platform=x64%2CPreBuildEvent=calc", "/p:Configuration=Release%3BFoo=bar"}
	if !slices.Equal(got, want) {
		t.Fatalf("args %q\nwant %q", got, want)
	}
	if got := msbuildEscape("50%;a,b"); got != "50%25%3Ba%2Cb" {
		t.Fatalf("escape %q", got)
	}
}

// NuGetCli@1 pack: a ; in the configuration does not start another -Properties entry.
func TestNuGetPackEscapesConfiguration(t *testing.T) {
	rec := fakeFeedTool(t, "nuget", "true")
	work := t.TempDir()
	writeTree(t, filepath.Join(work, "12", "s"), map[string]string{"a/A.csproj": ""})
	f := &fakeReports{}
	runInWork(t, f, work, feedMessage(nil, installStep("NuGetCli", map[string]string{"command": "pack", "packagesToPack": "a/*.csproj",
		"configuration": "Release;OutputPath=/tmp/x"})))
	wantResults(t, f, protocol.Succeeded)
	calls := feedCalls(t, rec)
	if len(calls) != 1 || !slices.Contains(strings.Fields(calls[0][0]), "Configuration=Release%3BOutputPath=/tmp/x") {
		t.Fatalf("nuget calls %q", calls)
	}
}
