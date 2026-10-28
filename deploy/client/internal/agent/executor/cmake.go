// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
)

func init() {
	taskRunners["CMakeBuild@1"] = runCMakeBuild
}

// runCMakeBuild runs cmake <cmakeArgs> in workingDirectory, which it creates, directly or through
// the platform's shell with runInsideShell (docs/tasks/CMakeBuild.md).
func runCMakeBuild(_ context.Context, s *stepRun) (string, error) {
	dir := s.underWorkDir(cmp.Or(s.inputs["workingDirectory"], "build"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create the folder %s: %w", dir, err)
	}
	cmake, err := stepLookPath(s, "cmake")
	if err != nil {
		return "", err
	}
	args := s.inputs["cmakeArgs"]
	if !boolInput(s, "runInsideShell", false) {
		words, err := splitArgs(args)
		if err != nil {
			return "", err
		}
		return runCLI(s, append([]string{cmake}, words...), dir, s.env)
	}
	if runtime.GOOS == "windows" {
		line := `cmd.exe /D /S /C ""` + cmake + `" ` + args + `"`
		s.log("##[command]" + oneLine(line))
		return runScript(s, []string{"cmd.exe"}, dir, s.env, line, false)
	}
	quoted := "'" + strings.ReplaceAll(cmake, "'", `'\''`) + "'"
	return runCLI(s, []string{"sh", "-c", quoted + " " + args}, dir, s.env)
}
