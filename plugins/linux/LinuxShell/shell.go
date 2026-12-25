// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"minzo.dev/plugins/internal/cmdrun"
	"minzo.dev/plugins/internal/task"
)

// defaultShell runs the commands when the input executable is empty.
const defaultShell = "/bin/sh"

// execFunc runs one command: cmdrun.Run, or a fake in tests.
type execFunc func(*task.Run, cmdrun.Cmd) (cmdrun.Result, error)

// run reads and checks every input, skips when a creates or removes gate says so, checks that
// the shell exists, and runs it. The rc, stdout and stderr outputs are set on failure too.
// The commands are the user's own shell text, so they are not checked: running them is the task.
func run(r *task.Run, execute execFunc) error {
	c, err := readInputs()
	if err != nil {
		return err
	}
	skip, err := cmdrun.Skip(c)
	if err != nil {
		return err
	}
	if skip {
		cmdrun.SetOutputs(cmdrun.Result{Skipped: true})
		return nil
	}
	if err := findProgram(c.Argv[0]); err != nil {
		return fmt.Errorf("the input executable: %w", err)
	}
	res, err := execute(r, c)
	cmdrun.SetOutputs(res)
	return err
}

// readInputs builds the shell command from the inputs.
func readInputs() (cmdrun.Cmd, error) {
	var c cmdrun.Cmd
	script, free := task.Input("cmd"), task.Input("freeForm")
	switch {
	case script != "" && free != "":
		return c, errors.New("give the input cmd or the input freeForm, not both")
	case script == "" && free == "":
		return c, errors.New("the input cmd is required (or give freeForm)")
	case script == "":
		script = free
	}
	if strings.ContainsRune(script, 0) {
		return c, errors.New("the input cmd holds a NUL byte")
	}
	shell, err := executable("executable")
	if err != nil {
		return c, err
	}
	c.Argv = []string{shell, "-c", script}
	if strings.HasPrefix(script, "-") || strings.HasPrefix(script, "+") {
		// -- ends the shell's options, so the commands are run, not read as options. Only here, as
		// a program that is not a POSIX shell, such as python3, would take -- for its program text.
		c.Argv = []string{shell, "-c", "--", script}
	}
	if c.Dir, err = folder("chdir"); err != nil {
		return c, err
	}
	if c.Creates, err = gate("creates"); err != nil {
		return c, err
	}
	if c.Removes, err = gate("removes"); err != nil {
		return c, err
	}
	if c.Stdin, err = stdin(); err != nil {
		return c, err
	}
	return c, nil
}

// executable reads the shell: an absolute path or a name to look up on PATH, defaultShell when empty.
func executable(name string) (string, error) {
	v, err := oneLine(name)
	if err != nil || v == "" {
		return defaultShell, err
	}
	for i := 0; i < len(v); i++ {
		if c := v[i]; !(strings.IndexByte("/._+-=,@%:", c) >= 0 ||
			'0' <= c && c <= '9' || 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z') {
			return "", fmt.Errorf("the input %s %q may hold only letters, digits and / . _ + - = , @ %% :", name, v)
		}
	}
	switch {
	case strings.HasPrefix(v, "-"):
		return "", fmt.Errorf("the input %s %q starts with -", name, v)
	case strings.Contains(v, "/") && !filepath.IsAbs(v):
		return "", fmt.Errorf("the input %s %q must be an absolute path or a name found on PATH", name, v)
	}
	for _, part := range strings.Split(v, "/") {
		if part == ".." {
			return "", fmt.Errorf("the input %s must be a path without .. parts", name)
		}
	}
	return v, nil
}

// oneLine reads an input that must not hold a line break.
func oneLine(name string) (string, error) {
	v := task.Input(name)
	if strings.ContainsAny(v, "\r\n\x00") {
		return "", fmt.Errorf("the input %s must be one line", name)
	}
	return v, nil
}

// folder reads an optional folder input: it must exist, and comes back absolute.
func folder(name string) (string, error) {
	v, err := oneLine(name)
	if err != nil || v == "" {
		return "", err
	}
	for _, part := range strings.Split(v, "/") {
		if part == ".." {
			return "", fmt.Errorf("the input %s must be a path without .. parts", name)
		}
	}
	abs, err := filepath.Abs(v)
	if err != nil {
		return "", fmt.Errorf("the input %s: %w", name, err)
	}
	if fi, err := os.Stat(abs); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("the input %s: %s is not a folder", name, abs)
	}
	return abs, nil
}

// gate reads a creates or removes input: a path or a glob pattern.
func gate(name string) (string, error) {
	v, err := oneLine(name)
	if err != nil || v == "" {
		return "", err
	}
	if _, err := filepath.Match(v, ""); err != nil {
		return "", fmt.Errorf("the input %s is not a valid path pattern: %v", name, err)
	}
	return v, nil
}

// stdin reads the text for the shell's input, without its trailing line breaks, plus one
// line break when stdinAddNewline is true (the default).
func stdin() (string, error) {
	add, set, err := task.Bool("stdinAddNewline")
	if err != nil {
		return "", err
	}
	// Read as it is: task.Input would also trim the spaces the text starts with.
	raw := os.Getenv("INPUT_" + task.EnvName("stdin"))
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}
	s := strings.TrimRight(raw, "\r\n")
	if add || !set {
		s += "\n"
	}
	return s, nil
}

// findProgram checks that the shell can be started: an absolute path must be an executable
// file, a name must be found on PATH.
func findProgram(prog string) error {
	if !filepath.IsAbs(prog) {
		if _, err := exec.LookPath(prog); err != nil {
			return fmt.Errorf("the shell %s is not found on PATH", prog)
		}
		return nil
	}
	fi, err := os.Stat(prog)
	switch {
	case err != nil:
		return fmt.Errorf("the shell %s is not found", prog)
	case !fi.Mode().IsRegular() || fi.Mode()&0o111 == 0:
		return fmt.Errorf("the shell %s is not an executable file", prog)
	}
	return nil
}
