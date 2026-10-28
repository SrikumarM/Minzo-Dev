// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/batikair/pipelines/internal/protocol"
)

// The Kubernetes tasks of batch T3-2 (docs/tasks/KubectlRun.md, HelmRun.md and K8sManifest.md,
// ADR 0028) reach the cluster through a kubernetes connection written to a temporary kubeconfig,
// which they pass in KUBECONFIG, never on the command line, and delete when the step ends.
func init() {
	taskRunners["KubectlRun@1"] = runKubectlRun
}

// kubeEnv is the step's environment for kubectl and helm under connectionType ct: KUBECONFIG
// names a 0600 kubeconfig in Agent.TempDirectory written from the kubernetes connection that
// input names, which done deletes. None keeps the agent's own kubeconfig.
func kubeEnv(s *stepRun, ct, input string) (env []string, done func(), err error) {
	switch strings.ToLower(strings.ReplaceAll(ct, " ", "")) {
	case "none":
		return s.env, func() {}, nil
	case "cloud":
		return nil, nil, errors.New("connectionType Cloud: cloud connections are not built yet; use a kubernetes connection")
	}
	c, err := s.connection(input, "kubernetes")
	if err == nil && c == nil {
		err = fmt.Errorf("the input %s is required", input)
	}
	if err != nil {
		return nil, nil, err
	}
	file, err := writeKubeconfig(s.temp, c)
	if err != nil {
		return nil, nil, err
	}
	return append(slices.Clone(s.env), "KUBECONFIG="+file), func() { os.Remove(file) }, nil
}

// writeKubeconfig writes connection c as a kubeconfig file in dir: its own kubeconfig, or one
// built from its URL and token, as JSON, which kubectl and helm read like YAML.
func writeKubeconfig(dir string, c *protocol.Connection) (string, error) {
	b := []byte(c.Auth.Kubeconfig)
	if c.Auth.Kubeconfig == "" {
		cluster := map[string]any{"server": c.URL}
		if c.Auth.CACert != "" {
			cluster["certificate-authority-data"] = base64.StdEncoding.EncodeToString([]byte(c.Auth.CACert))
		}
		if c.Auth.Insecure {
			cluster["insecure-skip-tls-verify"] = true
		}
		b, _ = json.Marshal(map[string]any{"apiVersion": "v1", "kind": "Config", "current-context": "ci",
			"clusters": []any{map[string]any{"name": "ci", "cluster": cluster}},
			"users":    []any{map[string]any{"name": "ci", "user": map[string]string{"token": c.Auth.Token}}},
			"contexts": []any{map[string]any{"name": "ci", "context": map[string]string{"cluster": "ci", "user": "ci"}}}})
	}
	f, err := writeTemp(dir, "kubeconfig-*", b) // os.CreateTemp makes it 0600
	if err != nil {
		return "", fmt.Errorf("write the kubeconfig: %w", err)
	}
	return f, nil
}

// kubeRun logs argv and runs it to its end; ok is false when it failed the step.
func kubeRun(s *stepRun, argv []string, dir string, env []string) (ok bool, err error) {
	res, err := runCLI(s, argv, dir, env)
	return res == protocol.Succeeded, err
}

// kubeCapture logs argv and runs it as a step process in System.DefaultWorkingDirectory,
// returning its stdout unlogged: a manifest bundle or JSON the task reads. Its stderr goes to the
// log; a failure is an error.
func kubeCapture(s *stepRun, argv, env []string) ([]byte, error) {
	s.command(argv)
	out, r, err := capture(s, argv, env)
	if err == nil && r.exitCode != 0 {
		err = fmt.Errorf("%s exited with code %d", filepath.Base(argv[0]), r.exitCode)
	}
	if err != nil {
		return nil, err
	}
	return []byte(strings.Join(out, "\n") + "\n"), nil
}

// kubeExists reports whether kubectl get finds the object; any failure other than not found,
// such as a denied request, is an error.
func kubeExists(s *stepRun, kubectl string, env []string, args ...string) (bool, error) {
	out, err := kubeCapture(s, append(append([]string{kubectl, "get"}, args...), "--ignore-not-found", "-o", "name"), env)
	return strings.TrimSpace(string(out)) != "", err
}

// nsArgs is -n namespace, or nothing.
func nsArgs(ns string) []string {
	if ns == "" {
		return nil
	}
	return []string{"-n", ns}
}

// kubeObject creates a secret or ConfigMap with kubectl create <what> name args. An existing one
// is deleted first with force, else kept as it is.
func kubeObject(s *stepRun, kubectl, dir string, env []string, ns, what, name string, force bool, args ...string) (bool, error) {
	kind := strings.Fields(what)[0]
	if force {
		if ok, err := kubeRun(s, append([]string{kubectl, "delete", kind, name, "--ignore-not-found"}, nsArgs(ns)...), dir, env); !ok {
			return ok, err
		}
	} else if found, err := kubeExists(s, kubectl, env, append([]string{kind, name}, nsArgs(ns)...)...); err != nil {
		return false, err
	} else if found {
		s.log(fmt.Sprintf("The %s %s exists and is kept.", kind, name))
		return true, nil
	}
	argv := append(append([]string{kubectl, "create"}, strings.Fields(what)...), name)
	return kubeRun(s, append(append(argv, nsArgs(ns)...), args...), dir, env)
}

