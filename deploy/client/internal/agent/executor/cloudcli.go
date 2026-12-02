// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"

	"minzo.dev/minzo/internal/protocol"
)

// CloudCli@1 (docs/tasks/CloudCli.md, design/cloud-tasks-plan.md) signs the provider's CLI in with
// a cloud connection, then runs a script that uses it. Unlike CloudCommand@1, the script runs
// through a shell, so it may pipe, loop and call the CLI several times.
func init() {
	taskRunners["CloudCli@1"] = runCloudCli
}

func runCloudCli(_ context.Context, s *stepRun) (string, error) {
	conn, binary, err := cloudConn(s, "cloudConnection")
	if err != nil {
		return "", err
	}
	bin, err := stepLookPath(s, binary)
	if err != nil {
		return "", fmt.Errorf("%s is not on the agent's PATH; install it on the image or with an install step", binary)
	}
	env, done, failed, err := cloudSession(s, bin, conn.Provider, cloudAuth(conn),
		inputOr(s, "region", conn.Region),
		!boolInput(s, "useGlobalConfig", false),
		boolInput(s, "exposeCredentials", false),
		boolInput(s, "visibleCliLogin", true))
	if err != nil {
		return "", err
	}
	defer done()
	if failed {
		return protocol.Failed, nil // the sign-in command failed and already recorded an issue
	}

	stderrInput(s) // failOnStandardError -> failOnStderr
	return runCloudScript(s, env)
}

// runCloudScript writes the step's script and runs it with the sign-in environment, in
// workingDirectory. scriptType picks the shell; the script is a file (scriptPath) or inline text.
func runCloudScript(s *stepRun, env []string) (string, error) {
	inline := strings.EqualFold(s.inputs["scriptLocation"], "inlineScript")
	dir := workingDir(s, s.workDir)
	args, err := splitArgs(s.inputs["arguments"])
	if err != nil {
		return "", err
	}

	switch strings.ToLower(s.inputs["scriptType"]) {
	case "bash":
		file, err := cloudScript(s, inline, ".sh")
		if err != nil {
			return "", err
		}
		bash, err := s.bashPath()
		if err != nil {
			return "", err
		}
		argv := append([]string{bash, "--noprofile", "--norc", "-e", filepath.ToSlash(file)}, args...)
		return runScript(s, argv, dir, env, "", false)

	case "pscore", "ps":
		exe := "pwsh"
		if strings.EqualFold(s.inputs["scriptType"], "ps") {
			if runtime.GOOS != "windows" {
				return "", fmt.Errorf("scriptType ps (Windows PowerShell) runs only on a Windows agent; use pscore for pwsh")
			}
			exe = "powershell.exe"
		}
		text := s.inputs["inlineScript"]
		if !inline {
			file, err := inputPath(s, "scriptPath")
			if err != nil {
				return "", err
			}
			text = ". " + psQuote(file)
			if a := s.inputs["arguments"]; a != "" {
				text += " " + a
			}
		}
		// The BOM makes Windows PowerShell read the file as UTF-8, not in the ANSI code page.
		wrapper, err := writeScript(s, ".ps1", string([]byte{0xef, 0xbb, 0xbf})+text)
		if err != nil {
			return "", err
		}
		argv := []string{exe, "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Unrestricted",
			"-Command", powerShellCommand(wrapper, false, false)}
		return runScript(s, argv, dir, env, "", false)

	case "batch":
		if runtime.GOOS != "windows" {
			return "", fmt.Errorf("scriptType batch runs only on a Windows agent")
		}
		file := s.inputs["scriptPath"]
		if inline {
			// cmd.exe runs a batch file with LF line ends wrongly around labels and goto.
			text := strings.ReplaceAll(strings.ReplaceAll(s.inputs["inlineScript"], "\r\n", "\n"), "\n", "\r\n")
			if file, err = writeScript(s, ".cmd", text); err != nil {
				return "", err
			}
		} else if file, err = inputPath(s, "scriptPath"); err != nil {
			return "", err
		}
		return runScript(s, []string{"cmd.exe"}, dir, env, cmdScriptLine(file, s.inputs["arguments"], ""), false)

	default:
		return "", fmt.Errorf("the input scriptType is %q: use bash, pscore, ps or batch", s.inputs["scriptType"])
	}
}

// cloudScript is the script to run: an inline script written to a temp file with extension ext, or
// the scriptPath file.
func cloudScript(s *stepRun, inline bool, ext string) (string, error) {
	if inline {
		return writeScript(s, ext, s.inputs["inlineScript"])
	}
	return inputPath(s, "scriptPath")
}
