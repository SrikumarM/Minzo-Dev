// SPDX-License-Identifier: Apache-2.0

package tasks

import (
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/pipeline/diag"
)

// TestUnsupportedDefault: a left-out input whose default is not supported is a compile error
// when it applies to the step, and only then; "is not empty" in a condition.
func TestUnsupportedDefault(t *testing.T) {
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
	helmCloud := "input 'connectionType' of task 'HelmRun@1' defaults to 'Cloud', which is not supported here: cloud connections are not built yet; set connectionType: Kubernetes Service Connection or None"
	for _, tc := range []struct {
		ref  string
		in   map[string]string
		want string // "" for no error
	}{
		{"HelmRun@1", map[string]string{"command": "upgrade", "chartName": "c", "releaseName": "r"}, helmCloud},
		{"HelmRun@1", map[string]string{}, helmCloud}, // command defaults to ls
		{"HelmRun@1", map[string]string{"command": "package", "chartType": "FilePath", "chartPath": "chart"}, ""},
		{"HelmRun@1", map[string]string{"command": "$(cmd)"}, ""},
		{"HelmRun@1", map[string]string{"connectionType": "None"}, ""},
		{"HelmRun@1", map[string]string{"connectionType": "Kubernetes Service Connection", "kubernetesServiceConnection": "prod"}, ""},
		{"KubectlRun@1", map[string]string{"kubernetesServiceEndpoint": "prod", "command": "get"}, ""},
		{"KubectlRun@1", map[string]string{"kubernetesServiceEndpoint": "prod", "command": "get", "secretName": "pull"},
			"input 'containerRegistryType' of task 'KubectlRun@1' defaults to 'Cloud Container Registry', which is not supported here: cloud connections are not built yet; set containerRegistryType: Container Registry"},
		{"KubectlRun@1", map[string]string{"kubernetesServiceEndpoint": "prod", "command": "get", "secretName": "pull", "secretType": "generic"}, ""},
		{"KubectlRun@1", map[string]string{"kubernetesServiceEndpoint": "prod", "command": "get", "secretName": "pull",
			"containerRegistryType": "Container Registry", "dockerRegistryEndpoint": "reg"}, ""},
	} {
		if got := check(tc.ref, tc.in); got != tc.want {
			t.Errorf("%s %v:\n got %q\nwant %q", tc.ref, tc.in, got, tc.want)
		}
	}
}

func TestCondIsNotEmpty(t *testing.T) {
	ins := []Input{{Name: "a"}, {Name: "b"}}
	c, err := parseCond("a is not empty and b = x", ins)
	if err != nil {
		t.Fatal(err)
	}
	for vals, want := range map[[2]string]bool{{"1", "x"}: true, {"", "x"}: false, {"1", "y"}: false} {
		if got := c.holds(func(n string) string { return map[string]string{"a": vals[0], "b": vals[1]}[n] }); got != want {
			t.Errorf("%q: %v, want %v", vals, got, want)
		}
	}
	if _, err := parseCond("a is not set", ins); err == nil {
		t.Error("'a is not set' parsed")
	}
}