// kubeSecret creates secret name: an image pull secret from the registry connection reg, or a
// generic one from arguments. The pull secret's credentials go in a 0600 file, never argv.
func kubeSecret(s *stepRun, kubectl, dir string, env []string, ns, name, secretType, arguments string,
	reg *protocol.Connection, force bool) (bool, error) {
	if !strings.EqualFold(secretType, "dockerRegistry") {
		args, err := splitArgs(arguments)
		if err != nil {
			return false, err
		}
		return kubeObject(s, kubectl, dir, env, ns, "secret generic", name, force, args...)
	}
	if reg == nil {
		return false, errors.New("an image pull secret needs the input dockerRegistryEndpoint, a registry connection")
	}
	cfg, _ := json.Marshal(map[string]any{"auths": map[string]any{registryKey(registryHost(reg.URL)): map[string]string{
		"username": reg.Auth.Username, "password": reg.Auth.Password, "auth": registryAuth(reg)}}})
	file, err := writeTemp(s.temp, "dockerconfig-*.json", cfg)
	if err != nil {
		return false, err
	}
	defer os.Remove(file)
	return kubeObject(s, kubectl, dir, env, ns, "secret generic", name, force,
		"--type=kubernetes.io/dockerconfigjson", "--from-file=.dockerconfigjson="+file)
}

// noOutputFormat are the kubectl commands that take no -o json or yaml.
var noOutputFormat = []string{"", "delete", "exec", "logs", "rollout", "top"}

// runKubectlRun runs kubectl <command> with a secret and a ConfigMap made first when asked.
// login keeps the kubeconfig for the later steps of the job, and logout removes it.
func runKubectlRun(_ context.Context, s *stepRun) (string, error) {
	command := pick(s.inputs["command"], "apply", "create", "delete", "exec", "expose", "get", "login", "logout", "logs",
		"rollout", "run", "set", "top")
	if command == "logout" {
		if f := envValue(s.env, "KUBECONFIG"); f != "" && strings.HasPrefix(f, s.temp+string(filepath.Separator)) {
			os.Remove(f)
		}
		s.setJobEnv("KUBECONFIG", "")
		return protocol.Succeeded, nil
	}
	env, done, err := kubeEnv(s, inputOr(s, "connectionType", "Kubernetes Service Connection"), "kubernetesServiceEndpoint")
	if err != nil {
		return "", err
	}
	if command == "login" {
		// The agent empties Agent.TempDirectory at the job's end, and the kubeconfig with it.
		if f := envValue(env, "KUBECONFIG"); f != envValue(s.env, "KUBECONFIG") {
			s.setJobEnv("KUBECONFIG", f)
			s.log("KUBECONFIG is set for the later steps of the job.")
		}
		return protocol.Succeeded, nil
	}
	defer done()
	kubectl, err := stepLookPath(s, "kubectl")
	if strings.EqualFold(s.inputs["versionOrLocation"], "location") {
		kubectl, err = inputPath(s, "specifyLocation")
	}
	if err != nil {
		return "", err
	}
	dir, ns := s.workDir, s.inputs["namespace"]
	if d := s.inputs["workingDirectory"]; d != "" {
		dir = s.underWorkDir(d)
	}
	if name := s.inputs["secretName"]; name != "" {
		var reg *protocol.Connection
		if strings.EqualFold(inputOr(s, "secretType", "dockerRegistry"), "dockerRegistry") {
			if !strings.EqualFold(inputOr(s, "containerRegistryType", "Cloud Container Registry"), "Container Registry") {
				return "", errors.New("containerRegistryType Cloud Container Registry: cloud connections are not built yet; use Container Registry")
			}
			if reg, err = s.connection("dockerRegistryEndpoint", "registry"); err != nil {
				return "", err
			}
		}
		ok, err := kubeSecret(s, kubectl, dir, env, ns, name, inputOr(s, "secretType", "dockerRegistry"),
			s.inputs["secretArguments"], reg, boolInput(s, "forceUpdate", true))
		if !ok {
			return protocol.Failed, err
		}
	}
	if name := s.inputs["configMapName"]; name != "" {
		args, err := splitArgs(s.inputs["configMapArguments"])
		if err != nil {
			return "", err
		}
		if boolInput(s, "useConfigMapFile", false) {
			file, err := inputPath(s, "configMapFile")
			if err != nil {
				return "", err
			}
			args = []string{"--from-file=" + file}
		}
		if ok, err := kubeObject(s, kubectl, dir, env, ns, "configmap", name, boolInput(s, "forceUpdateConfigMap", false), args...); !ok {
			return protocol.Failed, err
		}
	}
	argv := []string{kubectl}
	if command != "" {
		argv = append(argv, command)
	}
	argv = append(argv, nsArgs(ns)...)
	if boolInput(s, "useConfigurationFile", false) {
		file, err := s.inputs["configuration"], error(nil)
		switch {
		case strings.EqualFold(s.inputs["configurationType"], "inline"):
			file, err = writeTemp(s.temp, "manifest-*.yaml", []byte(s.inputs["inline"]))
			defer os.Remove(file)
		case !strings.Contains(file, "://"): // kubectl reads a URL itself
			file, err = inputPath(s, "configuration")
		}
		if err != nil {
			return "", err
		}
		argv = append(argv, "-f", file)
	}
	if f := pick(inputOr(s, "outputFormat", "json"), "json", "yaml", "none"); f != "none" && !slices.Contains(noOutputFormat, command) {
		argv = append(argv, "-o", f)
	}
	args, err := splitArgs(s.inputs["arguments"])
	if err != nil {
		return "", err
	}
	var out []string
	s.command(append(argv, args...))
	res, err := runTapped(s, append(argv, args...), dir, env, "", func(l string) { out = append(out, s.m.Mask(l)) })
	if err == nil {
		s.setOutput("KubectlOutput", strings.Join(out, "\n"))
	}
	return res, err
}
