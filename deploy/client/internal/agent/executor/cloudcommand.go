// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"minzo.dev/minzo/internal/protocol"
)

// CloudCommand@1 (docs/tasks/CloudCommand.md, design/cloud-tasks-plan.md) signs in to a cloud
// connection's provider and runs that provider's CLI with an argument list, no shell: a pipeline
// value cannot inject a second command.
func init() {
	taskRunners["CloudCommand@1"] = runCloudCommand
}

// cloudCommandToken is a single token of the command path (a subcommand name), kept conservative so
// the command input cannot smuggle a flag or an injection attempt; flags and values go in arguments.
var cloudCommandToken = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func runCloudCommand(_ context.Context, s *stepRun) (string, error) {
	conn, binary, err := cloudConn(s, "cloudConnection")
	if err != nil {
		return "", err
	}
	bin, err := stepLookPath(s, binary)
	if err != nil {
		return "", fmt.Errorf("%s is not on the agent's PATH; install it on the image or with an install step", binary)
	}

	// command is the whole command path, split on whitespace; each token is a safe subcommand name.
	var cmd []string
	for _, t := range strings.Fields(s.inputs["command"]) {
		if !cloudCommandToken.MatchString(t) {
			return "", fmt.Errorf("command token %q is not a valid %s subcommand; flags and values go in arguments", t, binary)
		}
		cmd = append(cmd, t)
	}
	if len(cmd) == 0 {
		return "", errors.New("the input command is required")
	}
	args, err := splitArgs(s.inputs["arguments"])
	if err != nil {
		return "", err
	}

	env, done, failed, err := cloudSession(s, bin, conn.Provider, cloudAuth(conn), inputOr(s, "region", conn.Region), true, false, true)
	if err != nil {
		return "", err
	}
	defer done()
	if failed {
		return protocol.Failed, nil // the sign-in command failed and already recorded an issue
	}

	dir := s.workDir
	if d := s.inputs["workingDirectory"]; d != "" {
		dir = s.underWorkDir(d)
	}
	argv := append(append([]string{bin}, cmd...), args...)
	stderrInput(s) // failOnStandardError -> failOnStderr
	s.command(argv)
	return runScript(s, argv, dir, env, "", false)
}
