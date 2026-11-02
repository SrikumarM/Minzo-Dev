// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

// fakeKubeScript records each call of kubectl or helm in its own file under REC: the tool and its
// arguments, its folder, KUBECONFIG with the file's mode and text, a pull secret's docker config
// and an applied .json manifest. It prints the kubeconfig, so the log shows what is masked.
const fakeKubeScript = `#!/bin/sh
n=$(ls 'REC' | wc -l)
{ echo "$(basename "$0") $*"; pwd; echo "kc=$KUBECONFIG"
  if [ -n "$KUBECONFIG" ]; then stat -c %a "$KUBECONFIG"; cat "$KUBECONFIG"; echo; fi
  prev=
  for a in "$@"; do
    case "$a" in --from-file=.dockerconfigjson=*) cat "${a#*=*=}"; echo;; esac
    [ "$prev" = -f ] && case "$a" in *.json) cat "$a"; echo;; esac
    prev=$a
  done
} > 'REC'/$((n+10))
case "$*" in
  *dry-run*) cat "$KUBE_OBJS"; exit 0;;
  kustomize*|template*) echo "kind: Rendered"; exit 0;;
  "version --short") echo "${FAKE_HELM_VERSION:-v3.16.4+g1}"; exit 0;;
  "get "*absent*) exit 0;;
  "get "*denied*) echo 'Error from server (Forbidden): configmaps "denied-cm" is forbidden' >&2; exit 1;;
  *fail-me*) echo boom >&2; exit 3;;
  ls*) echo "a warning" >&2;;
esac
[ -n "$KUBECONFIG" ] && { cat "$KUBECONFIG"; echo; }
echo done
`

