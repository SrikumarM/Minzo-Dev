// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/minzo/internal/protocol"
)

func init() {
	taskRunners["K8sManifest@1"] = runK8sManifest
}

// runK8sManifest runs one action of docs/tasks/K8sManifest.md. The canary actions do not
// compile, so every action here works on the stable workloads.
func runK8sManifest(_ context.Context, s *stepRun) (string, error) {
	action := pick(inputOr(s, "action", "deploy"), "bake", "createSecret", "delete", "deploy", "patch", "scale")
	if action == "bake" {
		return k8sBake(s)
	}
	kubectl, err := stepLookPath(s, "kubectl")
	if err != nil {
		return "", err
	}
	env, done, err := kubeEnv(s, inputOr(s, "connectionType", "kubernetesServiceConnection"), "kubernetesServiceConnection")
	if err != nil {
		return "", err
	}
	defer done()
	ns, dir := s.inputs["namespace"], s.workDir
	timeout := "--timeout=" + inputOr(s, "rolloutStatusTimeout", "0") // 0 waits without a limit
	if _, err := strconv.Atoi(strings.TrimPrefix(timeout, "--timeout=")); err == nil {
		timeout += "s" // a plain number is seconds; a value with a unit, such as 2m, goes as it is
	}
	run := func(args ...string) (bool, error) {
		return kubeRun(s, append(append([]string{kubectl}, args...), nsArgs(ns)...), dir, env)
	}
	var ok bool
	switch action {
	case "deploy":
		return k8sDeploy(s, kubectl, env, ns, timeout)
	case "createSecret":
		var reg *protocol.Connection
		if reg, err = s.connection("dockerRegistryEndpoint", "registry"); err == nil {
			ok, err = kubeSecret(s, kubectl, dir, env, ns, s.inputs["secretName"], inputOr(s, "secretType", "dockerRegistry"),
				s.inputs["secretArguments"], reg, true)
		}
	case "delete":
		var args []string
		if args, err = splitArgs(s.inputs["arguments"]); err == nil {
			ok, err = run(append([]string{"delete"}, args...)...)
		}
	case "patch":
		target := []string{strings.ToLower(s.inputs["kind"]), s.inputs["name"]}
		if !strings.EqualFold(inputOr(s, "resourceToPatch", "file"), "name") {
			var f string
			f, err = inputPath(s, "resourceFileToPatch")
			target = []string{"-f", f}
		}
		if err == nil {
			ok, err = run(append(append([]string{"patch"}, target...), "--type", pick(inputOr(s, "mergeStrategy", "strategic"),
				"json", "merge", "strategic"), "-p", s.inputs["patch"])...)
		}
		// shortcut: a patch found by file is not waited for, as its kind is unknown without reading the manifest; read it when users need the wait (TD-182)
		if ok && target[0] != "-f" && target[0] != "replicaset" {
			ok, err = run("rollout", "status", target[0]+"/"+target[1], timeout)
		}
	case "scale":
		kind := strings.ToLower(s.inputs["kind"])
		if ok, err = run("scale", kind+"/"+s.inputs["name"], "--replicas="+s.inputs["replicas"]); ok && kind != "replicaset" {
			ok, err = run("rollout", "status", kind+"/"+s.inputs["name"], timeout)
		}
	default:
		return "", fmt.Errorf("action %s is not supported", action)
	}
	if !ok {
		return protocol.Failed, err
	}
	return protocol.Succeeded, nil
}

