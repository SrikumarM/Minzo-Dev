// SPDX-License-Identifier: Apache-2.0

package tasks

import (
	"slices"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/pipeline/diag"
)

func TestConnectionNames(t *testing.T) {
	for in, want := range map[string][]string{"": nil, "a": {"a"}, " a , b,,": {"a", "b"}, "x y": {"x y"}} {
		if got := ConnectionNames(in); !slices.Equal(got, want) {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// TestFeedTaskInputs checks the conditions of the T2-4 manifests: the inputs each command needs,
// and the inputs that are not supported.
func TestFeedTaskInputs(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	check := func(ref string, kv map[string]string) string {
		task, err := c.Resolve(ref)
		if err != nil {
			t.Fatal(err)
		}
		var in []InputValue
		for k, v := range kv {
			in = append(in, InputValue{Name: k, Value: v})
		}
		var l diag.List
		task.CheckInputs(in, diag.Pos{}, nil, &l)
		var msgs []string
		for _, d := range l.Items() {
			msgs = append(msgs, d.Message)
		}
		return strings.Join(msgs, "; ")
	}
	for _, tc := range []struct {
		ref  string
		in   map[string]string
		want string // "" for no error
	}{
		{"NpmCli@1", map[string]string{"command": "ci", "customEndpoint": "a,b"}, ""},
		{"NpmCli@1", map[string]string{"command": "ci", "customRegistry": "useFeed"}, "needs input 'customFeed'"},
		{"NpmCli@1", map[string]string{"command": "publish", "customRegistry": "useFeed"}, "needs input 'publishEndpoint'"},
		{"NpmCli@1", map[string]string{"command": "publish", "publishRegistry": "useFeed", "publishFeed": "a"}, ""},
		{"NpmFeedAuth@1", map[string]string{}, "needs input 'workingFile'"},
		{"NuGetFeedAuth@1", map[string]string{"federatedFeedConnection": "a", "feedUrl": "https://x"}, ""},
		{"NuGetCli@1", map[string]string{"command": "push"}, "needs input 'publishPlatformFeed'"},
		{"NuGetCli@1", map[string]string{"command": "push", "nuGetFeedType": "external", "externalEndpoint": "a"}, ""},
		{"NuGetCli@1", map[string]string{"command": "custom"}, "needs input 'arguments'"},
		{"NuGetCli@1", map[string]string{"command": "pack", "versioningScheme": "byEnvVar"}, "needs input 'versionEnvVar'"},
		{"DotNetCli@1", map[string]string{"command": "build", "ConnectedServiceName": "c"}, "is not supported"},
		{"DotNetCli@1", map[string]string{"command": "push", "nuGetFeedType": "external"}, "needs input 'publishFeedCredentials'"},
		{"DotNetCli@1", map[string]string{"command": "restore", "selectOrConfig": "config", "externalEndpoints": "a,b"}, ""},
		{"DotNetCli@1", map[string]string{"command": "pack", "versioningScheme": "bySemVerBuildNumber"}, ""},
	} {
		got := check(tc.ref, tc.in)
		if tc.want == "" && got != "" || tc.want != "" && !strings.Contains(got, tc.want) {
			t.Errorf("%s %v: %q, want %q", tc.ref, tc.in, got, tc.want)
		}
	}
}