// fakeKube puts fake kubectl and helm first on PATH and returns the folder of their calls.
func fakeKube(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake tools are shell scripts")
	}
	bin, rec := t.TempDir(), t.TempDir()
	for _, name := range []string{"kubectl", "helm"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(strings.ReplaceAll(fakeKubeScript, "REC", rec)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("KUBECONFIG", "")
	return rec
}

// kubeCall is the recorded call whose first line is want, or fails.
func kubeCall(t *testing.T, calls [][]string, want string) []string {
	t.Helper()
	for _, c := range calls {
		if c[0] == want {
			return c
		}
	}
	var got []string
	for _, c := range calls {
		got = append(got, c[0])
	}
	t.Fatalf("no call %q in %q", want, got)
	return nil
}

// kubeconfigOf is the kubeconfig text of a recorded call, after checking its mode and that the
// file is gone. It is "" when KUBECONFIG was not set.
func kubeconfigOf(t *testing.T, c []string, temp string) string {
	t.Helper()
	file := strings.TrimPrefix(c[2], "kc=")
	if file == "" {
		return ""
	}
	if !strings.HasPrefix(file, temp) || c[3] != "600" {
		t.Errorf("kubeconfig %s with mode %s, want 600 in %s", file, c[3], temp)
	}
	gone(t, file)
	return strings.Join(c[4:], "\n")
}

const kubeToken = "kube-secret-tok"

func kubeConns(m map[string]any) map[string]any {
	m["connections"] = map[string]protocol.Connection{
		"prod": {Kind: "kubernetes", URL: "https://prod.example:6443", Auth: protocol.ConnectionAuth{
			Kubeconfig: "apiVersion: v1\nkind: Config\nusers:\n- name: ci\n  user:\n    token: " + kubeToken}},
		"tok": {Kind: "kubernetes", URL: "https://tok.example:6443", Auth: protocol.ConnectionAuth{Token: "cluster-tok",
			CACert: "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n"}},
		"insecure": {Kind: "kubernetes", URL: "https://k3s:6443", Auth: protocol.ConnectionAuth{Token: "insecure-tok", Insecure: true}},
		"reg":      {Kind: "registry", URL: "https://reg.example", Auth: protocol.ConnectionAuth{Username: "reg-user", Password: "reg-pass"}},
	}
	return m
}

func noKubeSecret(t *testing.T, f *fakeReports, n int) {
	t.Helper()
	for seq := 1; seq <= n; seq++ {
		for _, l := range f.stepLines(t, seq) {
			if strings.Contains(l, kubeToken) || strings.Contains(l, "cluster-tok") || strings.Contains(l, "reg-pass") {
				t.Errorf("step %d logged a secret: %q", seq, l)
			}
		}
	}
}

// TestKubectlRun: the connection reaches kubectl as a 0600 kubeconfig in KUBECONFIG, deleted
// after; a pull secret's credentials go through a file; a ConfigMap that exists is kept unless
// forced; the output lands in KubectlOutput; login keeps the kubeconfig for the job, logout drops it.
func TestKubectlRun(t *testing.T) {
	newFakeTask(t)
	rec := fakeKube(t)
	work := t.TempDir()
	src, temp := filepath.Join(work, "12", "s"), filepath.Join(work, "_temp")
	writeTree(t, src, map[string]string{"k8s/app.yaml": "kind: Pod"})
	f := &fakeReports{}
	runInWork(t, f, work, kubeConns(fakeMessage(
		installStep("KubectlRun", map[string]string{"kubernetesServiceEndpoint": "prod", "namespace": "orders", "command": "apply",
			"useConfigurationFile": "true", "configuration": "k8s/app.yaml", "arguments": "--prune -l app=x", "secretName": "pull",
			"containerRegistryType": "Container Registry", "dockerRegistryEndpoint": "reg", "configMapName": "absent-cm",
			"configMapArguments": "--from-literal=a=b"}, "name", "k"),
		fakeStep(map[string]string{"env": "K_KUBECTLOUTPUT"}),
		installStep("KubectlRun", map[string]string{"kubernetesServiceEndpoint": "tok", "command": "get", "arguments": "pods",
			"outputFormat": "yaml", "configMapName": "settings"}),
		installStep("KubectlRun", map[string]string{"connectionType": "None", "command": "delete", "arguments": "pod fail-me"}),
		installStep("KubectlRun", map[string]string{"kubernetesServiceEndpoint": "reg", "command": "get"}, "condition", "always()"),
		installStep("KubectlRun", map[string]string{"kubernetesServiceEndpoint": "prod", "secretName": "pull", "command": "get"},
			"condition", "always()"),
	)))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Failed, protocol.Failed)
	calls := feedCalls(t, rec)
	apply := kubeCall(t, calls, "kubectl apply -n orders -f "+filepath.Join(src, "k8s/app.yaml")+" -o json --prune -l app=x")
	if kc := kubeconfigOf(t, apply, temp); !strings.Contains(kc, "token: "+kubeToken) {
		t.Errorf("kubeconfig %q", kc)
	}
	kubeCall(t, calls, "kubectl delete secret pull --ignore-not-found -n orders")
	for _, c := range calls {
		if strings.HasPrefix(c[0], "kubectl create secret generic pull -n orders --type=kubernetes.io/dockerconfigjson --from-file=.dockerconfigjson=") {
			file := strings.TrimPrefix(c[0], "kubectl create secret generic pull -n orders --type=kubernetes.io/dockerconfigjson --from-file=.dockerconfigjson=")
			gone(t, file)
			var cfg struct {
				Auths map[string]map[string]string `json:"auths"`
			}
			if err := json.Unmarshal([]byte(c[len(c)-1]), &cfg); err != nil || cfg.Auths["reg.example"]["password"] != "reg-pass" ||
				cfg.Auths["reg.example"]["auth"] != base64.StdEncoding.EncodeToString([]byte("reg-user:reg-pass")) {
				t.Errorf("pull secret config %q: %v", c[len(c)-1], err)
			}
		}
	}
	kubeCall(t, calls, "kubectl get configmap absent-cm -n orders --ignore-not-found -o name")
	kubeCall(t, calls, "kubectl create configmap absent-cm -n orders --from-literal=a=b")
	if !strings.HasPrefix(envLine(t, f, 2, "K_KUBECTLOUTPUT"), "apiVersion: v1") || !hasLine(t, f, 2, "done") || !hasLine(t, f, 2, "    token: ***") {
		t.Errorf("KubectlOutput %q", f.stepOutput(t, 2))
	}

	get := kubeCall(t, calls, "kubectl get -o yaml pods")
	var kc struct {
		Clusters []struct {
			Cluster map[string]any `json:"cluster"`
		} `json:"clusters"`
		Users []struct {
			User map[string]string `json:"user"`
		} `json:"users"`
	}
	if err := json.Unmarshal([]byte(kubeconfigOf(t, get, temp)), &kc); err != nil || kc.Clusters[0].Cluster["server"] != "https://tok.example:6443" ||
		kc.Users[0].User["token"] != "cluster-tok" || kc.Clusters[0].Cluster["certificate-authority-data"] !=
		base64.StdEncoding.EncodeToString([]byte("-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n")) {
		t.Errorf("token kubeconfig %+v: %v", kc, err)
	}
	kubeCall(t, calls, "kubectl get configmap settings --ignore-not-found -o name")
	if !hasLine(t, f, 3, "The configmap settings exists and is kept.") {
		t.Errorf("step 3 %q", f.stepOutput(t, 3))
	}
	if c := kubeCall(t, calls, "kubectl delete pod fail-me"); c[2] != "kc=" {
		t.Errorf("connectionType None set %s", c[2])
	}
	if !issueWith(f, 5, "did not receive kubernetes connection 'reg'") || !issueWith(f, 6, "cloud connections are not built yet") {
		t.Errorf("issues %q %q", issueTexts(f.record(5).Issues), issueTexts(f.record(6).Issues))
	}
	noKubeSecret(t, f, 6)
	if hasLine(t, f, 1, "    token: ***") == false {
		t.Errorf("the kubeconfig token is not masked: %q", f.stepOutput(t, 1))
	}

	f = &fakeReports{}
	runInWork(t, f, work, kubeConns(fakeMessage(
		installStep("KubectlRun", map[string]string{"kubernetesServiceEndpoint": "insecure", "command": "login"}),
		fakeStep(map[string]string{"env": "KUBECONFIG"}),
		installStep("KubectlRun", map[string]string{"command": "logout"}),
		fakeStep(map[string]string{"env": "KUBECONFIG"}),
	)))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	login := envLine(t, f, 2, "KUBECONFIG")
	if !strings.HasPrefix(login, temp) {
		t.Fatalf("login KUBECONFIG %q", login)
	}
	gone(t, login)
	if out := f.stepOutput(t, 4); !slices.Contains(out, "KUBECONFIG=") && !slices.Contains(out, "KUBECONFIG unset") {
		t.Errorf("logout left KUBECONFIG: %q", out)
	}

	// A ConfigMap kubectl may not read is not taken as missing: the step fails with kubectl's
	// error in its log and creates nothing.
	f = &fakeReports{}
	runInWork(t, f, work, kubeConns(fakeMessage(installStep("KubectlRun", map[string]string{"kubernetesServiceEndpoint": "prod",
		"command": "get", "configMapName": "denied-cm", "configMapArguments": "--from-literal=a=b"}))))
	wantResults(t, f, protocol.Failed)
	if !hasLine(t, f, 1, "Error from server (Forbidden)") || !issueWith(f, 1, "kubectl exited with code 1") {
		t.Errorf("denied get: %q %q", f.stepOutput(t, 1), issueTexts(f.record(1).Issues))
	}
	for _, c := range feedCalls(t, rec) {
		if strings.HasPrefix(c[0], "kubectl create configmap denied-cm") {
			t.Errorf("created after a failed get: %q", c[0])
		}
	}
}