// k8sDeploy reads the manifests through kubectl as JSON, swaps in the containers' images and
// adds the pull secrets, applies the result and waits for each workload's rollout.
func k8sDeploy(s *stepRun, kubectl string, env []string, ns, timeout string) (string, error) {
	files, err := globFind(s.workDir, s.inputs["manifests"], true, false)
	if err == nil && len(files) == 0 {
		err = fmt.Errorf("no manifest matches %s", s.inputs["manifests"])
	}
	if err != nil {
		return "", err
	}
	argv := []string{kubectl, "create", "--dry-run=client", "-o", "json"}
	for _, f := range files {
		argv = append(argv, "-f", f)
	}
	raw, err := kubeCapture(s, append(argv, nsArgs(ns)...), env)
	if err != nil {
		return "", err
	}
	objs, err := jsonObjects(raw)
	if err != nil {
		return "", fmt.Errorf("read the manifests: %w", err)
	}
	images, secrets := lines(s.inputs["containers"]), lines(s.inputs["imagePullSecrets"])
	matched := map[string]bool{}
	for _, o := range objs {
		if spec := podSpec(o); spec != nil {
			for _, sw := range setImages(spec, images) {
				matched[sw[1]] = true
				s.log(fmt.Sprintf("Image %s becomes %s", sw[0], sw[1]))
			}
			addPullSecrets(spec, secrets)
		}
	}
	for _, img := range images {
		if !matched[img] {
			// A warning, not a failure, as the reference task deploys on.
			s.warn(fmt.Sprintf("the containers entry %s matches no container image in the manifests, so it was not deployed", img))
		}
	}
	b, _ := json.Marshal(map[string]any{"apiVersion": "v1", "kind": "List", "items": objs})
	file, err := writeTemp(s.temp, "manifests-*.json", b)
	if err != nil {
		return "", err
	}
	defer os.Remove(file)
	if ok, err := kubeRun(s, append([]string{kubectl, "apply", "-f", file}, nsArgs(ns)...), s.workDir, env); !ok {
		return protocol.Failed, err
	}
	for _, o := range objs {
		kind, _ := o["kind"].(string)
		if !slices.Contains([]string{"Deployment", "StatefulSet", "DaemonSet"}, kind) {
			continue
		}
		meta, _ := o["metadata"].(map[string]any)
		name, _ := meta["name"].(string)
		objNS, _ := meta["namespace"].(string)
		if objNS == "" {
			objNS = ns
		}
		argv := append([]string{kubectl, "rollout", "status", strings.ToLower(kind) + "/" + name, timeout}, nsArgs(objNS)...)
		if ok, err := kubeRun(s, argv, s.workDir, env); !ok {
			return protocol.Failed, err
		}
	}
	return protocol.Succeeded, nil
}

// jsonObjects reads the objects kubectl printed: one JSON value per object, or a List of them.
func jsonObjects(raw []byte) ([]map[string]any, error) {
	var out []map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	for {
		var o map[string]any
		if err := dec.Decode(&o); errors.Is(err, io.EOF) {
			return out, nil
		} else if err != nil {
			return nil, err
		}
		if items, ok := o["items"].([]any); ok && o["kind"] == "List" {
			for _, it := range items {
				if m, ok := it.(map[string]any); ok {
					out = append(out, m)
				}
			}
			continue
		}
		out = append(out, o)
	}
}

// podSpec is the pod spec of a workload object, nil for any other kind.
func podSpec(o map[string]any) map[string]any {
	var path []string
	switch o["kind"] {
	case "Pod":
		path = []string{"spec"}
	case "Deployment", "ReplicaSet", "StatefulSet", "DaemonSet", "Job", "ReplicationController":
		path = []string{"spec", "template", "spec"}
	case "CronJob":
		path = []string{"spec", "jobTemplate", "spec", "template", "spec"}
	}
	if path == nil {
		return nil
	}
	m := o
	for _, k := range path {
		if m, _ = m[k].(map[string]any); m == nil {
			return nil
		}
	}
	return m
}

// imageName is an image reference without its tag or digest.
func imageName(ref string) string {
	ref, _, _ = strings.Cut(ref, "@")
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		return ref[:i]
	}
	return ref
}

