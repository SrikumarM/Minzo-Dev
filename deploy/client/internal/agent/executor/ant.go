// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
)

func init() {
	taskRunners["AntBuild@1"] = runAntBuild
}

// runAntBuild runs ant -buildfile <buildFile> <options> <targets> and publishes the JUnit
// results (docs/tasks/AntBuild.md).
// shortcut: no coverage instrumentation, so Cobertura and JaCoCo are compile errors, add build-file instrumentation when a pipeline needs Ant coverage (TD-164)
func runAntBuild(ctx context.Context, s *stepRun) (string, error) {
	file := s.underWorkDir(cmp.Or(s.inputs["buildFile"], "build.xml"))
	if _, err := os.Stat(file); err != nil {
		return "", fmt.Errorf("the Ant build file cannot be read: %w", err)
	}
	ant, err := stepLookPath(s, "ant")
	if err != nil {
		return "", err
	}
	env := slices.Clip(s.env)
	if home := s.inputs["antHomeDirectory"]; home != "" {
		env = append(env, "ANT_HOME="+home)
	}
	// javaEnv reads the JDK folder under its Maven name.
	if v := s.inputs["jdkUserInputDirectory"]; v != "" {
		s.inputs["jdkDirectory"] = v
	}
	if env, err = javaEnv(s, env); err != nil {
		return "", err
	}
	opts, err := splitArgs(s.inputs["options"])
	if err != nil {
		return "", err
	}
	argv := append(append([]string{ant, "-buildfile", file}, opts...), strings.Fields(s.inputs["targets"])...)
	result, err := runCLI(s, argv, s.workDir, env)
	if err != nil {
		return "", err
	}
	return result, publishJUnit(ctx, s, "**/TEST-*.xml")
}