// TestHelmRun: each command's arguments, the cluster through KUBECONFIG except for package, the
// outputs, Cloud refused at run time, and failOnStderr.
func TestHelmRun(t *testing.T) {
	newFakeTask(t)
	rec := fakeKube(t)
	work := t.TempDir()
	src, temp := filepath.Join(work, "12", "s"), filepath.Join(work, "_temp")
	f := &fakeReports{}
	ksc := "Kubernetes Service Connection"
	runInWork(t, f, work, kubeConns(fakeMessage(
		installStep("HelmRun", map[string]string{"connectionType": ksc, "kubernetesServiceConnection": "prod", "namespace": "orders",
			"command": "upgrade", "chartType": "FilePath", "chartPath": "charts/orders", "releaseName": "orders",
			"overrideValues": "image.tag=7\nreplicas=2", "valueFile": "values.yaml", "chartVersion": "1.2.3", "resetValues": "true"}, "name", "h"),
		fakeStep(map[string]string{"env": "H_HELMEXITCODE H_HELMOUTPUT"}),
		installStep("HelmRun", map[string]string{"connectionType": ksc, "kubernetesServiceConnection": "tok", "command": "install",
			"chartName": "bitnami/nginx", "waitForExecution": "false", "arguments": "--atomic"}),
		installStep("HelmRun", map[string]string{"command": "package", "chartPath": "charts/orders", "destination": "out",
			"updatedependency": "true", "chartVersion": "2.0.0"}),
		installStep("HelmRun", map[string]string{"command": "uninstall", "connectionType": "None", "releaseName": "orders"}),
		installStep("HelmRun", map[string]string{"command": "install", "chartName": "x"}),
		installStep("HelmRun", map[string]string{"connectionType": "None", "command": "rollback"}, "condition", "always()"),
		installStep("HelmRun", map[string]string{"connectionType": "None", "command": "ls", "failOnStderr": "true"}, "condition", "always()"),
	)))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded,
		protocol.Failed, protocol.Failed, protocol.Failed)
	calls := feedCalls(t, rec)
	up := kubeCall(t, calls, "helm upgrade orders "+filepath.Join(src, "charts/orders")+" --install --reset-values --version 1.2.3"+
		" --set image.tag=7 --set replicas=2 --values "+filepath.Join(src, "values.yaml")+" --wait --namespace orders")
	if kc := kubeconfigOf(t, up, temp); !strings.Contains(kc, "token: "+kubeToken) {
		t.Errorf("kubeconfig %q", kc)
	}
	if envLine(t, f, 2, "H_HELMEXITCODE") != "0" || !strings.HasPrefix(envLine(t, f, 2, "H_HELMOUTPUT"), "apiVersion: v1") || !hasLine(t, f, 2, "done") {
		t.Errorf("outputs %q", f.stepOutput(t, 2))
	}
	if kc := kubeconfigOf(t, kubeCall(t, calls, "helm install --generate-name bitnami/nginx --atomic"), temp); !strings.Contains(kc, `"token":"cluster-tok"`) {
		t.Errorf("token kubeconfig %q", kc)
	}
	dep := kubeCall(t, calls, "helm dependency update "+filepath.Join(src, "charts/orders"))
	pkg := kubeCall(t, calls, "helm package "+filepath.Join(src, "charts/orders")+" --destination "+filepath.Join(src, "out")+" --version 2.0.0")
	if dep[2] != "kc=" || pkg[2] != "kc=" {
		t.Errorf("package had a kubeconfig: %q %q", dep[2], pkg[2])
	}
	kubeCall(t, calls, "helm uninstall orders")
	if !issueWith(f, 6, "cloud connections are not built yet") || !issueWith(f, 7, "releaseName is required for rollback") ||
		!issueWith(f, 8, "failOnStderr") {
		t.Errorf("issues %q %q %q", issueTexts(f.record(6).Issues), issueTexts(f.record(7).Issues), issueTexts(f.record(8).Issues))
	}
	noKubeSecret(t, f, 8)

	// force is --force for Helm 3; Helm 4 renamed it and refuses it with server-side apply.
	for _, v := range []string{"v3.16.4+g1", "v4.3.1+gc0d08d0"} {
		t.Setenv("FAKE_HELM_VERSION", v)
		f := &fakeReports{}
		runInWork(t, f, work, kubeConns(fakeMessage(installStep("HelmRun", map[string]string{"connectionType": "None", "command": "upgrade",
			"chartName": "c", "releaseName": "r", "force": "true"}))))
		wantResults(t, f, protocol.Succeeded)
	}
	calls = feedCalls(t, rec)
	kubeCall(t, calls, "helm upgrade r c --install --force --wait")
	kubeCall(t, calls, "helm upgrade r c --install --force-replace --server-side=false --wait")
}