// setImages replaces the image of each container whose image has the name of one of images and
// returns the swaps made, old image and new.
func setImages(spec map[string]any, images []string) [][2]string {
	var swaps [][2]string
	for _, key := range []string{"containers", "initContainers"} {
		cs, _ := spec[key].([]any)
		for _, c := range cs {
			m, _ := c.(map[string]any)
			old, _ := m["image"].(string)
			for _, img := range images {
				if old != "" && imageName(old) == imageName(img) {
					m["image"] = img
					swaps = append(swaps, [2]string{old, img})
				}
			}
		}
	}
	return swaps
}

// addPullSecrets adds each secret the spec's imagePullSecrets do not name yet.
func addPullSecrets(spec map[string]any, secrets []string) {
	list, _ := spec["imagePullSecrets"].([]any)
	for _, name := range secrets {
		if !slices.ContainsFunc(list, func(e any) bool { m, _ := e.(map[string]any); return m["name"] == name }) {
			list = append(list, map[string]any{"name": name})
		}
	}
	if len(list) > 0 {
		spec["imagePullSecrets"] = list
	}
}

// helmSetEscape escapes one --set value as helm reads it, so the value stays one value: helm
// starts another key=value at a comma, reads a backslash as an escape, and reads a leading { as a
// list, after whose } another key may follow. Numbers and true or false keep their type, which
// --set-string would lose.
func helmSetEscape(v string) string {
	v = strings.NewReplacer(`\`, `\\`, ",", `\,`).Replace(v)
	if strings.HasPrefix(v, "{") {
		v = `\` + v
	}
	return v
}

// k8sBake renders manifests with helm template, kompose convert or kubectl kustomize into a new
// folder in Agent.TempDirectory and sets manifestsBundle to it. Nothing reaches the cluster.
func k8sBake(s *stepRun) (string, error) {
	bundle, err := os.MkdirTemp(s.temp, "baked-manifests-*")
	if err != nil {
		return "", err
	}
	var argv []string
	switch pick(inputOr(s, "renderType", "helm"), "helm", "kompose", "kustomize") {
	case "helm":
		helm, err := stepLookPath(s, "helm")
		if err != nil {
			return "", err
		}
		chart, err := inputPath(s, "helmChart")
		if err != nil {
			return "", err
		}
		argv = []string{helm, "template"}
		if r := s.inputs["releaseName"]; r != "" {
			argv = append(argv, r)
		}
		argv = append(argv, chart)
		if ns := s.inputs["namespace"]; ns != "" {
			argv = append(argv, "--namespace", ns)
		}
		for _, f := range lines(s.inputs["overrideFiles"]) {
			argv = append(argv, "--values", s.underWorkDir(f))
		}
		for _, o := range lines(s.inputs["overrides"]) {
			k, v, _ := strings.Cut(o, ":")
			argv = append(argv, "--set", strings.TrimSpace(k)+"="+helmSetEscape(strings.TrimSpace(v)))
		}
	case "kustomize":
		kubectl, err := stepLookPath(s, "kubectl")
		if err != nil {
			return "", err
		}
		path, err := inputPath(s, "kustomizationPath")
		if err != nil {
			return "", err
		}
		argv = []string{kubectl, "kustomize", path}
	case "kompose":
		kompose, err := stepLookPath(s, "kompose")
		if err != nil {
			return "", err
		}
		file, err := inputPath(s, "dockerComposeFile")
		if err != nil {
			return "", err
		}
		if ok, err := kubeRun(s, []string{kompose, "convert", "-f", file, "-o", bundle}, s.workDir, s.env); !ok {
			return protocol.Failed, err
		}
	}
	if argv != nil {
		out, err := kubeCapture(s, argv, s.env)
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(bundle, "manifests.yaml"), out, 0o600); err != nil {
			return "", err
		}
	}
	s.log("Rendered the manifests into " + bundle)
	s.setOutput("manifestsBundle", bundle)
	return protocol.Succeeded, nil
}
