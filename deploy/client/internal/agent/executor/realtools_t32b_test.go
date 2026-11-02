// SPDX-License-Identifier: Apache-2.0

//go:build realtools

package executor

// Real-tool runs of KubectlRun@1, HelmRun@1 and K8sManifest@1 with the real kubectl and helm
// against a real Kubernetes API (a k3s server reachable as https://k3s:6443). The cluster comes
// from the environment:
//   T32B_KUBECONFIG_B64  base64 of an admin kubeconfig whose server is https://k3s:6443
//   T32B_TOKEN           a cluster-admin service account token
//   T32B_CA_B64          base64 of the API server's PEM CA certificate

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
)

const k3sServer = "https://k3s:6443"

// realKube is the cluster's connections: kc (kubeconfig), tok (token and CA), ins (token,
// insecure) and reg (a registry for pull secrets), plus an admin kubectl for the checks.
type realKube struct {
	conns map[string]protocol.Connection
	admin string // kubeconfig file for the test's own kubectl calls
	token string
}

func newRealKube(t *testing.T) *realKube {
	t.Helper()
	kc, err := base64.StdEncoding.DecodeString(envOrSkip(t, "T32B_KUBECONFIG_B64"))
	if err != nil {
		t.Fatal(err)
	}
	ca, err := base64.StdEncoding.DecodeString(envOrSkip(t, "T32B_CA_B64"))
	if err != nil {
		t.Fatal(err)
	}
	token := envOrSkip(t, "T32B_TOKEN")
	admin := filepath.Join(t.TempDir(), "admin.yaml")
	if err := os.WriteFile(admin, kc, 0o600); err != nil {
		t.Fatal(err)
	}
	return &realKube{admin: admin, token: token, conns: map[string]protocol.Connection{
		"kc":  {Kind: "kubernetes", URL: k3sServer, Auth: protocol.ConnectionAuth{Kubeconfig: string(kc)}},
		"tok": {Kind: "kubernetes", URL: k3sServer, Auth: protocol.ConnectionAuth{Token: token, CACert: string(ca)}},
		"ins": {Kind: "kubernetes", URL: k3sServer, Auth: protocol.ConnectionAuth{Token: token, Insecure: true}},
		"reg": {Kind: "registry", URL: "https://registry.example.internal", Auth: protocol.ConnectionAuth{Username: "puller", Password: "reg-Pass-9"}},
	}}
}

// kubectl runs the real kubectl as the admin and returns stdout; a failure fails the test.
func (k *realKube) kubectl(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.Command("kubectl", args...)
	cmd.Env = append(os.Environ(), "KUBECONFIG="+k.admin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("kubectl %q: %v\n%s", args, err, out)
	}
	return string(out)
}

func (k *realKube) message(steps ...map[string]any) map[string]any {
	m := fakeMessage(steps...)
	m["connections"] = k.conns
	return m
}

// realNamespace is a fresh namespace name, deleted when the test ends.
func (k *realKube) namespace(t *testing.T, prefix string) string {
	ns := fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano()%1000000)
	t.Cleanup(func() {
		cmd := exec.Command("kubectl", "delete", "namespace", ns, "--ignore-not-found", "--wait=false")
		cmd.Env = append(os.Environ(), "KUBECONFIG="+k.admin)
		cmd.Run()
	})
	return ns
}

func (k *realKube) noSecrets(t *testing.T, f *fakeReports, n int) {
	t.Helper()
	noSecretInLog(t, f, n, append(kubeconfigSecret(k.conns["kc"].Auth), k.token, "reg-Pass-9")...)
}

func kubeconfigSecret(a protocol.ConnectionAuth) []string {
	var out []string
	for _, s := range a.Secrets() {
		if len(s) > 8 {
			out = append(out, s)
		}
	}
	return out
}