// TestK8sManifest: deploy reads the manifests through kubectl, swaps images and adds pull
// secrets, applies them and waits for each workload; the other actions run their one command;
// bake renders into a folder of Agent.TempDirectory without a cluster.
func TestK8sManifest(t *testing.T) {
	newFakeTask(t)
	rec := fakeKube(t)
	objs := filepath.Join(t.TempDir(), "objs.json")
	if err := os.WriteFile(objs, []byte(`{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"web","namespace":"orders"},
 "spec":{"template":{"spec":{"imagePullSecrets":[{"name":"existing"}],
  "containers":[{"name":"api","image":"registry.example.internal/orders-api:1"},{"name":"side","image":"registry.example.internal/orders-api-sidecar:1"}],
  "initContainers":[{"name":"init","image":"busybox"}]}}}}
{"apiVersion":"v1","kind":"List","items":[{"apiVersion":"v1","kind":"Service","metadata":{"name":"web"},"spec":{"ports":[{"port":80}]}},
 {"apiVersion":"apps/v1","kind":"StatefulSet","metadata":{"name":"db","namespace":"data"},"spec":{"template":{"spec":{"containers":[{"name":"db","image":"postgres:16"}]}}}}]}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBE_OBJS", objs)
	work := t.TempDir()
	src, temp := filepath.Join(work, "12", "s"), filepath.Join(work, "_temp")
	writeTree(t, src, map[string]string{"k8s/a.yaml": "a", "k8s/b.yaml": "b", "k8s/c.txt": "c"})
	f := &fakeReports{}
	runInWork(t, f, work, kubeConns(fakeMessage(
		installStep("K8sManifest", map[string]string{"kubernetesServiceConnection": "prod", "namespace": "orders", "manifests": "k8s/*.yaml",
			"containers": "registry.example.internal/orders-api:42\npostgres@sha256:abc\nmyreg.example/orders-api:42", "imagePullSecrets": "regcred\nexisting", "rolloutStatusTimeout": "300"}),
		installStep("K8sManifest", map[string]string{"action": "scale", "kubernetesServiceConnection": "tok", "kind": "deployment", "name": "web", "replicas": "3",
			"rolloutStatusTimeout": "2m"}),
		installStep("K8sManifest", map[string]string{"action": "patch", "kubernetesServiceConnection": "prod", "resourceToPatch": "name",
			"kind": "statefulset", "name": "db", "mergeStrategy": "merge", "patch": `{"spec":{"replicas":2}}`}),
		installStep("K8sManifest", map[string]string{"action": "patch", "kubernetesServiceConnection": "prod", "resourceFileToPatch": "k8s/a.yaml",
			"patch": `{"a":1}`}),
		installStep("K8sManifest", map[string]string{"action": "delete", "kubernetesServiceConnection": "prod", "namespace": "orders", "arguments": "deployment web"}),
		installStep("K8sManifest", map[string]string{"action": "createSecret", "kubernetesServiceConnection": "prod", "secretName": "regcred",
			"dockerRegistryEndpoint": "reg"}),
		installStep("K8sManifest", map[string]string{"action": "bake", "helmChart": "charts/orders", "releaseName": "orders",
			"overrides": "image.tag: 42", "overrideFiles": "v.yaml"}, "name", "bake"),
		fakeStep(map[string]string{"env": "BAKE_MANIFESTSBUNDLE", "sh": `cat "$BAKE_MANIFESTSBUNDLE/manifests.yaml"`}),
		installStep("K8sManifest", map[string]string{"action": "bake", "renderType": "kustomize", "kustomizationPath": "overlays/prod"}),
		installStep("K8sManifest", map[string]string{"action": "delete", "kubernetesServiceConnection": "prod", "arguments": "pod fail-me"}),
	)))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded,
		protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed)
	calls := feedCalls(t, rec)
	dry := kubeCall(t, calls, "kubectl create --dry-run=client -o json -f "+filepath.Join(src, "k8s/a.yaml")+" -f "+filepath.Join(src, "k8s/b.yaml")+" -n orders")
	kubeconfigOf(t, dry, temp)
	var apply []string
	for _, c := range calls {
		if strings.HasPrefix(c[0], "kubectl apply -f "+temp) && strings.HasSuffix(c[0], ".json -n orders") {
			apply = c
		}
	}
	if apply == nil {
		t.Fatalf("no apply in %q", calls)
	}
	gone(t, strings.Fields(apply[0])[3])
	var list struct {
		Kind  string           `json:"kind"`
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal([]byte(apply[len(apply)-1]), &list); err != nil || list.Kind != "List" || len(list.Items) != 3 {
		t.Fatalf("applied %q: %v", apply[len(apply)-1], err)
	}
	spec := podSpec(list.Items[0])
	b, _ := json.Marshal(spec)
	want := `{"containers":[{"image":"registry.example.internal/orders-api:42","name":"api"},{"image":"registry.example.internal/orders-api-sidecar:1","name":"side"}],` +
		`"imagePullSecrets":[{"name":"existing"},{"name":"regcred"}],"initContainers":[{"image":"busybox","name":"init"}]}`
	if string(b) != want {
		t.Errorf("deployment pod spec\n%s\nwant\n%s", b, want)
	}
	if b, _ := json.Marshal(podSpec(list.Items[2])); !strings.Contains(string(b), `"image":"postgres@sha256:abc"`) {
		t.Errorf("statefulset pod spec %s", b)
	}
	if list.Items[1]["spec"].(map[string]any)["imagePullSecrets"] != nil {
		t.Errorf("the service got pull secrets: %v", list.Items[1])
	}
	kubeCall(t, calls, "kubectl rollout status deployment/web --timeout=300s -n orders")
	kubeCall(t, calls, "kubectl rollout status statefulset/db --timeout=300s -n data")
	if !hasLine(t, f, 1, "Image registry.example.internal/orders-api:1 becomes registry.example.internal/orders-api:42") ||
		!hasLine(t, f, 1, "Image postgres:16 becomes postgres@sha256:abc") || len(f.record(1).Issues) != 1 ||
		!issueWith(f, 1, "the containers entry myreg.example/orders-api:42 matches no container image") {
		t.Errorf("deploy log %q, issues %q", f.stepOutput(t, 1), issueTexts(f.record(1).Issues))
	}
	kubeCall(t, calls, "kubectl scale deployment/web --replicas=3")
	kubeCall(t, calls, "kubectl rollout status deployment/web --timeout=2m")
	kubeCall(t, calls, `kubectl patch statefulset db --type merge -p {"spec":{"replicas":2}}`)
	kubeCall(t, calls, "kubectl rollout status statefulset/db --timeout=0s")
	kubeCall(t, calls, `kubectl patch -f `+filepath.Join(src, "k8s/a.yaml")+` --type strategic -p {"a":1}`)
	kubeCall(t, calls, "kubectl delete deployment web -n orders")
	kubeCall(t, calls, "kubectl delete secret regcred --ignore-not-found")
	tmpl := kubeCall(t, calls, "helm template orders "+filepath.Join(src, "charts/orders")+" --values "+filepath.Join(src, "v.yaml")+" --set image.tag=42")
	kust := kubeCall(t, calls, "kubectl kustomize "+filepath.Join(src, "overlays/prod"))
	if tmpl[2] != "kc=" || kust[2] != "kc=" {
		t.Errorf("bake had a kubeconfig: %q %q", tmpl[2], kust[2])
	}
	bundle := envLine(t, f, 8, "BAKE_MANIFESTSBUNDLE")
	if !strings.HasPrefix(bundle, temp) || !hasLine(t, f, 8, "kind: Rendered") {
		t.Errorf("bundle %s: %q", bundle, f.stepOutput(t, 8))
	}
	if !slices.ContainsFunc(f.record(10).Issues, func(is protocol.Issue) bool { return strings.Contains(is.Message, "exited with code 3") }) {
		t.Errorf("issues %q", issueTexts(f.record(10).Issues))
	}
	noKubeSecret(t, f, 10)
}

// TestKubeconfigSecrets: the credential values of a kubeconfig, YAML or JSON, are masked, and
// none of its other lines.
func TestKubeconfigSecrets(t *testing.T) {
	a := protocol.ConnectionAuth{Kubeconfig: "users:\n- name: u\n  user:\n    token: tok-1\n    client-key-data: a2V5\n" +
		"- name: v\n  user: {\"password\": \"pw-2\", \"token\": \"tok-3\"}\n    auth-provider:\n      config:\n        id-token: 'idt'\n        refresh-token: rt\n"}
	got := slices.DeleteFunc(a.Secrets(), func(s string) bool { return s == "" })
	if want := []string{"tok-1", "a2V5", "pw-2", "tok-3", "idt", "rt"}; !slices.Equal(got, want) {
		t.Errorf("secrets %q, want %q", got, want)
	}
}
