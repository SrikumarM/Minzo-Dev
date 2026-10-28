// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/batikair/pipelines/internal/protocol"
)

func init() {
	taskRunners["HelmRun@1"] = runHelmRun
}

// runHelmRun runs one Helm 3 command, with the cluster from a kubernetes connection unless the
// command is package (docs/tasks/HelmRun.md).
func runHelmRun(_ context.Context, s *stepRun) (string, error) {
	command := pick(inputOr(s, "command", "ls"), "create", "delete", "expose", "get", "install", "ls", "package",
		"rollback", "upgrade", "uninstall")
	helm, err := stepLookPath(s, "helm")
	if err != nil {
		return "", err
	}
	env := s.env
	if command != "package" {
		var done func()
		if env, done, err = kubeEnv(s, inputOr(s, "connectionType", "Cloud"), "kubernetesServiceConnection"); err != nil {
			return "", err
		}
		defer done()
	}
	chart := s.inputs["chartName"]
	if strings.EqualFold(s.inputs["chartType"], "FilePath") || command == "package" {
		if chart, err = inputPath(s, "chartPath"); err != nil {
			return "", err
		}
		if boolInput(s, "updatedependency", false) && (command == "install" || command == "package") {
			if ok, err := kubeRun(s, []string{helm, "dependency", "update", chart}, s.workDir, env); !ok {
				return protocol.Failed, err
			}
		}
	}
	release := s.inputs["releaseName"]
	needRelease := func() error {
		if release == "" {
			return errors.New("the input releaseName is required for " + command)
		}
		return nil
	}
	argv := []string{helm, command}
	switch command {
	case "install", "upgrade":
		switch {
		case command == "upgrade":
			if err := needRelease(); err != nil {
				return "", err
			}
			argv = append(argv, release, chart)
			if boolInput(s, "install", true) {
				argv = append(argv, "--install")
			}
			if boolInput(s, "resetValues", false) {
				argv = append(argv, "--reset-values")
			}
			if boolInput(s, "force", false) {
				force, err := helmForce(s, helm, env)
				if err != nil {
					return "", err
				}
				argv = append(argv, force...)
			}
		case release == "":
			argv = append(argv, "--generate-name", chart)
		default:
			argv = append(argv, release, chart)
		}
		if v := s.inputs["chartVersion"]; v != "" {
			argv = append(argv, "--version", v)
		}
		for _, l := range lines(s.inputs["overrideValues"]) {
			argv = append(argv, "--set", l)
		}
		if s.inputs["valueFile"] != "" {
			f, _ := inputPath(s, "valueFile")
			argv = append(argv, "--values", f)
		}
		if boolInput(s, "waitForExecution", true) {
			argv = append(argv, "--wait")
		}
	case "rollback", "uninstall", "delete":
		if err := needRelease(); err != nil {
			return "", err
		}
		argv = append(argv, release)
	case "package":
		argv = append(argv, chart, "--destination", s.underWorkDir(inputOr(s, "destination", "$(Build.ArtifactStagingDirectory)")))
		if v := s.inputs["chartVersion"]; v != "" {
			argv = append(argv, "--version", v)
		}
	case "create":
		if s.inputs["chartName"] == "" {
			return "", errors.New("the input chartName is required for create")
		}
		argv = append(argv, s.inputs["chartName"])
	}
	if ns := s.inputs["namespace"]; ns != "" && command != "package" && command != "create" {
		argv = append(argv, "--namespace", ns)
	}
	args, err := splitArgs(s.inputs["arguments"])
	if err != nil {
		return "", err
	}
	argv = append(argv, args...)
	// shortcut: publishPipelineMetadata records nothing, as there is no deployment record to attach the release to; record it when deployment records exist (TD-181)
	var out []string
	s.command(argv)
	res, err := runTapped(s, argv, s.workDir, env, "", func(l string) { out = append(out, s.m.Mask(l)) })
	if err == nil {
		s.mu.Lock()
		code := s.exitCode
		s.mu.Unlock()
		s.setOutput("helmExitCode", strconv.Itoa(code))
		s.setOutput("helmOutput", strings.Join(out, "\n"))
	}
	return res, err
}

// helmForce are the upgrade flags that replace resources: --force up to Helm 3; Helm 4 renamed
// it --force-replace and refuses it with server-side apply, its default.
func helmForce(s *stepRun, helm string, env []string) ([]string, error) {
	out, err := kubeCapture(s, []string{helm, "version", "--short"}, env)
	if err != nil {
		return nil, err
	}
	if v, _, ok := parseSemver(strings.TrimSpace(string(out))); ok && v.major >= 4 {
		return []string{"--force-replace", "--server-side=false"}, nil
	}
	return []string{"--force"}, nil
}
