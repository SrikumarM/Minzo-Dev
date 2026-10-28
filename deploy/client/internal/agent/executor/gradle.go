// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
)

func init() {
	taskRunners["GradleBuild@1"] = runGradleBuild
}

// runGradleBuild runs <wrapper> <options> <tasks> in workingDirectory and publishes the JUnit
// results.
func runGradleBuild(ctx context.Context, s *stepRun) (string, error) {
	wrapper := s.underWorkDir(cmp.Or(s.inputs["gradleWrapperFile"], "gradlew"))
	fi, err := os.Stat(wrapper)
	if err != nil {
		return "", fmt.Errorf("the Gradle wrapper cannot be read: %w", err)
	}
	env, err := javaEnv(s, slices.Clip(s.env))
	if err != nil {
		return "", err
	}
	env = append(env, "GRADLE_OPTS="+cmp.Or(s.inputs["gradleOptions"], "-Xmx1024m"))
	opts, err := splitArgs(s.inputs["options"])
	if err != nil {
		return "", err
	}
	argv := []string{wrapper}
	if runtime.GOOS != "windows" && fi.Mode()&0o111 == 0 {
		// A wrapper committed from Windows often lacks its executable bit.
		argv = []string{"sh", wrapper}
	}
	argv = append(append(argv, opts...), strings.Fields(cmp.Or(s.inputs["tasks"], "build"))...)
	result, err := runCLI(s, argv, dirInput(s, "workingDirectory"), env)
	if err != nil {
		return "", err
	}
	if err := publishJUnit(ctx, s, "**/TEST-*.xml"); err != nil {
		return "", err
	}
	return result, nil
}