// TestRealT32BKubectlAndManifests: KubectlRun creates a namespace with a kubeconfig, a pull
// secret and a ConfigMap with a token and CA, reads them insecurely; K8sManifest deploys a
// Deployment with a swapped image and the pull secret and waits for it, scales, patches and
// deletes it.
func TestRealT32BKubectlAndManifests(t *testing.T) {
	k := newRealKube(t)
	t.Logf("%s", k.kubectl(t, "version"))
	ns := k.namespace(t, "t32b")
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	writeTree(t, src, map[string]string{"k8s/web.yaml": `apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
  labels: {app: web}
spec:
  replicas: 1
  selector: {matchLabels: {app: web}}
  template:
    metadata: {labels: {app: web}}
    spec:
      containers:
        - name: pause
          image: rancher/mirrored-pause:0.0-old
          imagePullPolicy: IfNotPresent
---
apiVersion: v1
kind: Service
metadata:
  name: web
spec:
  selector: {app: web}
  ports: [{port: 80}]
`})
	newFakeTask(t)
	f := &fakeReports{}
	runInWork(t, f, work, k.message(
		installStep("KubectlRun", map[string]string{"kubernetesServiceEndpoint": "kc", "command": "create", "arguments": "namespace " + ns}, "name", "k"),
		fakeStep(map[string]string{"env": "K_KUBECTLOUTPUT"}),
		installStep("KubectlRun", map[string]string{"kubernetesServiceEndpoint": "tok", "namespace": ns, "command": "get", "arguments": "secrets",
			"secretName": "pull", "containerRegistryType": "Container Registry", "dockerRegistryEndpoint": "reg",
			"configMapName": "settings", "configMapArguments": "--from-literal=greeting=hello"}),
		installStep("KubectlRun", map[string]string{"kubernetesServiceEndpoint": "ins", "namespace": ns, "command": "apply",
			"useConfigurationFile": "true", "configurationType": "inline", "inline": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: inline\ndata:\n  a: b\n"}),
		installStep("K8sManifest", map[string]string{"kubernetesServiceConnection": "kc", "namespace": ns, "manifests": "k8s/*.yaml",
			"containers": "rancher/mirrored-pause:3.6", "imagePullSecrets": "pull", "rolloutStatusTimeout": "120"}),
		installStep("K8sManifest", map[string]string{"action": "scale", "kubernetesServiceConnection": "tok", "namespace": ns, "kind": "deployment",
			"name": "web", "replicas": "2", "rolloutStatusTimeout": "120"}),
		installStep("K8sManifest", map[string]string{"action": "patch", "kubernetesServiceConnection": "tok", "namespace": ns, "resourceToPatch": "name",
			"kind": "deployment", "name": "web", "mergeStrategy": "merge", "patch": `{"metadata":{"labels":{"patched":"yes"}}}`}),
		installStep("K8sManifest", map[string]string{"action": "createSecret", "kubernetesServiceConnection": "kc", "namespace": ns,
			"secretType": "generic", "secretName": "app", "secretArguments": "--from-literal=key=value"}),
		installStep("K8sManifest", map[string]string{"action": "delete", "kubernetesServiceConnection": "ins", "namespace": ns, "arguments": "service web"}),
		installStep("KubectlRun", map[string]string{"kubernetesServiceEndpoint": "kc", "namespace": ns, "command": "get", "arguments": "deployment nosuch"}),
	))
	for seq, r := range f.results(10) {
		if r == protocol.Failed && seq != 9 {
			t.Logf("step %d: %q %q", seq+1, f.stepOutput(t, seq+1), issueTexts(f.record(seq+1).Issues))
		}
	}
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded,
		protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed)
	if out := strings.Join(f.stepOutput(t, 2), "\n"); !strings.Contains(out, `"kind": "Namespace"`) {
		t.Errorf("KubectlOutput %q", out)
	}
	var dep struct {
		Metadata struct{ Labels map[string]string }
		Spec     struct {
			Replicas int
			Template struct {
				Spec struct {
					Containers       []struct{ Image string }
					ImagePullSecrets []struct{ Name string }
				}
			}
		}
		Status struct{ ReadyReplicas int }
	}
	if err := json.Unmarshal([]byte(k.kubectl(t, "get", "deployment", "web", "-n", ns, "-o", "json")), &dep); err != nil {
		t.Fatal(err)
	}
	if dep.Spec.Replicas != 2 || dep.Status.ReadyReplicas != 2 || dep.Spec.Template.Spec.Containers[0].Image != "rancher/mirrored-pause:3.6" ||
		len(dep.Spec.Template.Spec.ImagePullSecrets) != 1 || dep.Spec.Template.Spec.ImagePullSecrets[0].Name != "pull" || dep.Metadata.Labels["patched"] != "yes" {
		t.Errorf("deployment %+v", dep)
	}
	var pull struct {
		Type string
		Data map[string]string
	}
	json.Unmarshal([]byte(k.kubectl(t, "get", "secret", "pull", "-n", ns, "-o", "json")), &pull)
	cfg, _ := base64.StdEncoding.DecodeString(pull.Data[".dockerconfigjson"])
	if pull.Type != "kubernetes.io/dockerconfigjson" || !strings.Contains(string(cfg), `"registry.example.internal"`) || !strings.Contains(string(cfg), "reg-Pass-9") {
		t.Errorf("pull secret %s %s", pull.Type, cfg)
	}
	if got := k.kubectl(t, "get", "configmap", "settings", "-n", ns, "-o", "jsonpath={.data.greeting}"); got != "hello" {
		t.Errorf("configmap settings %q", got)
	}
	if got := k.kubectl(t, "get", "configmap", "inline", "-n", ns, "-o", "jsonpath={.data.a}"); got != "b" {
		t.Errorf("configmap inline %q", got)
	}
	if got := k.kubectl(t, "get", "secret", "app", "-n", ns, "-o", "jsonpath={.data.key}"); got != base64.StdEncoding.EncodeToString([]byte("value")) {
		t.Errorf("secret app %q", got)
	}
	if got := k.kubectl(t, "get", "service", "-n", ns, "-o", "name"); got != "" {
		t.Errorf("services left %q", got)
	}
	if !issueWith(f, 10, "exited with code 1") {
		t.Errorf("issues %q", issueTexts(f.record(10).Issues))
	}
	k.noSecrets(t, f, 10)
	if entries, _ := os.ReadDir(filepath.Join(work, "_temp")); len(entries) != 0 {
		t.Errorf("Agent.TempDirectory keeps %v", entries)
	}

	// A second run: the secret is replaced, the ConfigMap kept, and the existing workload applied
	// again with the replica count of its manifest.
	f = &fakeReports{}
	runInWork(t, f, work, k.message(
		installStep("KubectlRun", map[string]string{"kubernetesServiceEndpoint": "tok", "namespace": ns, "command": "get", "arguments": "configmap settings",
			"secretName": "pull", "containerRegistryType": "Container Registry", "dockerRegistryEndpoint": "reg",
			"configMapName": "settings", "configMapArguments": "--from-literal=greeting=again"}),
		installStep("K8sManifest", map[string]string{"kubernetesServiceConnection": "ins", "namespace": ns, "manifests": "k8s/web.yaml",
			"containers": "rancher/mirrored-pause:3.6", "rolloutStatusTimeout": "120"}),
		installStep("K8sManifest", map[string]string{"action": "delete", "kubernetesServiceConnection": "kc", "namespace": ns, "arguments": "deployment web"}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	if !hasLine(t, f, 2, "deployment.apps/web configured") {
		t.Errorf("redeploy %q", f.stepOutput(t, 2))
	}
	if !hasLine(t, f, 1, "The configmap settings exists and is kept.") || !hasLine(t, f, 1, `secret "pull" deleted`) {
		t.Errorf("step 1 %q", f.stepOutput(t, 1))
	}
	if got := k.kubectl(t, "get", "deployment", "-n", ns, "-o", "name"); got != "" {
		t.Errorf("deployments left %q", got)
	}
}

// TestRealT32BHelm: HelmRun installs a local chart with a kubeconfig, upgrades it with a token
// and CA, lists it insecurely, packages it without a cluster and uninstalls it; K8sManifest bakes
// the chart and deploys the bundle.
func TestRealT32BHelm(t *testing.T) {
	k := newRealKube(t)
	ns := k.namespace(t, "t32bhelm")
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	writeTree(t, src, map[string]string{
		"chart/Chart.yaml":              "apiVersion: v2\nname: tiny\nversion: 0.1.0\n",
		"chart/values.yaml":             "msg: zero\n",
		"chart/templates/settings.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: {{ .Release.Name }}-settings\ndata:\n  msg: {{ .Values.msg | quote }}\n",
		"values-two.yaml":               "msg: two\n",
	})
	newFakeTask(t)
	ksc := "Kubernetes Service Connection"
	f := &fakeReports{}
	dumpOnFail(t, f, 9)
	runInWork(t, f, work, k.message(
		installStep("HelmRun", map[string]string{"connectionType": ksc, "kubernetesServiceConnection": "kc", "namespace": ns, "command": "install",
			"chartType": "FilePath", "chartPath": "chart", "releaseName": "rel", "overrideValues": "msg=one", "arguments": "--create-namespace"}),
		installStep("HelmRun", map[string]string{"connectionType": ksc, "kubernetesServiceConnection": "tok", "namespace": ns, "command": "upgrade",
			"chartType": "FilePath", "chartPath": "chart", "releaseName": "rel", "valueFile": "values-two.yaml", "force": "true"}),
		installStep("HelmRun", map[string]string{"connectionType": ksc, "kubernetesServiceConnection": "ins", "namespace": ns, "command": "ls"}, "name", "h"),
		fakeStep(map[string]string{"env": "H_HELMOUTPUT H_HELMEXITCODE"}),
		installStep("HelmRun", map[string]string{"command": "package", "chartPath": "chart", "destination": "out", "chartVersion": "0.2.0"}),
		installStep("K8sManifest", map[string]string{"action": "bake", "helmChart": "chart", "releaseName": "baked", "overrides": "msg:three"}, "name", "bake"),
		installStep("K8sManifest", map[string]string{"kubernetesServiceConnection": "tok", "namespace": ns, "manifests": "$(bake.manifestsBundle)"}),
		installStep("HelmRun", map[string]string{"connectionType": ksc, "kubernetesServiceConnection": "kc", "namespace": ns, "command": "uninstall",
			"releaseName": "rel"}),
		installStep("HelmRun", map[string]string{"connectionType": ksc, "kubernetesServiceConnection": "kc", "namespace": ns, "command": "rollback",
			"releaseName": "nosuch"}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded,
		protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed)
	if !hasLine(t, f, 4, "H_HELMOUTPUT=NAME") || !hasLine(t, f, 4, "rel") || !hasLine(t, f, 4, "H_HELMEXITCODE=0") {
		t.Errorf("helm outputs %q", f.stepOutput(t, 4))
	}
	if _, err := os.Stat(filepath.Join(src, "out", "tiny-0.2.0.tgz")); err != nil {
		t.Errorf("package: %v", err)
	}
	if got := k.kubectl(t, "get", "configmap", "baked-settings", "-n", ns, "-o", "jsonpath={.data.msg}"); got != "three" {
		t.Errorf("baked configmap %q", got)
	}
	if got := k.kubectl(t, "get", "configmap", "-n", ns, "-o", "name"); strings.Contains(got, "rel-settings") {
		t.Errorf("the release is still installed: %q", got)
	}
	if !hasLine(t, f, 2, "STATUS: deployed") || !hasLine(t, f, 2, "REVISION: 2") {
		t.Errorf("upgrade output %q", f.stepOutput(t, 2))
	}
	k.noSecrets(t, f, 9)
}
