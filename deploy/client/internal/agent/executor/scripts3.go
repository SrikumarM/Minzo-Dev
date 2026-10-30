// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/batikair/pipelines/internal/protocol"
)

// The script-file tasks of batch T3-1 (docs/tasks/CmdScript.md and ShScript.md, ADR 0028).
func init() {
	taskRunners["CmdScript@1"] = runCmdScript
	taskRunners["ShScript@1"] = runShScript
}

// runCmdScript runs a batch file with cmd.exe and, with modifyEnvironment, carries the
// variables it set over to the later steps of the job.
func runCmdScript(_ context.Context, s *stepRun) (string, error) {
	if runtime.GOOS != "windows" {
		return "", errors.New("CmdScript@1 runs on Windows agents only: use ShScript@1 or BashScript@1")
	}
	file, err := scriptFile(s, "filename")
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(file)
	if d := s.inputs["workingFolder"]; d != "" {
		dir = s.underWorkDir(d)
	}
	stderrInput(s)
	envFile := ""
	if boolInput(s, "modifyEnvironment", false) {
		f, err := writeScript(s, ".env", "")
		if err != nil {
			return "", err
		}
		defer os.Remove(f)
		envFile = f
	}
	line := cmdScriptLine(file, s.inputs["arguments"], envFile)
	s.log("##[command]" + oneLine(line))
	result, err := runScript(s, []string{"cmd.exe"}, dir, s.env, line, false)
	if err != nil || result != protocol.Succeeded || envFile == "" {
		return result, err
	}
	out, err := os.ReadFile(envFile)
	if err != nil {
		return "", fmt.Errorf("read the environment the batch file left: %w", err)
	}
	set, skipped := envChanges(s.env, string(out))
	for _, kv := range set {
		k, v, _ := strings.Cut(kv, "=")
		s.setJobEnv(k, v)
		s.log("Set " + k + " for the later steps")
	}
	for _, k := range skipped {
		s.warn("the variable " + k + " has characters outside ASCII and was not carried over to the later steps")
	}
	return result, nil
}

// cmdScriptLine is the cmd.exe command line that calls file with args and, when envFile is
// set, writes the environment the file left to envFile after a zero exit. Built by hand, as in
// cmdExeLine, because cmd.exe does not understand Go's quoting.
func cmdScriptLine(file, args, envFile string) string {
	c := `CALL "` + file + `"`
	if args != "" {
		c += " " + args
	}
	if envFile != "" {
		c += ` && SET > "` + envFile + `"`
	}
	return `cmd.exe /D /E:ON /V:OFF /S /C "` + c + `"`
}

// envChanges reads the output of cmd.exe's SET and returns the NAME=value pairs that are new or
// differ from start, and the names of changed values it skipped.
// shortcut: SET writes in the console code page, so a value with bytes outside ASCII is skipped with a warning, read the code page when a toolchain needs such values (TD-163)
func envChanges(start []string, setOutput string) (set, skipped []string) {
	for line := range strings.SplitSeq(strings.ReplaceAll(setOutput, "\r\n", "\n"), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok || k == "" {
			continue
		}
		if envValue(start, k) == v { // SET never prints an empty value
			continue
		}
		if strings.ContainsFunc(v, func(r rune) bool { return r > 0x7f }) {
			skipped = append(skipped, k)
			continue
		}
		set = append(set, k+"="+v)
	}
	return set, skipped
}

// runShScript runs bash <scriptPath> <args>, in the script's folder unless disableAutoCwd.
func runShScript(_ context.Context, s *stepRun) (string, error) {
	file, err := scriptFile(s, "scriptPath")
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(file)
	if boolInput(s, "disableAutoCwd", false) {
		dir = s.workDir
		if d := s.inputs["cwd"]; d != "" {
			dir = s.underWorkDir(d)
		}
	}
	args, err := splitArgs(s.inputs["args"])
	if err != nil {
		return "", err
	}
	bash, err := s.bashPath()
	if err != nil {
		return "", err
	}
	stderrInput(s)
	return runCLI(s, append([]string{bash, filepath.ToSlash(file)}, args...), dir, s.env)
}

// scriptFile is the file input name under System.DefaultWorkingDirectory; it must exist.
func scriptFile(s *stepRun, name string) (string, error) {
	file, err := inputPath(s, name)
	if err != nil {
		return "", err
	}
	if fi, err := os.Stat(file); err != nil || fi.IsDir() {
		return "", fmt.Errorf("the script file %s cannot be read", file)
	}
	return file, nil
}

// stderrInput hands failOnStandardError to runScript, which reads failOnStderr.
func stderrInput(s *stepRun) {
	if v := s.inputs["failOnStandardError"]; v != "" {
		s.inputs["failOnStderr"] = v
	}
}
