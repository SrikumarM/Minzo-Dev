// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

// The CLI wrappers of the third Tier 2 batch (docs/tasks/GoCli.md, MavenBuild.md, GradleBuild.md,
// MsBuildRun.md and SolutionBuild.md, ADR 0028) share the helpers of this file.
func init() {
	taskRunners["GoCli@1"] = runGoCli
}

// runGoCli runs go <command> <arguments> in workingDirectory.
func runGoCli(_ context.Context, s *stepRun) (string, error) {
	cmd := strings.Fields(pick(inputOr(s, "command", "get"), "get", "build", "test", "custom"))
	if len(cmd) == 1 && cmd[0] == "custom" {
		if cmd = strings.Fields(s.inputs["customCommand"]); len(cmd) == 0 {
			return "", errors.New("the input customCommand is required when command = custom")
		}
	}
	args, err := splitArgs(s.inputs["arguments"])
	if err != nil {
		return "", err
	}
	goExe, err := stepLookPath(s, "go")
	if err != nil {
		return "", err
	}
	return runCLI(s, append(append([]string{goExe}, cmd...), args...), dirInput(s, "workingDirectory"), s.env)
}

// stepLookPath finds program name on the step's PATH, which holds the folders earlier steps
// prepended (InstallGo@1 and the other installers); exec.LookPath reads only the agent's own. A
// step that runs in a container looks inside it.
func stepLookPath(s *stepRun, name string) (string, error) {
	if s.ctr != nil {
		return s.ctr.lookPath(s.ctx, name, s.env)
	}
	for _, dir := range filepath.SplitList(envValue(s.env, "PATH")) {
		if dir == "" {
			continue
		}
		// With a folder in the name, LookPath checks that file, adding PATHEXT on Windows.
		if p, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s is not on the agent's PATH", name)
}

// envValue is the value of name in env, "" when it is not set; the last entry of a name wins.
func envValue(env []string, name string) string {
	v := ""
	for _, kv := range env {
		if k, val, ok := strings.Cut(kv, "="); ok && foldEnv(k) == foldEnv(name) {
			v = val
		}
	}
	return v
}

// dirInput is the folder input name under System.DefaultWorkingDirectory, or
// Build.SourcesDirectory when it is empty.
func dirInput(s *stepRun, name string) string {
	if d := s.inputs[name]; d != "" {
		return s.underWorkDir(d)
	}
	return s.sources
}

// runCLI logs argv as the step's command line and runs it to its end; a non-zero exit fails
// the step.
func runCLI(s *stepRun, argv []string, dir string, env []string) (string, error) {
	s.command(argv)
	return runScript(s, argv, dir, env, "", false)
}
