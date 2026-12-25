// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/cmdline"
)

// run reads and checks every input, then runs the command once, with no shell.
func run(r *task.Run, sys cmdline.System) error {
	c, err := cmdline.Read()
	if err != nil {
		return err
	}
	line, input, err := commandLine()
	if err != nil {
		return err
	}
	if err := c.Check(sys); err != nil {
		return err
	}
	if err := checkProgram(sys, line, input, c.Chdir); err != nil {
		return err
	}
	start := time.Now()
	res, runErr := sys.Run(r, c.Cmd(line))
	cmdline.SetOutputs(r, sys, c, res, start, time.Now(), nil)
	return runErr
}

// commandLine is the command line to run, from cmd as written or from argv quoted, and the input it came from.
func commandLine() (line, input string, err error) {
	cmd, argvText := task.Input("cmd"), task.Input("argv")
	switch {
	case cmd != "" && argvText != "":
		return "", "", errors.New("give the input cmd or the input argv, not both")
	case cmd == "" && argvText == "":
		return "", "", errors.New("the input cmd or the input argv is required")
	case cmd != "":
		input, line = "cmd", cmd
		if strings.ContainsAny(cmd, "\r\n\x00") {
			return "", "", errors.New("the input cmd is one command line; it holds a line break or a NUL character")
		}
		if strings.HasPrefix(cmd, `"`) && !strings.Contains(cmd[1:], `"`) {
			return "", "", errors.New(`the input cmd starts with a " that is not closed`)
		}
	default:
		input = "argv"
		var argv []string
		for _, a := range strings.Split(argvText, "\n") {
			if a = strings.TrimSpace(a); a != "" {
				argv = append(argv, a)
			}
		}
		if line, err = quoteArgv(argv); err != nil {
			return "", "", fmt.Errorf("the input argv: %w", err)
		}
	}
	if n := cmdline.LineLen(line); n > cmdline.MaxLine {
		return "", "", fmt.Errorf("the input %s makes a command line of %d characters; Windows takes at most %d", input, n, cmdline.MaxLine)
	}
	prog := program(line)
	if prog == "" {
		return "", "", fmt.Errorf("the input %s names no program", input)
	}
	if strings.HasPrefix(prog, "-") {
		return "", "", fmt.Errorf("the input %s names the program %q, which starts with -", input, prog)
	}
	return line, input, nil
}

// checkProgram finds the program, so a missing one fails before anything runs. A batch file
// given as argv is refused: cmd.exe would read its arguments again, so the quoting would not hold.
// A relative path such as tools\x.exe is taken from chdir, as Windows starts it from there.
func checkProgram(sys cmdline.System, line, input, chdir string) error {
	prog := program(line)
	find := prog
	if chdir != "" && !cmdline.WindowsAbs(prog) && strings.ContainsAny(prog, `\/`) {
		find = strings.TrimRight(chdir, `\/`) + `\` + prog
	}
	file, err := sys.LookPath(find)
	if err != nil {
		return fmt.Errorf("the program %s of the input %s was not found: %v", prog, input, err)
	}
	if input == "argv" {
		// cmd.exe itself splits its line by its own rules, where \" is no escape and & | < > act outside quotes.
		f := strings.ToLower(strings.ReplaceAll(file, `\`, "/"))
		switch ext := path.Ext(f); {
		case ext == ".bat", ext == ".cmd":
			return fmt.Errorf("the input argv names the batch file %s, whose arguments cmd.exe reads again, so the quoting would not hold; "+
				"give it as the input cmd, or use WinShell with executable cmd", file)
		case path.Base(f) == "cmd.exe":
			return fmt.Errorf("the input argv names %s, which reads its arguments by its own rules, so the quoting would not hold; "+
				"give it as the input cmd, or use WinShell with executable cmd", file)
		}
	}
	return nil
}

// program is the program a Windows command line starts with: up to the closing quote when it
// starts with ", else its first word. cmdrun reads the line the same way.
func program(line string) string {
	s := strings.TrimLeft(line, " \t")
	if rest, ok := strings.CutPrefix(s, `"`); ok {
		name, _, _ := strings.Cut(rest, `"`)
		return name
	}
	if f := strings.Fields(s); len(f) > 0 {
		return f[0]
	}
	return ""
}
