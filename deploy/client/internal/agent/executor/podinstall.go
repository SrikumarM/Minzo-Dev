// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"fmt"

	"github.com/batikair/pipelines/internal/protocol"
)

// PodInstall@1 (docs/tasks/PodInstall.md, ADR 0028): pod install, after pod repo update when
// forceRepoUpdate asks for it. CocoaPods itself finds the Podfile's Xcode project.
func init() {
	taskRunners["PodInstall@1"] = runPodInstall
}

func runPodInstall(_ context.Context, s *stepRun) (string, error) {
	pod, err := stepLookPath(s, "pod")
	if err != nil {
		return "", fmt.Errorf("%w: install CocoaPods on the agent", err)
	}
	dir := dirInput(s, "workingDirectory")
	if boolInput(s, "forceRepoUpdate", false) {
		if r, err := runCLI(s, []string{pod, "repo", "update"}, dir, s.env); err != nil || r != protocol.Succeeded {
			return r, err
		}
	}
	argv := []string{pod, "install"}
	if p := s.inputs["projectDirectory"]; p != "" {
		argv = append(argv, "--project-directory="+s.underWorkDir(p))
	}
	return runCLI(s, argv, dir, s.env)
}
