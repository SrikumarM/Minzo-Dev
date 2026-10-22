// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"os"
	"slices"
	"testing"
)

func TestVariablesCaseAndSecret(t *testing.T) {
	vs := variables{}
	vs.set("Color", "blue", false)
	vs.set("COLOR", "red", false)
	if v, ok := vs.get("color"); !ok || v != "red" || len(vs) != 1 {
		t.Fatalf("color = %q %v, %d variables", v, ok, len(vs))
	}
	if !vs.set("pw", "a", true) || !vs.set("PW", "b", false) || !vs["pw"].secret {
		t.Fatal("a secret name did not stay secret")
	}
	if _, ok := vs.get("nope"); ok {
		t.Fatal("unknown variable found")
	}
}

func TestRefusedVariable(t *testing.T) {
	ro := map[string]bool{"pinned": true}
	for name, want := range map[string]bool{
		"Pinned": true, "Build.BuildNumber": true, "agent.os": true, "System.AccessToken": true,
		"Pipeline.Workspace": true, "Environment.Name": true, "Strategy.CycleName": true, "resources.x": true,
		"System.Debug": false, "color": false, "Builder": false,
	} {
		if got := refusedVariable(name, ro); got != want {
			t.Errorf("refusedVariable(%q) = %v", name, got)
		}
	}
}

func TestEnvName(t *testing.T) {
	for in, want := range map[string]string{
		"Build.SourcesDirectory": "BUILD_SOURCESDIRECTORY", "my-var x": "MY_VAR_X", "a_b9": "A_B9",
	} {
		if got := envName(in); got != want {
			t.Errorf("envName(%q) = %q", in, got)
		}
	}
}

func TestEnviron(t *testing.T) {
	vs := variables{}
	vs.set("color", "blue", false)
	vs.set("token", "s3cr3t", true)
	vs.set("BASH_ENV", "/tmp/evil", false)
	vs.set("ld.preload", "x", false)
	vs.set("a.b", "dot", false)
	vs.set("a_b", "underscore", false)
	vs.set("Path", "/evil", false)
	sep := string(os.PathListSeparator)
	env, skipped := environ([]string{"PATH=/bin", "HOME=/root", "=C:=C:\\"}, vs,
		map[string]string{"BASH_ENV": "/ok", "COLOR": "green"}, []string{"/one", "/two"})
	for _, want := range []string{"PATH=/two" + sep + "/one" + sep + "/bin", "HOME=/root", "COLOR=green", "A_B=underscore", "BASH_ENV=/ok"} {
		if !slices.Contains(env, want) {
			t.Errorf("no %s in %q", want, env)
		}
	}
	for _, kv := range env {
		if kv == "TOKEN=s3cr3t" || kv == "LD_PRELOAD=x" {
			t.Errorf("%s mapped", kv)
		}
	}
	slices.Sort(skipped)
	if want := []string{"BASH_ENV", "LD_PRELOAD", "PATH"}; !slices.Equal(skipped, want) {
		t.Fatalf("skipped %q", skipped)
	}
}
