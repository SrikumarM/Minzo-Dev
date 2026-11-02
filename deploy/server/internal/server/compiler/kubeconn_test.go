// SPDX-License-Identifier: Apache-2.0

package compiler

import (
	"strings"
	"testing"
)

// TestKubernetesTaskInputs: the Kubernetes tasks take a kubernetes connection, and every cloud
// connection input, the Cloud connection types and the canary and Helm 2 values fail the compile
// with their reason.
func TestKubernetesTaskInputs(t *testing.T) {
	conns := func(_ *Context, r *fakeResolver) {
		r.conns["prod"], r.conns["acr"] = "kubernetes", "registry"
	}
	step := func(task, inputs string) map[string]string {
		return pipeline("  - task: " + task + "\n    inputs:\n" + inputs)
	}
	compileOK(t, step("KubectlRun@1", "      kubernetesServiceEndpoint: prod\n      command: apply\n      arguments: -f k8s/\n"), conns)
	compileOK(t, step("HelmRun@1", "      connectionType: Kubernetes Service Connection\n      kubernetesServiceEndpoint: prod\n      command: upgrade\n"+
		"      chartType: FilePath\n      chartPath: charts/app\n      releaseName: app\n"), conns)
	compileOK(t, step("HelmRun@1", "      command: package\n      chartPath: charts/app\n"), conns)
	compileOK(t, step("K8sManifest@1", "      kubernetesServiceConnection: prod\n      manifests: k8s/\n"), conns)
	compileOK(t, step("K8sManifest@1", "      action: bake\n      helmChart: charts/app\n"), conns)
	for _, c := range []struct{ task, inputs, want string }{
		{"KubectlRun@1", "      kubernetesServiceEndpoint: acr\n", "connection 'acr' is a registry connection, not kubernetes"},
		{"KubectlRun@1", "      command: get\n", "task 'KubectlRun' needs input 'kubernetesServiceEndpoint'"},
		{"KubectlRun@1", "      connectionType: Cloud\n      command: logout\n", "value 'Cloud' of input 'connectionType' is not supported: cloud connections are not built yet"},
		{"KubectlRun@1", "      connectionType: None\n      cloudEndpoint: arm\n", "input 'cloudEndpoint' of task 'KubectlRun@1' is not supported: cloud connections are not built yet"},
		{"KubectlRun@1", "      kubernetesServiceEndpoint: prod\n      checkLatest: true\n", "install a version with InstallKubectl@1"},
		{"HelmRun@1", "      command: install\n      connectionType: None\n", "task 'HelmRun' needs input 'chartName'"},
		{"HelmRun@1", "      command: init\n      connectionType: None\n", "init installs Tiller, which Helm 3 removed"},
		{"HelmRun@1", "      command: ls\n      connectionType: None\n      cloudConnectionForRegistry: arm\n", "cloud connections are not built yet"},
		{"K8sManifest@1", "      kubernetesServiceConnection: prod\n      manifests: k8s/\n      strategy: canary\n", "canary deployments are not built yet"},
		{"K8sManifest@1", "      kubernetesServiceConnection: prod\n      action: promote\n", "strategy canary is not built yet"},
		{"K8sManifest@1", "      connectionType: cloud\n      action: bake\n      helmChart: c\n", "cloud connections are not built yet"},
	} {
		res := compileFiles(t, step(c.task, c.inputs), conns)
		found := false
		for _, d := range res.Diagnostics {
			found = found || strings.Contains(d.String(), c.want)
		}
		if res.Plan != nil || !found {
			t.Errorf("%s with\n%s: diagnostics %v, want %q", c.task, c.inputs, res.Diagnostics, c.want)
		}
	}
}
